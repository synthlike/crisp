package lang

import (
	"math/big"
	"strings"
)

// Measure is a part of a test's cost that (measure "label" expr)
// recorded: what expr cost.
type Measure struct {
	Label string
	Cost  uint64
}

// costOf is (cost-of expr): expr's value, with what it cost, as (cost
// value).
func (in *Interp) costOf(n *Node, env *Env) (Value, error) {
	if len(n.Items) != 2 {
		return nil, in.errorf(n.Pos, "cost-of takes one expression: (cost-of expr), giving (cost value)")
	}
	start := in.Cost
	v, err := in.eval(n.Items[1], env)
	if err != nil {
		return nil, err
	}
	return List(Int(new(big.Int).SetUint64(in.Cost-start)), v), nil
}

// measure is (measure "label" expr): expr's value. It records what expr
// cost under label, for crisp snapshot.
func (in *Interp) measure(n *Node, env *Env) (Value, error) {
	if len(n.Items) != 3 || n.Items[1].Kind != NodeLiteral {
		return nil, in.errorf(n.Pos, `measure takes a label and an expression: (measure "label" expr)`)
	}
	a, ok := n.Items[1].Lit.(Atom)
	if !ok || a.Hint != HintString || len(a.Bytes) == 0 {
		return nil, in.errorf(n.Items[1].Pos, "measure's label is a string")
	}
	label := string(a.Bytes)
	if strings.Contains(label, "::") {
		return nil, in.errorf(n.Items[1].Pos, "measure's label can't hold ::, which crisp snapshot puts between a test and a label")
	}
	for _, m := range in.Measures {
		if m.Label == label {
			return nil, in.errorf(n.Pos, "measure %q again: each measure in a test needs its own label", label)
		}
	}
	start := in.Cost
	v, err := in.eval(n.Items[2], env)
	if err != nil {
		return nil, err
	}
	in.Measures = append(in.Measures, Measure{Label: label, Cost: in.Cost - start})
	return v, nil
}
