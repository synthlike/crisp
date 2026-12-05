package build

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/synthlike/go-chia/chia"

	"github.com/synthlike/crisp/lib"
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

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func TestRun(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"include/double.clib":   "((defun double (X) (* 2 X)))",
		"puzzles/add.clsp":      "(mod (A B) (+ A B))",
		"puzzles/sub/four.clsp": "(mod (X) (include double.clib) (double (double X)))",
		"puzzles/bad.clsp":      "(mod (X) (undefined X))",
		"puzzles/notes.txt":     "not a puzzle",
	})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum != (Summary{Compiled: 2, Failed: 1}) {
		t.Errorf("summary %+v", sum)
	}
	text := out.String()
	for _, want := range []string{
		"Compiling 3 puzzles\n[OK] puzzles/add.clsp  ",
		"[FAIL] puzzles/bad.clsp\n    puzzles/bad.clsp",
		"[OK] puzzles/sub/four.clsp  ",
		"Compiled 2, failed 1 in ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}

	// the compiled file is the program crisp's compile-file gives, and
	// its tree hash is in the hashes file
	b, err := hex.DecodeString(strings.TrimSuffix(read(t, filepath.Join(root, "out/puzzles/sub/four.clsp.hex")), "\n"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := lib.CompileFile(root, "puzzles/sub/four.clsp")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := lib.Serialize(v); !bytes.Equal(b, want) {
		t.Errorf("four.clsp.hex is %x, compile-file gives %x", b, want)
	}
	hash := chia.Program(b).TreeHash()
	hashes := read(t, filepath.Join(root, "out/hashes.json"))
	if !strings.Contains(hashes, `"puzzles/sub/four.clsp": "`+hex.EncodeToString(hash[:])+`"`) ||
		!strings.Contains(text, "0x"+hex.EncodeToString(hash[:])) || strings.Contains(hashes, "bad.clsp") {
		t.Errorf("tree hash 0x%x; hashes.json:\n%s", hash, hashes)
	}

	// building one puzzle keeps the others' outputs
	write(t, root, map[string]string{"puzzles/bad.clsp": "(mod (X) X)"})
	out.Reset()
	sum, err = Run(Options{Root: root, Paths: []string{filepath.Join(root, "puzzles/bad.clsp")}, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	hashes = read(t, filepath.Join(root, "out/hashes.json"))
	if sum != (Summary{Compiled: 1}) || !strings.Contains(out.String(), "Compiled 1 puzzle in ") ||
		strings.Count(hashes, ".clsp") != 3 {
		t.Errorf("summary %+v, output:\n%s\nhashes.json:\n%s", sum, out.String(), hashes)
	}

	// a puzzle that stops compiling, or is gone, loses its outputs
	write(t, root, map[string]string{"puzzles/bad.clsp": "(mod (X) (undefined X))"})
	if err := os.Remove(filepath.Join(root, "puzzles/add.clsp")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Root: root, Out: &out}); err != nil {
		t.Fatal(err)
	}
	hashes = read(t, filepath.Join(root, "out/hashes.json"))
	if exists(filepath.Join(root, "out/puzzles/bad.clsp.hex")) || exists(filepath.Join(root, "out/puzzles/add.clsp.hex")) ||
		strings.Count(hashes, ".clsp") != 1 {
		t.Errorf("stale outputs remain; hashes.json:\n%s", hashes)
	}
}

func TestNoPuzzles(t *testing.T) {
	root := t.TempDir()
	if _, err := Run(Options{Root: root, Out: &bytes.Buffer{}}); err != ErrNoPuzzles {
		t.Errorf("error %v, want ErrNoPuzzles", err)
	}
	if _, err := Files(root, []string{t.TempDir()}); err == nil || !strings.Contains(err.Error(), "is not in the project") {
		t.Errorf("a path outside the project: %v", err)
	}
}

// TestAllFailFresh checks a first build whose every puzzle fails reports
// the failures, not a missing out/.
func TestAllFailFresh(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"puzzles/bad.clsp": "(mod () (nope))"})
	var out bytes.Buffer
	sum, err := Run(Options{Root: root, Out: &out})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if sum.Failed != 1 || sum.Compiled != 0 {
		t.Errorf("summary %+v", sum)
	}
}
