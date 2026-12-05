package mutate

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if sum.Killed != 2 || sum.Survived != 3 || sum.Unchanged != 1 || len(sum.Survivors) != 3 {
		t.Errorf("summary %+v\n%s", sum, text)
	}
	for _, want := range []string{
		"Mutating 1 puzzle: 6 mutants, each tested against 1 test\n",
		"[KILLED]     puzzles/fee.clsp:2:20  constant  10 → 11  (1 test)\n",
		"[SURVIVED]   puzzles/fee.clsp:4:7  guard  (> A FEE) → 1\n",
		"[SURVIVED]   puzzles/fee.clsp:4:7  boundary  (> A FEE) → (> (+ A 1) FEE)\n",
		"[SURVIVED]   puzzles/fee.clsp:6:7  raise  (x) → ()\n",
		": 5 mutants tested, 2 killed, 3 survived; not tested: 1 compiled unchanged\n",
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
	if sum.Killed != 5 || sum.Survived != 0 {
		t.Errorf("summary %+v\n%s", sum, out.String())
	}
	for _, want := range []string{
		"    caught by test/refusal.crisp: refuses the fee alone\n",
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
