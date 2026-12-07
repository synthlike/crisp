package mutate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/synthlike/crisp/build"
	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/runner"
	"github.com/synthlike/crisp/vendoring"
)

// Options say which puzzles to mutate, which tests to run against them,
// and how to report.
type Options struct {
	// Root is the project root.
	Root string
	// Puzzles are puzzle files and directories of them; none means the
	// project's puzzles, less those crisp add copied in, which are
	// mutated only when named.
	Puzzles []string
	// Tests are test files and directories of them; none means the
	// project's tests, less the one crisp add generates, whose hash
	// checks would kill every mutant of a vendored puzzle. Match, if not
	// nil, selects tests by name.
	Tests []string
	Match *regexp.Regexp
	// Workers is how many mutants are tested at once; 0 means one per
	// CPU.
	Workers int
	// Verbose lists the tests that caught each mutant, and the mutants
	// that were skipped.
	Verbose bool
	Out     io.Writer
	// Seed and Runs are for property tests, as runner.Options has them.
	// One seed, random if 0, is used for every mutant, so that whether a
	// mutant is killed doesn't depend on which values were drawn for it.
	Seed uint64
	Runs int
}

// Status is what testing a mutant found.
type Status int

const (
	// Killed: a test failed, so the tests notice this change.
	Killed Status = iota
	// Survived: every test passed with the change.
	Survived
	// Invalid: the mutant doesn't compile, so it wasn't tested.
	Invalid
	// Unchanged: the mutant compiles to the same program, so it wasn't
	// tested.
	Unchanged
	// Ignored: a "; mutate: skip" comment skips the mutant.
	Ignored
)

var statusNames = [...]string{"KILLED", "SURVIVED", "INVALID", "UNCHANGED", "IGNORED"}

func (s Status) String() string { return statusNames[s] }

// Result is a mutant and what testing it found.
type Result struct {
	Mutant
	Status Status
	// Killers are the tests that failed, as "file: test", or "file" for
	// a file that failed to load.
	Killers []string
	// Err is why an Invalid mutant doesn't compile.
	Err error
}

// Summary counts the mutants by status.
type Summary struct {
	Puzzles                                       int
	Killed, Survived, Invalid, Unchanged, Ignored int
	// Survivors are the mutants that survived.
	Survivors []Result
}

var (
	// ErrNoMutants is Run's error when the puzzles give no mutants.
	ErrNoMutants = errors.New("no mutants: the puzzles have nothing to mutate")
	// ErrFailing is Run's error when the tests fail without mutations,
	// which would make every mutant look killed.
	ErrFailing = errors.New("the tests fail without mutations")
)

// Run makes the mutants of the puzzles opts selects, tests each, and
// reports them to opts.Out.
func Run(opts Options) (Summary, error) {
	start := time.Now()
	var sum Summary
	vendored, err := vendoring.Puzzles(opts.Root)
	if err != nil {
		return sum, err
	}
	testPaths := opts.Tests
	generated, err := filepath.Abs(filepath.Join(opts.Root, filepath.FromSlash(vendoring.TestFile)))
	if err != nil {
		return sum, err
	}
	leftOutTest := false
	if len(testPaths) == 0 {
		all, err := runner.Files(opts.Root, nil)
		if err != nil {
			return sum, err
		}
		for _, f := range all {
			if f == generated {
				leftOutTest = true
				continue
			}
			testPaths = append(testPaths, f)
		}
		if len(testPaths) == 0 {
			return sum, runner.ErrNoTests
		}
	}
	if opts.Seed == 0 {
		opts.Seed = runner.NewSeed()
	}
	tests := runner.Options{Root: opts.Root, Paths: testPaths, Match: opts.Match, Out: io.Discard, Seed: opts.Seed, Runs: opts.Runs}
	base, err := runner.Run(tests)
	if err != nil {
		return sum, err
	}
	if base.Failed > 0 {
		return sum, fmt.Errorf("%w: %s", ErrFailing, strings.Join(killers(base), "; "))
	}
	// each mutant is tested against the files that compile its puzzle,
	// and, unless every killer is wanted, until one fails
	testFiles, err := runner.Files(opts.Root, testPaths)
	if err != nil {
		return sum, err
	}
	fileDeps := map[string]deps{}
	for _, f := range testFiles {
		fileDeps[f] = findDeps(opts.Root, f)
	}
	tests.FailFast = !opts.Verbose

	files, err := build.Files(opts.Root, opts.Puzzles)
	if err != nil {
		return sum, err
	}
	leftOut := 0
	if len(opts.Puzzles) == 0 {
		files = slices.DeleteFunc(files, func(f string) bool {
			if vendored[f] {
				leftOut++
			}
			return vendored[f]
		})
	}
	if len(files) == 0 && leftOut > 0 {
		return sum, fmt.Errorf("%w: the project's %d %s came from crisp add; name the ones to mutate", build.ErrNoPuzzles, leftOut, plural(leftOut, "puzzle", "puzzles"))
	}
	if len(files) == 0 {
		return sum, build.ErrNoPuzzles
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return sum, err
	}
	var mutants []Mutant
	originals := map[string]lang.Value{}
	for _, path := range files {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return sum, err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return sum, err
		}
		if originals[rel], err = lib.Compile(opts.Root, string(src), rel, filepath.Dir(path)); err != nil {
			return sum, fmt.Errorf("%s: %w", rel, err)
		}
		ms, err := Generate(rel, string(src))
		if err != nil {
			return sum, err
		}
		mutants = append(mutants, ms...)
	}
	sum.Puzzles = len(files)
	if len(mutants) == 0 {
		return sum, ErrNoMutants
	}
	if leftOut > 0 || leftOutTest {
		var parts []string
		if leftOut > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", leftOut, plural(leftOut, "puzzle", "puzzles")))
		}
		if leftOutTest {
			parts = append(parts, vendoring.TestFile)
		}
		fmt.Fprintf(opts.Out, "Leaving out what crisp add vendored: %s (name them to include them)\n", strings.Join(parts, " and "))
	}
	fmt.Fprintf(opts.Out, "Mutating %d %s: %d %s, each tested against %d %s\n\n",
		len(files), plural(len(files), "puzzle", "puzzles"), len(mutants), plural(len(mutants), "mutant", "mutants"),
		base.Passed, plural(base.Passed, "test", "tests"))
	if base.Properties > 0 {
		fmt.Fprintf(opts.Out, "Property tests draw from -seed %d for every mutant\n\n", opts.Seed)
	}

	results := make([]Result, len(mutants))
	done := make([]chan struct{}, len(mutants))
	for i := range done {
		done[i] = make(chan struct{})
	}
	jobs := make(chan int)
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	var wg sync.WaitGroup
	var runErr error
	var once sync.Once
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				t := tests
				t.Paths = nil
				for _, f := range testFiles {
					if fileDeps[f].compiles(mutants[i].File) {
						t.Paths = append(t.Paths, f)
					}
				}
				r, err := test(opts, t, root, mutants[i], originals[mutants[i].File])
				if err != nil {
					once.Do(func() { runErr = err })
				}
				results[i] = r
				close(done[i])
			}
		}()
	}
	go func() {
		for i := range mutants {
			jobs <- i
		}
		close(jobs)
	}()
	for i := range mutants {
		<-done[i]
		report(opts, results[i])
		switch r := results[i]; r.Status {
		case Killed:
			sum.Killed++
		case Survived:
			sum.Survived++
			sum.Survivors = append(sum.Survivors, r)
		case Invalid:
			sum.Invalid++
		case Unchanged:
			sum.Unchanged++
		case Ignored:
			sum.Ignored++
		}
	}
	wg.Wait()
	if runErr != nil {
		return sum, runErr
	}

	tested := sum.Killed + sum.Survived
	fmt.Fprintf(opts.Out, "\nMutated %d %s in %s: %d %s tested, %d killed, %d survived",
		sum.Puzzles, plural(sum.Puzzles, "puzzle", "puzzles"), time.Since(start).Round(time.Millisecond),
		tested, plural(tested, "mutant", "mutants"), sum.Killed, sum.Survived)
	var skipped []string
	if sum.Invalid > 0 {
		skipped = append(skipped, fmt.Sprintf("%d didn't compile", sum.Invalid))
	}
	if sum.Unchanged > 0 {
		skipped = append(skipped, fmt.Sprintf("%d compiled unchanged", sum.Unchanged))
	}
	if sum.Ignored > 0 {
		skipped = append(skipped, fmt.Sprintf("%d skipped by comments", sum.Ignored))
	}
	if len(skipped) > 0 {
		fmt.Fprintf(opts.Out, "; not tested: %s", strings.Join(skipped, ", "))
	}
	fmt.Fprintln(opts.Out)
	return sum, nil
}

// test tests one mutant.
func test(opts Options, tests runner.Options, root string, m Mutant, original lang.Value) (Result, error) {
	r := Result{Mutant: m}
	if m.Skipped {
		r.Status = Ignored
		return r, nil
	}
	v, err := lib.Compile(opts.Root, m.Source, m.File, filepath.Dir(filepath.Join(root, m.File)))
	if err != nil {
		r.Status, r.Err = Invalid, err
		return r, nil
	}
	if lang.Equal(v, original) {
		r.Status = Unchanged
		return r, nil
	}
	if len(tests.Paths) == 0 {
		// no test compiles the puzzle, so none notices the change
		r.Status = Survived
		return r, nil
	}
	tests.Sources = map[string]string{filepath.Clean(m.File): m.Source}
	s, err := runner.Run(tests)
	if errors.Is(err, runner.ErrNoTests) {
		// -match selected none of these files' tests
		r.Status = Survived
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if s.Failed == 0 {
		r.Status = Survived
	} else {
		r.Status, r.Killers = Killed, killers(s)
	}
	return r, nil
}

// killers names a run's failed tests.
func killers(s runner.Summary) []string {
	var names []string
	for _, f := range s.Failures {
		if f.Test == "" {
			names = append(names, f.File+" (failed to load)")
		} else {
			names = append(names, f.File+": "+f.Test)
		}
	}
	return names
}

func report(opts Options, r Result) {
	switch r.Status {
	case Killed:
		if !opts.Verbose {
			// the run stopped at the first test that failed
			fmt.Fprintf(opts.Out, "%-12s %s\n", "[KILLED]", r.Mutant)
			break
		}
		fmt.Fprintf(opts.Out, "%-12s %s  (%d %s)\n", "[KILLED]", r.Mutant, len(r.Killers), plural(len(r.Killers), "test", "tests"))
		for _, k := range r.Killers {
			fmt.Fprintf(opts.Out, "    caught by %s\n", k)
		}
	case Survived:
		fmt.Fprintf(opts.Out, "%-12s %s\n", "[SURVIVED]", r.Mutant)
	case Invalid:
		if opts.Verbose {
			fmt.Fprintf(opts.Out, "%-12s %s\n    %v\n", "[INVALID]", r.Mutant, r.Err)
		}
	case Unchanged, Ignored:
		if opts.Verbose {
			fmt.Fprintf(opts.Out, "%-12s %s\n", "["+r.Status.String()+"]", r.Mutant)
		}
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
