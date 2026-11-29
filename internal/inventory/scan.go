package inventory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"meshara/internal/db/catalog"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Entry struct {
	Path, Kind, Group, Title string
	Size                     int64
	Modified                 time.Time
}

func Read(ctx context.Context, directory string, progress func(int) error) ([]Entry, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	start, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	err = fs.WalkDir(root.FS(), ".", func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(item.Name(), ".") {
			if item.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !item.Type().IsRegular() {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		first, _, nested := strings.Cut(name, "/")
		kind := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		group, title := "folder/"+first, first
		if !nested {
			title = strings.TrimSuffix(first, path.Ext(first))
			group = "file/" + title
		}
		entries = append(entries, Entry{name, kind, group, title, info.Size(), info.ModTime()})
		if len(entries)%100 == 0 {
			return progress(len(entries))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	end, err := os.Stat(directory)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(start, end) {
		return nil, errors.New("library root changed during scan")
	}
	return entries, nil
}

// Open pins filesystem resolution to the configured root even when links change.
func Open(directory, relative string) (*os.File, error) {
	local, err := filepath.Localize(relative)
	if err != nil || local == "." {
		return nil, fs.ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(local)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	file, err := root.Open(local)
	if err != nil {
		return nil, err
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil, fs.ErrInvalid
	}
	return file, nil
}

func Scan(ctx context.Context, pool *pgxpool.Conn, library catalog.Library, job catalog.ScanJob) {
	q := catalog.New(pool)
	var checked int32
	entries, err := Read(ctx, library.RootPath, func(n int) error {
		checked = int32(n)
		return q.ScanProgress(ctx, catalog.ScanProgressParams{ID: job.ID, Checked: checked})
	})
	if err == nil {
		checked = int32(len(entries))
		var result bool
		err = pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM files WHERE library_id = $1 AND NOT missing)", library.ID).Scan(&result)
		if err == nil && result && len(entries) == 0 {
			if _, markerErr := os.Stat(filepath.Join(library.RootPath, ".meshara-library")); markerErr != nil {
				err = errors.New("library is empty. Verify the mount or create a .meshara-library marker to allow empty scans")
			}
		}
		if err == nil {
			err = reconcile(ctx, pool, library.ID, job.ID, entries)
		}
	}
	if err != nil {
		finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		detail := fmt.Sprintf("Inventory preserved. %v", err)
		_ = q.EndScan(finish, catalog.EndScanParams{ID: job.ID, Status: "failed", Checked: checked, Detail: detail})
	}
}

func reconcile(ctx context.Context, pool *pgxpool.Conn, libraryID, jobID int64, entries []Entry) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := catalog.New(tx)
	if err := q.MarkMissing(ctx, libraryID); err != nil {
		return err
	}
	groups := make(map[string]int64)
	for _, entry := range entries {
		project, exists := groups[entry.Group]
		if !exists {
			project, err = q.EnsureProject(ctx, catalog.EnsureProjectParams{LibraryID: libraryID, GroupingKey: entry.Group, Title: entry.Title})
			if err != nil {
				return err
			}
			groups[entry.Group] = project
		}
		if err := q.RefreshFile(ctx, catalog.RefreshFileParams{
			LibraryID: libraryID, ProjectID: project, RelativePath: entry.Path, Kind: entry.Kind,
			SizeBytes: entry.Size, ModifiedAt: pgtype.Timestamptz{Time: entry.Modified, Valid: true},
		}); err != nil {
			return err
		}
	}
	if err := q.EndScan(ctx, catalog.EndScanParams{ID: jobID, Status: "finished", Checked: int32(len(entries))}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
