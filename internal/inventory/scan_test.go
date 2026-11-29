package inventory

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReadGroupsLooseAndNestedFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Grommet-13p2.stl", "Housing/Source/design.step", "Housing/README.md", ".meshara-import-123/hidden.stl"} {
		target := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	items, err := Read(context.Background(), root, func(int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Group != "file/Grommet-13p2" || items[1].Group != "folder/Housing" || items[2].Group != "folder/Housing" {
		t.Fatalf("wrong inventory: %#v", items)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	items, err = Read(ctx, root, func(int) error { return nil })
	if !errors.Is(err, context.Canceled) || items != nil {
		t.Fatalf("cancelled scan returned %#v, %v", items, err)
	}
}

func TestOpenContainedOriginal(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "model.3mf"), []byte("exact original"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../private", "/private", ".", "nested/../../private"} {
		if f, err := Open(root, name); err == nil {
			f.Close()
			t.Errorf("opened %q", name)
		}
	}
	f, err := Open(root, "model.3mf")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil || string(data) != "exact original" {
		t.Fatalf("original differs: %q, %v", data, err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if f, err := Open(root, "escape"); err == nil {
		f.Close()
		t.Fatal("opened a symlink outside the root")
	}
}
