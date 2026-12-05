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
		sb.WriteString("#<" + x.TypeName() + ">")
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
	// as CLVM's tools print data
	switch {
	case len(b) == 0:
		return "()"
	case len(b) > 2:
		if printable(b) {
			return strconv.Quote(string(b))
		}
	default:
		if string(clvm.NumberToBytes(clvm.NumberFromBytes(b))) == string(b) {
			return clvm.NumberFromBytes(b).String()
		}
	}
	return "0x" + hex.EncodeToString(b)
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
