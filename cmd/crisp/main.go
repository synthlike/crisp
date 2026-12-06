// Command crisp is a toolkit for developing Chia puzzles: crisp new
// starts a project, crisp add copies in puzzles from another project,
// crisp build compiles its puzzles, crisp test runs its tests, and crisp
// mutate checks that the tests notice changes to the puzzles.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/synthlike/crisp/build"
	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/mutate"
	"github.com/synthlike/crisp/project"
	"github.com/synthlike/crisp/runner"
	"github.com/synthlike/crisp/vendoring"
)

const usage = `crisp develops Chia puzzles.

usage:
  crisp new [-no-git] <dir>              start a project in dir
  crisp add -from <folder|url[@commit]> [-dir d] <puzzle...>
                                         copy puzzles from another project, such as
                                         chia_puzzles, with the include files they need
  crisp build [path...]                  compile the project's puzzles, or those in path, to out/
  crisp test [-match re] [-v] [path...]  run the project's tests, or those in path
  crisp mutate [-test path] [-match re] [-j n] [-v] [puzzle...]
                                         change the puzzles, or those given, in small ways,
                                         and report the changes no test notices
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
