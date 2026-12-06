package lang

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxDepth limits nested calls, so that runaway recursion is a fault
// rather than a crash.
const maxDepth = 10_000

// Func is a function: a closure made by fn or def, or a builtin.
type Func struct {
	Name string
	// a closure: its parameters (a pattern matched against the list of
	// arguments), body and environment
	Params *Node
	Body   []*Node
	Env    *Env
	// a builtin, with its parameters as its signature names them, and
	// its number of arguments: Max < 0 for any number
	Builtin  func(in *Interp, args []Value) (Value, error)
	Args     []string
	Min, Max int
}

// Signature is a builtin's call as its signature gives it, such as
// "(chain/push sim spends [keys])".
func (f *Func) Signature() string {
	return "(" + strings.Join(append([]string{f.Name}, f.Args...), " ") + ")"
}

// ArgName is the name of a builtin's argument i, from 0, without
// brackets or dots: the rest parameter's name for any argument past the
// last.
func (f *Func) ArgName(i int) string {
	if len(f.Args) == 0 {
		return ""
	}
	i = min(i, len(f.Args)-1)
	return strings.TrimSuffix(strings.Trim(f.Args[i], "[]"), "...")
}

// Env holds names and their values. Values are immutable; an Env is
// written only while it is being built.
type Env struct {
	vars   map[string]Value
	parent *Env
}

// NewEnv is an empty environment inside parent.
func NewEnv(parent *Env) *Env { return &Env{vars: map[string]Value{}, parent: parent} }

// Lookup finds name in e or its parents.
func (e *Env) Lookup(name string) (Value, bool) {
	for ; e != nil; e = e.parent {
		if v, ok := e.vars[name]; ok {
			return v, true
		}
	}
	return nil, false
}

// Set binds name in e.
func (e *Env) Set(name string, v Value) { e.vars[name] = v }

// Test is a test a file declares with (test "name" body...), or a
// property test, with (test-property "name" (bindings...) body...).
type Test struct {
	Name string
	Pos  Pos
	Body []*Node
	// Bindings are a property test's: its body runs with values they
	// draw (see RunProperty).
	Bindings []Binding
	// Runs is how many times a property test asks to run, with :runs;
	// 0 if it doesn't say.
	Runs int
}

// Property reports whether t is a property test.
func (t *Test) Property() bool { return len(t.Bindings) > 0 }

// Interp evaluates crisp. It is not safe for concurrent use.
type Interp struct {
	Globals *Env
	// Out receives print's output.
	Out io.Writer
	// Tests are the tests the loaded files declare, in order.
	Tests []*Test
	// Cost is the CLVM cost the puzzles run since it was last reset;
	// functions that run CLVM add to it (AddCost).
	Cost uint64
	// Measures are the parts of the cost that measure recorded since
	// they were last reset.
	Measures []Measure
	// Dir is the directory relative to which functions find files: the
	// project root.
	Dir string
	// Sources, if set, replace the files functions read, by their path
	// relative to Dir, cleaned: compile-file compiles Sources[path]
	// instead of the file at path. Mutation testing uses it.
	Sources map[string]string

	loaded  map[string]bool // files by path: false while they load
	loading []string        // the files loading, each using the next

	depth int
	pos   Pos // of the call being evaluated
}

// New is an interpreter with the core functions.
func New() *Interp {
	in := &Interp{Globals: NewEnv(nil), Out: os.Stdout}
	installCore(in)
	return in
}

// Define binds a global name, as def does.
func (in *Interp) Define(name string, v Value) {
	if f, ok := v.(*Func); ok && f.Name == "" {
		f.Name = name
	}
	in.Globals.Set(name, v)
}

// Builtin defines a function written in Go.
//
// sig is its name and parameters, as a call: optional ones in brackets,
// alone or in groups, and a last one ending in ... for any number more:
// "chain/push sim spends [keys]", "coin/id coin-or-parent-id [puzzle-hash
// amount]", "+ numbers...". The parameters say how many arguments it
// takes, and errors name them.
func (in *Interp) Builtin(sig string, fn func(in *Interp, args []Value) (Value, error)) {
	words := strings.Fields(sig)
	f := &Func{Name: words[0], Builtin: fn, Args: words[1:]}
	depth := 0
	for i, w := range f.Args {
		optional := depth > 0 || strings.HasPrefix(w, "[")
		depth += strings.Count(w, "[") - strings.Count(w, "]")
		switch {
		case strings.HasSuffix(strings.TrimRight(w, "]"), "..."):
			if i != len(f.Args)-1 {
				panic("crisp: in " + sig + ", only the last parameter can take any number")
			}
			f.Max = -1
			continue
		case !optional:
			f.Min++
		}
		f.Max++
	}
	in.Define(f.Name, f)
}

// AddCost adds CLVM cost to Cost.
func (in *Interp) AddCost(c uint64) { in.Cost += c }

// Pos is the position of the call being evaluated, for builtins that
// report where they were called.
func (in *Interp) Pos() Pos { return in.pos }

func (in *Interp) errorf(p Pos, format string, args ...any) error {
	return &Error{Pos: p, Msg: fmt.Sprintf(format, args...)}
}

// Load evaluates a file's forms: defs and tests, which belong at the top
// level only, and other expressions. It returns the last expression's
// value.
func (in *Interp) Load(file, src string) (Value, error) {
	return in.load(file, src)
}

// load loads a file, as Load or use does.
func (in *Interp) load(file, src string) (Value, error) {
	forms, err := Read(file, src)
	if err != nil {
		return nil, err
	}
	key := in.path(file)
	if in.loaded == nil {
		in.loaded = map[string]bool{}
	}
	in.loaded[key] = false
	in.loading = append(in.loading, file)
	defer func() {
		in.loaded[key] = true
		in.loading = in.loading[:len(in.loading)-1]
	}()
	var last Value = Nil
	for _, f := range forms {
		switch f.Head() {
		case "def":
			if err := in.def(f); err != nil {
				return nil, err
			}
			last = Nil
		case "test", "test-property":
			if n := len(in.loading); n > 1 {
				return nil, in.errorf(f.Pos, "%s uses %s, so it can't hold tests: they would run in every file that uses it", in.loading[n-2], file)
			}
			declare := in.declareTest
			if f.Head() == "test-property" {
				declare = in.declareProperty
			}
			if err := declare(f); err != nil {
				return nil, err
			}
			last = Nil
		case "use":
			if err := in.use(f); err != nil {
				return nil, err
			}
			last = Nil
		default:
			v, err := in.eval(f, in.Globals)
			if err != nil {
				return nil, err
			}
			if r, ok := v.(*Result); ok && !r.Ok && f != forms[len(forms)-1] {
				return nil, in.dropped(f, r)
			}
			last = v
		}
	}
	return last, nil
}

// path is where file is: relative to Dir unless absolute.
func (in *Interp) path(file string) string {
	if !filepath.IsAbs(file) {
		file = filepath.Join(in.Dir, file)
	}
	return filepath.Clean(file)
}

// use loads the file (use "path") names, relative to Dir, unless it has
// been loaded.
func (in *Interp) use(f *Node) error {
	if len(f.Items) != 2 || f.Items[1].Kind != NodeLiteral {
		return in.errorf(f.Pos, `use takes the path of a file, from the project root: (use "test/helpers.crisp")`)
	}
	a, ok := f.Items[1].Lit.(Atom)
	if !ok || a.Hint != HintString {
		return in.errorf(f.Items[1].Pos, "use takes the path of a file as a string")
	}
	name := filepath.ToSlash(filepath.Clean(string(a.Bytes)))
	key := in.path(name)
	if done, ok := in.loaded[key]; ok {
		if done {
			return nil
		}
		return in.errorf(f.Pos, "use cycle: %s -> %s", strings.Join(in.loading, " -> "), name)
	}
	src, err := os.ReadFile(key)
	if errors.Is(err, fs.ErrNotExist) {
		return in.errorf(f.Items[1].Pos, "there is no file %s in the project", name)
	}
	if err != nil {
		return in.errorf(f.Items[1].Pos, "use: %v", err)
	}
	_, err = in.load(name, string(src))
	return err
}

// RunTest evaluates a test's body. The test passes if it returns without
// a fault, and its value is neither #f nor an (err ...); the error says
// why it failed.
// A property test is run with RunProperty.
func (in *Interp) RunTest(t *Test) (Value, error) {
	if t.Property() {
		return nil, in.errorf(t.Pos, "%q is a property test: run it with RunProperty", t.Name)
	}
	v, err := in.body(t.Body, NewEnv(in.Globals))
	if err != nil {
		return nil, err
	}
	return v, in.check(t, v)
}

// check is the error for a test that returned v: nil unless v is #f or
// an (err ...).
func (in *Interp) check(t *Test, v Value) error {
	switch x := v.(type) {
	case Bool:
		if !x {
			return in.errorf(t.Pos, "the test returned #f")
		}
	case *Result:
		if !x.Ok {
			return in.errorf(t.Pos, "the test returned %s", Format(x))
		}
	}
	return nil
}

func (in *Interp) def(f *Node) error {
	if len(f.Items) < 3 {
		return in.errorf(f.Pos, "def needs a name and a value: (def name value) or (def (name params...) body...)")
	}
	target := f.Items[1]
	var name string
	var v Value
	switch target.Kind {
	case NodeSymbol:
		if len(f.Items) != 3 {
			return in.errorf(f.Pos, "(def %s value) takes one value", target.Sym)
		}
		name = target.Sym
		var err error
		if v, err = in.eval(f.Items[2], in.Globals); err != nil {
			return err
		}
	case NodeList:
		if len(target.Items) == 0 || target.Items[0].Kind != NodeSymbol {
			return in.errorf(target.Pos, "a function's def starts with its name: (def (name params...) body...)")
		}
		name = target.Items[0].Sym
		params := &Node{Kind: NodeList, Pos: target.Pos, Src: target.Src, Items: target.Items[1:], Tail: target.Tail}
		v = &Func{Name: name, Params: params, Body: f.Items[2:], Env: in.Globals}
	default:
		return in.errorf(target.Pos, "def needs a name, not %s", target.Src)
	}
	if _, ok := in.Globals.Lookup(name); ok {
		return in.errorf(target.Pos, "%s is already defined", name)
	}
	in.Define(name, v)
	return nil
}

func (in *Interp) declareTest(f *Node) error {
	if len(f.Items) < 3 || f.Items[1].Kind != NodeLiteral {
		return in.errorf(f.Pos, `a test needs a name and a body: (test "name" body...)`)
	}
	a, ok := f.Items[1].Lit.(Atom)
	if !ok || a.Hint != HintString {
		return in.errorf(f.Items[1].Pos, "a test's name is a string")
	}
	name := string(a.Bytes)
	for _, t := range in.Tests {
		if t.Name == name {
			return in.errorf(f.Pos, "there is already a test named %q, at %s", name, t.Pos)
		}
	}
	in.Tests = append(in.Tests, &Test{Name: name, Pos: f.Pos, Body: f.Items[2:]})
	return nil
}

// dropped is the fault for an (err ...) that a body ignores.
func (in *Interp) dropped(n *Node, r *Result) error {
	return in.errorf(n.Pos, "%s returned %s, which was dropped: check it with assert-err, match or unwrap", n.Src, Format(r))
}

// body evaluates forms in order, returning the last one's value. An (err
// ...) from any but the last is a fault: an error is not ignored quietly.
func (in *Interp) body(forms []*Node, env *Env) (Value, error) {
	var v Value = Nil
	for i, f := range forms {
		var err error
		if v, err = in.eval(f, env); err != nil {
			return nil, err
		}
		if r, ok := v.(*Result); ok && !r.Ok && i < len(forms)-1 {
			return nil, in.dropped(f, r)
		}
	}
	return v, nil
}

// Eval evaluates a form in the global environment.
func (in *Interp) Eval(n *Node) (Value, error) { return in.eval(n, in.Globals) }

func (in *Interp) eval(n *Node, env *Env) (Value, error) {
	switch n.Kind {
	case NodeLiteral:
		return n.Lit, nil
	case NodeSymbol:
		if v, ok := env.Lookup(n.Sym); ok {
			return v, nil
		}
		return nil, in.errorf(n.Pos, "%s is not defined", n.Sym)
	}
	if len(n.Items) == 0 {
		if n.Tail != nil {
			return nil, in.errorf(n.Pos, "bad form %s", n.Src)
		}
		return Nil, nil
	}
	if n.Tail != nil {
		return nil, in.errorf(n.Pos, "%s is a dotted pair, which can't be called: quote it to make data", n.Src)
	}
	if sf, ok := specialForms[n.Head()]; ok {
		return sf(in, n, env)
	}
	fv, err := in.eval(n.Items[0], env)
	if err != nil {
		return nil, err
	}
	args := make([]Value, len(n.Items)-1)
	for i, a := range n.Items[1:] {
		if args[i], err = in.eval(a, env); err != nil {
			return nil, err
		}
	}
	return in.call(n, fv, args)
}

func (in *Interp) call(n *Node, fv Value, args []Value) (Value, error) {
	f, ok := fv.(*Func)
	if !ok {
		return nil, in.errorf(n.Pos, "%s is %s %s %s, not a function", n.Items[0].Src, article(TypeName(fv)), TypeName(fv), Format(fv))
	}
	saved := in.pos
	in.pos = n.Pos
	defer func() { in.pos = saved }()
	v, err := in.Apply(f, args)
	if err != nil {
		if _, ok := err.(*Error); !ok {
			err = in.errorf(n.Pos, "%s: %v", f.Name, err)
		}
	}
	return v, err
}

// Apply calls f with args. Builtins call it to call functions they are
// given.
func (in *Interp) Apply(f *Func, args []Value) (Value, error) {
	if in.depth >= maxDepth {
		return nil, in.errorf(in.pos, "calls are nested more than %d deep", maxDepth)
	}
	in.depth++
	defer func() { in.depth-- }()
	if f.Builtin != nil {
		if len(args) < f.Min || f.Max >= 0 && len(args) > f.Max {
			return nil, in.errorf(in.pos, "%s takes %s, not %d: %s", f.Name, arity(f.Min, f.Max), len(args), f.Signature())
		}
		v, err := f.Builtin(in, args)
		if ae, ok := err.(*ArgError); ok {
			// named here, not by the caller: a builtin such as map may be
			// what called f
			where := fmt.Sprintf("argument %d", ae.Arg+1)
			if name := f.ArgName(ae.Arg); name != "" {
				where += ", " + name
			}
			if ae.Item > 0 {
				where += fmt.Sprintf(", item %d", ae.Item)
			}
			return nil, in.errorf(in.pos, "%s: %s: %v", f.Name, where, ae.Err)
		}
		return v, err
	}
	env := NewEnv(f.Env)
	ok, err := in.match(f.Params, List(args...), env, env)
	if err != nil {
		return nil, err
	}
	if !ok {
		name := f.Name
		if name == "" {
			name = "fn"
		}
		return nil, in.errorf(in.pos, "the arguments %s don't fit %s's parameters %s", Format(List(args...)), name, f.Params.Src)
	}
	return in.body(f.Body, env)
}

func arity(min, max int) string {
	switch {
	case max < 0 && min == 1:
		return "at least 1 argument"
	case max < 0:
		return fmt.Sprintf("at least %d arguments", min)
	case min == max && min == 1:
		return "1 argument"
	case min == max:
		return fmt.Sprintf("%d arguments", min)
	}
	return fmt.Sprintf("%d to %d arguments", min, max)
}

func article(s string) string {
	if s != "" && strings.ContainsRune("aeiou", rune(s[0])) {
		return "an"
	}
	return "a"
}

type specialForm func(in *Interp, n *Node, env *Env) (Value, error)

var specialForms map[string]specialForm

func init() {
	specialForms = map[string]specialForm{
		"quote":      (*Interp).quote,
		"quasiquote": (*Interp).quasiquote,
		"unquote": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "%s is outside a quasiquote", n.Src)
		},
		"unquote-splicing": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "%s is outside a quasiquote", n.Src)
		},
		"if":         (*Interp).ifForm,
		"when":       (*Interp).when,
		"cond":       (*Interp).cond,
		"do":         func(in *Interp, n *Node, env *Env) (Value, error) { return in.body(n.Items[1:], env) },
		"and":        (*Interp).and,
		"or":         (*Interp).or,
		"let":        (*Interp).let,
		"fn":         (*Interp).fn,
		"match":      (*Interp).matchForm,
		"assert":     (*Interp).assert,
		"assert-eq":  (*Interp).assertEqual,
		"assert-err": (*Interp).assertErr,
		"cost-of":    (*Interp).costOf,
		"measure":    (*Interp).measure,
		"def": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "def belongs at the top level of a file: use let inside a function or test")
		},
		"test": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "test belongs at the top level of a file")
		},
		"use": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "use belongs at the top level of a file")
		},
		"test-property": func(in *Interp, n *Node, _ *Env) (Value, error) {
			return nil, in.errorf(n.Pos, "test-property belongs at the top level of a file")
		},
	}
}

func (in *Interp) quote(n *Node, _ *Env) (Value, error) {
	if len(n.Items) != 2 {
		return nil, in.errorf(n.Pos, "quote takes one form")
	}
	return datum(n.Items[1]), nil
}

// datum is a form as data: lists become pairs, and symbols the atoms of
// their names, as Chialisp quotes them.
func datum(n *Node) Value {
	switch n.Kind {
	case NodeLiteral:
		return n.Lit
	case NodeSymbol:
		return Atom{Bytes: []byte(n.Sym)}
	}
	var tail Value = Nil
	if n.Tail != nil {
		tail = datum(n.Tail)
	}
	for i := len(n.Items) - 1; i >= 0; i-- {
		tail = &Pair{datum(n.Items[i]), tail}
	}
	return tail
}

func (in *Interp) quasiquote(n *Node, env *Env) (Value, error) {
	if len(n.Items) != 2 {
		return nil, in.errorf(n.Pos, "quasiquote takes one form")
	}
	return in.qq(n.Items[1], env)
}

// qq is a quasiquoted form as data, with ,x replaced by x's value and ,@x
// by the elements of the list x.
func (in *Interp) qq(n *Node, env *Env) (Value, error) {
	switch n.Kind {
	case NodeLiteral, NodeSymbol:
		return datum(n), nil
	}
	if n.Head() == "unquote" {
		if len(n.Items) != 2 {
			return nil, in.errorf(n.Pos, "unquote takes one form")
		}
		return in.eval(n.Items[1], env)
	}
	if n.Head() == "unquote-splicing" {
		return nil, in.errorf(n.Pos, "%s splices into a list: put it inside one", n.Src)
	}
	var tail Value = Nil
	if n.Tail != nil {
		var err error
		if tail, err = in.qq(n.Tail, env); err != nil {
			return nil, err
		}
	}
	for i := len(n.Items) - 1; i >= 0; i-- {
		item := n.Items[i]
		if item.Head() == "unquote-splicing" {
			if len(item.Items) != 2 {
				return nil, in.errorf(item.Pos, "unquote-splicing takes one form")
			}
			v, err := in.eval(item.Items[1], env)
			if err != nil {
				return nil, err
			}
			elems, ok := Items(v)
			if !ok {
				return nil, in.errorf(item.Pos, "%s is %s, not a list to splice", item.Src, Format(v))
			}
			for j := len(elems) - 1; j >= 0; j-- {
				tail = &Pair{elems[j], tail}
			}
			continue
		}
		v, err := in.qq(item, env)
		if err != nil {
			return nil, err
		}
		tail = &Pair{v, tail}
	}
	return tail, nil
}

// condition evaluates n, which must give a Bool.
func (in *Interp) condition(n *Node, env *Env, what string) (bool, error) {
	v, err := in.eval(n, env)
	if err != nil {
		return false, err
	}
	b, ok := v.(Bool)
	if !ok {
		return false, in.errorf(n.Pos, "%s needs #t or #f, and %s is %s: compare it with = or test it with nil?", what, n.Src, Format(v))
	}
	return bool(b), nil
}

func (in *Interp) ifForm(n *Node, env *Env) (Value, error) {
	if len(n.Items) != 4 {
		return nil, in.errorf(n.Pos, "if takes a condition, a then and an else: (if c then else)")
	}
	c, err := in.condition(n.Items[1], env, "if")
	if err != nil {
		return nil, err
	}
	if c {
		return in.eval(n.Items[2], env)
	}
	return in.eval(n.Items[3], env)
}

// when is (when c body...): the body's value if c is #t, and () if it is
// #f.
func (in *Interp) when(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 3 {
		return nil, in.errorf(n.Pos, "when takes a condition and a body: (when c body...)")
	}
	c, err := in.condition(n.Items[1], env, "when")
	if err != nil || !c {
		return Nil, err
	}
	return in.body(n.Items[2:], env)
}

func (in *Interp) cond(n *Node, env *Env) (Value, error) {
	for _, clause := range n.Items[1:] {
		if clause.Kind != NodeList || len(clause.Items) < 2 || clause.Tail != nil {
			return nil, in.errorf(clause.Pos, "a cond clause is (condition body...)")
		}
		test := clause.Items[0]
		if test.Kind == NodeSymbol && test.Sym == "else" {
			return in.body(clause.Items[1:], env)
		}
		c, err := in.condition(test, env, "cond")
		if err != nil {
			return nil, err
		}
		if c {
			return in.body(clause.Items[1:], env)
		}
	}
	return nil, in.errorf(n.Pos, "no cond clause holds: add an else clause")
}

func (in *Interp) and(n *Node, env *Env) (Value, error) {
	for _, a := range n.Items[1:] {
		c, err := in.condition(a, env, "and")
		if err != nil || !c {
			return Bool(false), err
		}
	}
	return Bool(true), nil
}

func (in *Interp) or(n *Node, env *Env) (Value, error) {
	for _, a := range n.Items[1:] {
		c, err := in.condition(a, env, "or")
		if err != nil || c {
			return Bool(c), err
		}
	}
	return Bool(false), nil
}

func (in *Interp) let(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 3 || n.Items[1].Kind != NodeList || n.Items[1].Tail != nil {
		return nil, in.errorf(n.Pos, "let takes bindings and a body: (let ((name value) ...) body...)")
	}
	inner := NewEnv(env)
	for _, b := range n.Items[1].Items {
		if b.Kind != NodeList || len(b.Items) != 2 || b.Tail != nil {
			return nil, in.errorf(b.Pos, "a let binding is (pattern value)")
		}
		v, err := in.eval(b.Items[1], inner)
		if err != nil {
			return nil, err
		}
		next := NewEnv(inner)
		ok, err := in.match(b.Items[0], v, inner, next)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, in.errorf(b.Pos, "%s doesn't fit %s", Format(v), b.Items[0].Src)
		}
		inner = next
	}
	return in.body(n.Items[2:], inner)
}

func (in *Interp) fn(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 3 {
		return nil, in.errorf(n.Pos, "fn takes parameters and a body: (fn (params...) body...)")
	}
	params := n.Items[1]
	if params.Kind == NodeLiteral {
		return nil, in.errorf(params.Pos, "fn's parameters are a list of names or patterns")
	}
	return &Func{Params: params, Body: n.Items[2:], Env: env}, nil
}

func (in *Interp) matchForm(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 3 {
		return nil, in.errorf(n.Pos, "match takes a value and arms: (match value (pattern body...) ...)")
	}
	v, err := in.eval(n.Items[1], env)
	if err != nil {
		return nil, err
	}
	for _, arm := range n.Items[2:] {
		if arm.Kind != NodeList || len(arm.Items) < 2 || arm.Tail != nil {
			return nil, in.errorf(arm.Pos, "a match arm is (pattern body...)")
		}
		inner := NewEnv(env)
		ok, err := in.match(arm.Items[0], v, env, inner)
		if err != nil {
			return nil, err
		}
		if ok {
			return in.body(arm.Items[1:], inner)
		}
	}
	return nil, in.errorf(n.Pos, "no pattern matches %s: add a _ arm", Format(v))
}

func (in *Interp) assert(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 2 || len(n.Items) > 3 {
		return nil, in.errorf(n.Pos, "assert takes a condition and an optional message")
	}
	c, err := in.condition(n.Items[1], env, "assert")
	if err != nil || c {
		return Bool(c), err
	}
	msg := "assertion failed: " + n.Items[1].Src
	if len(n.Items) == 3 {
		m, err := in.eval(n.Items[2], env)
		if err != nil {
			return nil, err
		}
		msg += ": " + Display(m)
	}
	return nil, in.errorf(n.Pos, "%s", msg)
}

func (in *Interp) assertEqual(n *Node, env *Env) (Value, error) {
	if len(n.Items) != 3 {
		return nil, in.errorf(n.Pos, "assert-eq takes the actual value and the expected one")
	}
	actual, err := in.eval(n.Items[1], env)
	if err != nil {
		return nil, err
	}
	expected, err := in.eval(n.Items[2], env)
	if err != nil {
		return nil, err
	}
	if Equal(actual, expected) {
		return Bool(true), nil
	}
	return nil, in.errorf(n.Pos, "assertion failed: %s\n    actual:   %s\n    expected: %s", n.Src, Format(Hinted(actual, expected)), Format(expected))
}

func (in *Interp) assertErr(n *Node, env *Env) (Value, error) {
	if len(n.Items) < 2 || len(n.Items) > 3 {
		return nil, in.errorf(n.Pos, "assert-err takes an expression and an optional pattern for its error")
	}
	v, err := in.eval(n.Items[1], env)
	if err != nil {
		return nil, err
	}
	r, ok := v.(*Result)
	if !ok || r.Ok {
		return nil, in.errorf(n.Pos, "assertion failed: %s\n    expected an (err ...), got %s", n.Src, Format(v))
	}
	if len(n.Items) == 3 {
		ok, err := in.match(n.Items[2], r.Value, env, NewEnv(env))
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, in.errorf(n.Pos, "assertion failed: %s\n    the error %s doesn't match %s", n.Src, Format(r.Value), n.Items[2].Src)
		}
	}
	return Bool(true), nil
}

// match matches v against the pattern p, binding names into binds;
// expressions in the pattern (,x) are evaluated in env.
//
//	_              anything
//	name           anything, bound to name
//	42 "s" 0xab    an atom with the same bytes
//	#t :key        the same Bool or Keyword
//	()             the empty atom
//	(p q)          a list of two elements matching p and q
//	(p q . rest)   a list of at least two, with rest bound to the others
//	(ok p) (err p) a Result
//	'datum         the quoted data
//	,expr          a value equal to expr's
func (in *Interp) match(p *Node, v Value, env, binds *Env) (bool, error) {
	switch p.Kind {
	case NodeLiteral:
		return Equal(p.Lit, v), nil
	case NodeSymbol:
		if p.Sym == "_" {
			return true, nil
		}
		if _, ok := binds.vars[p.Sym]; ok {
			return false, in.errorf(p.Pos, "%s appears twice in the pattern", p.Sym)
		}
		binds.Set(p.Sym, v)
		return true, nil
	}
	switch head := p.Head(); {
	case head == "quote" && len(p.Items) == 2:
		return Equal(datum(p.Items[1]), v), nil
	case head == "unquote" && len(p.Items) == 2:
		want, err := in.eval(p.Items[1], env)
		if err != nil {
			return false, err
		}
		return Equal(want, v), nil
	case (head == "ok" || head == "err") && len(p.Items) == 2 && p.Tail == nil:
		r, ok := v.(*Result)
		if !ok || r.Ok != (head == "ok") {
			return false, nil
		}
		return in.match(p.Items[1], r.Value, env, binds)
	}
	for _, item := range p.Items {
		pair, ok := v.(*Pair)
		if !ok {
			return false, nil
		}
		if ok, err := in.match(item, pair.First, env, binds); !ok || err != nil {
			return false, err
		}
		v = pair.Rest
	}
	if p.Tail != nil {
		return in.match(p.Tail, v, env, binds)
	}
	return IsNil(v), nil
}
