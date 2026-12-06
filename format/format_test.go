package format

import (
	"strings"
	"testing"
)

func TestSource(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a body form's body is indented 2", `
(test "t"
(assert-eq 1
1))`, `(test "t"
  (assert-eq 1
             1))
`},
		{"its arguments before the body 4, the body 2", `
(let
((a 1)
(b 2))
(+ a b))`, `(let
    ((a 1)
     (b 2))
  (+ a b))
`},
		{"test-property's :runs n comes before its bindings", `
(test-property "p" :runs 20
((x (gen/int 0 9)))
(= x x))`, `(test-property "p" :runs 20
    ((x (gen/int 0 9)))
  (= x x))
`},
		{"when's body is indented 2", `
(when (sim? chain)
(sim/mint chain ph 1))`, `(when (sim? chain)
  (sim/mint chain ph 1))
`},
		{"a call with no argument on its line indents 2", `
(list
1
2)`, `(list
  1
  2)
`},
		{"a closing paren on its own line lines up with its (", `
(def x
  (list 1
    2
        )
)`, `(def x
  (list 1
        2
  )
)
`},
		{"cond's else is a clause, not a call", `
(cond ((nil? x)
1)
(else
2))`, `(cond ((nil? x)
       1)
      (else
       2))
`},
		{"quoted lists line up as data", "(def c\n`((,A 1)\n(,B 2)))", "(def c\n  `((,A 1)\n    (,B 2)))\n"},
		{"strings and comments hold no parens", `
(def s "(((" ; (((
1)`, `(def s "(((" ; (((
  1)
`},
		{"a string's later lines stay as written", "(def s \"one\n   two (\"\n1)", "(def s \"one\n   two (\"\n  1)\n"},
		{"trailing spaces and extra blank lines go", "(def a 1)   \n\n\n\n(def b 2)\n\n", "(def a 1)\n\n(def b 2)\n"},
		{"names may hold multibyte runes", "(def é→ (list 1\n2))", "(def é→ (list 1\n              2))\n"},
	}
	for _, c := range cases {
		got, err := Source(strings.TrimPrefix(c.in, "\n"))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", c.name, got, c.want)
		}
		// formatting is idempotent
		if again, _ := Source(got); again != got {
			t.Errorf("%s: formatting twice gives:\n%s", c.name, again)
		}
	}
}

func TestSourceErrors(t *testing.T) {
	for in, want := range map[string]string{
		"(def a 1))":    "line 1: a ) with no (",
		"(def a\n(list": "line 2: a ( that isn't closed",
		`(def s "x)`:    "a string isn't closed",
	} {
		if _, err := Source(in); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", in, err, want)
		}
	}
}
