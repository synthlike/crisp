// Package lang is crisp's lisp: its reader, values, printer and
// evaluator, with the core functions. The Chia functions are in package
// lib.
//
// crisp's data is CLVM's: an Atom is bytes, and a *Pair holds two values.
// Lists end in the empty atom, which is also 0 and "", as in CLVM. Around
// the data are values that never reach CLVM: Bool, Keyword, *Result,
// *Func and host objects such as a simulator.
package lang

import (
	"bytes"
	"fmt"
	"math/big"

	clvm "github.com/synthlike/go-clvm"
)

// Value is a crisp value: Atom, *Pair, Bool, Keyword, *Result, *Func or
// Object.
type Value any

// Hint says how an atom prints. It is not part of the value: atoms are
// equal when their bytes are.
type Hint uint8

const (
	// HintNone prints an atom as CLVM's tools do: a number if it is
	// short and canonical, a string if it is printable, else hex.
	HintNone Hint = iota
	HintInt
	HintBytes
	HintString
)

// Atom is CLVM's atom: bytes, read as a signed big-endian number where a
// number is wanted.
type Atom struct {
	Bytes []byte
	Hint  Hint
}

// Nil is the empty atom: (), 0 and "".
var Nil = Atom{}

// Pair is CLVM's pair. A list is a chain of pairs ending in Nil.
type Pair struct {
	First, Rest Value
}

// Bool is #t or #f. Conditions take a Bool: no other value is true or
// false.
type Bool bool

// Keyword is :name, a value that stands for itself.
type Keyword string

// Result is (ok value) or (err value): how a function reports an outcome
// a test may expect, such as a puzzle raising.
type Result struct {
	Ok    bool
	Value Value
}

// Object is a host value, such as a simulator or a secret key.
type Object interface {
	TypeName() string
}

// Describer is an Object that says which one it is, as it prints:
// #<type description>.
type Describer interface {
	Describe() string
}

// Int is the atom of n, printed as a number.
func Int(n *big.Int) Atom { return Atom{Bytes: clvm.NumberToBytes(n), Hint: HintInt} }

// Int64 is the atom of n, printed as a number.
func Int64(n int64) Atom { return Int(big.NewInt(n)) }

// Bytes is the atom of b, printed as hex.
func Bytes(b []byte) Atom { return Atom{Bytes: b, Hint: HintBytes} }

// String is the atom of s's bytes, printed as a string.
func String(s string) Atom { return Atom{Bytes: []byte(s), Hint: HintString} }

// Number is the atom read as a signed number.
func (a Atom) Number() *big.Int { return clvm.NumberFromBytes(a.Bytes) }

// IsNil reports whether a is the empty atom.
func (a Atom) IsNil() bool { return len(a.Bytes) == 0 }

// List is the list of vs.
func List(vs ...Value) Value {
	var l Value = Nil
	for i := len(vs) - 1; i >= 0; i-- {
		l = &Pair{vs[i], l}
	}
	return l
}

// IsNil reports whether v is the empty atom.
func IsNil(v Value) bool {
	a, ok := v.(Atom)
	return ok && a.IsNil()
}

// Items is the elements of the list v; false if v is not a list ending in
// the empty atom.
func Items(v Value) ([]Value, bool) {
	var items []Value
	for {
		switch x := v.(type) {
		case *Pair:
			items = append(items, x.First)
			v = x.Rest
		case Atom:
			return items, x.IsNil()
		default:
			return nil, false
		}
	}
}

// Equal reports whether a and b are the same value: atoms with the same
// bytes, whatever their hints, and pairs whose parts are equal.
func Equal(a, b Value) bool {
	for {
		switch x := a.(type) {
		case Atom:
			y, ok := b.(Atom)
			return ok && bytes.Equal(x.Bytes, y.Bytes)
		case *Pair:
			y, ok := b.(*Pair)
			if !ok {
				return false
			}
			if !Equal(x.First, y.First) {
				return false
			}
			a, b = x.Rest, y.Rest
		case Bool, Keyword:
			return a == b
		case *Result:
			y, ok := b.(*Result)
			if !ok || x.Ok != y.Ok {
				return false
			}
			a, b = x.Value, y.Value
		default:
			return a == b
		}
	}
}

// TypeName names v's type, for errors.
func TypeName(v Value) string {
	switch x := v.(type) {
	case Atom:
		if x.IsNil() {
			return "nil"
		}
		return "atom"
	case *Pair:
		return "pair"
	case Bool:
		return "bool"
	case Keyword:
		return "keyword"
	case *Result:
		return "result"
	case *Func:
		return "function"
	case Object:
		return x.TypeName()
	}
	return fmt.Sprintf("%T", v)
}

// Error is a fault: a failure that stops the evaluation, with where it
// happened.
type Error struct {
	Pos Pos
	Msg string
}

func (e *Error) Error() string {
	if e.Pos.File == "" {
		return e.Msg
	}
	return e.Pos.String() + ": " + e.Msg
}

// Pos is a position in a source file.
type Pos struct {
	File      string
	Line, Col int
}

func (p Pos) String() string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col) }
