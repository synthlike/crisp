// Package runner runs crisp test files, as crisp test does.
package runner

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
)

// Options say which tests to run and how to report them.
type Options struct {
	// Root is the project root, relative to which puzzles are found.
	Root string
	// Paths are test files and directories of them; none means the
	// project's test directory.
	Paths []string
	// Match, if not nil, selects the tests whose names it matches.
	Match *regexp.Regexp
	// Verbose shows what every test prints, not only failing tests.
	Verbose bool
	Out     io.Writer
}

// Summary counts the tests run.
type Summary struct {
	Files, Passed, Failed int
}

// ErrNoTests is Run's error when no test is selected.
var ErrNoTests = errors.New("no tests found")

// Files finds the .crisp files of paths, sorted, or of root/test if
// paths is empty.
func Files(root string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		paths = []string{filepath.Join(root, "test")}
	}
	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".crisp") {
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

// Run runs the tests of the files opts selects and reports each to
// opts.Out.
func Run(opts Options) (Summary, error) {
	files, err := Files(opts.Root, opts.Paths)
	if err != nil {
		return Summary{}, err
	}
	start := time.Now()
	var sum Summary
	for _, f := range files {
		p, f2, ran, err := runFile(opts, f)
		if err != nil {
			return sum, err
		}
		if ran {
			sum.Files++
		}
		sum.Passed += p
		sum.Failed += f2
	}
	if sum.Passed+sum.Failed == 0 {
		return sum, ErrNoTests
	}
	fmt.Fprintf(opts.Out, "\nRan %d test %s in %s: %d tests passed, %d failed (%d total tests)\n",
		sum.Files, plural(sum.Files, "suite", "suites"), elapsed(start), sum.Passed, sum.Failed, sum.Passed+sum.Failed)
	return sum, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func elapsed(start time.Time) string {
	return time.Since(start).Round(100 * time.Microsecond).String()
}

// display is the path as reports show it: relative to the root.
func display(root, path string) string {
	abs, err1 := filepath.Abs(path)
	absRoot, err2 := filepath.Abs(root)
	if err1 == nil && err2 == nil {
		if rel, err := filepath.Rel(absRoot, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}

// indent indents each line of s by four spaces.
func indent(s string) string {
	s = strings.TrimRight(s, "\n")
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}

// runFile loads a file and runs its selected tests, reporting whether it
// had any.
func runFile(opts Options, path string) (passed, failed int, ran bool, err error) {
	name := display(opts.Root, path)
	src, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false, err
	}
	start := time.Now()
	in := lang.New()
	in.Dir = opts.Root
	lib.Install(in)
	var out bytes.Buffer
	in.Out = &out
	if _, err := in.Load(name, string(src)); err != nil {
		fmt.Fprintf(opts.Out, "\nFailed to load %s\n%s\n", name, indent(err.Error()))
		if out.Len() > 0 {
			fmt.Fprintln(opts.Out, indent(out.String()))
		}
		return 0, 1, true, nil
	}
	var tests []*lang.Test
	for _, t := range in.Tests {
		if opts.Match == nil || opts.Match.MatchString(t.Name) {
			tests = append(tests, t)
		}
	}
	if len(tests) == 0 {
		return 0, 0, false, nil
	}
	fmt.Fprintf(opts.Out, "\nRan %d %s for %s\n", len(tests), plural(len(tests), "test", "tests"), name)
	for _, t := range tests {
		out.Reset()
		in.Cost = 0
		_, err := in.RunTest(t)
		if err != nil {
			failed++
			fmt.Fprintf(opts.Out, "[FAIL] %s\n%s\n", t.Name, indent(err.Error()))
		} else {
			passed++
			fmt.Fprintf(opts.Out, "[PASS] %s (cost: %d)\n", t.Name, in.Cost)
		}
		if out.Len() > 0 && (err != nil || opts.Verbose) {
			fmt.Fprintf(opts.Out, "  Logs:\n%s\n", indent(out.String()))
		}
	}
	result := "ok"
	if failed > 0 {
		result = "FAILED"
	}
	fmt.Fprintf(opts.Out, "Suite result: %s. %d passed; %d failed; finished in %s\n", result, passed, failed, elapsed(start))
	return passed, failed, true, nil
}
