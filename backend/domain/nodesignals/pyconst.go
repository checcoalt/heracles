package nodesignals

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrConstantMissing reports a script that does not assign one of the
// signal constants asked for.
var ErrConstantMissing = errors.New("signal constant missing")

// ScriptError is a script whose signal constants cannot be read: its file,
// the 1-based line of the offending token, and why.
type ScriptError struct {
	File   string
	Line   int
	Reason string
}

// Error returns "file:line: reason".
func (e *ScriptError) Error() string {
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Reason)
}

// ScriptConstants reads the module-level constants names from a Python
// script without running it, and returns their values by name. Only the lines
// that assign them at column zero are read: each constant must be assigned
// once, to a parenthesized tuple or a list of plain string literals
// (optionally annotated, as in NAME: tuple[str, ...] = (...)). One assigned
// any other way, or twice, is a *ScriptError naming the file and line; one
// never assigned is ErrConstantMissing, naming it. A constant the script
// changes later is caught by node-runner, which compares it with the wiring.
func ScriptConstants(src []byte, file string, names ...string) (map[string][]string, error) {
	if !utf8.Valid(src) {
		return nil, &ScriptError{File: file, Line: 1, Reason: "the script is not UTF-8"}
	}
	text := string(src)
	found := make(map[string][]string, len(names))
	for _, name := range names {
		starts := assignments(text, name)
		if len(starts) == 0 {
			return nil, fmt.Errorf("%s: %w: %s", file, ErrConstantMissing, name)
		}
		line := func(i int) int { return 1 + strings.Count(text[:starts[i]], "\n") }
		if len(starts) > 1 {
			return nil, &ScriptError{File: file, Line: line(1), Reason: fmt.Sprintf("%s is assigned again (first at line %d); assign it once", name, line(0))}
		}
		r := &literalReader{file: file, name: name, src: text, pos: starts[0], line: line(0)}
		values, err := r.sequence()
		if err != nil {
			return nil, err
		}
		found[name] = values
	}
	return found, nil
}

// assignments returns where the value of each assignment to name at column
// zero of src starts.
func assignments(src, name string) []int {
	var starts []int
	for _, m := range regexp.MustCompile(`(?m)^`+name+`[ \t]*(?::[^=\n]*)?=`).FindAllStringIndex(src, -1) {
		// NAME == ... compares
		if !strings.HasPrefix(src[m[1]:], "=") {
			starts = append(starts, m[1])
		}
	}
	return starts
}

// literalReader reads the value of the constant name from pos, at the 1-based
// line of file.
type literalReader struct {
	file, name string
	src        string
	pos, line  int
}

// refuse returns a *ScriptError about the constant at the reader's line.
func (r *literalReader) refuse(reason string) error {
	return r.errorf("%s %s", r.name, reason)
}

// errorf returns a *ScriptError at the reader's line.
func (r *literalReader) errorf(format string, args ...any) error {
	return &ScriptError{File: r.file, Line: r.line, Reason: fmt.Sprintf(format, args...)}
}

// sequence reads a parenthesized tuple or a list of plain string literals,
// adjacent literals concatenated, then the end of its line.
func (r *literalReader) sequence() ([]string, error) {
	r.skip(false)
	closer, ok := map[string]string{"(": ")", "[": "]"}[r.peek()]
	if !ok {
		return nil, r.refuse("must be a parenthesized tuple or a list of string literals")
	}
	opened := *r
	r.pos++
	var values []string
	commas := 0
	for r.skip(true); r.peek() != closer; r.skip(true) {
		value, err := r.strings()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		if r.peek() == closer {
			break
		}
		if r.peek() != "," {
			return nil, r.refuse("must separate its string literals with commas")
		}
		r.pos++
		commas++
	}
	r.pos++
	// ("a") is a string, not a tuple
	if closer == ")" && len(values) == 1 && commas == 0 {
		return nil, opened.refuse("is a parenthesized string, not a tuple: add a trailing comma")
	}
	r.skip(false)
	if next := r.peek(); next != "" && next != "\n" {
		return nil, r.refuse("must end its line after the literal")
	}
	return values, nil
}

// peek returns the character at the reader, empty at the end of the script.
func (r *literalReader) peek() string {
	_, size := utf8.DecodeRuneInString(r.src[r.pos:])
	return r.src[r.pos : r.pos+size]
}

// blank matches what separates tokens on one logical line, and anywhere
// inside brackets.
var (
	blank         = regexp.MustCompile(`^(?:[ \t\r\f]|\\\r?\n|#[^\n]*)+`)
	blankInBraces = regexp.MustCompile(`^(?:\s|\\\r?\n|#[^\n]*)+`)
)

// skip moves past blanks, comments and line continuations, and past line ends
// too inside brackets.
func (r *literalReader) skip(brackets bool) {
	re := blank
	if brackets {
		re = blankInBraces
	}
	skipped := re.FindString(r.src[r.pos:])
	r.pos += len(skipped)
	r.line += strings.Count(skipped, "\n")
}

// stringStart matches the prefix and opening quotes of a string literal, and
// word a name or a number.
var (
	stringStart = regexp.MustCompile(`^([A-Za-z]{0,2})("""|\'\'\'|"|\')`)
	word        = regexp.MustCompile(`^[\pL\pN_]+`)
)

// strings reads a string literal and every adjacent one, and returns their
// joined value; f-strings, bytes and anything else are refused.
func (r *literalReader) strings() (string, error) {
	var b strings.Builder
	open := stringStart.FindStringSubmatch(r.src[r.pos:])
	if open == nil {
		found := word.FindString(r.src[r.pos:])
		if found == "" {
			found = r.peek()
		}
		return "", r.refuse(fmt.Sprintf("holds %q: only string literals are allowed", found))
	}
	for ; open != nil; open = stringStart.FindStringSubmatch(r.src[r.pos:]) {
		prefix := strings.ToLower(open[1])
		if prefix != "" && prefix != "r" && prefix != "u" {
			return "", r.refuse(fmt.Sprintf("holds a string with prefix %q, such as an f-string or bytes: only plain string literals are allowed", open[1]))
		}
		r.pos += len(open[0])
		if err := r.str(&b, open[2], prefix == "r"); err != nil {
			return "", err
		}
		r.skip(true)
	}
	return b.String(), nil
}

// str reads a string's content into b up to its closing quotes.
func (r *literalReader) str(b *strings.Builder, quotes string, raw bool) error {
	unterminated := r.errorf("unterminated string literal")
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		switch {
		case strings.HasPrefix(r.src[r.pos:], quotes):
			r.pos += len(quotes)
			return nil
		case c == '\n' && len(quotes) == 1:
			return unterminated
		case c == '\\':
			if err := r.escape(b, raw); err != nil {
				return err
			}
		default:
			if c == '\n' {
				r.line++
			}
			b.WriteByte(c)
			r.pos++
		}
	}
	return unterminated
}

// simpleEscapes maps the single-character escapes to their values.
var simpleEscapes = map[byte]string{'\\': "\\", '\'': "'", '"': "\"", 'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v"}

// escape reads the escape sequence at r.pos into b: kept verbatim in a raw
// string (where it still cannot end the literal), decoded otherwise. \N{...}
// is refused, since resolving a character name needs Python's database.
func (r *literalReader) escape(b *strings.Builder, raw bool) error {
	if r.pos+1 >= len(r.src) {
		return r.errorf("unterminated string literal")
	}
	c := r.src[r.pos+1]
	if c == '\n' {
		r.line++
		r.pos += 2
		if raw {
			b.WriteString("\\\n")
		}
		return nil
	}
	if raw {
		b.WriteByte('\\')
		b.WriteByte(c)
		r.pos += 2
		return nil
	}
	if v, ok := simpleEscapes[c]; ok {
		b.WriteString(v)
		r.pos += 2
		return nil
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}
	switch {
	case digits[c] > 0:
		return r.hexEscape(b, digits[c])
	case c >= '0' && c <= '7':
		end := r.pos + 1
		for end < len(r.src) && end < r.pos+4 && r.src[end] >= '0' && r.src[end] <= '7' {
			end++
		}
		n, _ := strconv.ParseUint(r.src[r.pos+1:end], 8, 32)
		b.WriteRune(rune(n)) // #nosec G115 -- at most three octal digits, so n <= 0o777.
		r.pos = end
		return nil
	case c == 'N':
		return r.errorf("\\N{...} escapes are not supported in a signal name")
	}
	// Python keeps an unknown escape as it is
	b.WriteByte('\\')
	r.pos++
	return nil
}

// hexEscape decodes \x, \u or \U with n hex digits into b.
func (r *literalReader) hexEscape(b *strings.Builder, n int) error {
	start := r.pos + 2
	if start+n > len(r.src) {
		return r.errorf("truncated \\%c escape", r.src[r.pos+1])
	}
	v, err := strconv.ParseUint(r.src[start:start+n], 16, 32)
	if err != nil || v > utf8.MaxRune {
		return r.errorf("invalid \\%c escape", r.src[r.pos+1])
	}
	b.WriteRune(rune(v))
	r.pos = start + n
	return nil
}
