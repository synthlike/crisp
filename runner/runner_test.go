package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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

// counts is a summary's counts: files, passed and failed.
func counts(s Summary) [3]int { return [3]int{s.Files, s.Passed, s.Failed} }

func TestRun(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"puzzles/add.clsp": "(mod (A B) (+ A B))",
		"test/add.crisp": `
(def add (compile-file "puzzles/add.clsp"))
(test "adds" (assert-eq (run add '(2 3)) (ok 5)))
(test "fails" (print "debugging" 42) (assert-eq (run add '(2 3)) (ok 6)))
`,
		"test/sub/quiet.crisp": `(test "prints" (print "hello") #t)`,
		"test/notes.txt":       "not a test",
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if counts(sum) != [3]int{2, 2, 1} {
		t.Errorf("summary %+v", sum)
	}
	if len(sum.Failures) != 1 || sum.Failures[0].File != "test/add.crisp" || sum.Failures[0].Test != "fails" || sum.Failures[0].Err == nil {
		t.Errorf("failures %+v", sum.Failures)
	}
	text := out.String()
	for _, want := range []string{
		"Ran 2 tests for test/add.crisp\n[PASS] adds (cost: ",
		"[FAIL] fails\n    test/add.crisp:4:38: assertion failed: (assert-eq (run add '(2 3)) (ok 6))\n        actual:   (ok 5)\n        expected: (ok 6)\n  Logs:\n    debugging 42\n",
		"Suite result: FAILED. 1 passed; 1 failed; finished in ",
		"Ran 1 test for test/sub/quiet.crisp\n[PASS] prints (cost: 0)\nSuite result: ok.",
		"Ran 2 test suites in ",
		": 2 tests passed, 1 failed (3 total tests)\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "hello") {
		t.Errorf("a passing test's logs are shown without -v:\n%s", text)
	}

	// one test: the summary says "1 test", not "1 tests"
	out.Reset()
	if _, err := Run(Options{Root: root, Out: &out, Match: regexp.MustCompile("^adds$")}); err != nil {
		t.Fatal(err)
	}
	if want := ": 1 test passed, 0 failed (1 total test)\n"; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}

	out.Reset()
	sum, err = Run(Options{Root: root, Out: &out, Match: regexp.MustCompile("^print"), Verbose: true})
	if err != nil {
		t.Fatal(err)
	}
	if counts(sum) != [3]int{1, 1, 0} || !strings.Contains(out.String(), "  Logs:\n    hello\n") {
		t.Errorf("summary %+v, output:\n%s", sum, out.String())
	}

	out.Reset()
	if _, err := Run(Options{Root: root, Out: &out, Match: regexp.MustCompile("nothing")}); err != ErrNoTests {
		t.Errorf("error %v, want ErrNoTests", err)
	}
}

func TestLoadFailure(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"test/broken.crisp": "(test \"x\" #t)\n(def (f) (+ 1)"})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Failed != 1 || !strings.Contains(out.String(), "Failed to load test/broken.crisp\n    test/broken.crisp:2:1: this list is not closed") {
		t.Errorf("summary %+v, output:\n%s", sum, out.String())
	}
	if len(sum.Failures) != 1 || sum.Failures[0].File != "test/broken.crisp" || sum.Failures[0].Test != "" {
		t.Errorf("failures %+v", sum.Failures)
	}
}

func TestSources(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"puzzles/add.clsp": "(mod (A B) (+ A B))",
		"test/add.crisp": `
(def add (compile-file "puzzles/add.clsp"))
(test "adds" (assert-eq (run add '(2 3)) (ok 5)))
`,
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out, Sources: map[string]string{"puzzles/add.clsp": "(mod (A B) (- A B))"}})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Failed != 1 || !strings.Contains(out.String(), "actual:   (ok -1)") {
		t.Errorf("summary %+v, output:\n%s", sum, out.String())
	}
}

func TestFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"test/b.crisp": "", "test/a.crisp": "", "other/c.crisp": ""})
	files, err := Files(root, []string{filepath.Join(root, "test"), filepath.Join(root, "other/c.crisp"), filepath.Join(root, "test/a.crisp")})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, display(root, f))
	}
	if strings.Join(names, " ") != "other/c.crisp test/a.crisp test/b.crisp" {
		t.Errorf("files %v", names)
	}
	if _, err := Files(root, []string{filepath.Join(root, "missing")}); err == nil {
		t.Error("no error for a missing path")
	}
}

// TestUse runs test files that share a helper file in test/, which isn't
// a suite of its own.
func TestUse(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"puzzles/add.clsp":       "(mod (A B) (+ A B))",
		"test/helpers/add.crisp": `(def add (compile-file "puzzles/add.clsp")) (def (sum a b) (unwrap (run add (list a b))))`,
		"test/one.crisp":         `(use "test/helpers/add.crisp") (test "one" (assert-eq (sum 1 2) 3))`,
		"test/two.crisp":         `(use "test/helpers/add.crisp") (test "two" (assert-eq (sum 2 2) 4))`,
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if counts(sum) != [3]int{2, 2, 0} || strings.Contains(out.String(), "helpers") {
		t.Errorf("summary %+v, output:\n%s", sum, out.String())
	}
}

func TestProperties(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"test/p.crisp": `
(test-property "commutes" ((a (gen/int 0 9)) (b (gen/int 0 9))) (= (+ a b) (+ b a)))
(test-property "alice's small" ((x (gen/int 0 1_000_000))) (print "x" x) (< x 1000))
`,
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out, Seed: 99, Runs: 20})
	if err != nil {
		t.Fatal(err)
	}
	if counts(sum) != [3]int{1, 1, 1} || sum.Properties != 2 || sum.Seed != 99 {
		t.Errorf("summary %+v", sum)
	}
	text := out.String()
	for _, want := range []string{
		"[PASS] commutes (runs: 20, μ: 0, ~: 0)\n",
		"[FAIL] alice's small\n    falsified after ",
		"        x = 1000\n    test/p.crisp:3:1: the test returned #f\n  Logs:\n    x 1000\n" +
			`  Rerun it: crisp test -seed 99 -match '^alice'\''s small$' test/p.crisp` + "\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	// :runs, unless -runs overrides it
	write(t, root, map[string]string{"test/q.crisp": `(test-property "few" :runs 3 ((x (gen/int 0 9))) #t)`})
	out.Reset()
	Run(Options{Root: root, Out: &out, Paths: []string{filepath.Join(root, "test/q.crisp")}})
	if !strings.Contains(out.String(), "[PASS] few (runs: 3,") {
		t.Errorf(":runs ignored:\n%s", out.String())
	}
	out.Reset()
	Run(Options{Root: root, Out: &out, Runs: 5, Paths: []string{filepath.Join(root, "test/q.crisp")}})
	if !strings.Contains(out.String(), "[PASS] few (runs: 5,") {
		t.Errorf("-runs didn't override :runs:\n%s", out.String())
	}
	// no seed: a random one, reported
	if sum, _ := Run(Options{Root: root, Out: &out}); sum.Seed == 0 {
		t.Error("no seed chosen")
	}
}
