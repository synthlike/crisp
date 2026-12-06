package mutate

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/synthlike/crisp/build"
	"github.com/synthlike/crisp/runner"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// fee is a puzzle that pays A, less a fee, to a puzzle hash, and refuses
// amounts not above the fee. UNUSED compiles away.
const fee = `(mod (A)
  (defconstant FEE 10)
  (defconstant UNUSED 7)
  (if (> A FEE)
      (list (list 51 0x00 (- A FEE)))
      (x)
  )
)`

const happyTest = `
(def fee (compile-file "puzzles/fee.clsp"))
(test "pays the rest" (assert-eq (run fee '(25)) (ok '((51 0x00 15)))))
`

const refusalTests = `
(def fee (compile-file "puzzles/fee.clsp"))
(test "refuses the fee alone" (assert-err (run fee '(10)) (:raise _)))
(test "takes one more" (assert (ok? (run fee '(11)))))
`

func TestRun(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"puzzles/fee.clsp": fee, "test/happy.crisp": happyTest})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	text := out.String()
	// the happy path alone checks the amount, but not the refusal
	if sum.Killed != 3 || sum.Survived != 3 || sum.Unchanged != 1 || len(sum.Survivors) != 3 {
		t.Errorf("summary %+v\n%s", sum, text)
	}
	for _, want := range []string{
		"Mutating 1 puzzle: 7 mutants, each tested against 1 test\n",
		// without -v, a mutant's run stops at the first test it fails
		"[KILLED]     puzzles/fee.clsp:2:20  constant  10 → 11\n",
		"[KILLED]     puzzles/fee.clsp:4:3  branch  ",
		"[SURVIVED]   puzzles/fee.clsp:4:7  guard  (> A FEE) → 1\n",
		"[SURVIVED]   puzzles/fee.clsp:4:7  boundary  (> A FEE) → (> (+ A 1) FEE)\n",
		"[SURVIVED]   puzzles/fee.clsp:6:7  raise  (x) → ()\n",
		": 6 mutants tested, 3 killed, 3 survived; not tested: 1 compiled unchanged\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "UNCHANGED") || strings.Contains(text, "caught by") {
		t.Errorf("skipped mutants or killers shown without -v:\n%s", text)
	}

	// the refusal tests catch the rest
	write(t, root, map[string]string{"test/refusal.crisp": refusalTests})
	out.Reset()
	sum, err = Run(Options{Root: root, Out: &out, Verbose: true})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Killed != 6 || sum.Survived != 0 {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
	for _, want := range []string{
		"    caught by test/refusal.crisp: refuses the fee alone\n",
		// with -v, every test runs, and the count is of all that fail
		"[KILLED]     puzzles/fee.clsp:4:3  branch  ",
		"[UNCHANGED]  puzzles/fee.clsp:3:23  constant  7 → 8\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}

	// tests and puzzles can be chosen
	out.Reset()
	sum, err = Run(Options{Root: root, Out: &out, Tests: []string{filepath.Join(root, "test/happy.crisp")}})
	if err != nil || sum.Survived != 3 {
		t.Errorf("only happy.crisp: summary %+v, error %v", sum, err)
	}
}

func TestRunSkipComment(t *testing.T) {
	root := t.TempDir()
	src := strings.Replace(fee, "(if (> A FEE)", "(if (> A FEE) ; mutate: skip guard, boundary", 1)
	src = strings.Replace(src, "(x)", "(x) ; mutate: skip", 1)
	write(t, root, map[string]string{"puzzles/fee.clsp": src, "test/happy.crisp": happyTest})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Survived != 0 || sum.Ignored != 3 || !strings.Contains(out.String(), "3 skipped by comments") {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
}

func TestRunNeedsPassingTests(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"puzzles/fee.clsp": fee,
		"test/wrong.crisp": `(def fee (compile-file "puzzles/fee.clsp"))
(test "wrong" (assert-eq (run fee '(25)) (ok ())))`,
	})
	_, err := Run(Options{Root: root, Out: &bytes.Buffer{}})
	if !errors.Is(err, ErrFailing) || !strings.Contains(err.Error(), "test/wrong.crisp: wrong") {
		t.Errorf("error %v", err)
	}
}

func TestInvalidMutant(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"puzzles/fee.clsp": fee, "test/happy.crisp": happyTest})
	r, err := test(Options{Root: root}, runner.Options{Root: root, Out: io.Discard}, root, Mutant{File: "puzzles/fee.clsp", Source: "(mod (A) (+ A"}, nil)
	if err != nil || r.Status != Invalid || r.Err == nil {
		t.Errorf("result %+v, error %v", r, err)
	}
}

// Puzzles crisp add copied in are left out unless named, and so is the
// test it generates, whose hash checks would kill every mutant.
func TestRunLeavesOutVendored(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"crisp.toml":            "[project]\n\n[[vendor]]\nsource = \"/src\"\nfiles = [\n  { path = \"puzzles/chia/fee.clsp\", from = \"fee.clsp\", tree_hash = \"00\" },\n]\n",
		"puzzles/chia/fee.clsp": fee,
		"puzzles/fee.clsp":      fee,
		"test/happy.crisp":      happyTest,
		// stands in for the hash checks: fails for any change to either
		"test/vendored.crisp": `
(test "unchanged" (assert-eq (compile-file "puzzles/chia/fee.clsp") (compile-file "puzzles/fee.clsp")))`,
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Puzzles != 1 || sum.Survived != 3 {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
	if want := "Leaving out what crisp add vendored: 1 puzzle and test/vendored.crisp (name them to include them)\n"; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}

	// named, the vendored puzzle is mutated, still without the generated
	// test: no other test uses it, so every mutant survives
	out.Reset()
	sum, err = Run(Options{Root: root, Out: &out, Puzzles: []string{filepath.Join(root, "puzzles/chia")}})
	if err != nil || sum.Puzzles != 1 || sum.Survived != 6 || !strings.Contains(out.String(), "puzzles/chia/fee.clsp") {
		t.Errorf("named: %+v, %v\n%s", sum, err, out.String())
	}

	// with -test naming it, the generated test runs, and kills them all
	sum, err = Run(Options{Root: root, Out: io.Discard, Tests: []string{filepath.Join(root, "test")}})
	if err != nil || sum.Survived != 0 {
		t.Errorf("with the generated test: %+v, %v", sum, err)
	}

	// a project whose puzzles are all vendored says so
	os.Remove(filepath.Join(root, "puzzles/fee.clsp"))
	write(t, root, map[string]string{"test/happy.crisp": `(test "t" (assert (= 1 1)))`})
	_, err = Run(Options{Root: root, Out: io.Discard})
	if !errors.Is(err, build.ErrNoPuzzles) || !strings.Contains(err.Error(), "came from crisp add") {
		t.Errorf("all vendored: %v", err)
	}
}

// TestRunProperties: property tests alone kill every mutant of fee, and
// all of them draw from one seed.
func TestRunProperties(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"puzzles/fee.clsp": fee, "test/props.crisp": `
(def fee (compile-file "puzzles/fee.clsp"))
(test-property "pays what is over the fee" ((a (gen/int 11 1000)))
  (assert-eq (run fee (list a)) (ok (list (list 51 0x00 (- a 10))))))
(test-property "refuses the fee or less" ((a (gen/int 0 10)))
  (assert-err (run fee (list a)) (:raise _)))
`})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out, Seed: 5, Runs: 30})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Killed != 6 || sum.Survived != 0 {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
	if !strings.Contains(out.String(), "Property tests draw from -seed 5 for every mutant\n") {
		t.Errorf("no seed reported:\n%s", out.String())
	}
}

// A mutant runs only the test files that compile its puzzle, following
// use; a file that compiles a path it builds runs for every puzzle.
func TestRunSelectsTestFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"puzzles/fee.clsp":     fee,
		"puzzles/other.clsp":   "(mod (A) (if (> A 3) A (x)))",
		"test/helpers/h.crisp": `(def fee (compile-file "puzzles/fee.clsp"))`,
		"test/fee.crisp":       `(use "test/helpers/h.crisp")` + "\n" + refusalTests[strings.Index(refusalTests, "(test"):],
		// compiles other.clsp, and says it ran
		"test/other.crisp": `(def other (compile-file "puzzles/other.clsp"))
(test "other" (print "ran other") (assert-eq (run other '(5)) (ok 5)) (assert-err (run other '(3)) (:raise _)))`,
	})
	d := findDeps(root, filepath.Join(root, "test/fee.crisp"))
	if !d.compiles("puzzles/fee.clsp") || d.compiles("puzzles/other.clsp") || d.any {
		t.Errorf("fee.crisp deps %+v", d)
	}
	write(t, root, map[string]string{"test/dynamic.crisp": `(def (load name) (compile-file (str "puzzles/" name)))`})
	if d := findDeps(root, filepath.Join(root, "test/dynamic.crisp")); !d.any {
		t.Errorf("dynamic deps %+v", d)
	}
	os.Remove(filepath.Join(root, "test/dynamic.crisp"))

	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out, Verbose: true, Puzzles: []string{filepath.Join(root, "puzzles/other.clsp")}})
	if err != nil {
		t.Fatal(err)
	}
	// other.clsp's mutants are caught by other.crisp alone: fee.crisp,
	// which doesn't compile it, isn't run for them
	if sum.Survived != 0 || strings.Contains(out.String(), "caught by test/fee.crisp") {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
}
