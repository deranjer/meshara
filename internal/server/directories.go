package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

type directoryView struct {
	Path        string   `json:"path"`
	Directories []string `json:"directories"`
}

func (s *Service) browseLibraryDirectories(_ context.Context, in *struct {
	Path string `query:"path" default:"." maxLength:"1024"`
}) (*result[directoryView], error) {
	if s.base == "" {
		return nil, huma.Error400BadRequest("Configure a library root in Compose before browsing")
	}
	path := filepath.FromSlash(in.Path)
	if !filepath.IsLocal(path) {
		return nil, huma.Error400BadRequest("Choose a directory inside the library root")
	}
	path = filepath.Clean(path)
	root, err := os.OpenRoot(s.base)
	if err != nil {
		return nil, huma.Error400BadRequest("The configured library root is unavailable")
	}
	defer root.Close()
	folder, err := root.Open(path)
	if err != nil {
		return nil, huma.Error400BadRequest("Unable to open this folder")
	}
	defer folder.Close()
	entries, err := folder.ReadDir(-1)
	if err != nil {
		return nil, huma.Error400BadRequest("Unable to read this folder")
	}
	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			directories = append(directories, entry.Name())
		}
	}
	slices.Sort(directories)
	return &result[directoryView]{Body: directoryView{Path: filepath.ToSlash(path), Directories: directories}}, nil
}
