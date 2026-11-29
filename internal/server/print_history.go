package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"meshara/internal/db/catalog"
	"meshara/internal/inventory"
	"meshara/internal/preview"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type printRunView struct {
	ID             int64           `json:"id"`
	FileID         int64           `json:"fileId,omitempty"`
	VersionToken   string          `json:"versionToken,omitempty"`
	FilePath       string          `json:"filePath"`
	FileModified   time.Time       `json:"fileModified"`
	FileBytes      int64           `json:"fileBytes"`
	PrintedAt      time.Time       `json:"printedAt"`
	Outcome        string          `json:"outcome"`
	Printer        string          `json:"printer"`
	Filament       string          `json:"filament"`
	Notes          string          `json:"notes"`
	SlicerSettings json.RawMessage `json:"slicerSettings,omitempty"`
}

func printRunResponse(row catalog.PrintRun) printRunView {
	return printRunView{ID: row.ID, FileID: row.FileID.Int64, FilePath: row.FilePath, FileModified: row.FileModifiedAt.Time, FileBytes: row.FileSizeBytes,
		PrintedAt: row.PrintedAt.Time, Outcome: row.Outcome, Printer: row.Printer, Filament: row.Filament, Notes: row.Notes,
		SlicerSettings: row.SlicerSettings}
}

func (s *Service) listPrintRuns(ctx context.Context, in *struct {
	IDPath
	Offset int32 `query:"offset" minimum:"0"`
}) (*result[[]printRunView], error) {
	if _, err := s.q.GetProject(ctx, in.ID); err != nil {
		return nil, resourceError(err)
	}
	rows, err := s.q.ListPrintRuns(ctx, catalog.ListPrintRunsParams{ProjectID: in.ID, PageOffset: in.Offset})
	if err != nil {
		return nil, resourceError(err)
	}
	runs := make([]printRunView, 0, len(rows))
	for _, row := range rows {
		run := printRunResponse(row.PrintRun)
		run.VersionToken = row.VersionToken
		runs = append(runs, run)
	}
	return &result[[]printRunView]{Body: runs}, nil
}

func (s *Service) addPrintRun(ctx context.Context, in *struct {
	IDPath
	Body struct {
		FileID       int64     `json:"fileId" minimum:"1"`
		FileModified time.Time `json:"fileModified"`
		FileBytes    int64     `json:"fileBytes" minimum:"0"`
		PrintedAt    time.Time `json:"printedAt"`
		Outcome      string    `json:"outcome" enum:"success,failed,partial"`
		Printer      string    `json:"printer,omitempty" maxLength:"240"`
		Filament     string    `json:"filament,omitempty" maxLength:"240"`
		Notes        string    `json:"notes,omitempty" maxLength:"20000"`
	}
}) (*result[printRunView], error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	b := in.Body
	item, err := s.q.GetFile(ctx, b.FileID)
	if err != nil || item.ProjectID != in.ID || item.Missing || item.SizeBytes != b.FileBytes ||
		item.ModifiedAt.Time.UnixMicro() != b.FileModified.UnixMicro() {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, resourceError(err)
		}
		return nil, huma.Error409Conflict("This file revision is no longer available. Refresh the project and pick a current file.")
	}
	var snapshot []byte
	if item.Kind == "3mf" {
		library, err := s.q.GetLibrary(ctx, item.LibraryID)
		if err != nil {
			return nil, resourceError(err)
		}
		root, err := s.allowedRoot(library.RootPath)
		if err != nil || root != library.RootPath {
			return nil, huma.Error503ServiceUnavailable("Library unavailable")
		}
		file, err := inventory.Open(root, item.RelativePath)
		if err != nil {
			return nil, huma.Error409Conflict("The original is unavailable. Rescan the library and try again.")
		}
		defer file.Close()
		stat, err := file.Stat()
		if err != nil || stat.Size() != item.SizeBytes || stat.ModTime().UnixMicro() != item.ModifiedAt.Time.UnixMicro() {
			return nil, huma.Error409Conflict("The original changed on disk. Rescan the library and try again.")
		}
		if settings := preview.ReadPrintSettings(file, stat.Size()); settings != nil {
			snapshot, err = json.Marshal(settings)
			if err != nil {
				return nil, resourceError(err)
			}
		}
	}
	row, err := s.q.AddPrintRun(ctx, catalog.AddPrintRunParams{
		ProjectID: in.ID, ID: b.FileID, PrintedAt: pgtype.Timestamptz{Time: b.PrintedAt, Valid: true},
		ExpectedModified: pgtype.Timestamptz{Time: b.FileModified, Valid: true}, ExpectedSize: b.FileBytes,
		Outcome: b.Outcome, Printer: b.Printer, Filament: b.Filament, Notes: b.Notes, SlicerSettings: snapshot,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, huma.Error409Conflict("This file revision is no longer available. Refresh the project and pick a current file.")
	}
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[printRunView]{Body: printRunResponse(row)}, nil
}

func (s *Service) deletePrintRun(ctx context.Context, in *struct {
	IDPath
	RunID int64 `path:"run" minimum:"1"`
}) (*struct{}, error) {
	n, err := s.q.DeletePrintRun(ctx, catalog.DeletePrintRunParams{ProjectID: in.ID, ID: in.RunID})
	if err != nil {
		return nil, resourceError(err)
	}
	if n == 0 {
		return nil, huma.Error404NotFound("Print run not found")
	}
	return nil, nil
}
