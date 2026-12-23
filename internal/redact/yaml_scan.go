package redact

import (
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// position is a place in the text: a line and a byte offset in it.
type position struct {
	line int
	byte int
}

func indentOf(text string) int {
	return len(text) - len(strings.TrimLeft(text, " \t"))
}

// byteOffset converts a zero-based column in characters to a byte offset in the line.
func byteOffset(text string, column int) int {
	offset := 0

	for i := 0; i < column && offset < len(text); i++ {
		_, size := utf8.DecodeRuneInString(text[offset:])
		offset += size
	}

	return offset
}

// scalarSpec identifies the start position, YAML style, and flow context of a scalar to scan.
type scalarSpec struct {
	from  position
	style yaml.Style
	flow  bool
}

// quoteSearch identifies the start position and opening quote byte of a quoted scalar.
type quoteSearch struct {
	from  position
	quote byte
}

// plainScanner scans a single-line plain YAML scalar.
type plainScanner struct {
	text  string
	start int
	pos   int
	flow  bool
}

// quoteScanner scans one line for the closing quote of a YAML quoted scalar.
type quoteScanner struct {
	text  string
	pos   int
	quote byte
}

// scalarEnd finds the end of the single-line or quoted scalar described by spec.
// A quoted scalar can span lines. ok is false when no end is found.
func scalarEnd(lines []bufLine, spec scalarSpec) (position, bool) {
	switch {
	case spec.style&yaml.DoubleQuotedStyle != 0:
		return quotedEnd(lines, quoteSearch{from: spec.from, quote: '"'})
	case spec.style&yaml.SingleQuotedStyle != 0:
		return quotedEnd(lines, quoteSearch{from: spec.from, quote: '\''})
	}

	text := lines[spec.from.line].text
	scanner := plainScanner{text: text, start: spec.from.byte, flow: spec.flow}
	end := scanner.end()

	return position{line: spec.from.line, byte: len(strings.TrimRight(text[:end], " \t"))}, true
}

// end gives the offset where the plain scalar ends: at a comment, or
// in a flow collection at the next separator or closing bracket.
func (s *plainScanner) end() int {
	for s.pos = s.start; s.pos < len(s.text); s.pos++ {
		if s.endsHere() {
			return s.pos
		}
	}

	return len(s.text)
}

func (s *plainScanner) endsHere() bool {
	if s.isCommentStart() {
		return true
	}

	return s.flow && s.isFlowEnd()
}

func (s *plainScanner) isCommentStart() bool {
	return s.text[s.pos] == '#' && s.pos > s.start && isBlank(s.text[s.pos-1])
}

func (s *plainScanner) isFlowEnd() bool {
	c := s.text[s.pos]

	return c == ',' || c == '}' || c == ']'
}

// quotedEnd gives the position after the closing quote of the quoted scalar described by search.
func quotedEnd(lines []bufLine, search quoteSearch) (position, bool) {
	col := search.from.byte + 1

	for cur := search.from.line; cur < len(lines); cur++ {
		scanner := quoteScanner{text: lines[cur].text, pos: col, quote: search.quote}
		if end, ok := scanner.closingOffset(); ok {
			return position{line: cur, byte: end}, true
		}

		col = 0
	}

	return position{}, false
}

// closingOffset gives the offset after the closing quote in the line, from q.pos on. A double-quoted
// scalar escapes with a backslash, a single-quoted one doubles the quote.
func (q *quoteScanner) closingOffset() (int, bool) {
	for q.pos < len(q.text) {
		switch {
		case q.quote == '"' && q.text[q.pos] == '\\':
			q.pos += 2
		case q.isDoubled():
			q.pos += 2
		case q.text[q.pos] == q.quote:
			return q.pos + 1, true
		default:
			q.pos++
		}
	}

	return q.pos, false
}

// isDoubled says whether q.pos holds two single quotes: an escaped quote.
func (q *quoteScanner) isDoubled() bool {
	return q.quote == '\'' && q.text[q.pos] == q.quote && q.pos+1 < len(q.text) && q.text[q.pos+1] == q.quote
}
