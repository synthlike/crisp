package lang

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// ArgError is a builtin's error about its argument Arg, from 0, or about
// item Item of it, from 1, if Item isn't 0. The interpreter names the
// argument from the builtin's signature:
//
//	chain/push: argument 2, spends, item 1: 0x18c6... is not a coin
type ArgError struct {
	Arg, Item int
	Err       error
}

func (e *ArgError) Error() string {
	s := fmt.Sprintf("argument %d", e.Arg+1)
	if e.Item > 0 {
		s += fmt.Sprintf(", item %d", e.Item)
	}
	return s + ": " + e.Err.Error()
}

func (e *ArgError) Unwrap() error { return e.Err }

// ArgErr is err as an error about argument i, from 0. nil stays nil, and
// an ArgError is kept as it is.
func ArgErr(i int, err error) error {
	if _, ok := err.(*ArgError); ok || err == nil {
		return err
	}
	return &ArgError{Arg: i, Err: err}
}

// ItemErr is err as an error about item j, from 0, of argument i. The
// item's own ArgError, from taking the list's items as arguments, gives
// its error.
func ItemErr(i, j int, err error) error {
	if err == nil {
		return nil
	}
	if ae, ok := err.(*ArgError); ok {
		err = ae.Err
	}
	return &ArgError{Arg: i, Item: j + 1, Err: err}
}

// AtomArg is args[i] as an atom, or an ArgError.
func AtomArg(args []Value, i int) (Atom, error) {
	a, ok := args[i].(Atom)
	if !ok {
		return Atom{}, ArgErr(i, fmt.Errorf("%s is %s %s, not an atom", Format(args[i]), article(TypeName(args[i])), TypeName(args[i])))
	}
	return a, nil
}

// IntArg is args[i] as a number.
func IntArg(args []Value, i int) (*big.Int, error) {
	a, err := AtomArg(args, i)
	if err != nil {
		return nil, err
	}
	return a.Number(), nil
}

// ListArg is args[i] as a list.
func ListArg(args []Value, i int) ([]Value, error) {
	items, ok := Items(args[i])
	if !ok {
		return nil, ArgErr(i, fmt.Errorf("%s is not a list", Format(args[i])))
	}
	return items, nil
}

// FuncArg is args[i] as a function.
func FuncArg(args []Value, i int) (*Func, error) {
	f, ok := args[i].(*Func)
	if !ok {
		return nil, ArgErr(i, fmt.Errorf("%s is not a function", Format(args[i])))
	}
	return f, nil
}

func boolArg(args []Value, i int) (Bool, error) {
	b, ok := args[i].(Bool)
	if !ok {
		return false, ArgErr(i, fmt.Errorf("%s is not #t or #f", Format(args[i])))
	}
	return b, nil
}

func installCore(in *Interp) {
	installGen(in)
	arith := func(name string, unit int64, op func(a, b *big.Int) *big.Int) {
		in.Builtin(name+" numbers...", func(_ *Interp, args []Value) (Value, error) {
			acc := big.NewInt(unit)
			for i := range args {
				n, err := IntArg(args, i)
				if err != nil {
					return nil, err
				}
				acc = op(acc, n)
			}
			return Int(acc), nil
		})
	}
	arith("+", 0, func(a, b *big.Int) *big.Int { return new(big.Int).Add(a, b) })
	arith("*", 1, func(a, b *big.Int) *big.Int { return new(big.Int).Mul(a, b) })
	in.Builtin("- number numbers...", func(_ *Interp, args []Value) (Value, error) {
		acc, err := IntArg(args, 0)
		if err != nil {
			return nil, err
		}
		if len(args) == 1 {
			return Int(new(big.Int).Neg(acc)), nil
		}
		acc = new(big.Int).Set(acc)
		for i := 1; i < len(args); i++ {
			n, err := IntArg(args, i)
			if err != nil {
				return nil, err
			}
			acc.Sub(acc, n)
		}
		return Int(acc), nil
	})
	// / and mod round toward negative infinity, as CLVM's do
	divide := func(name string, pick func(q, m *big.Int) *big.Int) {
		in.Builtin(name+" a b", func(_ *Interp, args []Value) (Value, error) {
			a, err := IntArg(args, 0)
			if err != nil {
				return nil, err
			}
			b, err := IntArg(args, 1)
			if err != nil {
				return nil, err
			}
			if b.Sign() == 0 {
				return nil, errors.New("division by zero")
			}
			q, m := new(big.Int).DivMod(a, b, new(big.Int))
			// DivMod is Euclidean: make the remainder take b's sign
			if m.Sign() != 0 && b.Sign() < 0 {
				q.Sub(q, big.NewInt(1))
				m.Add(m, b)
			}
			return Int(pick(q, m)), nil
		})
	}
	divide("/", func(q, _ *big.Int) *big.Int { return q })
	divide("mod", func(_, m *big.Int) *big.Int { return m })

	compare := func(name string, ok func(c int) bool) {
		in.Builtin(name+" a b", func(_ *Interp, args []Value) (Value, error) {
			a, err := IntArg(args, 0)
			if err != nil {
				return nil, err
			}
			b, err := IntArg(args, 1)
			if err != nil {
				return nil, err
			}
			return Bool(ok(a.Cmp(b))), nil
		})
	}
	compare("<", func(c int) bool { return c < 0 })
	compare(">", func(c int) bool { return c > 0 })
	compare("<=", func(c int) bool { return c <= 0 })
	compare(">=", func(c int) bool { return c >= 0 })
	// >s compares bytes, as CLVM's does: an atom's bytes as an unsigned
	// big-endian string, so a coin id beginning 0x80 is not negative
	in.Builtin(">s a b", func(_ *Interp, args []Value) (Value, error) {
		a, err := AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		b, err := AtomArg(args, 1)
		if err != nil {
			return nil, err
		}
		return Bool(bytes.Compare(a.Bytes, b.Bytes) > 0), nil
	})
	in.Builtin("= a b", func(_ *Interp, args []Value) (Value, error) {
		return Bool(Equal(args[0], args[1])), nil
	})
	in.Builtin("not bool", func(_ *Interp, args []Value) (Value, error) {
		b, err := boolArg(args, 0)
		return !b, err
	})

	// atoms
	in.Builtin("concat atoms...", func(_ *Interp, args []Value) (Value, error) {
		var b []byte
		hint := HintString
		for i := range args {
			a, err := AtomArg(args, i)
			if err != nil {
				return nil, err
			}
			if a.Hint != HintString {
				hint = HintBytes
			}
			b = append(b, a.Bytes...)
		}
		return Atom{Bytes: b, Hint: hint}, nil
	})
	in.Builtin("substr atom start [end]", func(_ *Interp, args []Value) (Value, error) {
		a, err := AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		bound := func(i int) (int, error) {
			n, err := IntArg(args, i)
			if err != nil {
				return 0, err
			}
			if !n.IsInt64() || n.Int64() < 0 || n.Int64() > int64(len(a.Bytes)) {
				return 0, ArgErr(i, fmt.Errorf("%s is outside the atom, of %d %s", n, len(a.Bytes), plural(len(a.Bytes), "byte", "bytes")))
			}
			return int(n.Int64()), nil
		}
		start, err := bound(1)
		if err != nil {
			return nil, err
		}
		end := len(a.Bytes)
		if len(args) == 3 {
			if end, err = bound(2); err != nil {
				return nil, err
			}
		}
		if end < start {
			return nil, fmt.Errorf("the end %d is before the start %d", end, start)
		}
		return Atom{Bytes: a.Bytes[start:end], Hint: a.Hint}, nil
	})
	in.Builtin("parse-number text", func(_ *Interp, args []Value) (Value, error) {
		a, err := AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		s := strings.TrimSpace(string(a.Bytes))
		if !isNumber(s) {
			return nil, ArgErr(0, fmt.Errorf("%s is not a number: write it as 500, 1_000 or 1.5xch", Format(a)))
		}
		n, err := number(s)
		if err != nil {
			return nil, ArgErr(0, fmt.Errorf("%s is %v", Format(a), err))
		}
		return Int(n), nil
	})
	in.Builtin("parse-bytes text", func(_ *Interp, args []Value) (Value, error) {
		a, err := AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		s := strings.TrimPrefix(strings.TrimSpace(string(a.Bytes)), "0x")
		b, err := hex.DecodeString(s)
		if err != nil {
			return nil, ArgErr(0, fmt.Errorf("%s is not hex: write it as 0xcafe", Format(a)))
		}
		return Bytes(b), nil
	})
	in.Builtin("strlen atom", func(_ *Interp, args []Value) (Value, error) {
		a, err := AtomArg(args, 0)
		return Int64(int64(len(a.Bytes))), err
	})
	rehint := func(name string, h Hint) {
		in.Builtin(name+" atom", func(_ *Interp, args []Value) (Value, error) {
			a, err := AtomArg(args, 0)
			return Atom{Bytes: a.Bytes, Hint: h}, err
		})
	}
	rehint("int", HintInt)
	rehint("hex", HintBytes)
	in.Builtin("str values...", func(_ *Interp, args []Value) (Value, error) {
		var sb strings.Builder
		for _, a := range args {
			sb.WriteString(Display(a))
		}
		return String(sb.String()), nil
	})

	// lists
	in.Builtin("list values...", func(_ *Interp, args []Value) (Value, error) { return List(args...), nil })
	in.Builtin("cons first rest", func(_ *Interp, args []Value) (Value, error) { return &Pair{args[0], args[1]}, nil })
	pairArg := func(args []Value) (*Pair, error) {
		p, ok := args[0].(*Pair)
		if !ok {
			return nil, ArgErr(0, fmt.Errorf("%s is not a pair", Format(args[0])))
		}
		return p, nil
	}
	in.Builtin("first pair", func(_ *Interp, args []Value) (Value, error) {
		p, err := pairArg(args)
		if err != nil {
			return nil, err
		}
		return p.First, nil
	})
	in.Builtin("rest pair", func(_ *Interp, args []Value) (Value, error) {
		p, err := pairArg(args)
		if err != nil {
			return nil, err
		}
		return p.Rest, nil
	})
	in.Builtin("nil? value", func(_ *Interp, args []Value) (Value, error) { return Bool(IsNil(args[0])), nil })
	in.Builtin("pair? value", func(_ *Interp, args []Value) (Value, error) {
		_, ok := args[0].(*Pair)
		return Bool(ok), nil
	})
	in.Builtin("atom? value", func(_ *Interp, args []Value) (Value, error) {
		_, ok := args[0].(Atom)
		return Bool(ok), nil
	})
	in.Builtin("length list", func(_ *Interp, args []Value) (Value, error) {
		items, err := ListArg(args, 0)
		return Int64(int64(len(items))), err
	})
	in.Builtin("nth list index", func(_ *Interp, args []Value) (Value, error) {
		items, err := ListArg(args, 0)
		if err != nil {
			return nil, err
		}
		n, err := IntArg(args, 1)
		if err != nil {
			return nil, err
		}
		if !n.IsInt64() || n.Int64() < 0 || n.Int64() >= int64(len(items)) {
			return nil, ArgErr(1, fmt.Errorf("%s is outside the list, of %d %s", n, len(items), plural(len(items), "item", "items")))
		}
		return items[n.Int64()], nil
	})
	in.Builtin("append lists...", func(_ *Interp, args []Value) (Value, error) {
		var all []Value
		for i := range args {
			items, err := ListArg(args, i)
			if err != nil {
				return nil, err
			}
			all = append(all, items...)
		}
		return List(all...), nil
	})
	in.Builtin("reverse list", func(_ *Interp, args []Value) (Value, error) {
		items, err := ListArg(args, 0)
		if err != nil {
			return nil, err
		}
		var l Value = Nil
		for _, v := range items {
			l = &Pair{v, l}
		}
		return l, nil
	})
	in.Builtin("map function list", func(in *Interp, args []Value) (Value, error) {
		f, err := FuncArg(args, 0)
		if err != nil {
			return nil, err
		}
		items, err := ListArg(args, 1)
		if err != nil {
			return nil, err
		}
		out := make([]Value, len(items))
		for i, v := range items {
			if out[i], err = in.Apply(f, []Value{v}); err != nil {
				return nil, err
			}
		}
		return List(out...), nil
	})
	in.Builtin("filter function list", func(in *Interp, args []Value) (Value, error) {
		f, err := FuncArg(args, 0)
		if err != nil {
			return nil, err
		}
		items, err := ListArg(args, 1)
		if err != nil {
			return nil, err
		}
		var out []Value
		for _, v := range items {
			keep, err := test(in, f, v)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, v)
			}
		}
		return List(out...), nil
	})
	// any and all stop at the first item that decides
	quantifier := func(name string, want bool) {
		in.Builtin(name+" function list", func(in *Interp, args []Value) (Value, error) {
			f, err := FuncArg(args, 0)
			if err != nil {
				return nil, err
			}
			items, err := ListArg(args, 1)
			if err != nil {
				return nil, err
			}
			for _, v := range items {
				b, err := test(in, f, v)
				if err != nil {
					return nil, err
				}
				if b == want {
					return Bool(want), nil
				}
			}
			return Bool(!want), nil
		})
	}
	quantifier("any", true)
	quantifier("all", false)
	in.Builtin("member? value list", func(_ *Interp, args []Value) (Value, error) {
		items, err := ListArg(args, 1)
		if err != nil {
			return nil, err
		}
		for _, v := range items {
			if Equal(v, args[0]) {
				return Bool(true), nil
			}
		}
		return Bool(false), nil
	})
	in.Builtin("range [start] end", func(_ *Interp, args []Value) (Value, error) {
		var bounds [2]int64
		for i := range args {
			n, err := IntArg(args, i)
			if err != nil {
				return nil, err
			}
			if !n.IsInt64() || n.Int64() < -1_000_000 || n.Int64() > 1_000_000 {
				return nil, ArgErr(i, fmt.Errorf("%s is too large for a range", n))
			}
			bounds[i] = n.Int64()
		}
		start, end := bounds[0], bounds[1]
		if len(args) == 1 {
			start, end = 0, bounds[0]
		}
		var out []Value
		for i := start; i < end; i++ {
			out = append(out, Int64(i))
		}
		return List(out...), nil
	})
	// sort is stable, so items the function finds equal keep their order
	in.Builtin("sort list less", func(in *Interp, args []Value) (Value, error) {
		items, err := ListArg(args, 0)
		if err != nil {
			return nil, err
		}
		f, err := FuncArg(args, 1)
		if err != nil {
			return nil, err
		}
		sorted := slices.Clone(items)
		var failed error
		less := func(a, b Value) bool {
			if failed != nil {
				return false
			}
			r, err := in.Apply(f, []Value{a, b})
			if err != nil {
				failed = err
				return false
			}
			l, ok := r.(Bool)
			if !ok {
				failed = fmt.Errorf("the function returned %s for %s and %s, not #t or #f", Format(r), Format(a), Format(b))
			}
			return bool(l)
		}
		slices.SortStableFunc(sorted, func(a, b Value) int {
			switch {
			case less(a, b):
				return -1
			case less(b, a):
				return 1
			}
			return 0
		})
		if failed != nil {
			return nil, failed
		}
		return List(sorted...), nil
	})
	in.Builtin("reduce function initial list", func(in *Interp, args []Value) (Value, error) {
		f, err := FuncArg(args, 0)
		if err != nil {
			return nil, err
		}
		items, err := ListArg(args, 2)
		if err != nil {
			return nil, err
		}
		acc := args[1]
		for _, v := range items {
			if acc, err = in.Apply(f, []Value{acc, v}); err != nil {
				return nil, err
			}
		}
		return acc, nil
	})

	// results
	in.Builtin("ok value", func(_ *Interp, args []Value) (Value, error) { return &Result{Ok: true, Value: args[0]}, nil })
	in.Builtin("err value", func(_ *Interp, args []Value) (Value, error) { return &Result{Value: args[0]}, nil })
	resultArg := func(args []Value) (*Result, error) {
		r, ok := args[0].(*Result)
		if !ok {
			return nil, ArgErr(0, fmt.Errorf("%s is not (ok ...) or (err ...)", Format(args[0])))
		}
		return r, nil
	}
	in.Builtin("ok? value", func(_ *Interp, args []Value) (Value, error) {
		r, err := resultArg(args)
		if err != nil {
			return nil, err
		}
		return Bool(r.Ok), nil
	})
	in.Builtin("err? value", func(_ *Interp, args []Value) (Value, error) {
		r, err := resultArg(args)
		if err != nil {
			return nil, err
		}
		return Bool(!r.Ok), nil
	})
	in.Builtin("unwrap result", func(_ *Interp, args []Value) (Value, error) {
		r, err := resultArg(args)
		if err != nil {
			return nil, err
		}
		if !r.Ok {
			return nil, fmt.Errorf("the value is %s", Format(r))
		}
		return r.Value, nil
	})

	// output and faults
	in.Builtin("print values...", func(in *Interp, args []Value) (Value, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = Display(a)
		}
		fmt.Fprintln(in.Out, strings.Join(parts, " "))
		return Nil, nil
	})
	in.Builtin("fail message values...", func(_ *Interp, args []Value) (Value, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = Display(a)
		}
		return nil, errors.New(strings.Join(parts, " "))
	})
}

// test applies a predicate to v, which must answer #t or #f.
func test(in *Interp, f *Func, v Value) (bool, error) {
	r, err := in.Apply(f, []Value{v})
	if err != nil {
		return false, err
	}
	b, ok := r.(Bool)
	if !ok {
		return false, fmt.Errorf("the function returned %s for %s, not #t or #f", Format(r), Format(v))
	}
	return bool(b), nil
}
