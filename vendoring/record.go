// Package vendoring copies Chialisp puzzles from another project into a
// crisp project, as crisp add does: from a folder or a git repository,
// with the include files they need, checked against the compiled
// programs the source keeps, and recorded in crisp.toml so a generated
// test can check them again.
package vendoring

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/synthlike/crisp/project"
)

const (
	// TestFile is the test crisp add generates from the record.
	TestFile = "test/vendored.crisp"
	// DefaultDir is where puzzles go, unless crisp add is told otherwise.
	DefaultDir = "puzzles/chia"
)

// File is one vendored file.
type File struct {
	// Path is where it is in the project, with slashes.
	Path string
	// Source is the folder (an absolute path) or git URL it came from,
	// and Commit the commit it was at, if the source is a repository.
	Source string
	Commit string
	// Modified says the file differed from Commit when it was copied.
	Modified bool
	// From is its path in the source.
	From string
	// TreeHash is what a puzzle compiles to, in hex; include files have
	// none.
	TreeHash string
	// Checked is the source's compiled program that TreeHash was checked
	// against when the puzzle was added, a path in the source, or empty
	// if the source had none.
	Checked string
}

// Record is what crisp add has vendored: the [[vendor]] tables of
// crisp.toml.
type Record struct {
	Files []File
}

// The record in crisp.toml: a [[vendor]] table for each source and
// commit, listing the files copied from it.
type tomlFile struct {
	Path     string `toml:"path"`
	From     string `toml:"from"`
	TreeHash string `toml:"tree_hash"`
	Checked  string `toml:"checked"`
	Modified bool   `toml:"modified"`
}

type tomlVendor struct {
	Source string     `toml:"source"`
	Commit string     `toml:"commit"`
	Files  []tomlFile `toml:"files"`
}

type tomlConfig struct {
	Vendor []tomlVendor `toml:"vendor"`
}

// Read is root's record, empty if crisp.toml has none.
func Read(root string) (Record, error) {
	var r Record
	var c tomlConfig
	_, err := toml.DecodeFile(filepath.Join(root, project.Marker), &c)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("%s: %w", project.Marker, err)
	}
	for _, v := range c.Vendor {
		for _, f := range v.Files {
			r.Files = append(r.Files, File{Path: f.Path, Source: v.Source, Commit: v.Commit,
				Modified: f.Modified, From: f.From, TreeHash: f.TreeHash, Checked: f.Checked})
		}
	}
	return r, nil
}

// vendorComment begins the section of crisp.toml that Write rewrites.
const vendorComment = "# Puzzles copied in by crisp add, which rewrites this section."

// header matches a TOML table header line.
var header = regexp.MustCompile(`^\s*\[\[?\s*[A-Za-z0-9_."' -]+\s*\]\]?\s*(#.*)?$`)

// Write puts r in root's crisp.toml, replacing the [[vendor]] tables it
// had and leaving the rest of the file as it was.
func (r Record) Write(root string) error {
	path := filepath.Join(root, project.Marker)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(b) == 0 {
		lines = nil
	}

	// cut out the old section: from the comment or the first [[vendor]],
	// to the next table that isn't one
	start, end := -1, len(lines)
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case start < 0 && (t == vendorComment || isVendor(t)):
			start = i
		case start >= 0 && header.MatchString(line) && !isVendor(t):
			end = i
		}
		if end < len(lines) {
			break
		}
	}
	section := r.toml()
	var out []string
	if start < 0 {
		out = lines
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" && section != "" {
			out = append(out, "")
		}
		if section != "" {
			out = append(out, section)
		}
	} else {
		before := lines[:start]
		after := lines[end:]
		out = append(out, before...)
		if section != "" {
			out = append(out, section)
			if len(after) > 0 {
				out = append(out, "")
			}
		}
		out = append(out, after...)
	}
	text := strings.Join(out, "\n") + "\n"
	var check tomlConfig
	if _, err := toml.Decode(text, &check); err != nil {
		return fmt.Errorf("%s: crisp add would make it invalid: %w", project.Marker, err)
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func isVendor(t string) bool {
	return strings.ReplaceAll(strings.SplitN(t, "#", 2)[0], " ", "") == "[[vendor]]"
}

// toml is r as crisp.toml's section: a comment, then a [[vendor]] table
// for each source and commit, sorted.
func (r Record) toml() string {
	if len(r.Files) == 0 {
		return ""
	}
	files := slices.Clone(r.Files)
	slices.SortFunc(files, func(a, b File) int {
		return cmp.Or(strings.Compare(a.Source, b.Source), strings.Compare(a.Commit, b.Commit), strings.Compare(a.Path, b.Path))
	})
	var b strings.Builder
	b.WriteString(vendorComment + "\n")
	for i, f := range files {
		if i == 0 || f.Source != files[i-1].Source || f.Commit != files[i-1].Commit {
			if i > 0 {
				b.WriteString("]\n")
			}
			fmt.Fprintf(&b, "\n[[vendor]]\nsource = %s\n", strconv.Quote(f.Source))
			if f.Commit != "" {
				fmt.Fprintf(&b, "commit = %s\n", strconv.Quote(f.Commit))
			}
			b.WriteString("files = [\n")
		}
		fmt.Fprintf(&b, "  { path = %s, from = %s", strconv.Quote(f.Path), strconv.Quote(f.From))
		if f.TreeHash != "" {
			fmt.Fprintf(&b, ", tree_hash = %s", strconv.Quote(f.TreeHash))
		}
		if f.Checked != "" {
			fmt.Fprintf(&b, ", checked = %s", strconv.Quote(f.Checked))
		}
		if f.Modified {
			b.WriteString(", modified = true")
		}
		b.WriteString(" },\n")
	}
	b.WriteString("]")
	return b.String()
}

// put adds f to r, replacing the file at the same path.
func (r *Record) put(f File) {
	for i := range r.Files {
		if r.Files[i].Path == f.Path {
			r.Files[i] = f
			return
		}
	}
	r.Files = append(r.Files, f)
}

// Puzzles are the absolute paths of root's vendored puzzles.
func Puzzles(root string) (map[string]bool, error) {
	r, err := Read(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	puzzles := map[string]bool{}
	for _, f := range r.Files {
		if f.TreeHash != "" {
			puzzles[filepath.Join(root, filepath.FromSlash(f.Path))] = true
		}
	}
	return puzzles, nil
}
