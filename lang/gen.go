package lang

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
)

// Gen is a generator: it draws values for a property test, and shrinks a
// value that fails one toward a simpler one.
//
// A generator works on raw values, its own representation of what it
// draws, and turns a raw value into a crisp value only when a test needs
// it. Shrinking works on raw values, so a generator made with gen/map
// shrinks as the one it maps does.
type Gen struct {
	// Desc is how it prints: the call that made it, such as (gen/int 1 10).
	Desc string
	// Draw draws a raw value.
	Draw func(r *rand.Rand) any
	// Shrink gives simpler raw values than raw, the simplest first; none
	// if raw is as simple as it gets.
	Shrink func(raw any) []any
	// Simplest is the simplest raw value, which Shrink tends to.
	Simplest func() any
	// Value is the crisp value of raw.
	Value func(in *Interp, raw any) (Value, error)
}

func (*Gen) TypeName() string   { return "generator" }
func (g *Gen) Describe() string { return g.Desc }

// GenArg is args[i] as a generator, or an ArgError.
func GenArg(args []Value, i int) (*Gen, error) {
	g, ok := args[i].(*Gen)
	if !ok {
		return nil, ArgErr(i, fmt.Errorf("%s is %s %s, not a generator", Format(args[i]), article(TypeName(args[i])), TypeName(args[i])))
	}
	return g, nil
}

// IntGen draws integers from lo to hi, inclusive, more often at the
// edges: lo, hi, 0 (or the end nearer it) and the neighbours of each, as
// off-by-one mistakes sit there. It shrinks toward 0, or the end of the
// range nearer 0.
func IntGen(lo, hi *big.Int) *Gen {
	target := new(big.Int)
	if lo.Sign() > 0 {
		target.Set(lo)
	} else if hi.Sign() < 0 {
		target.Set(hi)
	}
	span := new(big.Int).Sub(hi, lo)
	span.Add(span, big.NewInt(1))
	var edges []*big.Int
	for _, e := range []*big.Int{lo, hi, target} {
		for _, d := range []int64{-1, 0, 1} {
			n := new(big.Int).Add(e, big.NewInt(d))
			if n.Cmp(lo) >= 0 && n.Cmp(hi) <= 0 && !slices.ContainsFunc(edges, func(e *big.Int) bool { return e.Cmp(n) == 0 }) {
				edges = append(edges, n)
			}
		}
	}
	return &Gen{
		Desc: fmt.Sprintf("(gen/int %s %s)", lo, hi),
		Draw: func(r *rand.Rand) any {
			if r.IntN(5) == 0 {
				return edges[r.IntN(len(edges))]
			}
			return new(big.Int).Add(lo, randBelow(r, span))
		},
		Shrink: func(raw any) []any {
			v := raw.(*big.Int)
			dist := new(big.Int).Sub(v, target)
			if dist.Sign() == 0 {
				return nil
			}
			// the simplest values: target and the next few from it toward
			// v, which halving alone can step over, as it goes from 3 to 0
			// and 2, never 1, and an odd value can't shrink
			step := big.NewInt(int64(dist.Sign()))
			var out []any
			for k := range int64(5) {
				c := new(big.Int).Add(target, new(big.Int).Mul(step, big.NewInt(k)))
				if new(big.Int).Abs(new(big.Int).Sub(c, target)).Cmp(new(big.Int).Abs(dist)) >= 0 {
					break
				}
				out = append(out, c)
			}
			// then halfway between target and v, and so on, to a step of 1
			for d := new(big.Int).Quo(dist, big.NewInt(2)); d.Sign() != 0; d = new(big.Int).Quo(d, big.NewInt(2)) {
				if c := new(big.Int).Sub(v, d); new(big.Int).Abs(new(big.Int).Sub(c, target)).Cmp(big.NewInt(5)) >= 0 {
					out = append(out, c)
				}
			}
			out = append(out, new(big.Int).Sub(v, step))
			return slices.CompactFunc(out, func(a, b any) bool { return a.(*big.Int).Cmp(b.(*big.Int)) == 0 })
		},
		Simplest: func() any { return target },
		Value:    func(_ *Interp, raw any) (Value, error) { return Int(raw.(*big.Int)), nil },
	}
}

// randBelow is a random number from 0 to n-1, for n > 0.
func randBelow(r *rand.Rand, n *big.Int) *big.Int {
	if n.IsUint64() {
		return new(big.Int).SetUint64(r.Uint64N(n.Uint64()))
	}
	// more random bits than n has, reduced mod n: the bias is negligible
	buf := make([]byte, (n.BitLen()+7)/8+8)
	for i := 0; i < len(buf); i += 8 {
		u := r.Uint64()
		for j := 0; j < 8 && i+j < len(buf); j++ {
			buf[i+j] = byte(u >> (8 * j))
		}
	}
	return new(big.Int).Mod(new(big.Int).SetBytes(buf), n)
}

// BytesGen draws atoms of min to max bytes: random, or now and then all
// 0x00 or all 0xff. It shrinks toward min zero bytes.
func BytesGen(min, max int) *Gen {
	desc := fmt.Sprintf("(gen/bytes %d)", min)
	if min != max {
		desc = fmt.Sprintf("(gen/bytes %d %d)", min, max)
	}
	return &Gen{
		Desc: desc,
		Draw: func(r *rand.Rand) any {
			b := make([]byte, min+r.IntN(max-min+1))
			switch r.IntN(10) {
			case 0:
			case 1:
				for i := range b {
					b[i] = 0xff
				}
			default:
				for i := range b {
					b[i] = byte(r.Uint32())
				}
			}
			return b
		},
		Shrink: func(raw any) []any {
			b := raw.([]byte)
			var out []any
			for _, n := range []int{min, len(b) / 2, len(b) - 1} {
				if n >= min && n < len(b) {
					out = append(out, b[:n:n])
				}
			}
			if i := slices.IndexFunc(b, func(c byte) bool { return c != 0 }); i >= 0 {
				out = append(out, make([]byte, len(b)))
				// the first nonzero byte zeroed, then halved
				zeroed := slices.Clone(b)
				zeroed[i] = 0
				out = append(out, zeroed)
				if b[i] > 1 {
					halved := slices.Clone(b)
					halved[i] /= 2
					out = append(out, halved)
				}
			}
			return out
		},
		Simplest: func() any { return make([]byte, min) },
		Value:    func(_ *Interp, raw any) (Value, error) { return Bytes(slices.Clone(raw.([]byte))), nil },
	}
}

// ListGen draws lists of min to max values that g draws. It shrinks a
// list by dropping values, then by shrinking them.
func ListGen(g *Gen, min, max int) *Gen {
	return &Gen{
		Desc: fmt.Sprintf("(gen/list %s %d %d)", g.Desc, min, max),
		Draw: func(r *rand.Rand) any {
			raws := make([]any, min+r.IntN(max-min+1))
			for i := range raws {
				raws[i] = g.Draw(r)
			}
			return raws
		},
		Shrink: func(raw any) []any {
			raws := raw.([]any)
			var out []any
			if len(raws) > min {
				out = append(out, raws[:min:min])
				if half := len(raws) / 2; half > min {
					out = append(out, slices.Clone(raws[:half]), slices.Clone(raws[len(raws)-half:]))
				}
				for i := range raws {
					out = append(out, slices.Delete(slices.Clone(raws), i, i+1))
				}
			}
			for i, x := range raws {
				for _, s := range g.Shrink(x) {
					c := slices.Clone(raws)
					c[i] = s
					out = append(out, c)
				}
			}
			return out
		},
		Simplest: func() any {
			raws := make([]any, min)
			for i := range raws {
				raws[i] = g.Simplest()
			}
			return raws
		},
		Value: func(in *Interp, raw any) (Value, error) {
			raws := raw.([]any)
			vs := make([]Value, len(raws))
			for i, x := range raws {
				var err error
				if vs[i], err = g.Value(in, x); err != nil {
					return nil, err
				}
			}
			return List(vs...), nil
		},
	}
}

// choice is a raw value of OneOfGen: which option, and the raw value its
// generator drew, if it is one.
type choice struct {
	i   int
	raw any
}

// OneOfGen picks one of options, or draws from the option picked if it
// is a generator. It shrinks toward the first option.
func OneOfGen(options []Value) *Gen {
	desc := "(gen/one-of"
	for _, o := range options {
		desc += " " + Format(o)
	}
	desc += ")"
	simplest := func(i int) any {
		if g, ok := options[i].(*Gen); ok {
			return choice{i, g.Simplest()}
		}
		return choice{i, nil}
	}
	return &Gen{
		Desc: desc,
		Draw: func(r *rand.Rand) any {
			i := r.IntN(len(options))
			if g, ok := options[i].(*Gen); ok {
				return choice{i, g.Draw(r)}
			}
			return choice{i, nil}
		},
		Shrink: func(raw any) []any {
			c := raw.(choice)
			var out []any
			for j := range c.i {
				out = append(out, simplest(j))
			}
			if g, ok := options[c.i].(*Gen); ok {
				for _, s := range g.Shrink(c.raw) {
					out = append(out, choice{c.i, s})
				}
			}
			return out
		},
		Simplest: func() any { return simplest(0) },
		Value: func(in *Interp, raw any) (Value, error) {
			c := raw.(choice)
			if g, ok := options[c.i].(*Gen); ok {
				return g.Value(in, c.raw)
			}
			return options[c.i], nil
		},
	}
}

// MapGen draws what g draws, given to f. It shrinks as g does.
func MapGen(f *Func, g *Gen) *Gen {
	name := f.Name
	if name == "" {
		name = "#<fn>"
	}
	return &Gen{
		Desc:     fmt.Sprintf("(gen/map %s %s)", name, g.Desc),
		Draw:     g.Draw,
		Shrink:   g.Shrink,
		Simplest: g.Simplest,
		Value: func(in *Interp, raw any) (Value, error) {
			v, err := g.Value(in, raw)
			if err != nil {
				return nil, err
			}
			return in.Apply(f, []Value{v})
		},
	}
}

func installGen(in *Interp) {
	in.Builtin("gen/int lo hi", func(_ *Interp, args []Value) (Value, error) {
		lo, err := IntArg(args, 0)
		if err != nil {
			return nil, err
		}
		hi, err := IntArg(args, 1)
		if err != nil {
			return nil, err
		}
		if lo.Cmp(hi) > 0 {
			return nil, fmt.Errorf("gen/int: lo %s is more than hi %s", lo, hi)
		}
		return IntGen(lo, hi), nil
	})
	in.Builtin("gen/bytes length-or-min [max]", func(_ *Interp, args []Value) (Value, error) {
		min, err := smallInt(args, 0)
		if err != nil {
			return nil, err
		}
		max := min
		if len(args) > 1 {
			if max, err = smallInt(args, 1); err != nil {
				return nil, err
			}
		}
		if min > max {
			return nil, fmt.Errorf("gen/bytes: min %d is more than max %d", min, max)
		}
		return BytesGen(min, max), nil
	})
	in.Builtin("gen/list generator [min max]", func(_ *Interp, args []Value) (Value, error) {
		g, err := GenArg(args, 0)
		if err != nil {
			return nil, err
		}
		min, max := 0, 10
		switch len(args) {
		case 2:
			return nil, fmt.Errorf("gen/list takes both a min and a max length, or neither")
		case 3:
			if min, err = smallInt(args, 1); err != nil {
				return nil, err
			}
			if max, err = smallInt(args, 2); err != nil {
				return nil, err
			}
		}
		if min > max {
			return nil, fmt.Errorf("gen/list: min %d is more than max %d", min, max)
		}
		return ListGen(g, min, max), nil
	})
	in.Builtin("gen/one-of options...", func(_ *Interp, args []Value) (Value, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("gen/one-of needs at least one option")
		}
		return OneOfGen(slices.Clone(args)), nil
	})
	in.Builtin("gen/map function generator", func(_ *Interp, args []Value) (Value, error) {
		f, err := FuncArg(args, 0)
		if err != nil {
			return nil, err
		}
		g, err := GenArg(args, 1)
		if err != nil {
			return nil, err
		}
		return MapGen(f, g), nil
	})
}

// smallInt is args[i] as a length: from 0 to 1_000_000.
func smallInt(args []Value, i int) (int, error) {
	n, err := IntArg(args, i)
	if err != nil {
		return 0, err
	}
	if n.Sign() < 0 || n.Cmp(big.NewInt(1_000_000)) > 0 {
		return 0, ArgErr(i, fmt.Errorf("%s is not a length from 0 to 1000000", n))
	}
	return int(n.Int64()), nil
}
