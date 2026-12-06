package lang

import (
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"

	clvm "github.com/synthlike/go-clvm"
)

// Format is v as crisp text: strings quoted, as a test failure shows it.
func Format(v Value) string {
	var sb strings.Builder
	format(&sb, v, true)
	return sb.String()
}

// Display is v as print shows it: an atom hinted as a string is its text,
// without quotes; anything else is as Format gives it.
func Display(v Value) string {
	if a, ok := v.(Atom); ok && a.Hint == HintString && utf8.Valid(a.Bytes) {
		return string(a.Bytes)
	}
	return Format(v)
}

func format(sb *strings.Builder, v Value, quote bool) {
	switch x := v.(type) {
	case Atom:
		sb.WriteString(formatAtom(x))
	case *Pair:
		sb.WriteByte('(')
		format(sb, x.First, quote)
		rest := x.Rest
		for {
			if p, ok := rest.(*Pair); ok {
				sb.WriteByte(' ')
				format(sb, p.First, quote)
				rest = p.Rest
				continue
			}
			if !IsNil(rest) {
				sb.WriteString(" . ")
				format(sb, rest, quote)
			}
			break
		}
		sb.WriteByte(')')
	case Bool:
		if x {
			sb.WriteString("#t")
		} else {
			sb.WriteString("#f")
		}
	case Keyword:
		sb.WriteString(":" + string(x))
	case *Result:
		if x.Ok {
			sb.WriteString("(ok ")
		} else {
			sb.WriteString("(err ")
		}
		format(sb, x.Value, quote)
		sb.WriteByte(')')
	case *Func:
		if x.Name != "" {
			sb.WriteString("#<fn " + x.Name + ">")
		} else {
			sb.WriteString("#<fn>")
		}
	case Object:
		if d, ok := x.(Describer); ok && d.Describe() != "" {
			sb.WriteString("#<" + x.TypeName() + " " + d.Describe() + ">")
		} else {
			sb.WriteString("#<" + x.TypeName() + ">")
		}
	default:
		sb.WriteString("#<?>")
	}
}

func formatAtom(a Atom) string {
	b := a.Bytes
	switch a.Hint {
	case HintInt:
		return a.Number().String()
	case HintBytes:
		if len(b) == 0 {
			return "()"
		}
		return "0x" + hex.EncodeToString(b)
	case HintString:
		if printable(b) || len(b) == 0 {
			return strconv.Quote(string(b))
		}
		return "0x" + hex.EncodeToString(b)
	}
	// as CLVM's tools print data, except that canonical numbers of up to
	// 8 bytes, which hold any amount, print as numbers, not only those of
	// up to 2
	switch {
	case len(b) == 0:
		return "()"
	case len(b) > 2 && printable(b):
		return strconv.Quote(string(b))
	case len(b) <= 8 && canonical(b):
		return clvm.NumberFromBytes(b).String()
	}
	return "0x" + hex.EncodeToString(b)
}

// canonical reports whether b is a number's shortest encoding.
func canonical(b []byte) bool {
	return string(clvm.NumberToBytes(clvm.NumberFromBytes(b))) == string(b)
}

// Hinted is v with the hints of like where their shapes agree: so a
// failure prints the actual value the way the expected one was written,
// an amount as a number on both sides. An int hint is taken only by a
// canonical atom of up to 8 bytes, so a hash where a number was expected
// stays hex.
func Hinted(v, like Value) Value {
	switch x := v.(type) {
	case Atom:
		l, ok := like.(Atom)
		if !ok || x.Hint != HintNone || l.Hint == HintNone {
			return x
		}
		if l.Hint == HintInt && (len(x.Bytes) > 8 || !canonical(x.Bytes)) {
			return x
		}
		x.Hint = l.Hint
		return x
	case *Pair:
		l, ok := like.(*Pair)
		if !ok {
			return x
		}
		return &Pair{First: Hinted(x.First, l.First), Rest: Hinted(x.Rest, l.Rest)}
	case *Result:
		l, ok := like.(*Result)
		if !ok {
			return x
		}
		return &Result{Ok: x.Ok, Value: Hinted(x.Value, l.Value)}
	}
	return v
}

// printable reports whether b is text without control characters.
func printable(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return false
		}
	}
	return true
}
