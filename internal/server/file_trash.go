package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var fileTrashToken = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

func fileTrashDirectory(token string) string { return ".meshara-file-" + token }

func versionBackupPath(token string) string {
	return filepath.Join(fileTrashDirectory(token), "original")
}

type trashedFileView struct {
	Token     string    `json:"token"`
	Path      string    `json:"path"`
	Bytes     int64     `json:"bytes"`
	Replaced  bool      `json:"replaced"`
	TrashedAt time.Time `json:"trashedAt"`
}

type fileTrashInput struct {
	IDPath
	Token string `path:"token" pattern:"^[A-Z2-7]{26,64}$"`
}

func (s *Service) listFileTrash(ctx context.Context, in *struct {
	IDPath
	Offset int32 `query:"offset" minimum:"0"`
}) (*result[[]trashedFileView], error) {
	rows, err := s.pool.Query(ctx, `SELECT t.token, t.file_path, t.size_bytes, t.replaced, t.trashed_at
		FROM file_trash t JOIN projects p ON p.id = t.project_id
		WHERE p.id = $1 AND NOT p.deleted AND t.version_file_id IS NULL
		ORDER BY t.trashed_at DESC, t.token LIMIT 100 OFFSET $2`, in.ID, in.Offset)
	if err != nil {
		return nil, resourceError(err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (trashedFileView, error) {
		var item trashedFileView
		err := row.Scan(&item.Token, &item.Path, &item.Bytes, &item.Replaced, &item.TrashedAt)
		return item, err
	})
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[[]trashedFileView]{Body: items}, nil
}

func (s *Service) restoreFileTrash(ctx context.Context, in *fileTrashInput) (*result[struct {
	Path string `json:"path"`
}], error) {
	name, err := s.changeFileTrash(ctx, in, true, nil)
	if err != nil {
		return nil, resourceError(err)
	}
	response := &result[struct {
		Path string `json:"path"`
	}]{}
	response.Body.Path = name
	return response, nil
}

func (s *Service) deleteFileTrash(ctx context.Context, in *fileTrashInput) (*struct{}, error) {
	if _, err := s.changeFileTrash(ctx, in, false, nil); err != nil {
		return nil, resourceError(err)
	}
	return nil, nil
}

func (s *Service) changeFileTrash(ctx context.Context, in *fileTrashInput, restoring bool, versionFileID *int64) (string, error) {
	if !fileTrashToken.MatchString(in.Token) {
		return "", huma.Error404NotFound("Trash entry not found")
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	project, err := s.q.GetProject(ctx, in.ID)
	if err != nil {
		return "", err
	}
	tx, err := s.beginImportPublication(ctx, project.LibraryID)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	library, err := s.q.GetLibrary(ctx, project.LibraryID)
	if err != nil {
		return "", err
	}
	directory, err := s.allowedRoot(library.RootPath)
	if err != nil || directory != library.RootPath {
		return "", huma.Error503ServiceUnavailable("Library unavailable")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var name, kind, label string
	var size int64
	var modified time.Time
	err = tx.QueryRow(ctx, `DELETE FROM file_trash WHERE token = $1 AND project_id = $2
		AND version_file_id IS NOT DISTINCT FROM $3::bigint
		RETURNING file_path, kind, label, size_bytes, modified_at`, in.Token, in.ID, versionFileID).Scan(&name, &kind, &label, &size, &modified)
	if err != nil {
		return "", err
	}
	staging := fileTrashDirectory(in.Token)
	backup := versionBackupPath(in.Token)
	commit := func() error {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return tx.Commit(finish)
	}
	if !restoring {
		err := purgeProjectFiles(root, []string{filepath.ToSlash(backup)}, commit)
		if err == nil {
			_ = root.Remove(staging)
		}
		return "", err
	}
	if err := checkProjectFileParents(root, backup); err != nil {
		return "", huma.Error409Conflict("The stored revision is unavailable")
	}
	stat, err := root.Lstat(backup)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != size || stat.ModTime().UnixMicro() != modified.UnixMicro() {
		return "", huma.Error409Conflict("The stored revision is unavailable or changed on disk")
	}
	name, local, err := restoreFileDestination(ctx, tx, root, project.LibraryID, name, in.Token)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO files (library_id, project_id, relative_path, kind, label, size_bytes, modified_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, project.LibraryID, project.ID, name, kind, label, size, modified); err != nil {
		return "", err
	}
	if err := copyProjectFile(root, backup, local); err != nil {
		return "", huma.Error409Conflict("Could not restore the file to its destination")
	}
	if err := commit(); err != nil {
		var dbError *pgconn.PgError
		if errors.Is(err, pgx.ErrTxCommitRollback) || errors.As(err, &dbError) {
			return "", errors.Join(err, root.Remove(local))
		}
		return "", huma.Error500InternalServerError("Could not confirm restore. Both copies were kept.")
	}
	if err := root.Remove(backup); err != nil {
		return name, huma.Error500InternalServerError("The file was restored, but the copy in " + staging + " could not be removed")
	}
	_ = root.Remove(staging)
	return name, nil
}

func restoreFileDestination(ctx context.Context, tx pgx.Tx, root *os.Root, libraryID int64, name, token string) (string, string, error) {
	local, err := filepath.Localize(name)
	if err != nil || local == "." {
		return "", "", huma.Error409Conflict("Invalid original file path")
	}
	if err := checkProjectFileParents(root, local); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", huma.Error409Conflict("The original file folder is unavailable")
	}
	_, err = root.Lstat(local)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	var indexed bool
	if queryErr := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM files WHERE library_id = $1 AND relative_path = $2)`,
		libraryID, name).Scan(&indexed); queryErr != nil {
		return "", "", queryErr
	}
	// Restore beside a newer revision instead of overwriting its bytes or catalog record.
	if err == nil || indexed {
		name = path.Join(path.Dir(name), "restored-"+token, path.Base(name))
		local, err = filepath.Localize(name)
		if err != nil {
			return "", "", err
		}
	}
	if err := root.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return "", "", err
	}
	if err := checkProjectFileParents(root, local); err != nil {
		return "", "", err
	}
	return name, local, nil
}
