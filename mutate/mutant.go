// Package mutate tests the tests: it makes small changes to a project's
// puzzles, mutants, runs the tests against each, and reports the mutants
// no test fails, as crisp mutate does.
//
// Mutants are edits to the Chialisp source, so a report points at a line
// of a puzzle:
//
//   - condition: a condition (list OP ...) becomes (list 1), a REMARK;
//   - guard: a comparison (> a b), (>s a b) or (= a b) becomes 1, true,
//     as does any other check of an assert;
//   - boundary: (> a b) becomes (> (+ a 1) b), which is a >= b;
//   - arithmetic: (+ a b) becomes (- a b), and (- a b) becomes (+ a b);
//   - raise: (x ...) becomes (), so what was refused passes;
//   - constant: (defconstant NAME n) has n+1.
//
// A comment "; mutate: skip" on a line skips the mutants that start on
// it, and "; mutate: skip boundary guard" only those kinds: for
// equivalent mutants, which behave as the puzzle does, so no test can
// catch them.
package mutate

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/synthlike/crisp/lib"
)

// Mutant is one change to a puzzle.
type Mutant struct {
	// File is the puzzle's path in the project, as tests compile it.
	File string
	// Line and Col are where the change is, from 1.
	Line, Col int
	// Op names the kind of change: condition, guard, boundary,
	// arithmetic, raise or constant.
	Op string
	// Original is the source text the change replaces, and Replacement
	// what replaces it.
	Original, Replacement string
	// Source is the whole mutated file.
	Source string
	// Skipped is whether a "; mutate: skip" comment skips it.
	Skipped bool
}

// String is the mutant as a report shows it.
func (m Mutant) String() string {
	return fmt.Sprintf("%s:%d:%d  %s  %s → %s", m.File, m.Line, m.Col, m.Op, snippet(m.Original), snippet(m.Replacement))
}

// snippet is source text on one line, shortened.
func snippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "( ", "(")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:59]) + "…"
	}
	return s
}

// node is a form of Chialisp source: an atom, or a list of forms.
type node struct {
	start, end int // byte offsets of the form in the source
	list       bool
	text       string // an atom's text
	kids       []*node
}

// head is a list's first atom, or "".
func (n *node) head() string {
	if n.list && len(n.kids) > 0 && !n.kids[0].list {
		return n.kids[0].text
	}
	return ""
}

// parse reads the forms of Chialisp source, skipping comments.
func parse(src string) ([]*node, error) {
	var stack [][]*node
	var starts []int
	var top []*node
	add := func(n *node) {
		if len(stack) == 0 {
			top = append(top, n)
		} else {
			stack[len(stack)-1] = append(stack[len(stack)-1], n)
		}
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == ';':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '(':
			stack = append(stack, nil)
			starts = append(starts, i)
			i++
		case c == ')':
			if len(stack) == 0 {
				return nil, fmt.Errorf("unexpected ) at offset %d", i)
			}
			kids := stack[len(stack)-1]
			start := starts[len(starts)-1]
			stack, starts = stack[:len(stack)-1], starts[:len(starts)-1]
			i++
			add(&node{start: start, end: i, list: true, kids: kids})
		case c == '"' || c == '\'':
			start := i
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			if i >= len(src) {
				return nil, fmt.Errorf("a string at offset %d is not closed", start)
			}
			i++
			add(&node{start: start, end: i, text: src[start:i]})
		default:
			start := i
			for i < len(src) && !strings.ContainsRune(" \t\n\r();\"'", rune(src[i])) {
				i++
			}
			add(&node{start: start, end: i, text: src[start:i]})
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("a list at offset %d is not closed", starts[len(starts)-1])
	}
	return top, nil
}

// conditionNames are the condition opcodes a mutant can drop.
var conditionNames = func() map[string]bool {
	m := map[string]bool{}
	for name := range lib.Opcodes() {
		if name != "REMARK" {
			m[name] = true
		}
	}
	return m
}()

// paramsAt says which item of a form with this head is a parameter list,
// which mutants leave alone.
var paramsAt = map[string]int{"mod": 1, "defun": 2, "defun-inline": 2, "defmacro": 2, "lambda": 1}

var skipComment = regexp.MustCompile(`;+\s*mutate:\s*skip\b([a-z ,]*)`)

// skips finds the "; mutate: skip" comments of source: by line, the
// kinds of mutant each skips, or nil for all.
func skips(src string) map[int][]string {
	m := map[int][]string{}
	for i, line := range strings.Split(src, "\n") {
		if sm := skipComment.FindStringSubmatch(line); sm != nil {
			m[i+1] = strings.FieldsFunc(sm[1], func(r rune) bool { return r == ' ' || r == ',' })
		}
	}
	return m
}

// Generate makes the mutants of a puzzle's source, in source order,
// marking those a comment skips.
func Generate(file, src string) ([]Mutant, error) {
	forms, err := parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	skipped := skips(src)
	var ms []Mutant
	add := func(n *node, op, replacement string) {
		line, col := 1, 1
		for _, c := range src[:n.start] {
			if c == '\n' {
				line, col = line+1, 1
			} else {
				col++
			}
		}
		ops, skip := skipped[line]
		if skip && len(ops) > 0 {
			skip = false
			for _, o := range ops {
				skip = skip || o == op
			}
		}
		ms = append(ms, Mutant{
			File: file, Line: line, Col: col, Op: op,
			Original: src[n.start:n.end], Replacement: replacement,
			Source:  src[:n.start] + replacement + src[n.end:],
			Skipped: skip,
		})
	}
	text := func(n *node) string { return src[n.start:n.end] }
	var walk func(n *node)
	walk = func(n *node) {
		if !n.list {
			return
		}
		h := n.head()
		switch h {
		case "q", "quote", "include":
			return // data, not code
		case "list":
			if len(n.kids) >= 2 && !n.kids[1].list && conditionNames[n.kids[1].text] {
				add(n, "condition", "(list 1)")
			}
		case ">", ">s", "=":
			if len(n.kids) == 3 {
				add(n, "guard", "1")
				if h != "=" {
					add(n, "boundary", fmt.Sprintf("(%s (+ %s 1) %s)", h, text(n.kids[1]), text(n.kids[2])))
				}
			}
		case "assert":
			// every check but the last item, the value; comparisons
			// are mutated as such below
			for _, k := range n.kids[1:max(len(n.kids)-1, 1)] {
				if h := k.head(); h != ">" && h != ">s" && h != "=" {
					add(k, "guard", "1")
				}
			}
		case "+", "-":
			if len(n.kids) == 3 {
				other := map[string]string{"+": "-", "-": "+"}[h]
				add(n, "arithmetic", fmt.Sprintf("(%s %s %s)", other, text(n.kids[1]), text(n.kids[2])))
			}
		case "x":
			add(n, "raise", "()")
		case "defconstant":
			if len(n.kids) == 3 && !n.kids[2].list {
				if v, ok := new(big.Int).SetString(n.kids[2].text, 10); ok {
					add(n.kids[2], "constant", v.Add(v, big.NewInt(1)).String())
				}
			}
		}
		skip, hasParams := paramsAt[h]
		for i, k := range n.kids {
			if hasParams && i == skip {
				continue
			}
			walk(k)
		}
	}
	for _, f := range forms {
		walk(f)
	}
	return ms, nil
}
