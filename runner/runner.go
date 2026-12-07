// Package runner runs crisp test files, as crisp test does.
package runner

import (
	"bytes"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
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
	// Sources replace the puzzle files the tests compile (see
	// lang.Interp.Sources).
	Sources map[string]string
	// Seed is where property tests' values come from: each test draws
	// from Seed and its file and name, so that one seed reruns them all.
	// 0 means a random seed, which Summary.Seed gives.
	Seed uint64
	// FailFast stops the run at the first test that fails.
	FailFast bool
	// Runs, if more than 0, is how many times every property test runs.
	// Otherwise each runs as many times as its :runs says, or
	// DefaultRuns.
	Runs int
}

// DefaultRuns is how many times a property test runs by default.
const DefaultRuns = 100

// Summary counts the tests run.
type Summary struct {
	Files, Passed, Failed int
	// Properties counts the property tests run, and Seed is the seed
	// they ran with.
	Properties int
	Seed       uint64
	// Failures are the tests that failed.
	Failures []Failure
	// Results are the tests that ran, in order, failed or not.
	Results []Result
}

// Result is a test that ran, and what it cost.
type Result struct {
	File, Test string
	Passed     bool
	// Cost is a test's cost, and Measures the parts of it that measure
	// recorded. A property test has instead its runs' costs, and no
	// measures.
	Cost     uint64
	Measures []lang.Measure
	Property bool
	Costs    []uint64
}

// Mean and Median are a property test's mean and median cost.
func (r Result) Mean() uint64   { return mean(r.Costs) }
func (r Result) Median() uint64 { return median(r.Costs) }

// Failure is a test that failed, or a file that failed to load, with
// Test empty.
type Failure struct {
	File, Test string
	Err        error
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
	if opts.Seed == 0 {
		opts.Seed = NewSeed()
	}
	sum := Summary{Seed: opts.Seed}
	for _, f := range files {
		ran, err := runFile(opts, f, &sum)
		if err != nil {
			return sum, err
		}
		if ran {
			sum.Files++
		}
		if opts.FailFast && sum.Failed > 0 {
			break
		}
	}
	if sum.Passed+sum.Failed == 0 {
		return sum, ErrNoTests
	}
	total := sum.Passed + sum.Failed
	fmt.Fprintf(opts.Out, "\nRan %d test %s in %s: %d %s passed, %d failed (%d total %s)\n",
		sum.Files, plural(sum.Files, "suite", "suites"), elapsed(start), sum.Passed, plural(sum.Passed, "test", "tests"),
		sum.Failed, total, plural(total, "test", "tests"))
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

// runFile loads a file and runs its selected tests, adding them to sum
// and reporting whether it had any.
func runFile(opts Options, path string, sum *Summary) (ran bool, err error) {
	name := display(opts.Root, path)
	src, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	start := time.Now()
	in := lang.New()
	in.Dir = opts.Root
	in.Sources = opts.Sources
	lib.Install(in)
	var out bytes.Buffer
	in.Out = &out
	if _, err := in.Load(name, string(src)); err != nil {
		fmt.Fprintf(opts.Out, "\nFailed to load %s\n%s\n", name, indent(err.Error()))
		if out.Len() > 0 {
			fmt.Fprintln(opts.Out, indent(out.String()))
		}
		sum.Failed++
		sum.Failures = append(sum.Failures, Failure{File: name, Err: err})
		return true, nil
	}
	var tests []*lang.Test
	for _, t := range in.Tests {
		if opts.Match == nil || opts.Match.MatchString(t.Name) {
			tests = append(tests, t)
		}
	}
	if len(tests) == 0 {
		return false, nil
	}
	var passed, failed int
	fmt.Fprintf(opts.Out, "\nRan %d %s for %s\n", len(tests), plural(len(tests), "test", "tests"), name)
	for _, t := range tests {
		out.Reset()
		in.Cost, in.Measures = 0, nil
		var err error
		cost := ""
		res := Result{File: name, Test: t.Name, Property: t.Property()}
		if t.Property() {
			sum.Properties++
			var stats lang.PropertyStats
			stats, err = in.RunProperty(t, testSeed(opts.Seed, name, t.Name), runs(opts, t))
			cost = costs(stats.Costs)
			res.Costs = stats.Costs
		} else {
			_, err = in.RunTest(t)
			cost = fmt.Sprintf("cost: %d", in.Cost)
			res.Cost, res.Measures = in.Cost, in.Measures
		}
		res.Passed = err == nil
		sum.Results = append(sum.Results, res)
		if err != nil {
			failed++
			sum.Failures = append(sum.Failures, Failure{File: name, Test: t.Name, Err: err})
			fmt.Fprintf(opts.Out, "[FAIL] %s\n%s\n", t.Name, indent(err.Error()))
		} else {
			passed++
			fmt.Fprintf(opts.Out, "[PASS] %s (%s)\n", t.Name, cost)
		}
		if out.Len() > 0 && (err != nil || opts.Verbose) {
			fmt.Fprintf(opts.Out, "  Logs:\n%s\n", indent(out.String()))
		}
		if err != nil && t.Property() {
			fmt.Fprintf(opts.Out, "  Rerun it: crisp test -seed %d -match %s %s\n", opts.Seed,
				shellQuote("^"+regexp.QuoteMeta(t.Name)+"$"), shellQuote(name))
		}
		if err != nil && opts.FailFast {
			break
		}
	}
	result := "ok"
	if failed > 0 {
		result = "FAILED"
	}
	fmt.Fprintf(opts.Out, "Suite result: %s. %d passed; %d failed; finished in %s\n", result, passed, failed, elapsed(start))
	sum.Passed += passed
	sum.Failed += failed
	return true, nil
}

// NewSeed is a random seed for property tests, never 0.
func NewSeed() uint64 {
	var b [8]byte
	for {
		crand.Read(b[:])
		if s := binary.LittleEndian.Uint64(b[:]); s != 0 {
			return s
		}
	}
}

// runs is how many times the property test t runs.
func runs(opts Options, t *lang.Test) int {
	switch {
	case opts.Runs > 0:
		return opts.Runs
	case t.Runs > 0:
		return t.Runs
	}
	return DefaultRuns
}

// testSeed is the seed of the test name in file, from the run's seed.
func testSeed(seed uint64, file, name string) uint64 {
	h := fnv.New64a()
	binary.Write(h, binary.LittleEndian, seed)
	h.Write([]byte(file + "\x00" + name))
	return h.Sum64()
}

// costs reports a property test's runs and their mean and median cost,
// as forge does: (runs: 100, μ: 1234, ~: 1200).
func costs(cs []uint64) string {
	if len(cs) == 0 {
		return "runs: 0"
	}
	return fmt.Sprintf("runs: %d, μ: %d, ~: %d", len(cs), mean(cs), median(cs))
}

func mean(cs []uint64) uint64 {
	if len(cs) == 0 {
		return 0
	}
	var total float64
	for _, c := range cs {
		total += float64(c)
	}
	return uint64(total/float64(len(cs)) + 0.5)
}

func median(cs []uint64) uint64 {
	if len(cs) == 0 {
		return 0
	}
	return slices.Sorted(slices.Values(cs))[len(cs)/2]
}

// shellQuote quotes s for a POSIX shell, unless it needs no quotes.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
