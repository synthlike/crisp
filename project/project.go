// Package project creates crisp projects and finds their root.
package project

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Marker is the file at the root of a project.
const Marker = "crisp.toml"

//go:embed all:template
var template embed.FS

// FindRoot is the nearest directory from dir upward that holds Marker.
func FindRoot(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, Marker)); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("%s is not in a crisp project: there is no %s in it or above it (crisp new makes one)", dir, Marker)
		}
		d = parent
	}
}

// Options are how New makes a project.
type Options struct {
	// Git runs git init in the project, if git is installed and the
	// project isn't already inside a repository's working tree.
	Git bool
}

// New makes a project in dir, which must not exist or be empty, named
// after dir: a counter puzzle, its tests and Chialisp include files. It
// returns the files it wrote, relative to dir.
func New(dir string, opts Options) ([]string, error) {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(abs)
	var written []string
	err = fs.WalkDir(template, "template", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(path, "template/")
		b, err := template.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".toml") || strings.HasSuffix(rel, ".md") {
			b = []byte(strings.ReplaceAll(string(b), "{{name}}", name))
		}
		out := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return err
		}
		written = append(written, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if opts.Git && !inRepository(dir) {
		if _, err := exec.LookPath("git"); err == nil {
			cmd := exec.Command("git", "init", "--quiet")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				return written, fmt.Errorf("git init: %v: %s", err, out)
			}
		}
	}
	return written, nil
}

// inRepository reports whether dir is inside a git working tree, such as
// a project made among another repository's files.
func inRepository(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
