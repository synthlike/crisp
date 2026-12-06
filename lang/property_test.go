package lang

import (
	"bytes"
	"errors"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"
)

// property loads src, which declares one property test, and runs it.
func property(t *testing.T, src string, seed uint64) (PropertyStats, error, string) {
	t.Helper()
	in := New()
	var out bytes.Buffer
	in.Out = &out
	if _, err := in.Load("p.crisp", src); err != nil {
		t.Fatal(err)
	}
	if len(in.Tests) != 1 || !in.Tests[0].Property() {
		t.Fatalf("tests %+v", in.Tests)
	}
	stats, err := in.RunProperty(in.Tests[0], seed, 100)
	return stats, err, out.String()
}

func TestPropertyShrinks(t *testing.T) {
	for _, tc := range []struct{ src, inputs string }{
		// to the boundary
		{`(test-property "small" ((x (gen/int 0 1_000_000))) (< x 1000))`, "x = 1000"},
		{`(test-property "negative" ((x (gen/int -1_000_000 -1))) (> x -10))`, "x = -10"},
		// halving alone goes from 3 to 0 and 2: odd values need 1 tried
		{`(test-property "even" ((x (gen/int 0 1_000_000))) (= (mod x 2) 0))`, "x = 1"},
		{`(test-property "even" ((x (gen/int -1_000_000 0))) (= (mod x 2) 0))`, "x = -1"},
		{`(test-property "three" ((x (gen/int 0 1_000_000))) (not (= (mod x 3) 2)))`, "x = 2"},
		// a range away from 0 shrinks toward its end nearer 0
		{`(test-property "above" ((x (gen/int 500 1000))) (> x 700))`, "x = 500"},
		// lists lose items, then their items shrink
		{`(test-property "short" ((xs (gen/list (gen/int -9 9)))) (< (length xs) 3))`, "xs = (0 0 0)"},
		{`(test-property "min" ((xs (gen/list (gen/int 0 9) 2 5))) (= (length xs) 7))`, "xs = (0 0)"},
		// bytes shrink to the fewest zero bytes, keeping what fails
		{`(test-property "empty" ((b (gen/bytes 0 8))) (= (strlen b) 0))`, "b = 0x00"},
		{`(test-property "32" ((b (gen/bytes 32))) (= b 1))`, "b = 0x" + strings.Repeat("00", 32)},
		// one-of shrinks toward its first option
		{`(test-property "one" ((v (gen/one-of 1 2 3))) (= v 9))`, "v = 1"},
		{`(test-property "inner" ((v (gen/one-of "a" (gen/int 10 20)))) (not (= v 15)))`, "v = 15"},
		// map shrinks as what it maps does, and patterns bind
		{`(test-property "map" ((x (gen/map (fn (n) (* n 2)) (gen/int 0 100)))) (< x 50))`, "x = 50"},
		{`(test-property "pattern" (((a b) (gen/list (gen/int 0 9) 2 2))) (< a 5))`, "(a b) = (5 0)"},
	} {
		_, err, _ := property(t, tc.src, 1)
		var pe *PropertyError
		if !errors.As(err, &pe) {
			t.Errorf("%s: error %v", tc.src, err)
			continue
		}
		if got := strings.Join(pe.Inputs, ", "); got != tc.inputs {
			t.Errorf("%s: shrank to %s, want %s", tc.src, got, tc.inputs)
		}
	}
}

func TestPropertyPasses(t *testing.T) {
	stats, err, out := property(t, `(test-property "commutes" ((a (gen/int -1xch 1xch)) (b (gen/int -1xch 1xch)))
  (print a)
  (assert-eq (+ a b) (+ b a)))`, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.Costs) != 100 {
		t.Errorf("%d runs", len(stats.Costs))
	}
	if out != "" {
		t.Errorf("a passing property printed %q", out)
	}
}

func TestPropertyFailure(t *testing.T) {
	src := `(test-property "small" ((x (gen/int 0 1_000_000)))
  (print "x is" x)
  (assert (< x 1000)))`
	_, err, out := property(t, src, 3)
	want := "falsified after 1 run, shrunk in "
	if err == nil || !strings.HasPrefix(err.Error(), want) ||
		!strings.Contains(err.Error(), ":\n    x = 1000\np.crisp:3:3: assertion failed: (< x 1000)") {
		t.Fatalf("error %q", err)
	}
	// only the shrunk case prints
	if out != "x is 1000\n" {
		t.Errorf("printed %q", out)
	}
	// the same seed draws the same values
	_, again, _ := property(t, src, 3)
	if again.Error() != err.Error() {
		t.Errorf("seed 3 gave %q, then %q", err, again)
	}
}

func TestPropertyErrors(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`(test-property "p" ((x 5)) #t)`, "5 is an atom, not a generator"},
		{`(test-property "p" ((x (gen/int 3 1))) #t)`, "lo 3 is more than hi 1"},
		{`(test-property "p" (((a b) (gen/int 0 9))) #t)`, "doesn't fit (a b)"},
	} {
		_, err, _ := property(t, tc.src, 1)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", tc.src, err, tc.want)
		}
	}
	for _, tc := range []struct{ src, want string }{
		{`(test-property "p" #t)`, "needs a name, bindings and a body"},
		{`(test-property "p" () #t)`, "needs a name, bindings and a body"},
		{`(test-property "p" ((x)) #t)`, "binding is (pattern generator)"},
		{`(do (test-property "p" ((x (gen/int 0 1))) #t))`, "belongs at the top level"},
		{`(test "p" #t) (test-property "p" ((x (gen/int 0 1))) #t)`, "already a test named"},
	} {
		_, err := New().Load("p.crisp", tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", tc.src, err, tc.want)
		}
	}
	in := New()
	in.Load("p.crisp", `(test-property "p" ((x (gen/int 0 1))) #t)`)
	if _, err := in.RunTest(in.Tests[0]); err == nil || !strings.Contains(err.Error(), "run it with RunProperty") {
		t.Errorf("RunTest of a property: %v", err)
	}
}

func TestIntGenEdges(t *testing.T) {
	g := IntGen(big.NewInt(-5), big.NewInt(5))
	r := rand.New(rand.NewPCG(1, 2))
	seen := map[int64]bool{}
	for range 1000 {
		n := g.Draw(r).(*big.Int)
		if n.Cmp(big.NewInt(-5)) < 0 || n.Cmp(big.NewInt(5)) > 0 {
			t.Fatalf("drew %s, out of range", n)
		}
		seen[n.Int64()] = true
	}
	if len(seen) != 11 {
		t.Errorf("drew %d of the 11 values", len(seen))
	}
	// in a wide range, 0's neighbours come up often: off-by-one guards
	// such as (> fee -1) are wrong exactly there
	wide := IntGen(big.NewInt(-1_000_000), big.NewInt(1_000_000_000))
	counts := map[int64]int{}
	for range 1000 {
		counts[wide.Draw(r).(*big.Int).Int64()]++
	}
	for _, n := range []int64{-1_000_000, -999_999, -1, 0, 1, 999_999_999, 1_000_000_000} {
		if counts[n] < 10 {
			t.Errorf("drew %d %d times in 1000", n, counts[n])
		}
	}
	// a range wider than 64 bits
	huge := IntGen(big.NewInt(0), new(big.Int).Lsh(big.NewInt(1), 200))
	for range 100 {
		if n := huge.Draw(r).(*big.Int); n.Sign() < 0 || n.BitLen() > 201 {
			t.Fatalf("drew %s", n)
		}
	}
}

func TestPropertyRuns(t *testing.T) {
	in := New()
	if _, err := in.Load("p.crisp", `(test-property "p" :runs 7 ((x (gen/int 0 9))) (print x) #t)`); err != nil {
		t.Fatal(err)
	}
	if tc := in.Tests[0]; tc.Runs != 7 || len(tc.Bindings) != 1 || len(tc.Body) != 2 {
		t.Errorf("test %+v", tc)
	}
	for _, src := range []string{
		`(test-property "p" :runs 0 ((x (gen/int 0 9))) #t)`,
		`(test-property "p" :runs "x" ((x (gen/int 0 9))) #t)`,
		`(test-property "p" :seed 3 ((x (gen/int 0 9))) #t)`,
		`(test-property "p" :runs 3)`,
	} {
		if _, err := New().Load("p.crisp", src); err == nil {
			t.Errorf("%s: no error", src)
		}
	}
}

func TestCostForms(t *testing.T) {
	in := New()
	in.Builtin("spend n", func(in *Interp, args []Value) (Value, error) {
		n, _ := IntArg(args, 0)
		in.AddCost(n.Uint64())
		return args[0], nil
	})
	v, err := in.Load("c.crisp", `(spend 5) (list (cost-of (spend 7)) (measure "part" (spend 11)) (measure "none" 3))`)
	if err != nil {
		t.Fatal(err)
	}
	if got := Format(v); got != "((7 7) 11 3)" {
		t.Errorf("got %s", got)
	}
	if in.Cost != 23 || len(in.Measures) != 2 || in.Measures[0] != (Measure{"part", 11}) || in.Measures[1] != (Measure{"none", 0}) {
		t.Errorf("cost %d, measures %+v", in.Cost, in.Measures)
	}
	for _, tc := range []struct{ src, want string }{
		{`(measure "part" 1)`, `measure "part" again`},
		{`(measure part 1)`, "takes a label and an expression"},
		{`(measure "a::b" 1)`, "can't hold ::"},
		{`(cost-of)`, "takes one expression"},
	} {
		if _, err := in.Load("c.crisp", tc.src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.src, err, tc.want)
		}
	}
}
