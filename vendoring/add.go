package vendoring

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/project"
)

// Options say what to add, from where, and where to report.
type Options struct {
	// Root is the project root.
	Root string
	// From is a folder, or a git URL optionally followed by @commit.
	From string
	// Puzzles name the puzzles to add: a file name, with or without
	// .clsp, found anywhere in the source, or a path in the source.
	Puzzles []string
	// Dir is where puzzles go in the project; empty means DefaultDir.
	// Include files go in include/.
	Dir string
	// Cache is where git URLs are cloned; empty means the user's cache
	// directory.
	Cache string
	Out   io.Writer
}

// Status is what Add did with a file.
type Status int

const (
	// Copied: the file is new to the project.
	Copied Status = iota
	// Unchanged: the project had the file already, the same.
	Unchanged
)

// Added is one file Add copied or found already there.
type Added struct {
	File
	Status Status
}

// Add copies the puzzles opts names, and the include files they need,
// into the project, checks each puzzle compiles to the program its
// source keeps beside it (name.clsp.hex), as chia_puzzles does, and
// records them in crisp.toml and TestFile. It changes nothing unless
// every puzzle is found and checks, and no file would be overwritten
// with different content.
func Add(opts Options) ([]Added, error) {
	if len(opts.Puzzles) == 0 {
		return nil, errors.New("no puzzles named")
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	dir := opts.Dir
	if dir == "" {
		dir = DefaultDir
	}
	dir = filepath.ToSlash(filepath.Clean(dir))
	if dir == ".." || strings.HasPrefix(dir, "../") || path.IsAbs(dir) {
		return nil, fmt.Errorf("%s is not in the project", dir)
	}
	if err := checkGenerated(root); err != nil {
		return nil, err
	}
	record, err := Read(root)
	if err != nil {
		return nil, err
	}
	cache := opts.Cache
	if cache == "" {
		if cache, err = defaultCache(); err != nil {
			return nil, err
		}
	}
	src, err := Open(opts.From, cache)
	if err != nil {
		return nil, err
	}
	idx, err := index(src.Dir)
	if err != nil {
		return nil, err
	}

	// the puzzles, then the include files they need, as paths in src
	var puzzles []string
	for _, name := range opts.Puzzles {
		p, err := idx.puzzle(name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(puzzles, p) {
			puzzles = append(puzzles, p)
		}
	}
	includes, err := idx.includes(src.Dir, puzzles)
	if err != nil {
		return nil, err
	}

	// where each goes, and whether it's there already
	var files []Added
	for _, p := range puzzles {
		files = append(files, Added{File: File{Path: dir + "/" + path.Base(p), From: p}})
	}
	for _, p := range includes {
		files = append(files, Added{File: File{Path: "include/" + path.Base(p), From: p}})
	}
	seen := map[string]string{}
	for i, f := range files {
		if other, ok := seen[f.Path]; ok {
			return nil, fmt.Errorf("%s and %s would both be %s", other, f.From, f.Path)
		}
		seen[f.Path] = f.From
		want, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(f.From)))
		if err != nil {
			return nil, err
		}
		have, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		switch {
		case err == nil && bytes.Equal(have, want):
			files[i].Status = Unchanged
		case err == nil:
			return nil, fmt.Errorf("%s is already in the project, and differs from %s in %s: remove it to replace it", f.Path, f.From, src.Name)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}

	// check each puzzle compiles to the program beside it, compiling it
	// in the source with the include files found there
	var incDirs []string
	for _, p := range includes {
		d := filepath.Join(src.Dir, filepath.FromSlash(path.Dir(p)))
		if !slices.Contains(incDirs, d) {
			incDirs = append(incDirs, d)
		}
	}
	for i := range puzzles {
		f := &files[i].File
		hash, checked, err := check(src.Dir, f.From, incDirs)
		if err != nil {
			return nil, err
		}
		f.TreeHash, f.Checked = hex.EncodeToString(hash[:]), checked
	}

	froms := make([]string, len(files))
	for i, f := range files {
		froms[i] = f.From
	}
	modified, err := src.modified(froms)
	if err != nil {
		return nil, err
	}

	for i := range files {
		f := &files[i]
		f.Source, f.Commit, f.Modified = src.Name, src.Commit, modified[f.From]
		if f.Status == Copied {
			b, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(f.From)))
			if err != nil {
				return nil, err
			}
			out := filepath.Join(root, filepath.FromSlash(f.Path))
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(out, b, 0o644); err != nil {
				return nil, err
			}
		}
		record.put(f.File)
	}
	if err := record.Write(root); err != nil {
		return nil, err
	}
	if err := writeTest(root, record); err != nil {
		return nil, err
	}
	if opts.Out != nil {
		report(opts.Out, src, files)
	}
	return files, nil
}

// check compiles the puzzle at p in dir, and compares its tree hash with
// that of the program in p.hex, if dir has one. It gives the hash, and
// the path of the program checked against, or "".
func check(dir, p string, includes []string) ([32]byte, string, error) {
	file := filepath.Join(dir, filepath.FromSlash(p))
	src, err := os.ReadFile(file)
	if err != nil {
		return [32]byte{}, "", err
	}
	prog, err := lib.Compile(dir, string(src), p, append([]string{filepath.Dir(file)}, includes...)...)
	if err != nil {
		return [32]byte{}, "", fmt.Errorf("%s: %w", p, err)
	}
	hash, err := lib.TreeHash(prog)
	if err != nil {
		return [32]byte{}, "", err
	}
	h, err := os.ReadFile(file + ".hex")
	if errors.Is(err, fs.ErrNotExist) {
		return hash, "", nil
	}
	if err != nil {
		return [32]byte{}, "", err
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(h)))
	if err != nil {
		return [32]byte{}, "", fmt.Errorf("%s.hex: %w", p, err)
	}
	want, err := lib.FromProgram(b)
	if err != nil {
		return [32]byte{}, "", fmt.Errorf("%s.hex: %w", p, err)
	}
	wantHash, err := lib.TreeHash(want)
	if err != nil {
		return [32]byte{}, "", err
	}
	if hash != wantHash {
		return [32]byte{}, "", fmt.Errorf("%s compiles to %x, but the program in %s.hex is %x: crisp's compiler and the source's differ on it", p, hash, p, wantHash)
	}
	return hash, p + ".hex", nil
}

// sourceIndex maps the file names of a source's .clsp and .clib files to
// their paths in it, with slashes.
type sourceIndex map[string][]string

// skipDirs are folders index doesn't look in, besides hidden ones.
var skipDirs = map[string]bool{"node_modules": true, "target": true, "out": true}

func index(dir string) (sourceIndex, error) {
	idx := sourceIndex{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(name, ".") || skipDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".clsp") || strings.HasSuffix(name, ".clib") {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			idx[name] = append(idx[name], filepath.ToSlash(rel))
		}
		return nil
	})
	return idx, err
}

// puzzle is the path of the puzzle name names.
func (idx sourceIndex) puzzle(name string) (string, error) {
	if strings.Contains(name, "/") {
		p := path.Clean(name)
		if !strings.HasSuffix(p, ".clsp") {
			p += ".clsp"
		}
		if slices.Contains(idx[path.Base(p)], p) {
			return p, nil
		}
		return "", fmt.Errorf("no puzzle %s in the source", p)
	}
	file := name
	if !strings.HasSuffix(file, ".clsp") {
		file += ".clsp"
	}
	switch paths := idx[file]; len(paths) {
	case 1:
		return paths[0], nil
	case 0:
		return "", fmt.Errorf("no puzzle %s in the source%s", file, idx.suggest(strings.TrimSuffix(file, ".clsp")))
	default:
		return "", fmt.Errorf("%s is in the source %d times: name one by its path (%s)", file, len(paths), strings.Join(paths, ", "))
	}
}

// suggest names up to five puzzles whose names contain part.
func (idx sourceIndex) suggest(part string) string {
	var names []string
	for name := range idx {
		if strings.HasSuffix(name, ".clsp") && strings.Contains(name, part) {
			names = append(names, strings.TrimSuffix(name, ".clsp"))
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	if len(names) > 5 {
		names = append(names[:5], "...")
	}
	return "; did you mean " + strings.Join(names, ", ") + "?"
}

var includeRe = regexp.MustCompile(`\(\s*include\s+([^\s()]+)\s*\)`)

// includes are the include files the files at paths in dir need,
// following includes of includes: each found beside the file that
// includes it, or else anywhere in the source, if only once.
func (idx sourceIndex) includes(dir string, paths []string) ([]string, error) {
	var found []string
	todo := slices.Clone(paths)
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			return nil, err
		}
		for _, m := range includeRe.FindAllStringSubmatch(stripComments(string(b)), -1) {
			name := strings.Trim(m[1], `"`)
			inc, err := idx.include(p, name)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(found, inc) {
				found = append(found, inc)
				todo = append(todo, inc)
			}
		}
	}
	return found, nil
}

func (idx sourceIndex) include(from, name string) (string, error) {
	beside := path.Join(path.Dir(from), name)
	if slices.Contains(idx[path.Base(beside)], beside) {
		return beside, nil
	}
	switch paths := idx[path.Base(name)]; len(paths) {
	case 1:
		return paths[0], nil
	case 0:
		return "", fmt.Errorf("%s includes %s, which isn't in the source", from, name)
	default:
		return "", fmt.Errorf("%s includes %s, which is in the source %d times (%s), none of them beside it", from, name, len(paths), strings.Join(paths, ", "))
	}
}

// stripComments removes Chialisp's ; comments, outside strings.
func stripComments(src string) string {
	var b strings.Builder
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '"':
			inString = !inString
		case c == ';' && !inString:
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				b.WriteByte('\n')
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func report(w io.Writer, src Source, files []Added) {
	from := src.Name
	if src.Commit != "" {
		from += " at " + src.Commit[:min(len(src.Commit), 12)]
	}
	fmt.Fprintf(w, "Adding from %s\n", from)
	width := 0
	for _, f := range files {
		width = max(width, len(f.Path))
	}
	for _, f := range files {
		notes := []string{"copied"}
		if f.Status == Unchanged {
			notes[0] = "already here"
		}
		switch {
		case f.TreeHash != "" && f.Checked != "":
			notes = append(notes, "matches "+f.Checked)
		case f.TreeHash != "":
			notes = append(notes, "no compiled program beside it: recorded the hash it compiles to")
		}
		if f.Modified {
			notes = append(notes, "modified since that commit")
		}
		fmt.Fprintf(w, "  %-*s  %s\n", width, f.Path, strings.Join(notes, "; "))
	}
	fmt.Fprintf(w, "Recorded in %s, checked by %s\n", project.Marker, TestFile)
}
