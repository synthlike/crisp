package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "piggy")
	files, err := New(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"crisp.toml", ".gitignore", "puzzles/counter.clsp", "test/counter.crisp", "include/condition_codes.clib", "include/curry.clib"} {
		if !slices.Contains(files, want) {
			t.Errorf("New didn't write %s: %v", want, files)
		}
	}
	toml, err := os.ReadFile(filepath.Join(dir, "crisp.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(toml), `name = "piggy"`) {
		t.Errorf("crisp.toml:\n%s", toml)
	}
	if _, err := New(dir, Options{}); err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Errorf("New into a project: %v", err)
	}

	sub := filepath.Join(dir, "test", "deeper")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := FindRoot(sub)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.EvalSymlinks(dir); root != dir && root != want {
		t.Errorf("FindRoot = %s, want %s", root, dir)
	}
	if _, err := FindRoot(t.TempDir()); err == nil || !strings.Contains(err.Error(), "crisp new makes one") {
		t.Errorf("FindRoot outside a project: %v", err)
	}
}

func TestNewGit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	if _, err := New(dir, Options{Git: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Skipf("no repository (is git installed?): %v", err)
	}
	// a project inside that repository gets none of its own
	sub := filepath.Join(dir, "sub")
	if _, err := New(sub, Options{Git: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(sub, ".git")); err == nil {
		t.Error("a project inside a repository got its own")
	}
}
