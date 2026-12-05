package vendoring

import (
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/runner"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// compiled is the hex of src compiled with includes in dirs, as
// chia_puzzles keeps it in name.clsp.hex.
func compiled(t *testing.T, src string, dirs ...string) string {
	t.Helper()
	v, err := lib.Compile(t.TempDir(), src, "", dirs...)
	if err != nil {
		t.Fatal(err)
	}
	b, err := lib.Serialize(v)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b) + "\n"
}

const (
	pay = `(mod (amount)
  (include condition_codes.clib)
  (include pay_truths.clib)  ; (include not_this.clib)
  (list (list CREATE_COIN PAYEE amount)))`
	codes = "(\n  (defconstant CREATE_COIN 51)\n)\n"
	// pay_truths, beside pay, includes payee, in another folder
	truths = "(\n  (include payee.clib)\n  (defconstant TRUTH 1)\n)\n"
	payee  = "(\n  (defconstant PAYEE 0xcafe)\n)\n"
	other  = "(mod () (q . 1))"
)

// source makes a source in the style of chia_puzzles: puzzles beside
// their compiled programs, include files in more than one folder.
func source(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"puzzles/condition_codes.clib":       codes,
		"puzzles/pay/pay_truths.clib":        truths,
		"puzzles/lib/payee.clib":             payee,
		"puzzles/pay/pay.clsp":               pay,
		"puzzles/pay/pay_more.clsp":          other,
		"puzzles/other.clsp":                 other,
		"puzzles/a/twice.clsp":               other,
		"puzzles/b/twice.clsp":               other,
		"target/build/pay.clsp":              "not looked at",
		"puzzles/pay/unrelated_note.txt":     "",
		".hidden/pay.clsp":                   "not looked at",
		"puzzles/pay/pay_more.clsp.hex.note": "",
	})
	write(t, dir, map[string]string{
		"puzzles/other.clsp.hex":   compiled(t, other),
		"puzzles/pay/pay.clsp.hex": compiled(t, pay, filepath.Join(dir, "puzzles"), filepath.Join(dir, "puzzles/pay"), filepath.Join(dir, "puzzles/lib")),
	})
	return dir
}

func newProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, map[string]string{"crisp.toml": "[project]\n", "include/condition_codes.clib": codes})
	return root
}

func TestAdd(t *testing.T) {
	src, root := source(t), newProject(t)
	var out strings.Builder
	added, err := Add(Options{Root: root, From: src, Puzzles: []string{"pay", "other.clsp"}, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Added{}
	for _, a := range added {
		got[a.Path] = a
	}
	for path, want := range map[string]struct {
		from    string
		status  Status
		checked bool
	}{
		"puzzles/chia/pay.clsp":        {"puzzles/pay/pay.clsp", Copied, true},
		"puzzles/chia/other.clsp":      {"puzzles/other.clsp", Copied, true},
		"include/condition_codes.clib": {"puzzles/condition_codes.clib", Unchanged, false},
		"include/pay_truths.clib":      {"puzzles/pay/pay_truths.clib", Copied, false},
		"include/payee.clib":           {"puzzles/lib/payee.clib", Copied, false},
	} {
		a, ok := got[path]
		if !ok {
			t.Errorf("%s not added", path)
			continue
		}
		if a.From != want.from || a.Status != want.status || (a.Checked != "") != want.checked {
			t.Errorf("%s: got from %s, status %d, checked %q", path, a.From, a.Status, a.Checked)
		}
		if a.Source != src || a.Commit != "" {
			t.Errorf("%s: source %q, commit %q", path, a.Source, a.Commit)
		}
	}
	if len(added) != 5 {
		t.Errorf("added %d files, want 5: the include in a comment isn't one", len(added))
	}
	if b, err := os.ReadFile(filepath.Join(root, "include/pay_truths.clib")); err != nil || string(b) != truths {
		t.Errorf("include/pay_truths.clib: %q, %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, TestFile)); strings.Index(string(b), "other.clsp") > strings.Index(string(b), "pay.clsp") {
		t.Errorf("the generated tests aren't in order of path:\n%s", b)
	}
	if !strings.Contains(out.String(), "matches puzzles/pay/pay.clsp.hex") {
		t.Errorf("report:\n%s", out.String())
	}

	r, err := Read(root)
	if err != nil || len(r.Files) != 5 {
		t.Fatalf("record: %+v, %v", r, err)
	}
	puzzles, err := Puzzles(root)
	if err != nil || len(puzzles) != 2 || !puzzles[filepath.Join(root, "puzzles/chia/pay.clsp")] {
		t.Errorf("Puzzles: %v, %v", puzzles, err)
	}

	// the generated test passes, and fails if the copy drifts
	sum, err := runner.Run(runner.Options{Root: root, Out: io.Discard})
	if err != nil || sum.Passed != 2 || sum.Failed != 0 {
		t.Fatalf("generated test: %+v, %v", sum, err)
	}
	write(t, root, map[string]string{"puzzles/chia/pay.clsp": strings.Replace(pay, "PAYEE amount", "PAYEE (+ amount 1)", 1)})
	if sum, _ := runner.Run(runner.Options{Root: root, Out: io.Discard}); sum.Failed != 1 {
		t.Errorf("a drifted copy: %+v", sum)
	}
}

func TestAddAgain(t *testing.T) {
	src, root := source(t), newProject(t)
	if _, err := Add(Options{Root: root, From: src, Puzzles: []string{"pay"}}); err != nil {
		t.Fatal(err)
	}
	added, err := Add(Options{Root: root, From: src, Puzzles: []string{"pay", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range added {
		if want := a.Path == "puzzles/chia/other.clsp"; (a.Status == Copied) != want {
			t.Errorf("%s: status %d", a.Path, a.Status)
		}
	}
	if r, _ := Read(root); len(r.Files) != 5 {
		t.Errorf("record has %d files, want 5", len(r.Files))
	}
}

func TestAddUnchecked(t *testing.T) {
	src, root := source(t), newProject(t)
	added, err := Add(Options{Root: root, From: src, Puzzles: []string{"pay_more"}, Dir: "puzzles/vendor"})
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 1 || added[0].Path != "puzzles/vendor/pay_more.clsp" || added[0].Checked != "" || added[0].TreeHash == "" {
		t.Fatalf("added %+v", added)
	}
	b, _ := os.ReadFile(filepath.Join(root, TestFile))
	if !strings.Contains(string(b), "pay_more.clsp compiles as when it was added") {
		t.Errorf("test file:\n%s", b)
	}
}

// Add refuses, and changes nothing.
func TestAddRefuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, src, root string)
		puzzles []string
		want    string
	}{
		{"unknown", nil, []string{"pya"}, "no puzzle pya.clsp in the source"},
		{"suggests", nil, []string{"pa"}, "did you mean pay, pay_more?"},
		{"ambiguous", nil, []string{"twice"}, "puzzles/a/twice.clsp, puzzles/b/twice.clsp"},
		{"by path", nil, []string{"puzzles/c/twice"}, "no puzzle puzzles/c/twice.clsp"},
		{"wrong hex", func(t *testing.T, src, root string) {
			write(t, src, map[string]string{"puzzles/other.clsp.hex": compiled(t, "(mod () (q . 2))")})
		}, []string{"pay", "other"}, "puzzles/other.clsp compiles to"},
		{"differs", func(t *testing.T, src, root string) {
			write(t, root, map[string]string{"include/condition_codes.clib": "(\n  (defconstant CREATE_COIN 52)\n)\n"})
		}, []string{"pay"}, "include/condition_codes.clib is already in the project, and differs"},
		{"missing include", func(t *testing.T, src, root string) {
			os.Remove(filepath.Join(src, "puzzles/pay/pay_truths.clib"))
		}, []string{"pay"}, "puzzles/pay/pay.clsp includes pay_truths.clib, which isn't in the source"},
		{"hand-written test", func(t *testing.T, src, root string) {
			write(t, root, map[string]string{TestFile: "; mine\n"})
		}, []string{"pay"}, "crisp add didn't write it"},
		{"outside", nil, nil, "no puzzles named"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, root := source(t), newProject(t)
			if tc.setup != nil {
				tc.setup(t, src, root)
			}
			before := tree(t, root)
			_, err := Add(Options{Root: root, From: src, Puzzles: tc.puzzles})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
			if after := tree(t, root); after != before {
				t.Errorf("the project changed:\n%s\nto\n%s", before, after)
			}
		})
	}
	if _, err := Add(Options{Root: newProject(t), From: source(t), Puzzles: []string{"pay"}, Dir: "../elsewhere"}); err == nil {
		t.Error("a dir outside the project")
	}
	if _, err := Add(Options{Root: newProject(t), From: filepath.Join(t.TempDir(), "none"), Puzzles: []string{"pay"}}); err == nil {
		t.Error("a source that doesn't exist")
	}
}

// tree lists root's files and their contents.
func tree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			c, _ := os.ReadFile(p)
			b.WriteString(p + ": " + string(c) + "\n")
		}
		return err
	})
	return b.String()
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestAddFromRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	src, root := source(t), newProject(t)
	gitRun(t, src, "init", "--quiet")
	gitRun(t, src, "add", ".")
	gitRun(t, src, "commit", "--quiet", "-m", "puzzles")
	head, err := git(src, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	// a change since the commit, to an include file
	write(t, src, map[string]string{"puzzles/pay/pay_truths.clib": strings.Replace(truths, "TRUTH 1", "TRUTH 2", 1)})
	added, err := Add(Options{Root: root, From: filepath.Join(src, "puzzles"), Puzzles: []string{"pay"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range added {
		if a.Commit != head {
			t.Errorf("%s: commit %q, want %q", a.Path, a.Commit, head)
		}
		if want := a.Path == "include/pay_truths.clib"; a.Modified != want {
			t.Errorf("%s: modified %v", a.Path, a.Modified)
		}
		// From is relative to the folder given
		if strings.HasPrefix(a.From, "puzzles/") {
			t.Errorf("%s: from %s", a.Path, a.From)
		}
	}
}

func TestAddFromURL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	src, cache := source(t), t.TempDir()
	gitRun(t, src, "init", "--quiet", "--initial-branch=main")
	gitRun(t, src, "add", ".")
	gitRun(t, src, "commit", "--quiet", "-m", "one")
	first, _ := git(src, "rev-parse", "HEAD")
	gitRun(t, src, "tag", "v1")
	url := "file://" + src

	add := func(from string, puzzles ...string) []Added {
		t.Helper()
		added, err := Add(Options{Root: newProject(t), From: from, Puzzles: puzzles, Cache: cache})
		if err != nil {
			t.Fatal(err)
		}
		return added
	}
	added := add(url, "other")
	if added[0].Source != url || added[0].Commit != first || added[0].Modified {
		t.Fatalf("added %+v", added[0])
	}

	// a new commit upstream: no @commit follows it, @v1 and the first
	// commit don't
	write(t, src, map[string]string{"puzzles/new.clsp": other})
	gitRun(t, src, "add", ".")
	gitRun(t, src, "commit", "--quiet", "-m", "two")
	second, _ := git(src, "rev-parse", "HEAD")
	if a := add(url, "new"); a[0].Commit != second {
		t.Errorf("no @commit: %s, want %s", a[0].Commit, second)
	}
	for _, rev := range []string{"v1", first, first[:10]} {
		if a := add(url+"@"+rev, "other"); a[0].Commit != first {
			t.Errorf("@%s: %s, want %s", rev, a[0].Commit, first)
		}
	}
	if a := add(url+"@main", "other"); a[0].Commit != second {
		t.Errorf("@main: %s, want %s", a[0].Commit, second)
	}
	// new.clsp isn't at the first commit
	if _, err := Add(Options{Root: newProject(t), From: url + "@v1", Puzzles: []string{"new"}, Cache: cache}); err == nil || !strings.Contains(err.Error(), "no puzzle new.clsp") {
		t.Errorf("new.clsp at v1: %v", err)
	}
	if _, err := Add(Options{Root: newProject(t), From: url + "@nope", Puzzles: []string{"other"}, Cache: cache}); err == nil || !strings.Contains(err.Error(), "has no commit, tag or branch nope") {
		t.Errorf("@nope: %v", err)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 1 {
		t.Errorf("cache has %d entries, want one clone", len(entries))
	}
}

func TestSplitRev(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://github.com/Chia-Network/chia_puzzles":         {"https://github.com/Chia-Network/chia_puzzles", ""},
		"https://github.com/Chia-Network/chia_puzzles@1afa173": {"https://github.com/Chia-Network/chia_puzzles", "1afa173"},
		"https://user@host/repo":                               {"https://user@host/repo", ""},
		"git@github.com:org/repo":                              {"git@github.com:org/repo", ""},
		"git@github.com:org/repo@v1":                           {"git@github.com:org/repo", "v1"},
		"git@host:repo":                                        {"git@host:repo", ""},
	} {
		if url, rev := splitRev(in); url != want[0] || rev != want[1] {
			t.Errorf("splitRev(%q) = %q, %q", in, url, rev)
		}
	}
	if a, b := cacheName("https://github.com/a/b"), cacheName("https://github.com/a_b"); a == b || !strings.HasPrefix(a, "github.com_a_b-") {
		t.Errorf("cache names %q, %q", a, b)
	}
}
