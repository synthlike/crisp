// Package build compiles a project's puzzles, as crisp build does.
package build

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/synthlike/crisp/lib"
)

const (
	// OutDir is where Run writes, in the project root.
	OutDir = "out"
	// HashesFile, in OutDir, maps each puzzle to its tree hash.
	HashesFile = "hashes.json"
	// Ext is added to a puzzle's path for its compiled file: the hex of
	// its serialization, as chia_puzzles keeps them.
	Ext = ".hex"
)

// Options say which puzzles to compile and where to report.
type Options struct {
	// Root is the project root.
	Root string
	// Paths are .clsp files and directories of them; none means the
	// project's puzzles directory.
	Paths []string
	Out   io.Writer
}

// Summary counts the puzzles compiled.
type Summary struct {
	Compiled, Failed int
}

// ErrNoPuzzles is Run's error when there is nothing to compile.
var ErrNoPuzzles = errors.New("no puzzles found")

// Files finds the .clsp files of paths, or of root/puzzles if paths is
// empty, as absolute paths in the project, sorted.
func Files(root string, paths []string) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		if _, err := os.Stat(filepath.Join(root, "puzzles")); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		paths = []string{filepath.Join(root, "puzzles")}
	}
	var files []string
	for _, p := range paths {
		p, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(root, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s is not in the project", p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".clsp") {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// Run compiles the puzzles opts selects. Each goes to OutDir under its
// path in the project, with Ext added, and its tree hash to HashesFile.
// A puzzle that fails to compile loses its old output. With no paths,
// compiled files of puzzles that are gone are removed too, so OutDir
// holds what puzzles/ compiles to.
func Run(opts Options) (Summary, error) {
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return Summary{}, err
	}
	files, err := Files(root, opts.Paths)
	if err != nil {
		return Summary{}, err
	}
	if len(files) == 0 {
		return Summary{}, ErrNoPuzzles
	}
	out := filepath.Join(root, OutDir)
	hashes := map[string]string{}
	if len(opts.Paths) > 0 {
		if hashes, err = readHashes(out); err != nil {
			return Summary{}, err
		}
	}

	start := time.Now()
	fmt.Fprintf(opts.Out, "Compiling %s\n", plural(len(files), "puzzle"))
	var sum Summary
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		name := filepath.ToSlash(rel)
		dest := filepath.Join(out, rel+Ext)
		b, hash, err := compile(root, rel)
		if err != nil {
			sum.Failed++
			fmt.Fprintf(opts.Out, "[FAIL] %s\n%s\n", name, indent(err.Error()))
			delete(hashes, name)
			if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return sum, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return sum, err
		}
		if err := os.WriteFile(dest, []byte(hex.EncodeToString(b)+"\n"), 0o644); err != nil {
			return sum, err
		}
		sum.Compiled++
		hashes[name] = hex.EncodeToString(hash[:])
		fmt.Fprintf(opts.Out, "[OK] %s  %s  0x%x\n", name, plural(len(b), "byte"), hash)
	}
	if len(opts.Paths) == 0 {
		if err := removeStale(out, hashes); err != nil {
			return sum, err
		}
	}
	if err := writeHashes(out, hashes); err != nil {
		return sum, err
	}

	took := time.Since(start).Round(time.Millisecond)
	if sum.Failed > 0 {
		fmt.Fprintf(opts.Out, "Compiled %d, failed %d in %s\n", sum.Compiled, sum.Failed, took)
	} else {
		fmt.Fprintf(opts.Out, "Compiled %s in %s: %s/\n", plural(sum.Compiled, "puzzle"), took, OutDir)
	}
	return sum, nil
}

// compile is the serialization and tree hash of the puzzle at rel.
func compile(root, rel string) ([]byte, [32]byte, error) {
	v, err := lib.CompileFile(root, rel)
	if err != nil {
		return nil, [32]byte{}, err
	}
	b, err := lib.Serialize(v)
	if err != nil {
		return nil, [32]byte{}, err
	}
	hash, err := lib.TreeHash(v)
	return b, hash, err
}

func readHashes(out string) (map[string]string, error) {
	hashes := map[string]string{}
	b, err := os.ReadFile(filepath.Join(out, HashesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return hashes, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &hashes); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(OutDir, HashesFile), err)
	}
	return hashes, nil
}

func writeHashes(out string, hashes map[string]string) error {
	b, err := json.MarshalIndent(hashes, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, HashesFile), append(b, '\n'), 0o644)
}

// removeStale removes the compiled files in out of puzzles not in
// hashes.
func removeStale(out string, hashes map[string]string) error {
	if _, err := os.Stat(out); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(out, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".clsp"+Ext) {
			return err
		}
		rel, err := filepath.Rel(out, path)
		if err != nil {
			return err
		}
		if _, ok := hashes[strings.TrimSuffix(filepath.ToSlash(rel), Ext)]; ok {
			return nil
		}
		return os.Remove(path)
	})
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}
