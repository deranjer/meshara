package server

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"meshara/internal/db/catalog"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Service) deleteProject(ctx context.Context, in *struct {
	IDPath
	Body struct {
		Confirmation string `json:"confirmation" minLength:"1" maxLength:"240"`
	}
}) (*struct{}, error) {
	if err := s.purgeProject(ctx, in.ID, in.Body.Confirmation); err != nil {
		return nil, resourceError(err)
	}
	return nil, nil
}

func (s *Service) purgeProject(ctx context.Context, id int64, confirmation string) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()

	project, err := s.q.GetProject(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.beginImportPublication(ctx, project.LibraryID)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	var title string
	if err := tx.QueryRow(ctx, "SELECT title FROM projects WHERE id = $1 AND NOT deleted FOR UPDATE", id).Scan(&title); err != nil {
		return err
	}
	if title != confirmation {
		return huma.Error400BadRequest("Type the exact project name to confirm deletion")
	}
	q := catalog.New(tx)
	library, err := q.GetLibrary(ctx, project.LibraryID)
	if err != nil {
		return err
	}
	directory, err := s.allowedRoot(library.RootPath)
	if err != nil || directory != library.RootPath {
		return huma.Error503ServiceUnavailable("Library unavailable")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	// Deleting these rows locks file membership before touching disk. A file
	// concurrently moved to a different project is excluded by PostgreSQL.
	rows, err := tx.Query(ctx, "DELETE FROM files WHERE project_id = $1 RETURNING relative_path", id)
	if err != nil {
		return err
	}
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	rows, err = tx.Query(ctx, "SELECT token FROM file_trash WHERE project_id = $1", id)
	if err != nil {
		return err
	}
	tokens, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, token := range tokens {
		if !fileTrashToken.MatchString(token) {
			return errors.New("invalid file trash token")
		}
		paths = append(paths, fileTrashDirectory(token)+"/original")
	}
	if _, err := tx.Exec(ctx, "DELETE FROM projects WHERE id = $1", id); err != nil {
		return err
	}
	err = purgeProjectFiles(root, paths, func() error {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return tx.Commit(finish)
	})
	if err == nil {
		for _, token := range tokens {
			_ = root.Remove(fileTrashDirectory(token))
		}
	}
	return err
}

func purgeProjectFiles(root *os.Root, paths []string, commit func() error) error {
	staging := ".meshara-delete-" + rand.Text()
	if err := root.Mkdir(staging, 0700); err != nil {
		return huma.Error409Conflict("Cannot stage files for deletion in this library")
	}
	type stagedFile struct{ original, backup string }
	staged := make([]stagedFile, 0, len(paths))
	restore := func(failure error) error {
		for i := len(staged) - 1; i >= 0; i-- {
			file := staged[i]
			if _, err := root.Lstat(file.original); !errors.Is(err, fs.ErrNotExist) {
				slog.Error("Project deletion rollback would overwrite an existing path", "path", file.original, "staging", staging)
				return huma.Error500InternalServerError("Deletion was interrupted. Some files remain in " + staging)
			}
			if err := moveProjectFile(root, file.backup, file.original); err != nil {
				slog.Error("Could not restore staged project file", "path", file.original, "staging", staging, "error", err)
				return huma.Error500InternalServerError("Deletion was interrupted. Some files remain in " + staging)
			}
		}
		_ = root.RemoveAll(staging)
		return failure
	}
	for _, name := range paths {
		local, err := filepath.Localize(name)
		if err != nil || local == "." {
			return restore(huma.Error409Conflict("A project file has an invalid path"))
		}
		err = checkProjectFileParents(root, local)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return restore(huma.Error409Conflict("A project file is in a folder that moved or became a link"))
		}
		info, err := root.Lstat(local)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return restore(huma.Error409Conflict("A project file is unavailable or is no longer a regular file"))
		}
		backup := filepath.Join(staging, local)
		if err := root.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return restore(huma.Error409Conflict("Could not stage " + name + " for deletion"))
		}
		if err := moveProjectFile(root, local, backup); err != nil {
			slog.Warn("Could not stage project file for deletion", "path", name, "error", err)
			return restore(huma.Error409Conflict("Could not remove " + name + " from its folder"))
		}
		staged = append(staged, stagedFile{local, backup})
	}
	if err := commit(); err != nil {
		var dbError *pgconn.PgError
		if errors.Is(err, pgx.ErrTxCommitRollback) || errors.As(err, &dbError) {
			return restore(err)
		}
		slog.Error("Could not confirm project deletion commit", "staging", staging, "error", err)
		return huma.Error500InternalServerError("Could not confirm deletion. Staged files remain in " + staging)
	}
	if err := root.RemoveAll(staging); err != nil {
		slog.Error("Could not purge staged project files", "staging", staging, "error", err)
		return huma.Error500InternalServerError("The project was removed from the catalog. Some files remain in " + staging)
	}
	return nil
}

func moveProjectFile(root *os.Root, from, to string) error {
	err := root.Rename(from, to)
	// Some Windows filesystems reject the handle-relative rename operation.
	// Keep both the copy and the removal rooted when that happens.
	const windowsInvalidHandle = syscall.Errno(6)
	if runtime.GOOS != "windows" || !errors.Is(err, windowsInvalidHandle) {
		return err
	}
	if err := copyProjectFile(root, from, to); err != nil {
		return err
	}
	if err := root.Remove(from); err != nil {
		_ = root.Remove(to)
		return err
	}
	return nil
}

func copyProjectFile(root *os.Root, from, to string) error {
	input, err := root.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	original, err := input.Stat()
	if err != nil {
		return err
	}
	if !original.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	output, err := root.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, original.Mode().Perm())
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = root.Remove(to)
		}
	}()
	written, copyErr := io.Copy(output, io.LimitReader(input, original.Size()+1))
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return err
	}
	current, err := root.Lstat(from)
	if err != nil {
		return err
	}
	if written != original.Size() || !os.SameFile(original, current) ||
		original.Size() != current.Size() || !original.ModTime().Equal(current.ModTime()) {
		return errors.New("file changed while being staged")
	}
	if err := root.Chtimes(to, original.ModTime(), original.ModTime()); err != nil {
		return err
	}
	if err := input.Close(); err != nil {
		return err
	}
	complete = true
	return nil
}

func checkProjectFileParents(root *os.Root, local string) error {
	parent := filepath.Dir(local)
	if parent == "." {
		return nil
	}
	if err := checkProjectFileParents(root, parent); err != nil {
		return err
	}
	info, err := root.Lstat(parent)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fs.ErrInvalid
	}
	return nil
}
