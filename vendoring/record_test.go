package vendoring

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordInCrispToml(t *testing.T) {
	root := t.TempDir()
	mine := "# my project\n[project]\nname = \"p\"  # its name\n"
	write(t, root, map[string]string{"crisp.toml": mine})
	read := func() string {
		b, err := os.ReadFile(filepath.Join(root, "crisp.toml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	r := Record{Files: []File{
		{Path: "puzzles/chia/b.clsp", Source: "https://example.com/p", Commit: "c1", From: "b.clsp", TreeHash: "bb", Checked: "b.clsp.hex"},
		{Path: "include/x.clib", Source: "https://example.com/p", Commit: "c1", From: "lib/x.clib", Modified: true},
		{Path: "puzzles/chia/a.clsp", Source: "/src/other", From: "a.clsp", TreeHash: "aa"},
	}}
	if err := r.Write(root); err != nil {
		t.Fatal(err)
	}
	want := mine + `
# Puzzles copied in by crisp add, which rewrites this section.

[[vendor]]
source = "/src/other"
files = [
  { path = "puzzles/chia/a.clsp", from = "a.clsp", tree_hash = "aa" },
]

[[vendor]]
source = "https://example.com/p"
commit = "c1"
files = [
  { path = "include/x.clib", from = "lib/x.clib", modified = true },
  { path = "puzzles/chia/b.clsp", from = "b.clsp", tree_hash = "bb", checked = "b.clsp.hex" },
]
`
	if got := read(); got != want {
		t.Fatalf("crisp.toml:\n%s\nwant:\n%s", got, want)
	}
	back, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Files) != 3 || back.Files[0].Path != "puzzles/chia/a.clsp" || !back.Files[1].Modified || back.Files[2].Checked != "b.clsp.hex" {
		t.Errorf("read back %+v", back.Files)
	}

	// a table the user adds after the section stays, and the section is
	// rewritten where it is
	write(t, root, map[string]string{"crisp.toml": read() + "\n[later]\nkey = 1\n"})
	r.Files = r.Files[:1]
	if err := r.Write(root); err != nil {
		t.Fatal(err)
	}
	got := read()
	if !strings.HasPrefix(got, mine) || !strings.HasSuffix(got, "]\n\n[later]\nkey = 1\n") || strings.Count(got, "[[vendor]]") != 1 {
		t.Errorf("crisp.toml:\n%s", got)
	}

	// an empty record leaves no section
	if err := (Record{}).Write(root); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != mine+"\n[later]\nkey = 1\n" {
		t.Errorf("crisp.toml:\n%q", got)
	}
}
