package server

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"meshara/internal/db/catalog"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type fileVersion struct {
	Token      string    `json:"token"`
	Bytes      int64     `json:"bytes"`
	Modified   time.Time `json:"modified"`
	ArchivedAt time.Time `json:"archivedAt"`
	Note       string    `json:"note"`
}

type fileVersions struct {
	Tracking  bool          `json:"tracking"`
	Note      string        `json:"note"`
	SavedSize int64         `json:"savedSize"`
	Versions  []fileVersion `json:"versions"`
}

func (s *Service) listFileVersions(ctx context.Context, in *struct {
	IDPath
	Offset int32 `query:"offset" minimum:"0"`
}) (*result[fileVersions], error) {
	var response fileVersions
	err := s.pool.QueryRow(ctx, `SELECT f.track_versions, f.version_note,
		COALESCE((SELECT SUM(t.size_bytes)::bigint FROM file_trash t WHERE t.version_file_id = f.id), 0)
		FROM files f JOIN projects p ON p.id = f.project_id WHERE f.id = $1 AND NOT p.deleted`, in.ID).
		Scan(&response.Tracking, &response.Note, &response.SavedSize)
	if err != nil {
		return nil, resourceError(err)
	}
	rows, err := s.pool.Query(ctx, `SELECT token, size_bytes, modified_at, trashed_at, version_note
		FROM file_trash WHERE version_file_id = $1 ORDER BY trashed_at DESC, token LIMIT 100 OFFSET $2`, in.ID, in.Offset)
	if err != nil {
		return nil, resourceError(err)
	}
	response.Versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (fileVersion, error) {
		var version fileVersion
		err := row.Scan(&version.Token, &version.Bytes, &version.Modified, &version.ArchivedAt, &version.Note)
		return version, err
	})
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[fileVersions]{Body: response}, nil
}

func (s *Service) setFileVersionTracking(ctx context.Context, in *struct {
	IDPath
	Body struct {
		Tracking bool `json:"tracking"`
	}
}) (*struct{}, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	item, err := s.q.GetFile(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	tx, err := s.beginImportPublication(ctx, item.LibraryID)
	if err != nil {
		return nil, resourceError(err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := catalog.New(tx).LockFile(ctx, in.ID); err != nil {
		return nil, resourceError(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE files SET track_versions = $2 WHERE id = $1", in.ID, in.Body.Tracking); err != nil {
		return nil, resourceError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, resourceError(err)
	}
	return nil, nil
}

func (s *Service) deleteFileVersion(ctx context.Context, in *fileTrashInput) (*struct{}, error) {
	item, err := s.q.GetFile(ctx, in.ID)
	if err != nil {
		return nil, resourceError(err)
	}
	entry := fileTrashInput{IDPath: IDPath{ID: item.ProjectID}, Token: in.Token}
	if _, err := s.changeFileTrash(ctx, &entry, false, &in.ID); err != nil {
		return nil, resourceError(err)
	}
	return nil, nil
}

func (s *Service) restoreFileVersion(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	token := chi.URLParam(r, "token")
	if err != nil || id < 1 || !fileTrashToken.MatchString(token) {
		http.Error(w, "Revision not found", http.StatusNotFound)
		return
	}
	if err := s.applyFileChange(w, r, id, token); err != nil {
		status := resourceError(err)
		http.Error(w, status.Error(), status.GetStatus())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
