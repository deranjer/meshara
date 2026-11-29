package server

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"meshara/internal/db/catalog"
	"meshara/internal/inventory"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const maxImportBytes int64 = 512 << 20
const maxImportFiles = 5000

var importToken = regexp.MustCompile(`^\.meshara-import-[0-9]+$`)

func (s *Service) writableRoot(w http.ResponseWriter, r *http.Request) (catalog.Library, string) {
	var library catalog.Library
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err == nil {
		library, err = s.q.GetLibrary(r.Context(), id)
	}
	if err != nil {
		http.Error(w, "Library not found", http.StatusNotFound)
		return library, ""
	}
	if library.ReadOnly {
		http.Error(w, "Library is read-only", http.StatusForbidden)
		return library, ""
	}
	root, err := s.allowedRoot(library.RootPath)
	if err != nil || root != library.RootPath {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return library, ""
	}
	return library, root
}

func (s *Service) reviewImport(w http.ResponseWriter, r *http.Request) {
	_, root := s.writableRoot(w, r)
	if root == "" {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+(1<<20))
	multipart, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Choose files or a ZIP archive", http.StatusBadRequest)
		return
	}
	directory, err := os.MkdirTemp(root, ".meshara-import-")
	if err != nil {
		http.Error(w, "Cannot stage the import in this library", http.StatusConflict)
		return
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(directory)
		}
	}()
	stage, err := os.OpenRoot(directory)
	if err != nil {
		http.Error(w, "Cannot open staged import", http.StatusInternalServerError)
		return
	}
	defer stage.Close()
	budget := maxImportBytes
	sizes := make(map[string]int64)
	for {
		part, err := multipart.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			http.Error(w, "Could not read the upload", http.StatusBadRequest)
			return
		}
		_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name := params["filename"]
		if part.FormName() != "files" || name == "" {
			part.Close()
			continue
		}
		if strings.EqualFold(filepath.Ext(name), ".zip") {
			err = expandImport(stage, part, &budget, sizes)
		} else {
			err = saveImport(stage, name, part, &budget, sizes)
		}
		part.Close()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if len(sizes) == 0 {
		http.Error(w, "The upload contains no files", http.StatusBadRequest)
		return
	}
	keep = true
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"token": filepath.Base(directory), "files": slices.Sorted(maps.Keys(sizes)), "sizes": sizes})
}

func saveImport(root *os.Root, name string, r io.Reader, budget *int64, sizes map[string]int64) error {
	name = strings.ReplaceAll(name, "\\", "/")
	local, err := filepath.Localize(name)
	if err != nil || local == "." || len(name) > 1024 || len(sizes) >= maxImportFiles {
		return errors.New("Invalid import path or too many files")
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasPrefix(component, ".") || strings.Contains(component, ":") || strings.TrimRight(component, " .") != component {
			return errors.New("Invalid import path component")
		}
	}
	if err := root.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	f, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return errors.New("Duplicate or unavailable import path")
	}
	n, copyErr := io.Copy(f, io.LimitReader(r, *budget+1))
	closeErr := f.Close()
	if n > *budget {
		return errors.New("Import exceeds the extraction limit")
	}
	*budget -= n
	if err := errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	sizes[name] = n
	return nil
}

func expandImport(root *os.Root, r io.Reader, budget *int64, sizes map[string]int64) error {
	f, err := os.CreateTemp("", "meshara-upload-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(r, maxImportBytes+1))
	if err != nil {
		return err
	}
	if n > maxImportBytes {
		return errors.New("ZIP upload exceeds the size limit")
	}
	archive, err := zip.NewReader(f, n)
	if err != nil {
		return errors.New("Invalid ZIP archive")
	}
	if len(archive.File) > maxImportFiles {
		return errors.New("ZIP has too many entries")
	}
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(*budget) {
			return errors.New("ZIP contains an unsupported entry or exceeds the extraction limit")
		}
		item, err := entry.Open()
		if err != nil {
			return err
		}
		err = saveImport(root, entry.Name, item, budget, sizes)
		item.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) commitImport(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if !importToken.MatchString(token) {
		http.Error(w, "Invalid import review token", http.StatusBadRequest)
		return
	}
	var body struct {
		Destination string         `json:"destination"`
		Project     *projectFields `json:"project"`
		CoverPath   string         `json:"coverPath"`
		ProjectID   *int64         `json:"projectId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&body); err != nil {
		http.Error(w, "Invalid import request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(body.Destination)
	if body.ProjectID != nil && (*body.ProjectID < 1 || body.Project != nil || name != "" || body.CoverPath != "") {
		http.Error(w, "Choose one target project for the upload", http.StatusBadRequest)
		return
	}
	if body.ProjectID == nil && !validImportFolder(name) {
		http.Error(w, "Choose a single visible project folder name", http.StatusBadRequest)
		return
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	library, directory := s.writableRoot(w, r)
	if directory == "" {
		return
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return
	}
	defer root.Close()
	if info, err := root.Lstat(token); err != nil || !info.IsDir() {
		http.Error(w, "Import review is unavailable or already committed", http.StatusNotFound)
		return
	}
	if body.ProjectID != nil {
		if err := s.addProjectFiles(r.Context(), root, library, token, *body.ProjectID); err != nil {
			status := resourceError(err)
			http.Error(w, status.Error(), status.GetStatus())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "The destination already exists", http.StatusConflict)
		return
	}
	if body.Project != nil {
		id, err := s.publishProjectImport(r, root, library, token, name, body.CoverPath, *body.Project)
		if err != nil {
			status := resourceError(err)
			http.Error(w, status.Error(), status.GetStatus())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"destination": name, "projectId": id})
		return
	}
	if err := root.Rename(token, name); err != nil {
		http.Error(w, "Could not publish the project folder", http.StatusConflict)
		return
	}
	_, scanErr := s.runScan(r.Context(), library)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"destination": name, "scanStarted": scanErr == nil})
}

func validImportFolder(name string) bool {
	return name != "" && len(name) <= 160 && !strings.ContainsAny(name, "/\\:") &&
		!strings.HasPrefix(name, ".") && strings.TrimRight(name, " .") == name && filepath.IsLocal(name)
}

func (s *Service) addProjectFiles(ctx context.Context, root *os.Root, library catalog.Library, token string, id int64) error {
	entries, err := readStagedImport(ctx, library, token)
	if err != nil {
		return err
	}
	tx, err := s.beginImportPublication(ctx, library.ID)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var groupingKey string
	if err := tx.QueryRow(ctx, "SELECT grouping_key FROM projects WHERE id = $1 AND library_id = $2 AND NOT deleted FOR UPDATE",
		id, library.ID).Scan(&groupingKey); err != nil {
		return err
	}
	batch := "upload-" + strings.TrimPrefix(token, ".meshara-import-")
	// Folder-backed projects keep their additions together. Loose and manually grouped projects use a batch at the library root.
	destination := "project-" + strconv.FormatInt(id, 10) + "-" + batch
	if folder, ok := strings.CutPrefix(groupingKey, "folder/"); ok && validImportFolder(folder) {
		if info, err := root.Lstat(folder); err == nil && info.IsDir() {
			destination = filepath.Join(folder, batch)
		}
	}
	for _, entry := range entries {
		relative := path.Join(filepath.ToSlash(destination), entry.Path)
		if _, err := tx.Exec(ctx, `INSERT INTO files (library_id, project_id, relative_path, kind, size_bytes, modified_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, library.ID, id, relative, entry.Kind, entry.Size, entry.Modified); err != nil {
			return err
		}
	}
	return commitImportFolder(ctx, tx, root, token, destination)
}

func readStagedImport(ctx context.Context, library catalog.Library, token string) ([]inventory.Entry, error) {
	entries, err := inventory.Read(ctx, filepath.Join(library.RootPath, token), func(int) error { return nil })
	if err != nil || len(entries) == 0 {
		return nil, huma.Error400BadRequest("The staged import has no available project files")
	}
	return entries, nil
}

func (s *Service) publishProjectImport(r *http.Request, root *os.Root, library catalog.Library, token, destination, coverPath string, fields projectFields) (int64, error) {
	ctx := r.Context()
	if utf8.RuneCountInString(fields.Title) > 240 || utf8.RuneCountInString(fields.Creator) > 240 || utf8.RuneCountInString(fields.SourceURL) > 2048 ||
		utf8.RuneCountInString(fields.Notes) > 20000 || utf8.RuneCountInString(fields.PrintNotes) > 20000 || len(fields.Tags) > 100 || len(fields.Collections) > 100 {
		return 0, huma.Error400BadRequest("Project details exceed the allowed length")
	}
	if !slices.Contains([]string{"", "planned", "printing", "printed", "needs-reprint"}, fields.PrintStatus) ||
		!slices.Contains([]string{"", "3mf", "stl", "obj", "step", "iges", "cad", "mesh", "gcode"}, fields.CoverIcon) {
		return 0, huma.Error400BadRequest("Choose a supported print status and preview icon")
	}
	fields.CoverFileID = nil
	entries, err := readStagedImport(ctx, library, token)
	if err != nil {
		return 0, err
	}
	if coverPath != "" && !slices.ContainsFunc(entries, func(entry inventory.Entry) bool {
		return entry.Path == coverPath && isCoverImage(entry.Kind)
	}) {
		return 0, huma.Error400BadRequest("Choose an image from the import")
	}

	tx, err := s.beginImportPublication(ctx, library.ID)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	q := catalog.New(tx)
	if _, err := root.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return 0, huma.Error409Conflict("The destination already exists")
	}
	id, err := q.EnsureProject(ctx, catalog.EnsureProjectParams{LibraryID: library.ID, GroupingKey: "folder/" + destination, Title: destination})
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "UPDATE files SET missing = true WHERE library_id = $1 AND left(relative_path, length($2::text)) = $2", library.ID, destination+"/"); err != nil {
		return 0, err
	}
	for _, entry := range entries {
		relative := path.Join(destination, entry.Path)
		if err := q.RefreshFile(ctx, catalog.RefreshFileParams{LibraryID: library.ID, ProjectID: id, RelativePath: relative,
			Kind: entry.Kind, SizeBytes: entry.Size, ModifiedAt: pgtype.Timestamptz{Time: entry.Modified, Valid: true}}); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, "UPDATE files SET project_id = $3 WHERE library_id = $1 AND relative_path = $2 AND project_id <> $3", library.ID, relative, id); err != nil {
			return 0, err
		}
		if coverPath != "" && entry.Path == coverPath {
			var coverID int64
			if err := tx.QueryRow(ctx, "SELECT id FROM files WHERE library_id = $1 AND relative_path = $2", library.ID, relative).Scan(&coverID); err != nil {
				return 0, err
			}
			fields.CoverFileID, fields.CoverIcon = &coverID, ""
		}
	}
	if err := saveProjectFields(ctx, q, id, fields); err != nil {
		return 0, err
	}
	if err := commitImportFolder(ctx, tx, root, token, destination); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Service) beginImportPublication(ctx context.Context, libraryID int64) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	var available bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", -libraryID).Scan(&available); err != nil || !available {
		_ = tx.Rollback(ctx)
		if err != nil {
			return nil, err
		}
		return nil, huma.Error409Conflict("A library scan is running. Try again when it finishes.")
	}
	var readOnly bool
	if err := tx.QueryRow(ctx, "SELECT read_only FROM libraries WHERE id = $1 FOR SHARE", libraryID).Scan(&readOnly); err != nil || readOnly {
		_ = tx.Rollback(ctx)
		if err != nil {
			return nil, err
		}
		return nil, huma.Error403Forbidden("Library is read-only")
	}
	return tx, nil
}

func commitImportFolder(ctx context.Context, tx pgx.Tx, root *os.Root, token, destination string) error {
	if _, err := root.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return huma.Error409Conflict("The destination already exists")
	}
	if err := root.Rename(token, destination); err != nil {
		return huma.Error409Conflict("Could not publish the upload folder")
	}
	if err := tx.Commit(ctx); err != nil {
		var dbError *pgconn.PgError
		if errors.Is(err, pgx.ErrTxCommitRollback) || errors.As(err, &dbError) {
			return errors.Join(err, root.Rename(destination, token))
		}
		// A transport failure leaves the commit outcome unknown. Keep the published originals available for a scan.
		return err
	}
	return nil
}
