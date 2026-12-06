// Package format lays out crisp source, as crisp fmt does.
//
// It only indents: line breaks, comments and everything within a line
// are kept as written, so formatting can't change what a file means.
// Each line is indented by the list it continues:
//
//   - in a body form, such as def, test, let, fn or match, the body is
//     indented 2 from the form's paren, and the arguments before it, its
//     name or bindings, 4 when they start a line;
//   - in a call, a line lines up with the call's first argument, if that
//     is on the call's first line, or else is indented 2 from the paren;
//   - in a list that doesn't start with a name, such as let's bindings
//     or a cond clause (else included), a line lines up with the first
//     item.
//
// A line that starts with ) lines up with its (. Trailing spaces go,
// runs of blank lines become one, and the file ends with one newline.
// Lines that continue a string are left as they are.
package format

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// bodyForms are the forms with a body, and how many arguments come
// before it.
var bodyForms = map[string]int{
	"def": 1, "test": 1, "test-property": 2, "let": 1, "fn": 1, "match": 1, "do": 0, "when": 1,
}

// list is an open list, as the formatter goes through the source.
type list struct {
	col   int    // the column of its (, from 0
	line  int    // the line of its (
	head  string // its first item, if a name
	named bool   // whether its first item is a name
	items int    // the items started so far
	// argCol is the column of its second item, if that is on the line of
	// the (; -1 if not
	argCol int
	// extra counts the arguments before a body that options add, as
	// test-property's :runs n does
	extra int
}

// indent is the indent of a line that starts the next item of l.
func (l *list) indent() int {
	if l.items == 0 {
		return l.col + 1
	}
	if n, ok := bodyForms[l.head]; ok && l.named {
		if l.items <= n+l.extra {
			return l.col + 4
		}
		return l.col + 2
	}
	if l.named {
		if l.argCol >= 0 {
			return l.argCol
		}
		return l.col + 2
	}
	return l.col + 1
}

// Source is src laid out. It is an error if src's parens don't balance
// or a string isn't closed: such a file is left as it is.
func Source(src string) (string, error) {
	var out strings.Builder
	var stack []*list
	inString := false
	blank := 0 // blank lines held back
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for n, raw := range lines {
		var text string
		var col int // the output column of text's start
		if inString {
			text = raw
		} else {
			text = strings.TrimLeft(raw, " \t")
			if strings.TrimSpace(text) == "" {
				blank++
				continue
			}
			switch {
			case strings.HasPrefix(text, ")") && len(stack) > 0:
				col = stack[len(stack)-1].col
			case len(stack) > 0:
				col = stack[len(stack)-1].indent()
			}
		}
		if blank > 0 && out.Len() > 0 {
			out.WriteString("\n")
		}
		blank = 0
		// go through the line, opening and closing lists
		c := col
		pending := false // a quote prefix waits for its item
		for i := 0; i < len(text); {
			r, size := utf8.DecodeRuneInString(text[i:])
			if inString {
				switch r {
				case '\\':
					i += size
					if i < len(text) {
						_, s := utf8.DecodeRuneInString(text[i:])
						i += s
						c++
					}
				case '"':
					inString = false
				}
				i += size
				c++
				continue
			}
			start := func(isName bool, name string) {
				if pending {
					pending = false
					return
				}
				if len(stack) == 0 {
					return
				}
				l := stack[len(stack)-1]
				switch l.items {
				case 0:
					l.named, l.head = isName && name != "else", name
				case 1:
					if n == l.line {
						l.argCol = c
					}
				case 2:
					if l.head == "test-property" && strings.HasPrefix(name, ":") {
						l.extra = 2
					}
				}
				l.items++
			}
			switch {
			case r == ';':
				i = len(text)
				continue
			case r == ' ' || r == '\t':
			case r == '(':
				start(false, "")
				stack = append(stack, &list{col: c, line: n, argCol: -1})
			case r == ')':
				if len(stack) == 0 {
					return "", fmt.Errorf("line %d: a ) with no (", n+1)
				}
				stack = stack[:len(stack)-1]
			case r == '"':
				start(false, "")
				inString = true
			case r == '\'' || r == '`' || r == ',':
				start(false, "")
				pending = true
				if r == ',' && strings.HasPrefix(text[i+size:], "@") {
					i++
					c++
				}
			default:
				j := i
				for j < len(text) && !strings.ContainsRune(" \t()\";", rune(text[j])) {
					j++
				}
				start(true, text[i:j])
				c += utf8.RuneCountInString(text[i:j])
				i = j
				continue
			}
			i += size
			c++
		}
		line := strings.Repeat(" ", col) + text
		if !inString {
			line = strings.TrimRight(line, " \t")
		}
		out.WriteString(line)
		if n < len(lines)-1 || inString {
			out.WriteString("\n")
		}
	}
	if inString {
		return "", fmt.Errorf("a string isn't closed")
	}
	if len(stack) > 0 {
		return "", fmt.Errorf("line %d: a ( that isn't closed", stack[len(stack)-1].line+1)
	}
	s := strings.TrimRight(out.String(), "\n")
	if s == "" {
		return "", nil
	}
	return s + "\n", nil
}
