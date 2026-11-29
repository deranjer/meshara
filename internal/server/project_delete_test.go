package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestCopyProjectFileKeepsBothRevisions(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, data := range map[string]string{"archived": "previous", "current": "replacement"} {
		if err := root.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyProjectFile(root, "archived", "current"); !os.IsExist(err) {
		t.Fatalf("copy would overwrite a current file: %v", err)
	}
	if err := copyProjectFile(root, "archived", "restored"); err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]string{"archived": "previous", "restored": "previous", "current": "replacement"} {
		got, err := root.ReadFile(name)
		if err != nil || string(got) != expected {
			t.Fatalf("%s: got %q: %v", name, got, err)
		}
	}
}

func TestPurgeProjectFiles(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		directory := t.TempDir()
		if err := os.Mkdir(filepath.Join(directory, "project"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"project/model.stl", "project/untracked.txt", "moved.md"} {
			if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0600); err != nil {
				t.Fatal(err)
			}
		}
		root, err := os.OpenRoot(directory)
		if err != nil {
			t.Fatal(err)
		}
		err = purgeProjectFiles(root, []string{"project/model.stl", "moved.md", "missing.stl"}, func() error {
			if rollback {
				return pgx.ErrTxCommitRollback
			}
			return nil
		})
		root.Close()
		if (rollback && !errors.Is(err, pgx.ErrTxCommitRollback)) || (!rollback && err != nil) {
			t.Fatalf("rollback %v: %v", rollback, err)
		}
		for _, name := range []string{"project/model.stl", "moved.md"} {
			content, err := os.ReadFile(filepath.Join(directory, name))
			if rollback && (err != nil || string(content) != name) || !rollback && !os.IsNotExist(err) {
				t.Fatalf("rollback %v, %s: %v", rollback, name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(directory, "project/untracked.txt")); err != nil {
			t.Fatal(err)
		}
		if matches, err := filepath.Glob(filepath.Join(directory, ".meshara-delete-*")); err != nil || len(matches) != 0 {
			t.Fatalf("staging files remained: %v %v", matches, err)
		}
	}
}
