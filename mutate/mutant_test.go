package mutate

import (
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	src := `; a puzzle (with parens in a comment)
(mod (A x)
  (include condition_codes.clib)
  (defconstant FEE 10)
  (defconstant NAME "fee (in mojos)")
  (defun pay (x amount) ; x is a parameter here, not a raise
    (list CREATE_COIN x amount))
  (if (> A FEE)
      (list (pay x (- A FEE)) (list REMARK "ok") (q . (x)))
      (x "too small")
  )
  (assert (not (logand A 1)) (> A 2) A)
)
`
	ms, err := Generate("puzzles/p.clsp", src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.String())
		if m.Source != src[:strings.Index(src, m.Original)]+m.Replacement+src[strings.Index(src, m.Original)+len(m.Original):] {
			t.Errorf("%s: the source isn't the original with one replacement", m)
		}
	}
	want := []string{
		"puzzles/p.clsp:4:20  constant  10 → 11",
		"puzzles/p.clsp:7:5  condition  (list CREATE_COIN x amount) → (list 1)",
		`puzzles/p.clsp:8:3  branch  (if (> A FEE) (list (pay x (- A FEE)) (list REMARK "ok") (q… → (if (> A FEE) (x "too small") (list (pay x (- A FEE)) (list…`,
		"puzzles/p.clsp:8:7  guard  (> A FEE) → 1",
		"puzzles/p.clsp:8:7  boundary  (> A FEE) → (> (+ A 1) FEE)",
		"puzzles/p.clsp:9:20  arithmetic  (- A FEE) → (+ A FEE)",
		`puzzles/p.clsp:10:7  raise  (x "too small") → ()`,
		"puzzles/p.clsp:12:11  guard  (not (logand A 1)) → 1",
		"puzzles/p.clsp:12:30  guard  (> A 2) → 1",
		"puzzles/p.clsp:12:30  boundary  (> A 2) → (> (+ A 1) 2)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("mutants:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenerateSkips(t *testing.T) {
	src := `(mod (A)
  (if (> A 0) A (x)) ; mutate: skip
  (if (> A 1) A (x)) ; mutate: skip boundary
  (if (> A 2) A (x)) ; mutate: skip raise, guard
  (if (> A 3) (> A 4) (x)) ; mutate: skip boundary (> A 3)
)`
	ms, err := Generate("p.clsp", src)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, m := range ms {
		if !m.Skipped {
			kept = append(kept, m.String())
		}
	}
	want := []string{
		"p.clsp:3:3  branch  (if (> A 1) A (x)) → (if (> A 1) (x) A)",
		"p.clsp:3:7  guard  (> A 1) → 1",
		"p.clsp:3:17  raise  (x) → ()",
		"p.clsp:4:3  branch  (if (> A 2) A (x)) → (if (> A 2) (x) A)",
		"p.clsp:4:7  boundary  (> A 2) → (> (+ A 1) 2)",
		// only (> A 3)'s boundary mutant is skipped, not (> A 4)'s
		"p.clsp:5:3  branch  (if (> A 3) (> A 4) (x)) → (if (> A 3) (x) (> A 4))",
		"p.clsp:5:7  guard  (> A 3) → 1",
		"p.clsp:5:15  guard  (> A 4) → 1",
		"p.clsp:5:15  boundary  (> A 4) → (> (+ A 1) 4)",
		"p.clsp:5:23  raise  (x) → ()",
	}
	if strings.Join(kept, "\n") != strings.Join(want, "\n") {
		t.Errorf("kept:\n%s\nwant:\n%s", strings.Join(kept, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenerateKinds(t *testing.T) {
	src := `(mod (A L)
  (defun-inline even (n) (- n (logand n 1)))
  (defun sum (a b) (+ a b))
  (c (even A) (c (sum A 1) L))
  (if (= A 1) L L)
)`
	ms, err := Generate("p.clsp", src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.String())
	}
	want := []string{
		"p.clsp:2:26  arithmetic  (- n (logand n 1)) → (+ n (logand n 1))",
		"p.clsp:3:20  arithmetic  (+ a b) → (- a b)",
		// a function of one parameter does nothing; sum has two
		"p.clsp:4:3  drop  (c (even A) (c (sum A 1) L)) → (c (sum A 1) L)",
		"p.clsp:4:6  call  (even A) → A",
		"p.clsp:4:15  drop  (c (sum A 1) L) → L",
		// branches that are the same text aren't swapped
		"p.clsp:5:7  guard  (= A 1) → 1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("mutants:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenerateErrors(t *testing.T) {
	for _, src := range []string{"(mod (A) (+ A 1)", "(mod (A) A))", `(mod (A) "open)`} {
		if _, err := Generate("p.clsp", src); err == nil || !strings.HasPrefix(err.Error(), "p.clsp: ") {
			t.Errorf("%s: error %v", src, err)
		}
	}
}
