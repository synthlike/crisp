package lang

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"
)

// NodeKind is the kind of a Node.
type NodeKind uint8

const (
	NodeList NodeKind = iota
	NodeSymbol
	NodeLiteral
)

// Node is a form as read: a list, a symbol or a literal value.
type Node struct {
	Kind NodeKind
	Pos  Pos
	// Src is the form's source text.
	Src string
	// Items are a list's elements, and Tail the part after a dot, as in
	// (a b . rest).
	Items []*Node
	Tail  *Node
	Sym   string
	// Lit is a literal: an Atom, Bool or Keyword.
	Lit Value
}

// Head is the symbol a list starts with, or "".
func (n *Node) Head() string {
	if n.Kind == NodeList && len(n.Items) > 0 && n.Items[0].Kind == NodeSymbol {
		return n.Items[0].Sym
	}
	return ""
}

// mojosPerXCH is the number of mojos in one XCH.
var mojosPerXCH = big.NewInt(1_000_000_000_000)

// Read reads the forms of a source file.
func Read(file, src string) ([]*Node, error) {
	r := &reader{file: file, src: src, line: 1, col: 1}
	var forms []*Node
	for {
		r.skipSpace()
		if r.eof() {
			return forms, nil
		}
		n, err := r.form()
		if err != nil {
			return nil, err
		}
		forms = append(forms, n)
	}
}

type reader struct {
	file      string
	src       string
	i         int
	line, col int
}

func (r *reader) eof() bool { return r.i >= len(r.src) }

func (r *reader) pos() Pos { return Pos{File: r.file, Line: r.line, Col: r.col} }

func (r *reader) peek() rune {
	c, _ := utf8.DecodeRuneInString(r.src[r.i:])
	return c
}

func (r *reader) next() rune {
	c, size := utf8.DecodeRuneInString(r.src[r.i:])
	r.i += size
	if c == '\n' {
		r.line, r.col = r.line+1, 1
	} else {
		r.col++
	}
	return c
}

func (r *reader) errorf(p Pos, format string, args ...any) error {
	return &Error{Pos: p, Msg: fmt.Sprintf(format, args...)}
}

func (r *reader) skipSpace() {
	for !r.eof() {
		switch c := r.peek(); {
		case c == ';':
			for !r.eof() && r.peek() != '\n' {
				r.next()
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			r.next()
		default:
			return
		}
	}
}

// delimiter reports whether c ends a token.
func delimiter(c rune) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '(', ')', '[', ']', '"', ';', '\'', '`', ',':
		return true
	}
	return false
}

var closer = map[rune]rune{'(': ')', '[': ']'}

func (r *reader) form() (*Node, error) {
	start, p := r.i, r.pos()
	n, err := r.formAt(p)
	if err != nil {
		return nil, err
	}
	n.Pos, n.Src = p, r.src[start:r.i]
	return n, nil
}

func (r *reader) formAt(p Pos) (*Node, error) {
	switch c := r.peek(); c {
	case '(', '[':
		return r.list()
	case ')', ']':
		return nil, r.errorf(p, "unexpected %q", c)
	case '\'', '`', ',':
		r.next()
		name := map[rune]string{'\'': "quote", '`': "quasiquote", ',': "unquote"}[c]
		if c == ',' && !r.eof() && r.peek() == '@' {
			r.next()
			name = "unquote-splicing"
		}
		r.skipSpace()
		if r.eof() {
			return nil, r.errorf(p, "%q is not followed by a form", c)
		}
		inner, err := r.form()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: NodeList, Items: []*Node{{Kind: NodeSymbol, Pos: p, Src: string(c), Sym: name}, inner}}, nil
	case '"':
		s, err := r.str()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: NodeLiteral, Lit: String(s)}, nil
	}
	tok := r.token()
	return r.atom(p, tok)
}

func (r *reader) list() (*Node, error) {
	p := r.pos()
	end := closer[r.next()]
	n := &Node{Kind: NodeList}
	for {
		r.skipSpace()
		if r.eof() {
			return nil, r.errorf(p, "this list is not closed")
		}
		c := r.peek()
		if c == ')' || c == ']' {
			if c != end {
				return nil, r.errorf(r.pos(), "%q closes a list opened with %q", c, map[rune]rune{')': '(', ']': '['}[end])
			}
			r.next()
			return n, nil
		}
		if c == '.' && r.i+1 < len(r.src) && delimiter(rune(r.src[r.i+1])) {
			dot := r.pos()
			r.next()
			if len(n.Items) == 0 {
				return nil, r.errorf(dot, "a dot needs a form before it")
			}
			r.skipSpace()
			if r.eof() {
				return nil, r.errorf(p, "this list is not closed")
			}
			tail, err := r.form()
			if err != nil {
				return nil, err
			}
			n.Tail = tail
			r.skipSpace()
			if r.eof() || r.peek() != end {
				return nil, r.errorf(dot, "a dot must be followed by one form and the end of the list")
			}
			r.next()
			return n, nil
		}
		item, err := r.form()
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, item)
	}
}

func (r *reader) str() (string, error) {
	p := r.pos()
	r.next()
	var sb strings.Builder
	for {
		if r.eof() {
			return "", r.errorf(p, "this string is not closed")
		}
		c := r.next()
		switch c {
		case '"':
			return sb.String(), nil
		case '\\':
			if r.eof() {
				return "", r.errorf(p, "this string is not closed")
			}
			e := r.next()
			switch e {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case '"', '\\':
				sb.WriteRune(e)
			default:
				return "", r.errorf(p, "unknown escape \\%c", e)
			}
		default:
			sb.WriteRune(c)
		}
	}
}

func (r *reader) token() string {
	start := r.i
	for !r.eof() && !delimiter(r.peek()) {
		r.next()
	}
	return r.src[start:r.i]
}

func (r *reader) atom(p Pos, tok string) (*Node, error) {
	lit := func(v Value) (*Node, error) { return &Node{Kind: NodeLiteral, Lit: v}, nil }
	switch {
	case tok == "":
		return nil, r.errorf(p, "unexpected %q", r.peek())
	case tok == "#t":
		return lit(Bool(true))
	case tok == "#f":
		return lit(Bool(false))
	case tok[0] == '#':
		return nil, r.errorf(p, "unknown literal %s: booleans are #t and #f", tok)
	case tok[0] == ':' && len(tok) > 1:
		return lit(Keyword(tok[1:]))
	case strings.HasPrefix(tok, "0x") || strings.HasPrefix(tok, "0X"):
		h := tok[2:]
		if len(h)%2 == 1 {
			h = "0" + h
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			return nil, r.errorf(p, "%s is not hex", tok)
		}
		return lit(Bytes(b))
	case isNumber(tok):
		n, err := number(tok)
		if err != nil {
			return nil, r.errorf(p, "%s: %v", tok, err)
		}
		return lit(Int(n))
	}
	return &Node{Kind: NodeSymbol, Sym: tok}, nil
}

// isNumber reports whether tok looks like a number: digits, with an
// optional sign, underscores, and an xch suffix.
func isNumber(tok string) bool {
	t := strings.TrimPrefix(strings.TrimPrefix(tok, "-"), "+")
	return t != "" && t[0] >= '0' && t[0] <= '9'
}

// number reads 1_000, -5 or 1.5xch (in mojos).
func number(tok string) (*big.Int, error) {
	t := strings.ReplaceAll(tok, "_", "")
	if s, ok := strings.CutSuffix(t, "xch"); ok {
		r, ok := new(big.Rat).SetString(s)
		if !ok {
			return nil, fmt.Errorf("not an amount of XCH")
		}
		r.Mul(r, new(big.Rat).SetInt(mojosPerXCH))
		if !r.IsInt() {
			return nil, fmt.Errorf("an amount of XCH has at most 12 decimals")
		}
		return r.Num(), nil
	}
	n, ok := new(big.Int).SetString(t, 10)
	if !ok {
		return nil, fmt.Errorf("not a number")
	}
	return n, nil
}
