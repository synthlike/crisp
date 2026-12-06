package mutate

import (
	"os"
	"path/filepath"

	"github.com/synthlike/crisp/lang"
)

// deps are the puzzles a test file compiles: those its compile-file
// calls name, its own and those of the files it uses, by their path in
// the project. any is set if one names a puzzle that isn't written out,
// as (compile-file (str dir name)) does: the file may compile any of
// them.
type deps struct {
	puzzles map[string]bool
	any     bool
}

// compiles reports whether the test file may compile puzzle.
func (d deps) compiles(puzzle string) bool {
	return d.any || d.puzzles[filepath.ToSlash(filepath.Clean(puzzle))]
}

// findDeps reads the test file at path, in the project at root, and the
// files it uses.
func findDeps(root, path string) deps {
	d := deps{puzzles: map[string]bool{}}
	seen := map[string]bool{}
	var read func(path string)
	read = func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		src, err := os.ReadFile(path)
		if err != nil {
			d.any = true
			return
		}
		forms, err := lang.Read(path, string(src))
		if err != nil {
			d.any = true
			return
		}
		var walk func(n *lang.Node)
		walk = func(n *lang.Node) {
			if n == nil {
				return
			}
			switch h := n.Head(); h {
			case "compile-file", "use":
				name, ok := literal(n)
				switch {
				case !ok && h == "compile-file":
					d.any = true
				case !ok:
					d.any = true // a use this can't follow
				case h == "compile-file":
					d.puzzles[filepath.ToSlash(filepath.Clean(name))] = true
				default:
					read(filepath.Join(root, filepath.FromSlash(name)))
				}
			}
			for _, k := range n.Items {
				walk(k)
			}
			walk(n.Tail)
		}
		for _, f := range forms {
			walk(f)
		}
	}
	read(path)
	return d
}

// literal is the string a call (f "text") gives its one argument.
func literal(n *lang.Node) (string, bool) {
	if len(n.Items) != 2 || n.Items[1].Kind != lang.NodeLiteral {
		return "", false
	}
	a, ok := n.Items[1].Lit.(lang.Atom)
	if !ok || a.Hint != lang.HintString {
		return "", false
	}
	return string(a.Bytes), true
}
