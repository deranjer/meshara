package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"meshara/internal/db/catalog"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Service) changeFileContents(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	if err := s.applyFileChange(w, r, id, ""); err != nil {
		status := resourceError(err)
		http.Error(w, status.Error(), status.GetStatus())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) applyFileChange(w http.ResponseWriter, r *http.Request, id int64, revision string) error {
	ctx := r.Context()
	item, err := s.q.GetFile(ctx, id)
	if err != nil {
		return err
	}
	library, err := s.q.GetLibrary(ctx, item.LibraryID)
	if err != nil {
		return err
	}
	if library.ReadOnly {
		return huma.Error403Forbidden("Library is read-only")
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
	token := rand.Text()
	staging := fileTrashDirectory(token)
	if err := root.Mkdir(staging, 0700); err != nil {
		return huma.Error409Conflict("Cannot stage changes in this library")
	}
	staged := filepath.Join(staging, "replacement")
	backup := filepath.Join(staging, "original")
	preserve := false
	defer func() {
		if !preserve {
			_ = root.Remove(staged)
			_ = root.Remove(backup)
			_ = root.Remove(staging)
		}
	}()
	replacing := r.Method == http.MethodPut || revision != ""
	var replacement fs.FileInfo
	var note string
	if replacing && revision == "" {
		replacement, err = stageReplacement(w, r, root, staged, filepath.Ext(item.RelativePath), &note)
		if err != nil {
			return err
		}
	}

	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.beginImportPublication(ctx, library.ID)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	item, err = catalog.New(tx).LockFile(ctx, id)
	if err != nil {
		return err
	}
	if revision != "" {
		if !fileTrashToken.MatchString(revision) {
			return huma.Error404NotFound("Revision not found")
		}
		var size int64
		var modified time.Time
		if err := tx.QueryRow(ctx, `SELECT size_bytes, modified_at, version_note FROM file_trash
			WHERE version_file_id = $1 AND token = $2`, id, revision).Scan(&size, &modified, &note); err != nil {
			return err
		}
		source := versionBackupPath(revision)
		if err := checkProjectFileParents(root, source); err != nil {
			return huma.Error409Conflict("The stored revision is unavailable")
		}
		info, err := root.Lstat(source)
		if err != nil || !info.Mode().IsRegular() || info.Size() != size || info.ModTime().UnixMicro() != modified.UnixMicro() {
			return huma.Error409Conflict("The stored revision is unavailable or changed on disk")
		}
		if err := copyProjectFile(root, source, staged); err != nil {
			return err
		}
		now := time.Now()
		if err := root.Chtimes(staged, now, now); err != nil {
			return err
		}
		replacement, err = root.Stat(staged)
		if err != nil {
			return err
		}
	}
	local, err := filepath.Localize(item.RelativePath)
	if err != nil || local == "." {
		return huma.Error409Conflict("The file path is unavailable")
	}
	if err := checkProjectFileParents(root, local); err != nil && (revision == "" && replacing || !errors.Is(err, fs.ErrNotExist)) {
		return huma.Error409Conflict("The file folder is unavailable or was moved")
	}
	if revision != "" {
		if err := root.MkdirAll(filepath.Dir(local), 0755); err != nil {
			return err
		}
		if err := checkProjectFileParents(root, local); err != nil {
			return err
		}
	}
	info, err := root.Lstat(local)
	hasOriginal := err == nil
	if (hasOriginal && !info.Mode().IsRegular()) || (!hasOriginal && !errors.Is(err, fs.ErrNotExist)) {
		return huma.Error409Conflict("The original is unavailable")
	}
	tracking := replacing && (item.TrackVersions || revision != "")
	if tracking && hasOriginal && replacement.Size() == info.Size() {
		same, err := identicalFileContents(ctx, root, local, staged)
		if err != nil {
			return err
		}
		if same {
			if !item.Missing && item.SizeBytes == info.Size() && item.ModifiedAt.Time.UnixMicro() == info.ModTime().UnixMicro() {
				return nil
			}
			_, err := tx.Exec(ctx, "UPDATE files SET size_bytes = $2, modified_at = $3, missing = false, version_note = '' WHERE id = $1",
				id, info.Size(), info.ModTime())
			if err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
	}
	if !tracking {
		note = ""
	}
	if hasOriginal {
		var versionFileID *int64
		var versionNote string
		if tracking {
			versionFileID, versionNote = &id, item.VersionNote
		}
		if _, err := tx.Exec(ctx, `INSERT INTO file_trash
			(token, project_id, file_path, kind, label, size_bytes, modified_at, replaced, version_file_id, version_note)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, token, item.ProjectID, item.RelativePath, item.Kind,
			item.Label, info.Size(), info.ModTime(), replacing, versionFileID, versionNote); err != nil {
			return err
		}
	}
	if replacing {
		_, err = tx.Exec(ctx, "UPDATE files SET size_bytes = $2, modified_at = $3, missing = false, version_note = $4 WHERE id = $1", id, replacement.Size(), replacement.ModTime(), note)
	} else {
		_, err = tx.Exec(ctx, "DELETE FROM files WHERE id = $1", id)
	}
	if err != nil {
		return err
	}
	if hasOriginal {
		if err := moveProjectFile(root, local, backup); err != nil {
			return huma.Error409Conflict("Could not move the original file")
		}
	}
	restore := func() error {
		if !hasOriginal {
			return nil
		}
		err := moveProjectFile(root, backup, local)
		preserve = err != nil
		return err
	}
	if replacing {
		if err := moveProjectFile(root, staged, local); err != nil {
			return errors.Join(huma.Error409Conflict("Could not publish the replacement"), restore())
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := tx.Commit(finish); err != nil {
		var dbError *pgconn.PgError
		if !errors.Is(err, pgx.ErrTxCommitRollback) && !errors.As(err, &dbError) {
			// Keep the backup if the server cannot determine whether the commit succeeded.
			preserve = true
			return err
		}
		if replacing {
			if moveErr := moveProjectFile(root, local, staged); moveErr != nil {
				preserve = true
				return errors.Join(err, moveErr)
			}
		}
		return errors.Join(err, restore())
	}
	preserve = hasOriginal
	return nil
}

func identicalFileContents(ctx context.Context, root *os.Root, first, second string) (bool, error) {
	a, err := root.Open(first)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := root.Open(second)
	if err != nil {
		return false, err
	}
	defer b.Close()
	left, right := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, aErr := io.ReadFull(a, left)
		m, bErr := io.ReadFull(b, right)
		for _, err := range []error{aErr, bErr} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if n != m || !bytes.Equal(left[:n], right[:m]) {
			return false, nil
		}
		if aErr != nil || bErr != nil {
			return aErr == bErr, nil
		}
	}
}

func stageReplacement(w http.ResponseWriter, r *http.Request, root *os.Root, destination, extension string, note *string) (fs.FileInfo, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+(1<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, huma.Error400BadRequest("Choose one replacement file")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return nil, huma.Error400BadRequest("Choose one replacement file")
	}
	if !strings.EqualFold(filepath.Ext(part.FileName()), extension) {
		return nil, huma.Error400BadRequest("Choose a replacement with the same file extension")
	}
	file, err := root.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	written, copyErr := io.Copy(file, io.LimitReader(part, maxImportBytes+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return nil, err
	}
	if written > maxImportBytes {
		return nil, huma.Error400BadRequest("Replacement exceeds the upload limit")
	}
	next, err := reader.NextPart()
	if err == nil && next.FormName() == "note" && next.FileName() == "" {
		text, readErr := io.ReadAll(io.LimitReader(next, 4001))
		if readErr != nil || len(text) > 4000 || !utf8.Valid(text) || utf8.RuneCount(text) > 1000 || bytes.ContainsRune(text, 0) {
			return nil, huma.Error400BadRequest("Revision notes must be 1,000 characters or fewer")
		}
		*note = strings.TrimSpace(string(text))
		_, err = reader.NextPart()
	}
	if !errors.Is(err, io.EOF) {
		return nil, huma.Error400BadRequest("Choose one replacement file")
	}
	return root.Stat(destination)
}
