package server

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"meshara/internal/db/catalog"
	"meshara/internal/inventory"
	"meshara/internal/preview"

	"github.com/go-chi/chi/v5"
)

func (s *Service) original(w http.ResponseWriter, r *http.Request) (*os.File, catalog.File) {
	var item catalog.File
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err == nil {
		item, err = s.q.GetFile(r.Context(), id)
	}
	revision := r.URL.Query().Get("revision")
	if err != nil || item.Missing && revision == "" {
		http.Error(w, "File not found", http.StatusNotFound)
		return nil, item
	}
	library, err := s.q.GetLibrary(r.Context(), item.LibraryID)
	if err != nil {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return nil, item
	}
	root, err := s.allowedRoot(library.RootPath)
	if err != nil || root != library.RootPath {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return nil, item
	}
	source := item.RelativePath
	if revision != "" {
		if !fileTrashToken.MatchString(revision) {
			http.NotFound(w, r)
			return nil, item
		}
		if err := s.pool.QueryRow(r.Context(), `SELECT size_bytes, modified_at FROM file_trash
			WHERE version_file_id = $1 AND token = $2`, item.ID, revision).
			Scan(&item.SizeBytes, &item.ModifiedAt); err != nil {
			http.NotFound(w, r)
			return nil, item
		}
		source = filepath.ToSlash(versionBackupPath(revision))
	}
	f, err := inventory.Open(root, source)
	if err != nil {
		http.Error(w, "Original unavailable", http.StatusNotFound)
		return nil, item
	}
	if revision != "" {
		info, err := f.Stat()
		if err != nil || info.Size() != item.SizeBytes || info.ModTime().UnixMicro() != item.ModifiedAt.Time.UnixMicro() {
			f.Close()
			http.Error(w, "The stored revision is unavailable or changed on disk", http.StatusConflict)
			return nil, item
		}
	}
	return f, item
}

func (s *Service) downloadFile(w http.ResponseWriter, r *http.Request) {
	f, item := s.original(w, r)
	if f == nil {
		return
	}
	defer f.Close()
	serveOriginal(w, r, f, item.RelativePath)
}

var instructionsMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

func (s *Service) fileInstructions(w http.ResponseWriter, r *http.Request) {
	f, item := s.original(w, r)
	if f == nil {
		return
	}
	defer f.Close()
	if item.Kind != "md" && item.Kind != "txt" && item.Kind != "markdown" {
		http.Error(w, "This file has no instruction preview", http.StatusUnsupportedMediaType)
		return
	}
	const maxInstructions = 1 << 20
	content, err := io.ReadAll(io.LimitReader(f, maxInstructions+1))
	if err != nil || len(content) > maxInstructions || !utf8.Valid(content) || bytes.ContainsRune(content, 0) {
		http.Error(w, "Inline instructions require a UTF-8 text file of 1 MiB or less.", http.StatusUnprocessableEntity)
		return
	}
	text := bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	response := struct {
		Text string `json:"text"`
		HTML string `json:"html,omitempty"`
	}{Text: string(text)}
	if item.Kind != "txt" {
		var rendered bytes.Buffer
		if err := instructionsMarkdown.Convert(text, &rendered); err != nil {
			http.Error(w, "Could not render Markdown", http.StatusUnprocessableEntity)
			return
		}
		response.HTML = rendered.String()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

func (s *Service) modelSource(w http.ResponseWriter, r *http.Request) {
	f, item := s.original(w, r)
	if f == nil {
		return
	}
	defer f.Close()
	if item.Kind != "obj" && item.Kind != "glb" {
		http.Error(w, "Unsupported model preview", http.StatusUnsupportedMediaType)
		return
	}
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	const maxModelPreviewBytes = 32 << 20
	if info.Size() > maxModelPreviewBytes {
		http.Error(w, "Model exceeds the 32 MiB preview limit", http.StatusUnprocessableEntity)
		return
	}
	serveOriginal(w, r, io.NewSectionReader(f, 0, info.Size()), item.RelativePath)
}

func serveOriginal(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, name string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
	http.ServeContent(w, r, path.Base(name), time.Time{}, f)
}

func (s *Service) imageFile(w http.ResponseWriter, r *http.Request) {
	f, item := s.original(w, r)
	if f == nil {
		return
	}
	defer f.Close()
	if item.Kind == "3mf" || item.Kind == "stl" {
		info, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		key := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%d/%d/%d/%s/%s", item.ID, info.Size(), info.ModTime().UnixNano(), item.Kind, item.RelativePath)))
		image, found := s.thumbnails.get(key)
		if !found {
			select {
			case s.previewSlots <- struct{}{}:
				defer func() { <-s.previewSlots }()
			case <-r.Context().Done():
				return
			}
			image, found = s.thumbnails.get(key)
			if !found {
				data, contentType, err := preview.ReadThumbnail(f, info.Size(), item.Kind)
				if err != nil {
					http.NotFound(w, r)
					return
				}
				image = thumbnailImage{key: key, data: data, contentType: contentType}
				s.thumbnails.put(image)
			}
		}
		w.Header().Set("Content-Type", image.contentType)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", `"`+key+`"`)
		http.ServeContent(w, r, path.Base(item.RelativePath), time.Time{}, bytes.NewReader(image.data))
		return
	}
	var header [512]byte
	n, _ := f.Read(header[:])
	contentType := http.DetectContentType(header[:n])
	switch contentType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		http.Error(w, "Unsupported image", http.StatusUnsupportedMediaType)
		return
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, path.Base(item.RelativePath), item.ModifiedAt.Time, f)
}

func (s *Service) previewFile(w http.ResponseWriter, r *http.Request) {
	plate := 0
	if raw := r.URL.Query().Get("plate"); raw != "" {
		var err error
		plate, err = strconv.Atoi(raw)
		if err != nil || plate < 0 {
			http.Error(w, "Invalid plate index", http.StatusBadRequest)
			return
		}
	}
	select {
	case s.previewSlots <- struct{}{}:
		defer func() { <-s.previewSlots }()
	case <-r.Context().Done():
		return
	}
	f, item := s.original(w, r)
	if f == nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "Original unavailable", http.StatusNotFound)
		return
	}
	var scene preview.Scene
	if item.Kind == "3mf" && r.URL.Query().Get("simplified") == "1" {
		scene, err = preview.ReadSimplifiedPlate(f, info.Size(), plate)
	} else {
		scene, err = preview.ReadPlate(f, info.Size(), item.Kind, plate)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(scene); err != nil {
		slog.Debug("Preview response interrupted", "error", err)
	}
}

func (s *Service) downloadProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	project, err := s.q.GetProject(ctx, id)
	if err != nil {
		http.Error(w, "Project not found", http.StatusNotFound)
		return
	}
	library, err := s.q.GetLibrary(ctx, project.LibraryID)
	if err != nil {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return
	}
	root, err := s.allowedRoot(library.RootPath)
	if err != nil || root != library.RootPath {
		http.Error(w, "Library unavailable", http.StatusServiceUnavailable)
		return
	}
	files, err := s.q.ProjectFiles(ctx, id)
	if err != nil {
		http.Error(w, "Could not list project files", http.StatusInternalServerError)
		return
	}
	tmp, err := os.CreateTemp("", "meshara-project-*.zip")
	if err != nil {
		http.Error(w, "Could not stage project download", http.StatusInternalServerError)
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	archive := zip.NewWriter(tmp)
	err = func() error {
		for _, item := range files {
			if item.Missing {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			f, err := inventory.Open(root, item.RelativePath)
			if err != nil {
				return fmt.Errorf("unavailable: %s", item.RelativePath)
			}
			entry, err := archive.Create(item.RelativePath)
			if err == nil {
				_, err = io.Copy(entry, f)
			}
			f.Close()
			if err != nil {
				return err
			}
		}
		return archive.Close()
	}()
	if err != nil {
		http.Error(w, "Could not package project: "+err.Error(), http.StatusConflict)
		return
	}
	name := fmt.Sprintf("meshara-project-%d.zip", project.ID)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, time.Time{}, tmp)
}
