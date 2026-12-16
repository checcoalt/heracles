package nodesignals

import (
	"errors"
	"fmt"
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

// tokenKind is the lexical class of a Python token, as far as the constant
// reader distinguishes them.
type tokenKind int

const (
	tokName tokenKind = iota + 1
	tokString
	tokOp
	tokNewline
	tokEOF
)

// token is one Python token: its kind, its text (an operator, a name, or a
// string's decoded value), its line and the column of a logical line's
// first token. A string token also carries its prefix, lower case.
type token struct {
	kind   tokenKind
	text   string
	prefix string
	line   int
	col    int
	first  bool
}

// lexer tokenizes the subset of Python the constant reader needs: names,
// numbers (as names), strings of every quoting and prefix, operators,
// comments, explicit and implicit line continuations, and f-strings with
// nested expressions, which it skips.
type lexer struct {
	file  string
	src   string
	pos   int
	line  int
	depth int
	// lineStart is set until the first token of a logical line is read.
	lineStart bool
	col       int
}

// ScriptConstants reads the module-level constants names from a Python
// script without running it: each must be assigned exactly once, at column
// zero, to a parenthesized tuple or a list of plain string literals
// (optionally annotated, as in NAME: tuple[str, ...] = (...)). It returns
// the values by name. A constant assigned any other way, twice, or in an
// indented block is a *ScriptError naming the file and line; one never
// assigned is ErrConstantMissing, naming it.
func ScriptConstants(src []byte, file string, names ...string) (map[string][]string, error) {
	if !utf8.Valid(src) {
		return nil, &ScriptError{File: file, Line: 1, Reason: "the script is not UTF-8"}
	}
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	lx := &lexer{file: file, src: string(src), line: 1, lineStart: true}
	found := map[string][]string{}
	where := map[string]int{}
	for {
		tok, err := lx.next()
		if err != nil {
			return nil, err
		}
		if tok.kind == tokEOF {
			break
		}
		if !tok.first || tok.kind != tokName || !wanted[tok.text] {
			continue
		}
		values, assigned, err := lx.assignment(tok)
		if err != nil {
			return nil, err
		}
		if !assigned {
			continue
		}
		if prev, dup := where[tok.text]; dup {
			return nil, &ScriptError{File: file, Line: tok.line, Reason: fmt.Sprintf("%s is assigned again (first at line %d); assign it once", tok.text, prev)}
		}
		found[tok.text], where[tok.text] = values, tok.line
	}
	for _, n := range names {
		if _, ok := found[n]; !ok {
			return nil, fmt.Errorf("%s: %w: %s", file, ErrConstantMissing, n)
		}
	}
	return found, nil
}

// assignment reads what follows name at the start of a logical line. It
// returns assigned false when the line does not bind name (a call such as
// NAME.append is still refused, since it changes the constant); otherwise
// the literal's values, or a *ScriptError for any binding that is not one
// literal assignment at column zero.
func (lx *lexer) assignment(name token) ([]string, bool, error) {
	refuse := func(line int, reason string) ([]string, bool, error) {
		return nil, true, &ScriptError{File: lx.file, Line: line, Reason: name.text + " " + reason}
	}
	tok, err := lx.next()
	if err != nil {
		return nil, false, err
	}
	switch {
	case tok.kind == tokOp && tok.text == ":":
		// An annotation: skip it to the "=" at bracket depth zero
		if tok, err = lx.skipAnnotation(); err != nil {
			return nil, false, err
		}
		if tok.kind != tokOp || tok.text != "=" {
			return refuse(name.line, "is annotated without a value; assign it a tuple or list of string literals")
		}
	case tok.kind == tokOp && tok.text == "=":
	case tok.kind == tokOp && rebinding[tok.text]:
		return refuse(name.line, "must be assigned once, as NAME = (...) or NAME = [...], not unpacked, changed or augmented")
	default:
		return nil, false, nil
	}
	if name.col != 0 {
		return refuse(name.line, "must be assigned at module level, not in an indented block")
	}
	values, err := lx.literal(name)
	if err != nil {
		return nil, true, err
	}
	return values, true, nil
}

// rebinding are the operators that, right after a constant's name at the
// start of a line, unpack, change or augment it.
var rebinding = map[string]bool{
	",": true, ".": true, "[": true, ":=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true,
	"&=": true, "|=": true, "^=": true, "@=": true, "**=": true, "//=": true, ">>=": true, "<<=": true,
}

// skipAnnotation consumes an annotation up to the "=" or the end of the
// logical line at bracket depth zero and returns that token.
func (lx *lexer) skipAnnotation() (token, error) {
	base := lx.depth
	for {
		tok, err := lx.next()
		if err != nil {
			return token{}, err
		}
		if tok.kind == tokNewline || tok.kind == tokEOF {
			return tok, nil
		}
		if tok.kind == tokOp && tok.text == "=" && lx.depth == base {
			return tok, nil
		}
	}
}

// literal reads a parenthesized tuple or a list of plain string literals,
// adjacent literals concatenated, then the end of the logical line.
func (lx *lexer) literal(name token) ([]string, error) {
	fail := func(line int, reason string) error {
		return &ScriptError{File: lx.file, Line: line, Reason: name.text + " " + reason}
	}
	open, err := lx.next()
	if err != nil {
		return nil, err
	}
	if open.kind != tokOp || (open.text != "(" && open.text != "[") {
		return nil, fail(open.line, "must be a parenthesized tuple or a list of string literals")
	}
	closer := map[string]string{"(": ")", "[": "]"}[open.text]
	var values []string
	commas := 0
	for {
		tok, err := lx.next()
		if err != nil {
			return nil, err
		}
		if tok.kind == tokOp && tok.text == closer {
			break
		}
		if tok.kind != tokString {
			return nil, fail(tok.line, fmt.Sprintf("holds %q: only string literals are allowed", tok.text))
		}
		value, tok, err := lx.concatenated(name, tok)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		if tok.kind == tokOp && tok.text == closer {
			break
		}
		if tok.kind != tokOp || tok.text != "," {
			return nil, fail(tok.line, "must separate its string literals with commas")
		}
		commas++
	}
	// ("a") is a string, not a tuple
	if open.text == "(" && len(values) == 1 && commas == 0 {
		return nil, fail(open.line, "is a parenthesized string, not a tuple: add a trailing comma")
	}
	end, err := lx.next()
	if err != nil {
		return nil, err
	}
	if end.kind != tokNewline && end.kind != tokEOF {
		return nil, fail(end.line, "must end its line after the literal")
	}
	return values, nil
}

// concatenated reads first and every adjacent string literal after it,
// refusing f-strings and bytes, and returns their joined value and the
// token that follows.
func (lx *lexer) concatenated(name token, first token) (string, token, error) {
	var b strings.Builder
	tok := first
	for tok.kind == tokString {
		if strings.ContainsAny(tok.prefix, "fb") {
			return "", token{}, &ScriptError{File: lx.file, Line: tok.line, Reason: name.text + " holds an f-string or bytes literal: only plain string literals are allowed"}
		}
		b.WriteString(tok.text)
		var err error
		if tok, err = lx.next(); err != nil {
			return "", token{}, err
		}
	}
	return b.String(), tok, nil
}

// errorf returns a *ScriptError at the lexer's current line.
func (lx *lexer) errorf(format string, args ...any) error {
	return &ScriptError{File: lx.file, Line: lx.line, Reason: fmt.Sprintf(format, args...)}
}

// next returns the next token, skipping blanks, comments and continuations;
// a NEWLINE token ends each logical line outside brackets.
func (lx *lexer) next() (token, error) {
	for lx.pos < len(lx.src) {
		switch lx.src[lx.pos] {
		case '\n':
			lx.pos++
			lx.line++
			if lx.depth > 0 || lx.lineStart {
				lx.col = 0
				continue
			}
			lx.lineStart, lx.col = true, 0
			return token{kind: tokNewline, line: lx.line - 1}, nil
		case ' ', '\t', '\r', '\f':
			lx.pos++
			if lx.lineStart {
				lx.col++
			}
		case '#':
			for lx.pos < len(lx.src) && lx.src[lx.pos] != '\n' {
				lx.pos++
			}
		case '\\':
			if lx.pos+1 < len(lx.src) && lx.src[lx.pos+1] == '\n' {
				lx.pos += 2
				lx.line++
				continue
			}
			if lx.pos+2 < len(lx.src) && lx.src[lx.pos+1] == '\r' && lx.src[lx.pos+2] == '\n' {
				lx.pos += 3
				lx.line++
				continue
			}
			return token{}, lx.errorf("a backslash outside a string must end its line")
		default:
			return lx.token()
		}
	}
	if !lx.lineStart && lx.depth == 0 {
		lx.lineStart = true
		return token{kind: tokNewline, line: lx.line}, nil
	}
	return token{kind: tokEOF, line: lx.line}, nil
}

// token reads the token at lx.pos, which is not blank: a string (with its
// prefix), a name or number, or an operator.
func (lx *lexer) token() (token, error) {
	tok := token{line: lx.line, col: lx.col, first: lx.lineStart}
	lx.lineStart = false
	start := lx.pos
	for lx.pos < len(lx.src) && isNameByte(lx.src[lx.pos]) {
		lx.pos++
	}
	word := lx.src[start:lx.pos]
	if lx.pos < len(lx.src) && (lx.src[lx.pos] == '"' || lx.src[lx.pos] == '\'') && isStringPrefix(word) {
		value, err := lx.str(strings.ToLower(word))
		if err != nil {
			return token{}, err
		}
		tok.kind, tok.text, tok.prefix = tokString, value, strings.ToLower(word)
		return tok, nil
	}
	if word != "" {
		tok.kind, tok.text = tokName, word
		return tok, nil
	}
	tok.kind, tok.text = tokOp, lx.op()
	switch tok.text {
	case "(", "[", "{":
		lx.depth++
	case ")", "]", "}":
		if lx.depth > 0 {
			lx.depth--
		}
	}
	return tok, nil
}

// twoByteOps are the operators of two characters the reader tells apart from
// their first character; the rest are read one byte at a time.
var twoByteOps = []string{"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@=", "==", "!=", "<=", ">=", ":=", "->", "**", "//", "<<", ">>"}

// op reads one operator or delimiter.
func (lx *lexer) op() string {
	rest := lx.src[lx.pos:]
	for _, op := range []string{"**=", "//=", ">>=", "<<="} {
		if strings.HasPrefix(rest, op) {
			lx.pos += len(op)
			return op
		}
	}
	for _, op := range twoByteOps {
		if strings.HasPrefix(rest, op) {
			lx.pos += len(op)
			return op
		}
	}
	_, size := utf8.DecodeRuneInString(rest)
	lx.pos += size
	return rest[:size]
}

// isNameByte reports whether c continues a name or a number; any non-ASCII
// byte counts, so a Unicode identifier reads as one name.
func isNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// isStringPrefix reports whether word is a Python string prefix (possibly
// empty), in any case.
func isStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "", "r", "u", "b", "f", "br", "rb", "fr", "rf", "t", "tr", "rt":
		return true
	}
	return false
}

// str reads a string literal opening at lx.pos with the given lower-case
// prefix and returns its value: decoded for a plain string, raw text for a
// raw one, and its source text (never used) for an f-string or bytes.
func (lx *lexer) str(prefix string) (string, error) {
	quote := lx.src[lx.pos]
	triple := strings.HasPrefix(lx.src[lx.pos:], strings.Repeat(string(quote), 3))
	delim := string(quote)
	if triple {
		delim = strings.Repeat(string(quote), 3)
	}
	lx.pos += len(delim)
	raw := strings.Contains(prefix, "r")
	formatted := strings.ContainsAny(prefix, "ft")
	startLine := lx.line
	var b strings.Builder
	for {
		if lx.pos >= len(lx.src) {
			return "", &ScriptError{File: lx.file, Line: startLine, Reason: "unterminated string literal"}
		}
		if strings.HasPrefix(lx.src[lx.pos:], delim) {
			lx.pos += len(delim)
			return b.String(), nil
		}
		c := lx.src[lx.pos]
		switch {
		case c == '\n' && !triple:
			return "", &ScriptError{File: lx.file, Line: startLine, Reason: "unterminated string literal"}
		case c == '\n':
			lx.line++
			b.WriteByte(c)
			lx.pos++
		case c == '\\':
			if err := lx.escape(&b, raw); err != nil {
				return "", err
			}
		case formatted && c == '{' && strings.HasPrefix(lx.src[lx.pos:], "{{"):
			b.WriteByte('{')
			lx.pos += 2
		case formatted && c == '{':
			if err := lx.skipReplacement(); err != nil {
				return "", err
			}
		default:
			b.WriteByte(c)
			lx.pos++
		}
	}
}

// skipReplacement skips an f-string replacement field from its "{" to the
// matching "}", reading nested strings (which may reuse the outer quote).
func (lx *lexer) skipReplacement() error {
	line := lx.line
	depth := 0
	for lx.pos < len(lx.src) {
		switch lx.src[lx.pos] {
		case '{', '(', '[':
			depth++
			lx.pos++
		case '}', ')', ']':
			depth--
			lx.pos++
			if depth == 0 {
				return nil
			}
		case '"', '\'':
			// A nested literal is formatted only when its own prefix says so
			start := lx.pos
			for start > 0 && isNameByte(lx.src[start-1]) {
				start--
			}
			prefix := strings.ToLower(lx.src[start:lx.pos])
			if !isStringPrefix(prefix) {
				prefix = ""
			}
			if _, err := lx.str(prefix); err != nil {
				return err
			}
		case '\n':
			lx.line++
			lx.pos++
		default:
			lx.pos++
		}
	}
	return &ScriptError{File: lx.file, Line: line, Reason: "unterminated f-string replacement field"}
}

// simpleEscapes maps the single-character escapes to their values.
var simpleEscapes = map[byte]string{'\\': "\\", '\'': "'", '"': "\"", 'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v"}

// escape reads the escape sequence at lx.pos into b: kept verbatim in a raw
// string (where it still cannot end the literal), decoded otherwise. \N{...}
// is refused, since resolving a character name needs Python's database.
func (lx *lexer) escape(b *strings.Builder, raw bool) error {
	if lx.pos+1 >= len(lx.src) {
		return lx.errorf("unterminated string literal")
	}
	c := lx.src[lx.pos+1]
	if c == '\n' {
		lx.line++
		lx.pos += 2
		if raw {
			b.WriteString("\\\n")
		}
		return nil
	}
	if raw {
		b.WriteByte('\\')
		b.WriteByte(c)
		lx.pos += 2
		return nil
	}
	if v, ok := simpleEscapes[c]; ok {
		b.WriteString(v)
		lx.pos += 2
		return nil
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}
	switch {
	case digits[c] > 0:
		return lx.hexEscape(b, digits[c])
	case c >= '0' && c <= '7':
		end := lx.pos + 1
		for end < len(lx.src) && end < lx.pos+4 && lx.src[end] >= '0' && lx.src[end] <= '7' {
			end++
		}
		n, _ := strconv.ParseUint(lx.src[lx.pos+1:end], 8, 32)
		b.WriteRune(rune(n)) // #nosec G115 -- at most three octal digits, so n <= 0o777.
		lx.pos = end
		return nil
	case c == 'N':
		return lx.errorf("\\N{...} escapes are not supported in a signal name")
	}
	// Python keeps an unknown escape as it is
	b.WriteByte('\\')
	lx.pos++
	return nil
}

// hexEscape decodes \x, \u or \U with n hex digits into b.
func (lx *lexer) hexEscape(b *strings.Builder, n int) error {
	start := lx.pos + 2
	if start+n > len(lx.src) {
		return lx.errorf("truncated \\%c escape", lx.src[lx.pos+1])
	}
	v, err := strconv.ParseUint(lx.src[start:start+n], 16, 32)
	if err != nil || v > utf8.MaxRune {
		return lx.errorf("invalid \\%c escape", lx.src[lx.pos+1])
	}
	b.WriteRune(rune(v))
	lx.pos = start + n
	return nil
}
