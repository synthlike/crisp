// Command crisp is a toolkit for developing Chia puzzles: crisp new
// starts a project, crisp add copies in puzzles from another project,
// crisp build compiles its puzzles, crisp test runs its tests, crisp
// snapshot records and checks what they cost, crisp mutate checks
// that the tests notice changes to the puzzles, and crisp run runs a
// script against a sim or a Chia network.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/synthlike/crisp/build"
	"github.com/synthlike/crisp/format"
	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/mutate"
	"github.com/synthlike/crisp/project"
	"github.com/synthlike/crisp/runner"
	"github.com/synthlike/crisp/snapshot"
	"github.com/synthlike/crisp/vendoring"
)

const usage = `crisp develops Chia puzzles.

usage:
  crisp new [-no-git] <dir>              start a project in dir
  crisp add -from <folder|url[@commit]> [-dir d] <puzzle...>
                                         copy puzzles from another project, such as
                                         chia_puzzles, with the include files they need
  crisp build [path...]                  compile the project's puzzles, or those in path, to out/
  crisp test [-match re] [-v] [-seed n] [-runs n] [-w] [path...]
                                         run the project's tests, or those in path;
                                         -w runs them again on every change
  crisp snapshot [-check | -diff] [-tolerance pct] [-match re] [path...]
                                         record what each test costs in .crisp-snapshot,
                                         or compare the tests with it
  crisp mutate [-test path] [-match re] [-j n] [-v] [puzzle...]
                                         change the puzzles, or those given, in small ways,
                                         and report the changes no test notices
  crisp fmt [-check] [path...]           indent the project's crisp files, or those in path
  crisp run [-network testnet11|mainnet [-rpc url] [-broadcast [-mainnet]]] <script> [arg...]
                                         run a script against a new sim, or a network: a dry
                                         run unless -broadcast is given
  crisp sign [-network name] [-keys n] <bundle.json>
                                         add the signatures your wallet's keys give to a bundle
                                         file that bundle/write made
  crisp push [-network name] [-rpc url] [-broadcast [-mainnet]] <bundle.json>
                                         send a signed bundle file: a dry run unless -broadcast
  crisp eval <code>                      evaluate crisp code and print its value
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is crisp with its arguments, returning the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "new":
		return newCmd(args[1:], stdout, stderr)
	case "add":
		return addCmd(args[1:], stdout, stderr)
	case "build":
		return buildCmd(args[1:], stdout, stderr)
	case "test":
		return testCmd(args[1:], stdout, stderr)
	case "mutate":
		return mutateCmd(args[1:], stdout, stderr)
	case "snapshot":
		return snapshotCmd(args[1:], stdout, stderr)
	case "fmt":
		return fmtCmd(args[1:], stdout, stderr)
	case "run":
		return runCmd(args[1:], stdout, stderr)
	case "sign":
		return signCmd(args[1:], stdout, stderr)
	case "push":
		return pushCmd(args[1:], stdout, stderr)
	case "eval":
		return evalCmd(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "crisp: unknown command %q\n\n%s", args[0], usage)
	return 2
}

func flags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("crisp "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func newCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("new", stderr)
	noGit := fs.Bool("no-git", false, "don't run git init (it isn't run inside a repository)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprint(stderr, "usage: crisp new [-no-git] <dir>\n")
		return 2
	}
	dir := fs.Arg(0)
	files, err := project.New(dir, project.Options{Git: !*noGit})
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Created a crisp project in %s:\n", dir)
	for _, f := range files {
		fmt.Fprintf(stdout, "  %s\n", f)
	}
	fmt.Fprintf(stdout, "\nRun its tests:\n  cd %s && crisp test\n", dir)
	return 0
}

func addCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("add", stderr)
	from := fs.String("from", "", "the folder or git URL to copy from; a URL may end in @commit, a tag or a branch")
	dir := fs.String("dir", vendoring.DefaultDir, "where the puzzles go in the project")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *from == "" || fs.NArg() == 0 {
		fmt.Fprint(stderr, "usage: crisp add -from <folder|url[@commit]> [-dir d] <puzzle...>\n")
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	_, err = vendoring.Add(vendoring.Options{Root: root, From: *from, Puzzles: fs.Args(), Dir: *dir, Out: stdout})
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	return 0
}

func buildCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("build", stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	sum, err := build.Run(build.Options{Root: root, Paths: fs.Args(), Out: stdout})
	if errors.Is(err, build.ErrNoPuzzles) {
		fmt.Fprintln(stderr, "crisp: no puzzles found")
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if sum.Failed > 0 {
		return 1
	}
	return 0
}

func testCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("test", stderr)
	match := fs.String("match", "", "run only the tests whose names match this regular expression")
	verbose := fs.Bool("v", false, "show what passing tests print, as well as failing ones")
	seed := fs.Uint64("seed", 0, "the seed property tests draw their values from (default: random)")
	runs := fs.Int("runs", 0, "how many times every property test runs (default: the test's :runs, or 100)")
	w := fs.Bool("w", false, "watch: run the tests again whenever a puzzle, include or test file changes")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	opts := runner.Options{Root: root, Paths: fs.Args(), Verbose: *verbose, Out: stdout, Seed: *seed, Runs: *runs}
	if *match != "" {
		if opts.Match, err = regexp.Compile(*match); err != nil {
			fmt.Fprintf(stderr, "crisp: -match: %v\n", err)
			return 2
		}
	}
	if *w {
		watchTests(opts, watchEvery, interrupted(), stdout, stderr)
		return 0
	}
	sum, err := runner.Run(opts)
	if errors.Is(err, runner.ErrNoTests) {
		fmt.Fprintln(stderr, "crisp: no tests found")
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if sum.Failed > 0 {
		return 1
	}
	return 0
}

// watchEvery is how often crisp test -w looks for changes.
var watchEvery = 300 * time.Millisecond

// watchTests runs the tests, and again on each change, until stop.
func watchTests(opts runner.Options, every time.Duration, stop <-chan struct{}, stdout, stderr io.Writer) {
	watch(opts.Root, every, stop, func(changed []string) {
		if changed != nil {
			fmt.Fprintf(stdout, "\n%s changed; running the tests again\n", strings.Join(changed, ", "))
		}
		_, err := runner.Run(opts)
		if errors.Is(err, runner.ErrNoTests) {
			fmt.Fprintln(stderr, "crisp: no tests found")
		} else if err != nil {
			fmt.Fprintf(stderr, "crisp: %v\n", err)
		}
		fmt.Fprintln(stdout, "\nWatching for changes (Ctrl-C to stop)")
	})
}

func snapshotCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("snapshot", stderr)
	check := fs.Bool("check", false, "compare the costs with .crisp-snapshot, and exit 1 if one changed")
	diff := fs.Bool("diff", false, "show how the costs differ from .crisp-snapshot, without writing it")
	tolerance := fs.Float64("tolerance", 0, "a change of at most this percent doesn't count")
	match := fs.String("match", "", "run only the tests whose names match this regular expression")
	verbose := fs.Bool("v", false, "show what passing tests print, as well as failing ones")
	seed := fs.Uint64("seed", snapshot.Seed, "the seed property tests draw their values from")
	runs := fs.Int("runs", 0, "how many times every property test runs (default: the test's :runs, or 100)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *check && *diff {
		fmt.Fprintln(stderr, "crisp: -check and -diff both compare; give one")
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	opts := runner.Options{Root: root, Paths: fs.Args(), Verbose: *verbose, Out: stdout, Seed: *seed, Runs: *runs}
	if *match != "" {
		if opts.Match, err = regexp.Compile(*match); err != nil {
			fmt.Fprintf(stderr, "crisp: -match: %v\n", err)
			return 2
		}
	}
	old, err := snapshot.Read(root)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if old == nil && (*check || *diff) {
		fmt.Fprintf(stderr, "crisp: there is no %s to compare with: run crisp snapshot to make one\n", snapshot.File)
		return 1
	}
	sum, err := runner.Run(opts)
	if errors.Is(err, runner.ErrNoTests) {
		fmt.Fprintln(stderr, "crisp: no tests found")
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	es, err := snapshot.Entries(sum.Results)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	some := opts.Match != nil || len(opts.Paths) > 0
	changes := snapshot.Compare(old, es, *tolerance, some)
	if *check || *diff {
		report(stdout, changes, *tolerance)
		if *check && len(changes) > 0 {
			return 1
		}
		return 0
	}
	if some {
		es = snapshot.Merge(old, es)
	}
	if err := snapshot.Write(root, es); err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if old != nil {
		report(stdout, changes, *tolerance)
	}
	fmt.Fprintf(stdout, "Wrote %s: %d %s\n", snapshot.File, len(es), plural(len(es), "entry", "entries"))
	return 0
}

// report prints what changed against the snapshot.
func report(w io.Writer, changes []snapshot.Change, tolerance float64) {
	if len(changes) == 0 {
		fmt.Fprintf(w, "\nNo cost changed against %s\n", snapshot.File)
		return
	}
	within := ""
	if tolerance > 0 {
		within = fmt.Sprintf(" by more than %g%%", tolerance)
	}
	fmt.Fprintf(w, "\nCosts that changed%s against %s:\n", within, snapshot.File)
	var changed, added, removed int
	for _, c := range changes {
		fmt.Fprintf(w, "  %s\n", c)
		switch {
		case c.Added:
			added++
		case c.Removed:
			removed++
		default:
			changed++
		}
	}
	fmt.Fprintf(w, "%d changed, %d new, %d gone\n", changed, added, removed)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func mutateCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("mutate", stderr)
	var tests []string
	fs.Func("test", "a test file or directory to run (repeatable; default: the project's tests)", func(p string) error {
		tests = append(tests, p)
		return nil
	})
	match := fs.String("match", "", "run only the tests whose names match this regular expression")
	workers := fs.Int("j", 0, "how many mutants to test at once (default: one per CPU)")
	verbose := fs.Bool("v", false, "list the tests that catch each mutant, and the mutants skipped")
	seed := fs.Uint64("seed", 0, "the seed property tests draw their values from, for every mutant (default: random)")
	runs := fs.Int("runs", 0, "how many times every property test runs (default: the test's :runs, or 100)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	opts := mutate.Options{Root: root, Puzzles: fs.Args(), Tests: tests, Workers: *workers, Verbose: *verbose, Out: stdout, Seed: *seed, Runs: *runs}
	if *match != "" {
		if opts.Match, err = regexp.Compile(*match); err != nil {
			fmt.Fprintf(stderr, "crisp: -match: %v\n", err)
			return 2
		}
	}
	sum, err := mutate.Run(opts)
	switch {
	case errors.Is(err, runner.ErrNoTests):
		fmt.Fprintln(stderr, "crisp: no tests found")
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if sum.Survived > 0 {
		return 1
	}
	return 0
}

func fmtCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("fmt", stderr)
	check := fs.Bool("check", false, "list the files that aren't formatted, and exit 1 if there are any, without changing them")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := project.FindRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	paths := fs.Args()
	if len(paths) == 0 {
		paths = []string{root}
	}
	files, err := crispFiles(paths)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	code := 0
	for _, f := range files {
		name := f
		if rel, err := filepath.Rel(root, f); err == nil && !strings.HasPrefix(rel, "..") {
			name = rel
		}
		src, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(stderr, "crisp: %v\n", err)
			return 1
		}
		out, err := format.Source(string(src))
		if err != nil {
			fmt.Fprintf(stderr, "crisp: %s: %v\n", name, err)
			code = 1
			continue
		}
		if out == string(src) {
			continue
		}
		if *check {
			fmt.Fprintln(stdout, name)
			code = 1
			continue
		}
		if err := os.WriteFile(f, []byte(out), 0o644); err != nil {
			fmt.Fprintf(stderr, "crisp: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Formatted %s\n", name)
	}
	return code
}

// crispFiles are the .crisp files of paths, sorted: files as given, and
// those in directories, outside out/ and hidden folders.
func crispFiles(paths []string) ([]string, error) {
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
		err = filepath.WalkDir(p, func(path string, d iofs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && path != p && (strings.HasPrefix(d.Name(), ".") || d.Name() == "out") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, ".crisp") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

func evalCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, "usage: crisp eval <code>\n")
		return 2
	}
	in := lang.New()
	in.Out = stdout
	in.Dir = "."
	if root, err := project.FindRoot("."); err == nil {
		in.Dir = root
	}
	lib.Install(in)
	v, err := in.Load("eval", args[0])
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, lang.Format(v))
	return 0
}
