package lang

import (
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
)

// Binding is one of a property test's bindings: a pattern, as let takes,
// and the expression of the generator that draws its values.
type Binding struct {
	Pattern, Gen *Node
}

// MaxShrinks is how many simpler cases a failing property test tries,
// at most, while it shrinks.
const MaxShrinks = 500

// PropertyStats is what a passing property test ran: the cost of each
// run.
type PropertyStats struct {
	Costs []uint64
}

// PropertyError is a property test's failure: after how many runs, how
// far it shrank, the inputs it shrank to and how the test failed with
// them.
type PropertyError struct {
	Runs, Shrinks int
	// Inputs are the bindings that fail, as "pattern = value".
	Inputs []string
	Err    error
}

func (e *PropertyError) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "falsified after %d %s, shrunk in %d %s:\n", e.Runs, plural(e.Runs, "run", "runs"),
		e.Shrinks, plural(e.Shrinks, "step", "steps"))
	for _, in := range e.Inputs {
		sb.WriteString("    " + in + "\n")
	}
	sb.WriteString(e.Err.Error())
	return sb.String()
}

func (e *PropertyError) Unwrap() error { return e.Err }

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (in *Interp) declareProperty(f *Node) error {
	items := f.Items
	runs := 0
	// (test-property "name" :runs n (bindings...) body...)
	if len(items) > 2 && items[2].Kind == NodeLiteral {
		if k, ok := items[2].Lit.(Keyword); ok {
			if k != "runs" {
				return in.errorf(items[2].Pos, "a property test takes one option, :runs n, not :%s", k)
			}
			var n Atom
			if len(items) > 3 && items[3].Kind == NodeLiteral {
				n, ok = items[3].Lit.(Atom)
			}
			if !ok || n.Hint == HintString || n.Number().Sign() <= 0 || !n.Number().IsInt64() {
				return in.errorf(items[2].Pos, ":runs takes a number of runs, more than 0")
			}
			runs = int(n.Number().Int64())
			items = append([]*Node{items[0], items[1]}, items[4:]...)
		}
	}
	if len(items) < 4 || items[2].Kind != NodeList || items[2].Tail != nil || len(items[2].Items) == 0 {
		return in.errorf(f.Pos, `a property test needs a name, bindings and a body: (test-property "name" [:runs n] ((pattern generator) ...) body...)`)
	}
	var binds []Binding
	for _, b := range items[2].Items {
		if b.Kind != NodeList || len(b.Items) != 2 || b.Tail != nil {
			return in.errorf(b.Pos, "a property test's binding is (pattern generator)")
		}
		binds = append(binds, Binding{Pattern: b.Items[0], Gen: b.Items[1]})
	}
	short := &Node{Kind: f.Kind, Pos: f.Pos, Src: f.Src, Items: append([]*Node{items[0], items[1]}, items[3:]...)}
	if err := in.declareTest(short); err != nil {
		return err
	}
	t := in.Tests[len(in.Tests)-1]
	t.Bindings, t.Runs = binds, runs
	return nil
}

// RunProperty runs a property test runs times, with values its
// generators draw from seed. On a failure it shrinks the inputs to the
// simplest it finds that still fail, runs the test once more with them,
// so that what it prints goes to Out, and returns a *PropertyError.
// Otherwise what the test prints is discarded.
func (in *Interp) RunProperty(t *Test, seed uint64, runs int) (PropertyStats, error) {
	gens := make([]*Gen, len(t.Bindings))
	for i, b := range t.Bindings {
		v, err := in.eval(b.Gen, in.Globals)
		if err != nil {
			return PropertyStats{}, err
		}
		g, ok := v.(*Gen)
		if !ok {
			return PropertyStats{}, in.errorf(b.Gen.Pos, "%s is %s %s, not a generator", b.Gen.Src, article(TypeName(v)), TypeName(v))
		}
		gens[i] = g
	}
	out := in.Out
	in.Out = io.Discard
	defer func() { in.Out = out }()

	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	var stats PropertyStats
	for run := 1; run <= runs; run++ {
		raws := make([]any, len(gens))
		for i, g := range gens {
			raws[i] = g.Draw(r)
		}
		in.Cost, in.Measures = 0, nil
		if err := in.runCase(t, gens, raws); err != nil {
			raws, shrinks, err := in.shrink(t, gens, raws, err)
			in.Out = out
			in.Cost, in.Measures = 0, nil
			if again := in.runCase(t, gens, raws); again != nil {
				err = again
			}
			return stats, &PropertyError{Runs: run, Shrinks: shrinks, Inputs: in.inputs(t, gens, raws), Err: err}
		}
		stats.Costs = append(stats.Costs, in.Cost)
	}
	return stats, nil
}

// runCase runs a property test with the values of raws.
func (in *Interp) runCase(t *Test, gens []*Gen, raws []any) error {
	env := NewEnv(in.Globals)
	for i, b := range t.Bindings {
		v, err := gens[i].Value(in, raws[i])
		if err != nil {
			return err
		}
		next := NewEnv(env)
		ok, err := in.match(b.Pattern, v, env, next)
		if err != nil {
			return err
		}
		if !ok {
			return in.errorf(b.Pattern.Pos, "%s doesn't fit %s", Format(v), b.Pattern.Src)
		}
		env = next
	}
	v, err := in.body(t.Body, env)
	if err != nil {
		return err
	}
	return in.check(t, v)
}

// shrink tries simpler inputs than raws, which fail with err, one binding
// at a time and the simplest candidate first, keeping each that still
// fails, until none does or it has tried MaxShrinks. It gives the inputs
// it ends with, how many simpler ones it kept, and their error.
func (in *Interp) shrink(t *Test, gens []*Gen, raws []any, err error) ([]any, int, error) {
	shrinks, tries := 0, 0
	for progress := true; progress && tries < MaxShrinks; {
		progress = false
	bindings:
		for i, g := range gens {
			for _, c := range g.Shrink(raws[i]) {
				if tries++; tries > MaxShrinks {
					break bindings
				}
				trial := append([]any(nil), raws...)
				trial[i] = c
				in.Cost, in.Measures = 0, nil
				if e := in.runCase(t, gens, trial); e != nil {
					raws, err = trial, e
					shrinks++
					progress = true
					break bindings
				}
			}
		}
	}
	return raws, shrinks, err
}

// inputs are raws as "pattern = value", for a report.
func (in *Interp) inputs(t *Test, gens []*Gen, raws []any) []string {
	out := make([]string, len(raws))
	for i, b := range t.Bindings {
		v, err := gens[i].Value(in, raws[i])
		s := Format(v)
		if err != nil {
			s = "(failed to make: " + err.Error() + ")"
		}
		out[i] = b.Pattern.Src + " = " + s
	}
	return out
}
