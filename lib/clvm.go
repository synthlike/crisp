// Package lib holds crisp's Chia functions: compiling Chialisp, currying,
// tree hashes, running puzzles, conditions, coins, keys and the
// simulator.
package lib

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	clsp "github.com/synthlike/go-clsp"
	clvm "github.com/synthlike/go-clvm"

	"github.com/synthlike/go-chia/chia"

	"github.com/synthlike/crisp/lang"
)

// MaxCost is the cost limit of run and cost: a block's.
const MaxCost = chia.MaxBlockCost

// Install adds the Chia functions to in. Files are found relative to
// in.Dir; Chialisp includes in the file's directory and in include/.
func Install(in *lang.Interp) {
	installCLVM(in)
	installChia(in)
	installSim(in)
	installAddress(in)
}

// Data is v as CLVM data: atoms and pairs, with #t as 1, #f as () and a
// keyword as the atom of its name.
func Data(v lang.Value) (lang.Value, error) {
	d, _, err := data(v)
	return d, err
}

// data is Data, and whether it differs from v.
func data(v lang.Value) (lang.Value, bool, error) {
	switch x := v.(type) {
	case lang.Atom:
		return x, false, nil
	case *lang.Pair:
		first, c1, err := data(x.First)
		if err != nil {
			return nil, false, err
		}
		rest, c2, err := data(x.Rest)
		if err != nil {
			return nil, false, err
		}
		if !c1 && !c2 {
			return x, false, nil
		}
		return &lang.Pair{First: first, Rest: rest}, true, nil
	}
	d, err := hostData(v)
	return d, true, err
}

// hostData is a host value as CLVM data.
func hostData(v lang.Value) (lang.Value, error) {
	switch x := v.(type) {
	case lang.Bool:
		if x {
			return lang.Int64(1), nil
		}
		return lang.Nil, nil
	case lang.Keyword:
		return lang.Atom{Bytes: []byte(x)}, nil
	}
	return nil, fmt.Errorf("%s is %s, which can't be CLVM data", lang.Format(v), lang.TypeName(v))
}

// ToNode builds v in a.
func ToNode(a *clvm.Allocator, v lang.Value) (clvm.NodePtr, error) {
	switch x := v.(type) {
	case lang.Atom:
		return a.NewAtom(x.Bytes)
	case *lang.Pair:
		first, err := ToNode(a, x.First)
		if err != nil {
			return clvm.Nil, err
		}
		rest, err := ToNode(a, x.Rest)
		if err != nil {
			return clvm.Nil, err
		}
		return a.NewPair(first, rest)
	}
	d, err := Data(v)
	if err != nil {
		return clvm.Nil, err
	}
	return ToNode(a, d)
}

// FromNode is the node n of a as a value.
func FromNode(a *clvm.Allocator, n clvm.NodePtr) lang.Value {
	if first, rest, ok := a.Pair(n); ok {
		return &lang.Pair{First: FromNode(a, first), Rest: FromNode(a, rest)}
	}
	return lang.Atom{Bytes: append([]byte{}, a.Atom(n)...)}
}

// Serialize is v in CLVM's serialization.
func Serialize(v lang.Value) ([]byte, error) {
	a := clvm.NewAllocator()
	n, err := ToNode(a, v)
	if err != nil {
		return nil, err
	}
	return clvm.NodeToBytes(a, n)
}

// Program is v as a go-chia program.
func Program(v lang.Value) (chia.Program, error) {
	b, err := Serialize(v)
	return chia.Program(b), err
}

// FromProgram is p as a value.
func FromProgram(p chia.Program) (lang.Value, error) {
	a := clvm.NewAllocator()
	n, err := clvm.NodeFromBytes(a, p)
	if err != nil {
		return nil, err
	}
	return FromNode(a, n), nil
}

// TreeHash is v's tree hash, as CLVM's sha256tree.
func TreeHash(v lang.Value) ([32]byte, error) {
	d, err := Data(v)
	if err != nil {
		return [32]byte{}, err
	}
	return treeHash(d), nil
}

func treeHash(v lang.Value) [32]byte {
	if p, ok := v.(*lang.Pair); ok {
		l, r := treeHash(p.First), treeHash(p.Rest)
		return sha256.Sum256(append(append([]byte{2}, l[:]...), r[:]...))
	}
	return sha256.Sum256(append([]byte{1}, v.(lang.Atom).Bytes...))
}

// Curry is (a (q . prog) (c (q . arg1) (c (q . arg2) ... 1))).
func Curry(prog lang.Value, args ...lang.Value) lang.Value {
	q, a, c := lang.Atom{Bytes: []byte{1}}, lang.Atom{Bytes: []byte{2}}, lang.Atom{Bytes: []byte{4}}
	var env lang.Value = q // the environment, 1
	for i := len(args) - 1; i >= 0; i-- {
		env = lang.List(c, &lang.Pair{First: q, Rest: args[i]}, env)
	}
	return lang.List(a, &lang.Pair{First: q, Rest: prog}, env)
}

// Uncurry undoes Curry: it gives the program and the arguments curried
// into it, or false if prog isn't a curried program. As go-chia's
// Program.Uncurry, it undoes one level of currying.
func Uncurry(prog lang.Value) (lang.Value, []lang.Value, bool) {
	isOp := func(v lang.Value, op byte) bool {
		a, ok := v.(lang.Atom)
		return ok && len(a.Bytes) == 1 && a.Bytes[0] == op
	}
	// quoted is x of (q . x)
	quoted := func(v lang.Value) (lang.Value, bool) {
		p, ok := v.(*lang.Pair)
		if !ok || !isOp(p.First, 1) {
			return nil, false
		}
		return p.Rest, true
	}
	items, ok := lang.Items(prog)
	if !ok || len(items) != 3 || !isOp(items[0], 2) {
		return nil, nil, false
	}
	mod, ok := quoted(items[1])
	if !ok {
		return nil, nil, false
	}
	var args []lang.Value
	for env := items[2]; !isOp(env, 1); {
		e, ok := lang.Items(env)
		if !ok || len(e) != 3 || !isOp(e[0], 4) {
			return nil, nil, false
		}
		arg, ok := quoted(e[1])
		if !ok {
			return nil, nil, false
		}
		args = append(args, arg)
		env = e[2]
	}
	return mod, args, true
}

// Run runs prog on env as the mempool does, returning its output and
// cost. If prog fails, the cost is what it spent before failing.
func Run(prog, env lang.Value) (lang.Value, uint64, error) {
	a := clvm.NewAllocator()
	p, err := ToNode(a, prog)
	if err != nil {
		return nil, 0, err
	}
	e, err := ToNode(a, env)
	if err != nil {
		return nil, 0, err
	}
	r, err := clvm.RunProgram(a, clvm.NewChiaDialect(clvm.MempoolMode), p, e, MaxCost)
	if err != nil {
		var ee *clvm.EvalErr
		if errors.As(err, &ee) && ee.Kind == clvm.KindRaise {
			return nil, uint64(r.Cost), &RaiseError{Value: FromNode(a, ee.Node)}
		}
		return nil, uint64(r.Cost), err
	}
	return FromNode(a, r.Node), uint64(r.Cost), nil
}

// RaiseError is a puzzle's (x value).
type RaiseError struct{ Value lang.Value }

func (e *RaiseError) Error() string { return "clvm raise " + lang.Format(e.Value) }

// runResult is run's result: (ok output), (err (:raise value)) for an
// (x value), and (err (:clvm "message")) for any other failure.
func runResult(out lang.Value, err error) lang.Value {
	if err == nil {
		return &lang.Result{Ok: true, Value: out}
	}
	var re *RaiseError
	if errors.As(err, &re) {
		return &lang.Result{Value: lang.List(lang.Keyword("raise"), re.Value)}
	}
	return &lang.Result{Value: lang.List(lang.Keyword("clvm"), lang.String(err.Error()))}
}

// Compile compiles Chialisp source. file names it in errors; includes
// are found in the directories given, then in root/include.
func Compile(root, src, file string, includes ...string) (lang.Value, error) {
	includes = append(includes, filepath.Join(root, "include"))
	cc := clsp.NewCompiler(includes...)
	if file != "" {
		cc.SourceFile = file
	}
	a := clvm.NewAllocator()
	n, err := cc.Compile(a, src)
	if err != nil {
		return nil, err
	}
	return FromNode(a, n), nil
}

// CompileFile compiles the Chialisp file name, relative to root unless
// it is absolute, with its includes found next to it and in
// root/include.
func CompileFile(root, name string) (lang.Value, error) {
	return compileFile(root, name, nil)
}

// compileFile is CompileFile, compiling sources[name] instead of the file
// if sources has it.
func compileFile(root, name string, sources map[string]string) (lang.Value, error) {
	path := name
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, name)
	}
	src, ok := sources[filepath.Clean(name)]
	if !ok {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		src = string(b)
	}
	v, err := Compile(root, src, name, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

func stringArg(args []lang.Value, i int) (string, error) {
	a, err := lang.AtomArg(args, i)
	return string(a.Bytes), err
}

func installCLVM(in *lang.Interp) {
	files := map[string]lang.Value{} // compiled once per interpreter
	in.Builtin("compile source", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		src, err := stringArg(args, 0)
		if err != nil {
			return nil, err
		}
		return Compile(in.Dir, src, "")
	})
	in.Builtin("compile-file path", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		name, err := stringArg(args, 0)
		if err != nil {
			return nil, err
		}
		if v, ok := files[name]; ok {
			return v, nil
		}
		v, err := compileFile(in.Dir, name, in.Sources)
		if err == nil {
			files[name] = v
		}
		return v, err
	})
	in.Builtin("assemble text", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		src, err := stringArg(args, 0)
		if err != nil {
			return nil, err
		}
		a := clvm.NewAllocator()
		n, err := clsp.Assemble(a, src)
		if err != nil {
			return nil, err
		}
		return FromNode(a, n), nil
	})
	in.Builtin("curry program arguments...", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		for i, v := range args {
			if _, err := Data(v); err != nil {
				return nil, lang.ArgErr(i, err)
			}
		}
		return Curry(args[0], args[1:]...), nil
	})
	in.Builtin("uncurry program", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		mod, curried, ok := Uncurry(args[0])
		if !ok {
			return nil, errors.New("not a curried program, (a (q . program) (c (q . argument) ... 1))")
		}
		return lang.List(mod, lang.List(curried...)), nil
	})
	in.Builtin("tree-hash value", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		h, err := TreeHash(args[0])
		return lang.Bytes(h[:]), lang.ArgErr(0, err)
	})
	in.Builtin("sha256 atoms...", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		h := sha256.New()
		for i := range args {
			a, err := lang.AtomArg(args, i)
			if err != nil {
				return nil, err
			}
			h.Write(a.Bytes)
		}
		return lang.Bytes(h.Sum(nil)), nil
	})
	in.Builtin("run program solution", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		out, cost, err := Run(args[0], args[1])
		in.AddCost(cost)
		return runResult(out, err), nil
	})
	in.Builtin("cost program solution", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		_, cost, err := Run(args[0], args[1])
		if err != nil {
			return nil, err
		}
		return lang.Int64(int64(cost)), nil
	})
	in.Builtin("serialize value", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		b, err := Serialize(args[0])
		return lang.Bytes(b), err
	})
	in.Builtin("deserialize bytes", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		a, err := lang.AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		return FromProgram(a.Bytes)
	})
}
