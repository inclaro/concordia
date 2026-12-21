package redact

import (
	"regexp"
	"strings"
)

var heredoc = regexp.MustCompile(`^<<-?[ \t]*["']?([A-Za-z_][A-Za-z0-9_]*)["']?`)

const bracketKind = "bracket"

// lineScope is a line of the buffer together with the end (exclusive) of the lines that a value
// which starts on it may span.
type lineScope struct {
	buf   *buffer
	line  int
	limit int
}

// text gives the text of the line.
func (s lineScope) text() string {
	return s.buf.lines[s.line].text
}

// tokenCursor points to the start of a token within a line of text.
type tokenCursor struct {
	text string
	pos  int
}

// heredocSpec pairs a line scope with the closing delimiter of a heredoc.
type heredocSpec struct {
	delimiter string
	scope     lineScope
}

// bracketStart pairs a line scope with the byte offset where a bracketed value opens.
type bracketStart struct {
	scope lineScope
	start int
}

// isBlank tells whether the character is a space or a tab.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t'
}

// valueAt reads the value that starts at the byte offset of the line. It gives the value without
// quotes, the end offset in the line, and how many following lines belong to it.
func valueAt(scope lineScope, start int, how mode) (value string, end, extra int) {
	text := scope.text()
	rest := text[start:]

	if h := heredoc.FindStringSubmatch(rest); h != nil {
		end, extra = (heredocSpec{scope: scope, delimiter: h[1]}).extent()

		return "heredoc", end, extra
	}

	if rest != "" && strings.IndexByte("[{", rest[0]) >= 0 {
		return (bracketStart{scope: scope, start: start}).value()
	}

	end = (tokenCursor{text: text, pos: start}).end(how)

	return unquote(text[start:end]), end, 0
}

// extent finds the line of the delimiter that closes the heredoc. It gives the end offset in
// the line of the heredoc start, and how many following lines belong to the heredoc.
func (h heredocSpec) extent() (end, extra int) {
	end = len(h.scope.text())

	for i := h.scope.line + 1; i < h.scope.limit; i++ {
		if strings.TrimSpace(h.scope.buf.lines[i].text) == h.delimiter {
			return end, i - h.scope.line
		}
	}

	return end, h.scope.limit - h.scope.line - 1
}

func unquote(value string) string {
	if len(value) < 2 {
		return value
	}

	quote := value[0]
	if quote != '"' && quote != '\'' {
		return value
	}

	if value[len(value)-1] == quote {
		return value[1 : len(value)-1]
	}

	return value
}

// bracketScan is the state of the scan of a bracketed value: the nesting depth and the open quote
// (0 for none).
type bracketScan struct {
	text  string
	pos   int
	depth int
	quote byte
}

// value consumes a balanced [..] or {..} value across lines. Quoted strings may hold brackets.
func (b bracketStart) value() (value string, end, extra int) {
	var scan bracketScan

	for i := b.scope.line; i < b.scope.limit; i++ {
		first := 0
		if i == b.scope.line {
			first = b.start
		}

		closeAt := scan.closeIndex(tokenCursor{text: b.scope.buf.lines[i].text, pos: first})
		if closeAt < 0 {
			continue
		}

		if i == b.scope.line {
			return bracketKind, closeAt + 1, 0
		}

		return bracketKind, len(b.scope.text()), i - b.scope.line
	}

	return bracketKind, len(b.scope.text()), b.scope.limit - b.scope.line - 1
}

// closeIndex gives the index of the character in cur.text from cur.pos on that closes the outermost
// bracket, or -1.
func (s *bracketScan) closeIndex(cur tokenCursor) int {
	s.text = cur.text

	for s.pos = cur.pos; s.pos < len(s.text); s.pos++ {
		if s.step() {
			return s.pos
		}
	}

	return -1
}

// step reads the character at s.pos and returns whether it closed the outermost bracket.
func (s *bracketScan) step() bool {
	char := s.text[s.pos]

	if s.quote != 0 {
		s.stepQuoted()

		return false
	}

	switch char {
	case '"', '\'':
		s.quote = char
	case '[', '{':
		s.depth++
	case ']', '}':
		s.depth--

		return s.depth == 0
	}

	return false
}

// stepQuoted reads the character at s.pos inside a quoted string. A backslash takes the next character.
func (s *bracketScan) stepQuoted() {
	switch s.text[s.pos] {
	case '\\':
		s.pos++
	case s.quote:
		s.quote = 0
	}
}

// end gives the end of the value token that starts at c.pos: a quoted string, or a bare word.
func (c tokenCursor) end(how mode) int {
	if c.pos >= len(c.text) {
		return len(c.text)
	}

	switch c.text[c.pos] {
	case '"':
		return c.doubleQuotedEnd()
	case '\'':
		return c.singleQuotedEnd()
	}

	if how.toEOL {
		return c.commentStart()
	}

	return c.bareEnd(how)
}

// bareEnd gives the end of the bare word that starts at c.pos: the first white space or stop character.
func (c tokenCursor) bareEnd(how mode) int {
	for i := c.pos; i < len(c.text); i++ {
		if isBlank(c.text[i]) || strings.IndexByte(how.stops, c.text[i]) >= 0 {
			return i
		}
	}

	return len(c.text)
}

// singleQuotedEnd gives the index after the closing quote of the string that opens at c.pos, or the end of the text.
func (c tokenCursor) singleQuotedEnd() int {
	i := strings.IndexByte(c.text[c.pos+1:], '\'')
	if i < 0 {
		return len(c.text)
	}

	return c.pos + 1 + i + 1
}

// doubleQuotedEnd gives the index after the closing quote of the string that opens at c.pos, or the end of the text.
func (c tokenCursor) doubleQuotedEnd() int {
	for i := c.pos + 1; i < len(c.text); i++ {
		switch c.text[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}

	return len(c.text)
}

// commentStart gives the end of a bare YAML value: the start of a ` #` comment, or the end of the line, without trailing white space.
func (c tokenCursor) commentStart() int {
	for i := c.pos + 1; i < len(c.text); i++ {
		if c.text[i] == '#' && isBlank(c.text[i-1]) {
			return len(strings.TrimRight(c.text[:i], " \t"))
		}
	}

	return len(strings.TrimRight(c.text, " \t"))
}
