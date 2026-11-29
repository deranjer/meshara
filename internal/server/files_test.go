package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"meshara/internal/preview"
)

func TestIdenticalFileContentsChecksWholeFile(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	content := bytes.Repeat([]byte{0xc5}, (64<<10)+1)
	for _, name := range []string{"active", "uploaded"} {
		if err := root.WriteFile(name, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if same, err := identicalFileContents(context.Background(), root, "active", "uploaded"); err != nil || !same {
		t.Fatalf("identical files: %v, %v", same, err)
	}
	content[len(content)-1]++
	if err := root.WriteFile("uploaded", content, 0600); err != nil {
		t.Fatal(err)
	}
	if same, err := identicalFileContents(context.Background(), root, "active", "uploaded"); err != nil || same {
		t.Fatalf("one differing byte: %v, %v", same, err)
	}
}

func TestExternal3MFFixtures(t *testing.T) {
	paths := filepath.SplitList(os.Getenv("MESHARA_TEST_3MF_FILES"))
	if len(paths) == 0 {
		t.Skip("set MESHARA_TEST_3MF_FILES to local 3MF paths")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := preview.Read(file, info.Size(), "3mf")
			if err != nil {
				t.Fatal(err)
			}
			if len(parsed.Plates) == 0 {
				t.Fatalf("no geometry: %s", parsed.Notice)
			}
			for _, plate := range parsed.Plates {
				t.Logf("%s has %d meshes", plate.Name, len(plate.Meshes))
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			serveOriginal(response, httptest.NewRequest(http.MethodGet, "/", nil), file, filepath.Base(path))
			if response.Code != http.StatusOK || sha256.Sum256(original) != sha256.Sum256(response.Body.Bytes()) {
				t.Fatal("download did not match the original")
			}
		})
	}
}

func TestInstructionsMarkdown(t *testing.T) {
	var html bytes.Buffer
	markdown := []byte("# Assembly\n\n- Fit **part A**\n\n[Unsafe](javascript:alert%281%29)\n\n<script>alert(1)</script>\n")
	if err := instructionsMarkdown.Convert(markdown, &html); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(html.Bytes(), []byte("<h1>Assembly</h1>")) ||
		!bytes.Contains(html.Bytes(), []byte("<strong>part A</strong>")) ||
		bytes.Contains(html.Bytes(), []byte("<script")) || bytes.Contains(html.Bytes(), []byte("javascript:")) {
		t.Fatalf("unexpected Markdown HTML: %s", html.Bytes())
	}
}

func TestOriginalDownloadHash(t *testing.T) {
	original := []byte{0x50, 0x4b, 0x03, 0x04, 0xee, 0xde, 0, 0x10}
	recorded := httptest.NewRecorder()
	serveOriginal(recorded, httptest.NewRequest(http.MethodGet, "/api/files/1/download", nil), bytes.NewReader(original), "project/parts/model.3mf")
	if recorded.Code != http.StatusOK || sha256.Sum256(original) != sha256.Sum256(recorded.Body.Bytes()) {
		t.Fatalf("download changed the original: %d %x", recorded.Code, recorded.Body.Bytes())
	}
	if want := `attachment; filename=model.3mf`; recorded.Header().Get("Content-Disposition") != want {
		t.Fatalf("unexpected filename: %s", recorded.Header().Get("Content-Disposition"))
	}
}

func TestFailedZIPDoesNotEscapeStaging(t *testing.T) {
	library := t.TempDir()
	staging := filepath.Join(library, ".meshara-import-123")
	if err := os.Mkdir(staging, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(staging)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	for _, name := range []string{"parts/design.stl", "../outside.stl"} {
		file, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte("part")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	budget := maxImportBytes
	sizes := make(map[string]int64)
	if err := expandImport(root, &payload, &budget, sizes); err == nil {
		t.Fatal("ZIP traversal accepted")
	}
	if sizes["parts/design.stl"] != 4 {
		t.Fatalf("incorrect extracted size: %+v", sizes)
	}
	items, err := os.ReadDir(library)
	if err != nil || len(items) != 1 || items[0].Name() != ".meshara-import-123" {
		t.Fatalf("ZIP wrote outside staging: %v, %v", items, err)
	}
}
