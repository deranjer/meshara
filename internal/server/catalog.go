package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"meshara/internal/db/catalog"
	"meshara/internal/inventory"
	"meshara/internal/preview"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	ctx          context.Context
	pool         *pgxpool.Pool
	q            *catalog.Queries
	base         string
	setupKey     string
	previewSlots chan struct{}
	thumbnails   thumbnailCache
	mutations    sync.Mutex
}

type result[T any] struct{ Body T }

// IDPath is embedded in request inputs that combine an ID with a body.
type IDPath struct {
	ID int64 `path:"id" minimum:"1"`
}

type libraryInput struct {
	Name     string `json:"name" minLength:"1" maxLength:"120"`
	Root     string `json:"root" minLength:"1" maxLength:"1024"`
	ReadOnly *bool  `json:"readOnly,omitempty"`
}
type libraryView struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	ReadOnly bool   `json:"readOnly"`
	Folder   string `json:"folder,omitempty"`
}
type jobView struct {
	Status          string     `json:"status"`
	Checked         int32      `json:"checked"`
	Detail          string     `json:"detail"`
	Started         *time.Time `json:"started,omitempty"`
	VisibleProjects *int64     `json:"visibleProjects,omitempty"`
	DeletedProjects *int64     `json:"deletedProjects,omitempty"`
}
type projectFields struct {
	Title       string   `json:"title" minLength:"1" maxLength:"240"`
	Creator     string   `json:"creator" maxLength:"240"`
	SourceURL   string   `json:"sourceUrl" maxLength:"2048"`
	Notes       string   `json:"notes" maxLength:"20000"`
	Tags        []string `json:"tags" maxItems:"100"`
	Collections []string `json:"collections" maxItems:"100"`
	PrintStatus string   `json:"printStatus" enum:",planned,printing,printed,needs-reprint"`
	PrintNotes  string   `json:"printNotes" maxLength:"20000"`
	CoverFileID *int64   `json:"coverFileId,omitempty"`
	CoverIcon   string   `json:"coverIcon,omitempty" enum:",3mf,stl,obj,step,iges,cad,mesh,gcode"`
}
type projectView struct {
	ID        int64 `json:"id"`
	LibraryID int64 `json:"libraryId"`
	projectFields
	MatchedFiles  []string `json:"matchedFiles,omitempty"`
	FileCount     int64    `json:"fileCount"`
	Formats       []string `json:"formats,omitempty"`
	PreviewFileID *int64   `json:"previewFileId,omitempty"`
}
type fileView struct {
	TrackVersions bool      `json:"trackVersions"`
	ID            int64     `json:"id"`
	Path          string    `json:"path"`
	Kind          string    `json:"kind"`
	Bytes         int64     `json:"bytes"`
	Modified      time.Time `json:"modified"`
	Missing       bool      `json:"missing"`
	Label         string    `json:"label"`
}
type detailView struct {
	Project projectView `json:"project"`
	Files   []fileView  `json:"files"`
}
type listView struct {
	Projects []projectView `json:"projects"`
}

func New(ctx context.Context, pool *pgxpool.Pool, base, setupKey string) *Service {
	return &Service{ctx: ctx, pool: pool, q: catalog.New(pool), base: base, setupKey: setupKey, previewSlots: make(chan struct{}, 2)}
}

func (s *Service) Register(router chi.Router, api huma.API) {
	s.registerUsers(router, api)
	huma.Get(api, "/api/library-directories", s.browseLibraryDirectories)
	huma.Get(api, "/api/libraries", s.listLibraries)
	huma.Post(api, "/api/libraries", s.createLibrary)
	huma.Patch(api, "/api/libraries/{id}", s.setLibraryReadOnly)
	huma.Delete(api, "/api/libraries/{id}", s.deleteLibrary)
	huma.Post(api, "/api/libraries/{id}/scan", s.startScan)
	huma.Get(api, "/api/libraries/{id}/scan", s.latestScan)
	huma.Get(api, "/api/projects", s.listProjects)
	huma.Get(api, "/api/project-facets", s.projectFacets)
	huma.Get(api, "/api/projects/{id}", s.getProject)
	huma.Delete(api, "/api/projects/{id}", s.deleteProject)
	huma.Put(api, "/api/projects/{id}", s.editProject)
	huma.Get(api, "/api/projects/{id}/prints", s.listPrintRuns)
	huma.Post(api, "/api/projects/{id}/prints", s.addPrintRun)
	huma.Delete(api, "/api/projects/{id}/prints/{run}", s.deletePrintRun)
	huma.Get(api, "/api/projects/{id}/trash", s.listFileTrash)
	huma.Post(api, "/api/projects/{id}/trash/{token}/restore", s.restoreFileTrash)
	huma.Delete(api, "/api/projects/{id}/trash/{token}", s.deleteFileTrash)
	huma.Put(api, "/api/files/{id}", s.editFile)
	router.Delete("/api/files/{id}", s.changeFileContents)
	router.Put("/api/files/{id}/content", s.changeFileContents)
	huma.Get(api, "/api/files/{id}/versions", s.listFileVersions)
	huma.Patch(api, "/api/files/{id}/versions", s.setFileVersionTracking)
	huma.Delete(api, "/api/files/{id}/versions/{token}", s.deleteFileVersion)
	router.Post("/api/files/{id}/versions/{token}/restore", s.restoreFileVersion)
	router.Get("/api/files/{id}/download", s.downloadFile)
	router.Get("/api/files/{id}/image", s.imageFile)
	router.Get("/api/files/{id}/preview", s.previewFile)
	router.Get("/api/files/{id}/instructions", s.fileInstructions)
	router.Get("/api/files/{id}/model", s.modelSource)
	router.Get("/api/projects/{id}/download", s.downloadProject)
	router.Post("/api/libraries/{id}/import/review", s.reviewImport)
	router.Post("/api/libraries/{id}/import/{token}", s.commitImport)
}

func (s *Service) createLibrary(ctx context.Context, in *struct{ Body libraryInput }) (*result[libraryView], error) {
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, huma.Error400BadRequest("Enter a library name")
	}
	readOnly := in.Body.ReadOnly == nil || *in.Body.ReadOnly
	root, err := s.allowedRoot(in.Body.Root)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if !readOnly {
		if err := checkLibraryWriteAccess(root); err != nil {
			return nil, err
		}
	}
	row, err := s.q.CreateLibrary(ctx, catalog.CreateLibraryParams{Name: name, RootPath: root, ReadOnly: readOnly})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return nil, huma.Error409Conflict("This directory already belongs to a library")
	}
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[libraryView]{Body: describeLibrary(s.libraryBase(), row)}, nil
}

type libraryList struct {
	Libraries []libraryView `json:"libraries"`
}

func (s *Service) listLibraries(ctx context.Context, _ *struct{}) (*result[libraryList], error) {
	rows, err := s.q.ListLibraries(ctx)
	if err != nil {
		return nil, resourceError(err)
	}
	base := s.libraryBase()
	libraries := make([]libraryView, 0, len(rows))
	for _, row := range rows {
		libraries = append(libraries, describeLibrary(base, row))
	}
	return &result[libraryList]{Body: libraryList{Libraries: libraries}}, nil
}

func (s *Service) libraryBase() string {
	if base, err := filepath.EvalSymlinks(s.base); err == nil {
		return base
	}
	return s.base
}

func describeLibrary(base string, row catalog.Library) libraryView {
	view := libraryView{ID: row.ID, Name: row.Name, ReadOnly: row.ReadOnly}
	if base != "" {
		if rel, err := filepath.Rel(base, row.RootPath); err == nil && filepath.IsLocal(rel) {
			view.Folder = filepath.ToSlash(rel)
		}
	}
	return view
}

type libraryAccessInput struct {
	IDPath
	Body struct {
		ReadOnly bool `json:"readOnly"`
	}
}

func (s *Service) setLibraryReadOnly(ctx context.Context, in *libraryAccessInput) (*result[libraryView], error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if !in.Body.ReadOnly {
		library, err := s.q.GetLibrary(ctx, in.ID)
		if err != nil {
			return nil, resourceError(err)
		}
		root, err := s.allowedRoot(library.RootPath)
		if err != nil || root != library.RootPath {
			return nil, huma.Error409Conflict("The library folder is unavailable")
		}
		if err := checkLibraryWriteAccess(root); err != nil {
			return nil, err
		}
	}
	row, err := s.q.SetLibraryReadOnly(ctx, catalog.SetLibraryReadOnlyParams{ID: in.ID, ReadOnly: in.Body.ReadOnly})
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[libraryView]{Body: describeLibrary(s.libraryBase(), row)}, nil
}

func checkLibraryWriteAccess(root string) error {
	path, err := os.MkdirTemp(root, ".meshara-write-check-")
	if err != nil {
		return huma.Error409Conflict("Meshara cannot write to this folder. Check that the Docker mount is writable and Meshara has permission to write there.")
	}
	if err := os.Remove(path); err != nil {
		return resourceError(err)
	}
	return nil
}

func (s *Service) deleteLibrary(ctx context.Context, in *IDPath) (*struct{}, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, resourceError(err)
	}
	defer tx.Rollback(ctx)

	var available bool
	err = tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", -in.ID).Scan(&available)
	if err != nil {
		return nil, resourceError(err)
	}
	if !available {
		return nil, huma.Error409Conflict("Wait for the library scan to finish before deleting it")
	}
	// Files reference projects as well as the library. Remove them before cascading to projects.
	if _, err := tx.Exec(ctx, "DELETE FROM files WHERE library_id = $1", in.ID); err != nil {
		return nil, resourceError(err)
	}
	deleted, err := tx.Exec(ctx, "DELETE FROM libraries WHERE id = $1", in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	if deleted.RowsAffected() == 0 {
		return nil, huma.Error404NotFound("Library not found")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, resourceError(err)
	}
	return nil, nil
}

func (s *Service) allowedRoot(input string) (string, error) {
	if s.base == "" {
		return "", errors.New("configure MESHARA_LIBRARY_BASE before adding a library")
	}
	base, err := filepath.EvalSymlinks(s.base)
	if err != nil {
		return "", errors.New("the configured library base is unavailable")
	}
	if !filepath.IsAbs(input) {
		input = filepath.Join(base, input)
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(input))
	if err != nil {
		return "", errors.New("the library directory is unavailable")
	}
	rel, err := filepath.Rel(base, root)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("the library directory must be inside the configured library base")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", errors.New("the library root must be a directory")
	}
	return root, nil
}

func (s *Service) runScan(ctx context.Context, library catalog.Library) (catalog.ScanJob, error) {
	root, err := s.allowedRoot(library.RootPath)
	if err != nil || root != library.RootPath {
		return catalog.ScanJob{}, huma.Error409Conflict("Library root is unavailable. Inventory preserved.")
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return catalog.ScanJob{}, err
	}
	var locked bool
	err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", -library.ID).Scan(&locked)
	if err != nil || !locked {
		conn.Release()
		if err != nil {
			return catalog.ScanJob{}, err
		}
		return catalog.ScanJob{}, huma.Error409Conflict("A scan is already running")
	}
	release := func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(c, "SELECT pg_advisory_unlock($1)", -library.ID); err != nil {
			_ = conn.Hijack().Close(c)
			return
		}
		conn.Release()
	}
	if _, err = conn.Exec(ctx, "UPDATE scan_jobs SET status = 'failed', detail = 'Scan was interrupted. Inventory preserved.', finished_at = now() WHERE library_id = $1 AND status = 'running'", library.ID); err != nil {
		release()
		return catalog.ScanJob{}, err
	}
	job, err := catalog.New(conn).StartScan(ctx, library.ID)
	if err != nil {
		release()
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return job, huma.Error404NotFound("Library not found")
		}
		return job, err
	}
	go func() {
		defer release()
		inventory.Scan(s.ctx, conn, library, job)
	}()
	return job, nil
}

func (s *Service) Schedule(interval time.Duration) {
	if interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				items, err := s.q.ListLibraries(s.ctx)
				if err != nil {
					slog.Warn("Scheduled scan could not list libraries", "error", err)
					continue
				}
				for _, item := range items {
					library, err := s.q.GetLibrary(s.ctx, item.ID)
					if err == nil {
						_, err = s.runScan(s.ctx, library)
					}
					var conflict huma.StatusError
					if err != nil && !errors.As(err, &conflict) {
						slog.Warn("Could not start scheduled scan", "library", item.ID, "error", err)
					}
				}
			}
		}
	}()
}

func (s *Service) startScan(ctx context.Context, in *IDPath) (*result[jobView], error) {
	item, err := s.q.GetLibrary(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	job, err := s.runScan(ctx, item)
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[jobView]{Body: jobResponse(job)}, nil
}

func (s *Service) latestScan(ctx context.Context, in *IDPath) (*result[jobView], error) {
	job, err := s.q.LatestScan(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &result[jobView]{Body: jobView{Status: "idle"}}, nil
	}
	if err != nil {
		return nil, resourceError(err)
	}
	if job.Status == "running" {
		var active bool
		err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database()) AND classid::bigint = (($1::bigint >> 32) & 4294967295) AND objid::bigint = ($1::bigint & 4294967295) AND objsubid = 1 AND granted)", -in.ID).Scan(&active)
		if err != nil {
			return nil, resourceError(err)
		}
		if !active {
			job, err = s.q.LatestScan(ctx, in.ID)
			if err != nil {
				return nil, resourceError(err)
			}
			if job.Status == "running" {
				job.Status, job.Detail = "failed", "Scan was interrupted. Inventory preserved."
			}
		}
	}
	view := jobResponse(job)
	if job.Status == "finished" {
		counts, err := s.q.ScanCatalogCounts(ctx, in.ID)
		if err != nil {
			return nil, resourceError(err)
		}
		view.VisibleProjects = &counts.VisibleProjects
		view.DeletedProjects = &counts.DeletedProjects
	}
	return &result[jobView]{Body: view}, nil
}

func jobResponse(row catalog.ScanJob) jobView {
	return jobView{Status: row.Status, Checked: row.Checked, Detail: row.Detail, Started: &row.StartedAt.Time}
}

func (s *Service) listProjects(ctx context.Context, in *struct {
	Term       string `query:"q" maxLength:"240"`
	LibraryID  int64  `query:"library" minimum:"0"`
	Offset     int32  `query:"offset" minimum:"0"`
	Tag        string `query:"tag" maxLength:"240"`
	Collection string `query:"collection" maxLength:"240"`
	Status     string `query:"status" enum:",planned,printing,printed,needs-reprint"`
	Format     string `query:"format" maxLength:"16"`
	Sort       string `query:"sort" enum:",title-desc,newest,files"`
}) (*result[listView], error) {
	rows, err := s.q.SearchProjects(ctx, catalog.SearchProjectsParams{
		Term: strings.TrimSpace(in.Term), Library: in.LibraryID, PageOffset: in.Offset,
		Tag: in.Tag, Collection: in.Collection, PrintStatus: in.Status, Format: strings.ToLower(in.Format), Sort: in.Sort,
	})
	if err != nil {
		return nil, resourceError(err)
	}
	out := &result[listView]{Body: listView{Projects: make([]projectView, 0, len(rows))}}
	for _, row := range rows {
		item := projectResponse(catalog.Project{
			ID: row.ID, LibraryID: row.LibraryID, Title: row.Title, Creator: row.Creator, SourceUrl: row.SourceUrl,
			Notes: row.Notes, Tags: row.Tags, Collections: row.Collections, PrintStatus: row.PrintStatus, PrintNotes: row.PrintNotes, CoverFileID: row.CoverFileID, CoverIcon: row.CoverIcon,
		})
		item.FileCount, item.Formats = row.FileCount, row.Formats
		if row.PreviewFileID != 0 {
			item.PreviewFileID = &row.PreviewFileID
		}
		if err := json.Unmarshal([]byte(row.MatchedFiles), &item.MatchedFiles); err != nil {
			return nil, resourceError(err)
		}
		out.Body.Projects = append(out.Body.Projects, item)
	}
	return out, nil
}

type facetsView struct {
	Tags        []string `json:"tags"`
	Collections []string `json:"collections"`
}

func (s *Service) projectFacets(ctx context.Context, in *struct {
	LibraryID int64 `query:"library" minimum:"0"`
}) (*result[facetsView], error) {
	row, err := s.q.ProjectFacets(ctx, in.LibraryID)
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[facetsView]{Body: facetsView{Tags: row.Tags, Collections: row.Collections}}, nil
}

func (s *Service) getProject(ctx context.Context, in *IDPath) (*result[detailView], error) {
	item, err := s.q.GetProject(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	files, err := s.q.ProjectFiles(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	out := detailView{Project: projectResponse(item), Files: make([]fileView, 0, len(files))}
	for _, f := range files {
		out.Files = append(out.Files, fileView{ID: f.ID, Path: f.RelativePath, Kind: f.Kind, Bytes: f.SizeBytes, Modified: f.ModifiedAt.Time, Missing: f.Missing, Label: f.Label, TrackVersions: f.TrackVersions})
		if !f.Missing {
			out.Project.FileCount++
			selected := item.CoverFileID.Valid && f.ID == item.CoverFileID.Int64
			if (selected && (isCoverImage(f.Kind) || preview.HasModelThumbnail(f.Kind))) ||
				(isCoverImage(f.Kind) && out.Project.PreviewFileID == nil && item.CoverIcon == "") {
				id := f.ID
				out.Project.PreviewFileID = &id
			}
		}
	}
	return &result[detailView]{Body: out}, nil
}

func projectResponse(row catalog.Project) projectView {
	fields := projectFields{Title: row.Title, Creator: row.Creator, SourceURL: row.SourceUrl, Notes: row.Notes,
		Tags: row.Tags, Collections: row.Collections, PrintStatus: row.PrintStatus, PrintNotes: row.PrintNotes, CoverIcon: row.CoverIcon}
	if row.CoverFileID.Valid {
		fields.CoverFileID = &row.CoverFileID.Int64
	}
	return projectView{ID: row.ID, LibraryID: row.LibraryID, projectFields: fields}
}

func (s *Service) editProject(ctx context.Context, in *struct {
	IDPath
	Body projectFields
}) (*result[detailView], error) {
	if err := saveProjectFields(ctx, s.q, in.ID, in.Body); err != nil {
		return nil, resourceError(err)
	}
	return s.getProject(ctx, &in.IDPath)
}

func isCoverImage(kind string) bool {
	switch kind {
	case "png", "jpg", "jpeg", "webp", "gif":
		return true
	}
	return false
}

func saveProjectFields(ctx context.Context, q *catalog.Queries, id int64, body projectFields) error {
	body.Title = strings.TrimSpace(body.Title)
	if body.Title == "" {
		return huma.Error400BadRequest("Enter a project title")
	}
	if body.SourceURL != "" {
		parsed, err := url.Parse(body.SourceURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return huma.Error400BadRequest("Enter an HTTP or HTTPS source URL")
		}
	}
	cover := pgtype.Int8{}
	if body.CoverFileID != nil {
		cover = pgtype.Int8{Int64: *body.CoverFileID, Valid: true}
	}
	if body.Tags == nil {
		body.Tags = []string{}
	}
	if body.Collections == nil {
		body.Collections = []string{}
	}
	n, err := q.EditProject(ctx, catalog.EditProjectParams{
		ID: id, Title: body.Title, Creator: body.Creator, SourceUrl: body.SourceURL, Notes: body.Notes, Tags: body.Tags, Collections: body.Collections,
		PrintStatus: body.PrintStatus, PrintNotes: body.PrintNotes, CoverFileID: cover, CoverIcon: body.CoverIcon,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return huma.Error400BadRequest("Invalid project or cover file")
	}
	return nil
}

func (s *Service) editFile(ctx context.Context, in *struct {
	IDPath
	Body struct {
		Label           string `json:"label" maxLength:"240"`
		ProjectID       int64  `json:"projectId,omitempty" minimum:"1"`
		NewProjectTitle string `json:"newProjectTitle,omitempty" maxLength:"240"`
	}
}) (*struct{}, error) {
	title := strings.TrimSpace(in.Body.NewProjectTitle)
	target := in.Body.ProjectID
	if (target > 0) == (title != "") {
		return nil, huma.Error400BadRequest("Choose an existing project or enter a new project title")
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, resourceError(err)
	}
	defer tx.Rollback(ctx)
	q := catalog.New(tx)
	file, err := q.LockFile(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	if title != "" {
		target, err = q.EnsureProject(ctx, catalog.EnsureProjectParams{
			LibraryID: file.LibraryID, Title: title, GroupingKey: "manual/" + rand.Text(),
		})
		if err != nil {
			return nil, resourceError(err)
		}
	}
	n, err := q.EditFile(ctx, catalog.EditFileParams{ID: in.ID, Label: in.Body.Label, ProjectID: target})
	if err != nil {
		return nil, resourceError(err)
	}
	if n == 0 {
		return nil, huma.Error400BadRequest("Choose a project in the same library")
	}
	if err := q.ClearMovedCover(ctx, catalog.ClearMovedCoverParams{CoverFileID: pgtype.Int8{Int64: in.ID, Valid: true}, ID: target}); err != nil {
		return nil, resourceError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, resourceError(err)
	}
	return &struct{}{}, nil
}

func resourceError(err error) huma.StatusError {
	if errors.Is(err, pgx.ErrNoRows) {
		return huma.Error404NotFound("Catalog entry not found")
	}
	var status huma.StatusError
	if errors.As(err, &status) {
		return status
	}
	slog.Error("Catalog operation failed", "error", err)
	return huma.Error500InternalServerError("Catalog operation failed")
}
