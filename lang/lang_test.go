package lang

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// eval evaluates src as a file and formats the last value.
func eval(t *testing.T, src string) (string, error) {
	t.Helper()
	in := New()
	var out bytes.Buffer
	in.Out = &out
	v, err := in.Load("t.crisp", src)
	if err != nil {
		return "", err
	}
	return Format(v), nil
}

func TestEval(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		// atoms and their printing
		{`42`, `42`},
		{`-7`, `-7`},
		{`1_000_000`, `1000000`},
		{`1xch`, `1000000000000`},
		{`0.000001xch`, `1000000`},
		{`0xCAFE`, `0xcafe`},
		{`0xabc`, `0x0abc`},
		{`"hi"`, `"hi"`},
		{`#t`, `#t`},
		{`:raise`, `:raise`},
		{`()`, `()`},
		{`'(1 "two" 0x03 . four)`, `(1 "two" 0x03 . "four")`},
		{`'foo`, `"foo"`},
		{`'(a b)`, `(97 98)`},
		{`'[1 2]`, `(1 2)`},
		// CLVM's data: 0, "" and () are one atom; atoms compare by bytes
		{`(= 0 '())`, `#t`},
		{`(= "" ())`, `#t`},
		{`(= 1 0x01)`, `#t`},
		{`(= "a" 97)`, `#t`},
		{`(= 128 0x80)`, `#f`},
		{`(= #t 1)`, `#f`},
		{`(= '(1 (2)) (list 1 (list 2)))`, `#t`},
		// arithmetic, floored as CLVM's
		{`(+ 1 2 3)`, `6`},
		{`(+)`, `0`},
		{`(- 10 3 2)`, `5`},
		{`(- 5)`, `-5`},
		{`(* 2 1xch)`, `2000000000000`},
		{`(/ 7 2)`, `3`},
		{`(/ -7 2)`, `-4`},
		{`(/ 7 -2)`, `-4`},
		{`(/ -7 -2)`, `3`},
		{`(mod -7 2)`, `1`},
		{`(mod 7 -2)`, `-1`},
		{`(mod -7 -2)`, `-1`},
		{`(< 1 2)`, `#t`},
		{`(>= 2 2)`, `#t`},
		{`(+ 0xff 1)`, `0`},
		// atoms
		{`(concat "ab" "cd")`, `"abcd"`},
		{`(concat 0x01 "a")`, `0x0161`},
		{`(substr "hello" 1 3)`, `"el"`},
		{`(strlen 0xcafe)`, `2`},
		{`(int 0x0100)`, `256`},
		{`(hex 256)`, `0x0100`},
		{`(str "n=" 5 " " '(1 2))`, `"n=5 (1 2)"`},
		// lists
		{`(list 1 2 3)`, `(1 2 3)`},
		{`(list)`, `()`},
		{`(cons 1 2)`, `(1 . 2)`},
		{`(first '(1 2))`, `1`},
		{`(rest '(1 2))`, `(2)`},
		{`(rest '(1))`, `()`},
		{`(nil? (rest '(1)))`, `#t`},
		{`(nil? 0)`, `#t`},
		{`(pair? '(1))`, `#t`},
		{`(atom? ())`, `#t`},
		{`(length '(1 2 3))`, `3`},
		{`(nth '(a b c) 2)`, `99`},
		{`(append '(1) '() '(2 3))`, `(1 2 3)`},
		{`(reverse '(1 2 3))`, `(3 2 1)`},
		{`(map (fn (x) (* x x)) '(1 2 3))`, `(1 4 9)`},
		{`(filter (fn (x) (> x 1)) '(1 2 3))`, `(2 3)`},
		{`(reduce + 0 '(1 2 3))`, `6`},
		// quasiquote
		{"(let ((x 5)) `(1 ,x ,(+ x 1)))", `(1 5 6)`},
		{"(let ((xs '(2 3))) `(1 ,@xs 4))", `(1 2 3 4)`},
		{"`(a . ,(+ 1 1))", `(97 . 2)`},
		// forms
		{`(if (< 1 2) "yes" "no")`, `"yes"`},
		{`(when (< 1 2) 1 "yes")`, `"yes"`},
		{`(parse-number "500")`, `500`},
		{`(parse-bytes "0xcafe")`, `0xcafe`},
		{`(parse-bytes "cafe")`, `0xcafe`},
		{`(strlen (parse-bytes "0x"))`, `0`},
		{`(parse-number " -1_000 ")`, `-1000`},
		{`(parse-number "1.5xch")`, `1500000000000`},
		{`(= (parse-number "0.000000000001xch") 1)`, `#t`},
		{`(when (> 1 2) (fail "not run"))`, `()`},
		{`(cond ((> 1 2) 1) ((> 2 1) 2) (else 3))`, `2`},
		{`(cond ((> 1 2) 1) (else 3))`, `3`},
		{`(and (< 1 2) (< 2 3))`, `#t`},
		{`(and (< 2 1) (fail "not evaluated"))`, `#f`},
		{`(or (< 2 1) (< 1 2))`, `#t`},
		{`(not #f)`, `#t`},
		{`(do 1 2 3)`, `3`},
		{`(let ((a 1) (b (+ a 1))) (* a b))`, `2`},
		{`(let (((x y . rest) '(1 2 3 4))) (list x y rest))`, `(1 2 (3 4))`},
		{`((fn (a b) (- a b)) 5 3)`, `2`},
		{`((fn args args) 1 2)`, `(1 2)`},
		{`((fn (a . rest) rest) 1 2 3)`, `(2 3)`},
		{"(def (fact n) (if (= n 0) 1 (* n (fact (- n 1)))))\n(fact 20)", `2432902008176640000`},
		{"(def x 5)\n(def (add-x n) (+ n x))\n(add-x 1)", `6`},
		{`(let ((add (fn (n) (fn (m) (+ n m))))) ((add 2) 3))`, `5`},
		// list predicates and ranges
		{`(member? 2 '(1 2 3))`, `#t`},
		{`(member? '(1) '((1) (2)))`, `#t`},
		{`(member? 4 '(1 2 3))`, `#f`},
		{`(member? 1 ())`, `#f`},
		{`(any (fn (x) (> x 2)) '(1 2 3))`, `#t`},
		{`(any (fn (x) (> x 5)) '(1 2 3))`, `#f`},
		{`(any (fn (x) (fail "not called")) ())`, `#f`},
		{`(all (fn (x) (> x 0)) '(1 2 3))`, `#t`},
		{`(all (fn (x) (> x 1)) '(1 2 3))`, `#f`},
		{`(all (fn (x) (fail "not called")) ())`, `#t`},
		{`(any (fn (x) (> x 0)) '(1 (fail "not reached")))`, `#t`},
		{`(sort '(3 1 2) <)`, `(1 2 3)`},
		{`(sort '(3 1 2) >)`, `(3 2 1)`},
		{`(sort () <)`, `()`},
		{`(sort '((1 "a") (0 "b") (1 "c") (0 "d")) (fn (x y) (< (first x) (first y))))`, `((0 "b") (0 "d") (1 "a") (1 "c"))`},
		{`(>s 0x80 0x7f)`, `#t`},
		{`(> 0x80 0x7f)`, `#f`},
		{`(>s 0x0100 0xff)`, `#f`},
		{`(>s "b" "a")`, `#t`},
		{`(>s "a" "a")`, `#f`},
		{`(range 3)`, `(0 1 2)`},
		{`(range 2 5)`, `(2 3 4)`},
		{`(range 0)`, `()`},
		{`(range 5 2)`, `()`},
		// match
		{`(match '(51 0xab 100) ((51 ph amount) amount) (_ 0))`, `100`},
		{`(match '(73 100) ((51 ph amount) amount) (_ "other"))`, `"other"`},
		{`(match '(1 2 3) ((a . rest) rest))`, `(2 3)`},
		{`(match () (() "empty") (_ "not"))`, `"empty"`},
		{`(match (ok 5) ((err e) e) ((ok v) (+ v 1)))`, `6`},
		{`(match (err '(:raise 7)) ((err (:raise v)) v))`, `7`},
		{"(def CREATE_COIN 51)\n(match '(51 1 2) ((,CREATE_COIN ph amount) ph) (_ 0))", `1`},
		{"(def CREATE_COIN 51)\n(match '(52 1 2) ((,CREATE_COIN ph amount) ph) (_ 0))", `0`},
		{`(match "foo" ('foo 1) (_ 2))`, `1`},
		{`(match #t (#f 0) (#t 1))`, `1`},
		// results
		{`(ok 1)`, `(ok 1)`},
		{`(unwrap (ok 1))`, `1`},
		{`(err? (err "x"))`, `#t`},
		{`(ok? (err "x"))`, `#f`},
		{`(= (ok '(1)) (ok (list 1)))`, `#t`},
		{`(assert-err (err '(:raise 1)) (:raise _))`, `#t`},
		{`(assert-eq (+ 1 1) 2)`, `#t`},
	} {
		got, err := eval(t, tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s = %s, want %s", tc.src, got, tc.want)
		}
	}
}

func TestFaults(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`(+ 1`, `t.crisp:1:1: this list is not closed`},
		{`(+ 1]`, `t.crisp:1:5: ']' closes a list opened with '('`},
		{`"abc`, `this string is not closed`},
		{`0xzz`, `0xzz is not hex`},
		{`1.5`, `not a number`},
		{`0.0000000000001xch`, `at most 12 decimals`},
		{`#x`, `booleans are #t and #f`},
		{`(a . b c)`, `a dot must be followed by one form`},
		{`nope`, `t.crisp:1:1: nope is not defined`},
		{`(1 2)`, `1 is an atom 1, not a function`},
		{`(if 1 2 3)`, `if needs #t or #f, and 1 is 1: compare it with = or test it with nil?`},
		{`(if (nil? ()) 2)`, `if takes a condition, a then and an else`},
		{`(when (nil? ()))`, `when takes a condition and a body`},
		{`(parse-bytes "0xcaf")`, `parse-bytes: argument 1, text: "0xcaf" is not hex: write it as 0xcafe`},
		{`(parse-number "ten")`, `parse-number: argument 1, text: "ten" is not a number: write it as 500, 1_000 or 1.5xch`},
		{`(parse-number "0xcafe")`, `"0xcafe" is not a number`},
		{`(parse-number "1.0000000000001xch")`, `at most 12 decimals`},
		{`(when 1 2)`, `when needs #t or #f, and 1 is 1`},
		{`(when (< 1 2) (err 1) 2)`, `(err 1) returned (err 1), which was dropped`},
		{`(+ 1 #t)`, `t.crisp:1:1: +: argument 2, numbers: #t is a bool, not an atom`},
		{`(map first '(1))`, `first: argument 1, pair: 1 is not a pair`},
		{`(/ 1 0)`, `division by zero`},
		{`(first ())`, `() is not a pair`},
		{`(nth '(1) 1)`, `nth: argument 2, index: 1 is outside the list, of 1 item`},
		{`(nth '(1 2) 2)`, `nth: argument 2, index: 2 is outside the list, of 2 items`},
		{`(substr "a" 2)`, `substr: argument 2, start: 2 is outside the atom, of 1 byte`},
		{`(cons 1)`, `cons takes 2 arguments, not 1: (cons first rest)`},
		{`(substr "abc")`, `substr takes 2 to 3 arguments, not 1: (substr atom start [end])`},
		{`(-)`, `- takes at least 1 argument, not 0: (- number numbers...)`},
		{`((fn (a b) a) 1)`, `the arguments (1) don't fit fn's parameters (a b)`},
		{`(let (((a b) '(1))) a)`, `(1) doesn't fit (a b)`},
		{`(match 3 (1 "one"))`, `no pattern matches 3: add a _ arm`},
		{`(match '(1 1) ((a a) a))`, `a appears twice in the pattern`},
		{`(cond ((> 1 2) 1))`, `no cond clause holds`},
		{`(unwrap (err "boom"))`, `unwrap: the value is (err "boom")`},
		{`(fail "bad" 5)`, `fail: bad 5`},
		{"(def x 1)\n(def x 2)", `t.crisp:2:6: x is already defined`},
		{`(def + 1)`, `+ is already defined`},
		{`(let ((x 1)) (def y 2))`, `def belongs at the top level`},
		{`(do (err "lost") 1)`, `(err "lost") returned (err "lost"), which was dropped`},
		{"(err 1)\n2", `(err 1) returned (err 1), which was dropped`},
		{`(assert (= 1 2))`, `assertion failed: (= 1 2)`},
		{`(assert (= 1 2) "math")`, `assertion failed: (= 1 2): math`},
		{`(assert-eq (+ 1 1) 3)`, "assertion failed: (assert-eq (+ 1 1) 3)\n    actual:   2\n    expected: 3"},
		{`(assert-err (ok 1))`, "expected an (err ...), got (ok 1)"},
		{`(any (fn (x) x) '(1))`, "the function returned 1 for 1, not #t or #f"},
		{`(range 10000000)`, "10000000 is too large for a range"},
		{`(sort '(1 2) (fn (a b) 1))`, "the function returned 1 for"},
		{`(assert-err (err 1) 2)`, "the error 1 doesn't match 2"},
		{`,x`, `,x is outside a quasiquote`},
		{"(def (loop n) (loop n))\n(loop 1)", `calls are nested more than 10000 deep`},
		{`(test "a" #t)` + "\n" + `(test "a" #t)`, `there is already a test named "a"`},
	} {
		_, err := eval(t, tc.src)
		if err == nil {
			t.Errorf("%s: no error, want %q", tc.src, tc.want)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q, want %q", tc.src, err, tc.want)
		}
	}
}

func TestTests(t *testing.T) {
	in := New()
	var out bytes.Buffer
	in.Out = &out
	_, err := in.Load("t.crisp", `
(def (double n) (* 2 n))
(test "doubles" (assert-eq (double 2) 4))
(test "false fails" (= 1 2))
(test "errors fail" (err :nope))
(test "prints" (print "value:" (double 3) "text") #t)
(test "faults fail" (assert-eq (double 2) 5))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"", "t.crisp:4:1: the test returned #f", "t.crisp:5:1: the test returned (err :nope)", "", "assertion failed"}
	if len(in.Tests) != len(want) {
		t.Fatalf("%d tests, want %d", len(in.Tests), len(want))
	}
	for i, tc := range in.Tests {
		_, err := in.RunTest(tc)
		switch {
		case want[i] == "" && err != nil:
			t.Errorf("%s: %v", tc.Name, err)
		case want[i] != "" && (err == nil || !strings.Contains(err.Error(), want[i])):
			t.Errorf("%s: error %v, want %q", tc.Name, err, want[i])
		}
	}
	if out.String() != "value: 6 text\n" {
		t.Errorf("printed %q", out.String())
	}
}

func TestRead(t *testing.T) {
	forms, err := Read("f", "; a comment\n(def (f x)\n  (+ x 1)) ; trailing\n'x")
	if err != nil {
		t.Fatal(err)
	}
	if len(forms) != 2 {
		t.Fatalf("%d forms", len(forms))
	}
	if forms[0].Pos != (Pos{"f", 2, 1}) || forms[0].Src != "(def (f x)\n  (+ x 1))" {
		t.Errorf("first form at %v: %q", forms[0].Pos, forms[0].Src)
	}
	body := forms[0].Items[2]
	if body.Pos != (Pos{"f", 3, 3}) {
		t.Errorf("body at %v", body.Pos)
	}
	if forms[1].Head() != "quote" || forms[1].Src != "'x" {
		t.Errorf("quote read as %q %q", forms[1].Head(), forms[1].Src)
	}
}

func TestUse(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		// two files use one helper file, which loads once
		"test/helpers/math.crisp": "(def (double n) (* 2 n))",
		"test/helpers/a.crisp":    `(use "test/helpers/math.crisp") (def (quad n) (double (double n)))`,
		"test/helpers/b.crisp":    `(use "test/helpers/./math.crisp") (def eight (double 4))`,
		"cycle/a.crisp":           `(use "cycle/b.crisp")`,
		"cycle/b.crisp":           `(use "cycle/a.crisp")`,
		"tests.crisp":             `(def x 1) (test "used" #t)`,
		"broken.crisp":            "(def y 1)\n(def z (+ y unbound))",
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	load := func(src string) (*Interp, error) {
		in := New()
		in.Dir = dir
		_, err := in.Load("test/main.crisp", src)
		return in, err
	}

	in, err := load(`(use "test/helpers/a.crisp") (use "test/helpers/b.crisp") (test "t" (assert-eq (quad eight) 32))`)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Tests) != 1 {
		t.Fatalf("%d tests", len(in.Tests))
	}
	if _, err := in.RunTest(in.Tests[0]); err != nil {
		t.Error(err)
	}

	for _, c := range []struct{ src, want string }{
		{`(use "cycle/a.crisp")`, `cycle/b.crisp:1:1: use cycle: test/main.crisp -> cycle/a.crisp -> cycle/b.crisp -> cycle/a.crisp`},
		{`(use "test/main.crisp")`, `test/main.crisp:1:1: use cycle: test/main.crisp -> test/main.crisp`},
		{`(use "tests.crisp")`, `tests.crisp:1:11: test/main.crisp uses tests.crisp, so it can't hold tests`},
		{`(use "missing.crisp")`, `test/main.crisp:1:6: there is no file missing.crisp in the project`},
		{`(use "broken.crisp")`, `broken.crisp:2:13: unbound is not defined`},
		{`(use "test/helpers/math.crisp") (def (double x) x)`, `test/main.crisp:1:38: double is already defined`},
		{`(use test/helpers/math.crisp)`, `use takes the path of a file, from the project root`},
		{`(use "a" "b")`, `use takes the path of a file, from the project root`},
		{`(use 42)`, `use takes the path of a file as a string`},
		{`(test "t" (use "test/helpers/math.crisp"))`, ""},
	} {
		in, err := load(c.src)
		if c.want == "" {
			// use inside a test is a fault when the test runs
			if err == nil {
				_, err = in.RunTest(in.Tests[0])
			}
			c.want = "use belongs at the top level of a file"
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", c.src, err, c.want)
		}
	}
}

// TestSignatures checks how a builtin's signature gives its number of
// arguments.
func TestSignatures(t *testing.T) {
	nop := func(*Interp, []Value) (Value, error) { return Nil, nil }
	for _, tc := range []struct {
		sig      string
		min, max int
	}{
		{"f", 0, 0},
		{"f a b", 2, 2},
		{"f a [b]", 1, 2},
		{"f a [b c]", 1, 3},
		{"f [a] b", 1, 2},
		{"f xs...", 0, -1},
		{"f a xs...", 1, -1},
		{"f a [xs...]", 1, -1},
	} {
		in := New()
		in.Builtin(tc.sig, nop)
		v, _ := in.Load("t.crisp", "f")
		f := v.(*Func)
		if f.Min != tc.min || f.Max != tc.max || f.Signature() != "("+tc.sig+")" {
			t.Errorf("%s: %d to %d, %s; want %d to %d", tc.sig, f.Min, f.Max, f.Signature(), tc.min, tc.max)
		}
	}
	f := &Func{Name: "f", Args: []string{"a", "[b]", "xs..."}}
	if got := []string{f.ArgName(0), f.ArgName(1), f.ArgName(5)}; strings.Join(got, ",") != "a,b,xs" {
		t.Errorf("names %v", got)
	}
}
