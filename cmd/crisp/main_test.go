package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/synthlike/crisp/runner"
)

func crisp(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// TestNewThenTest makes a project and runs its tests, then breaks the
// puzzle and checks that they fail.
func TestNewThenTest(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out, errOut := crisp("new", "-no-git", "counter")
	if code != 0 || !strings.Contains(out, "Created a crisp project in counter:") {
		t.Fatalf("new: %d %s %s", code, out, errOut)
	}
	t.Chdir("counter/test")
	code, out, errOut = crisp("build")
	if code != 0 || !strings.Contains(out, "[OK] puzzles/counter.clsp  ") {
		t.Fatalf("build: %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join("..", "out", "puzzles", "counter.clsp.hex")); err != nil {
		t.Errorf("build: %v", err)
	}
	code, out, errOut = crisp("test")
	if code != 0 || !strings.Contains(out, "3 tests passed, 0 failed") {
		t.Fatalf("test: %d\n%s%s", code, out, errOut)
	}
	code, out, _ = crisp("test", "-match", "lies")
	if code != 0 || !strings.Contains(out, "Ran 1 test for test/counter.crisp") {
		t.Errorf("test -match: %d\n%s", code, out)
	}

	// a counter that forgets to check its amount
	puzzle := filepath.Join("..", "puzzles", "counter.clsp")
	src, err := os.ReadFile(puzzle)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(src), "(list ASSERT_MY_AMOUNT my_amount)\n", "", 1)
	if broken == string(src) {
		t.Fatal("the template changed: update this test")
	}
	if err := os.WriteFile(puzzle, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = crisp("test")
	if code != 1 || !strings.Contains(out, "[FAIL] a spend that lies about the amount is rejected") ||
		!strings.Contains(out, "expected an (err ...), got (ok \"SUCCESS\")") {
		t.Errorf("test of a broken puzzle: %d\n%s", code, out)
	}
}

func TestOutsideAProject(t *testing.T) {
	t.Chdir(t.TempDir())
	code, _, errOut := crisp("test")
	if code != 1 || !strings.Contains(errOut, "is not in a crisp project") {
		t.Errorf("%d %s", code, errOut)
	}
}

func TestEval(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out, errOut := crisp("eval", `(tree-hash (curry (compile "(mod (A B) (+ A B))") 1))`)
	if code != 0 || !strings.HasPrefix(out, "0x") {
		t.Errorf("%d %q %s", code, out, errOut)
	}
	code, _, errOut = crisp("eval", "(+ 1")
	if code != 1 || !strings.Contains(errOut, "eval:1:1: this list is not closed") {
		t.Errorf("%d %s", code, errOut)
	}
}

func TestUsage(t *testing.T) {
	if code, _, errOut := crisp(); code != 2 || !strings.Contains(errOut, "usage:") {
		t.Errorf("%d %s", code, errOut)
	}
	if code, _, errOut := crisp("forge"); code != 2 || !strings.Contains(errOut, `unknown command "forge"`) {
		t.Errorf("%d %s", code, errOut)
	}
}

// TestMutate mutates the new project's puzzle: its tests catch every
// mutant, and a weaker test doesn't.
func TestMutate(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errOut := crisp("new", "-no-git", "counter"); code != 0 {
		t.Fatal(errOut)
	}
	t.Chdir("counter")
	code, out, errOut := crisp("mutate", "-v")
	if code != 0 || !strings.Contains(out, "3 mutants tested, 3 killed, 0 survived") || !strings.Contains(out, "    caught by test/counter.crisp: ") {
		t.Fatalf("mutate: %d\n%s%s", code, out, errOut)
	}
	weak := `(def counter (compile-file "puzzles/counter.clsp"))
(test "runs" (ok? (run (curry counter (tree-hash counter) 0) '(1))))
`
	if err := os.WriteFile(filepath.Join("test", "counter.crisp"), []byte(weak), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = crisp("mutate", "-j", "1")
	if code != 1 || !strings.Contains(out, "[SURVIVED]   puzzles/counter.clsp:13:5  condition  (list ASSERT_MY_AMOUNT my_amount) → (list 1)") {
		t.Errorf("mutate with a weak test: %d\n%s", code, out)
	}
	code, _, errOut = crisp("mutate", "-match", "nothing")
	if code != 1 || errOut != "crisp: no tests found\n" {
		t.Errorf("mutate -match nothing: %d %q", code, errOut)
	}
}

func TestSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errOut := crisp("new", "-no-git", "p"); code != 0 {
		t.Fatal(errOut)
	}
	t.Chdir("p")
	if code, _, errOut := crisp("snapshot", "-check"); code != 1 || !strings.Contains(errOut, "there is no .crisp-snapshot to compare with") {
		t.Errorf("check without a snapshot: %d %s", code, errOut)
	}
	code, out, errOut := crisp("snapshot")
	if code != 0 || !strings.Contains(out, "Wrote .crisp-snapshot: 3 entries\n") {
		t.Fatalf("snapshot: %d\n%s%s", code, out, errOut)
	}
	if code, out, _ := crisp("snapshot", "-check"); code != 0 || !strings.Contains(out, "No cost changed against .crisp-snapshot") {
		t.Errorf("check: %d\n%s", code, out)
	}
	// a puzzle that costs more
	src, _ := os.ReadFile("puzzles/counter.clsp")
	os.WriteFile("puzzles/counter.clsp", []byte(strings.Replace(string(src), "(+ COUNT 1)", "(- (+ COUNT 2) 1)", 1)), 0o644)
	code, out, _ = crisp("snapshot", "-check")
	if code != 1 || !strings.Contains(out, "test/counter.crisp:a spend recreates the counter with the next count (cost: 19849 → ") {
		t.Errorf("check after a change: %d\n%s", code, out)
	}
	if code, out, _ := crisp("snapshot", "-diff"); code != 0 || !strings.Contains(out, "Costs that changed against") {
		t.Errorf("diff: %d\n%s", code, out)
	}
	if code, _, _ := crisp("snapshot", "-check", "-tolerance", "50"); code != 0 {
		t.Errorf("check within 50%%: %d", code)
	}
	if code, _, errOut := crisp("snapshot", "-check", "-diff"); code != 2 || !strings.Contains(errOut, "give one") {
		t.Errorf("-check -diff: %d %s", code, errOut)
	}
}

func TestWatch(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errOut := crisp("new", "-no-git", "p"); code != 0 {
		t.Fatal(errOut)
	}
	root, _ := filepath.Abs("p")
	var out, errOut syncBuffer
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		watchTests(runner.Options{Root: root, Out: &out}, 20*time.Millisecond, stop, &out, &errOut)
		close(done)
	}()
	waitFor(t, &out, "Watching for changes")
	// a change runs the tests again, naming the file
	time.Sleep(30 * time.Millisecond) // a later modification time
	src, _ := os.ReadFile(filepath.Join(root, "test/counter.crisp"))
	os.WriteFile(filepath.Join(root, "test/counter.crisp"), append(src, []byte("\n(test \"added\" (= 1 1))\n")...), 0o644)
	waitFor(t, &out, "test/counter.crisp changed; running the tests again")
	waitFor(t, &out, "[PASS] added")
	// files outside the watched kinds don't
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644)
	time.Sleep(100 * time.Millisecond)
	if n := strings.Count(out.String(), "running the tests again"); n != 1 {
		t.Errorf("%d reruns:\n%s", n, out.String())
	}
	close(stop)
	<-done
}

// syncBuffer is a bytes.Buffer safe for a writer and a reader.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, b *syncBuffer, text string) {
	t.Helper()
	for range 200 {
		if strings.Contains(b.String(), text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %q in:\n%s", text, b.String())
}

func TestFmt(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errOut := crisp("new", "-no-git", "p"); code != 0 {
		t.Fatal(errOut)
	}
	t.Chdir("p")
	if code, out, errOut := crisp("fmt", "-check"); code != 0 || out != "" {
		t.Fatalf("a new project needs formatting: %d %q %q", code, out, errOut)
	}
	os.WriteFile("test/messy.crisp", []byte("(test \"t\"\n(= 1\n1))\n"), 0o644)
	if code, out, _ := crisp("fmt", "-check"); code != 1 || out != "test/messy.crisp\n" {
		t.Errorf("fmt -check: %d %q", code, out)
	}
	if src, _ := os.ReadFile("test/messy.crisp"); !strings.HasPrefix(string(src), "(test \"t\"\n(=") {
		t.Errorf("fmt -check changed the file:\n%s", src)
	}
	if code, out, _ := crisp("fmt"); code != 0 || out != "Formatted test/messy.crisp\n" {
		t.Errorf("fmt: %d %q", code, out)
	}
	if src, _ := os.ReadFile("test/messy.crisp"); string(src) != "(test \"t\"\n  (= 1\n     1))\n" {
		t.Errorf("formatted:\n%s", src)
	}
	// a file that doesn't parse is reported and left alone
	os.WriteFile("test/broken.crisp", []byte("(test \"t\""), 0o644)
	if code, _, errOut := crisp("fmt", "test/broken.crisp"); code != 1 || !strings.Contains(errOut, "test/broken.crisp: line 1: a ( that isn't closed") {
		t.Errorf("broken: %d %q", code, errOut)
	}
}
