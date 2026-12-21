package redact

import (
	"regexp"
	"strings"
)

var (
	dockerWord = regexp.MustCompile(`(?i)^(?:ENV|ARG)[ \t]+`)
	dockerPair = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.-]*)=`)
)

// dockerfilePass redacts the values of ENV and ARG instructions with a sensitive name, and
// sensitive assignments in the other (shell) instructions.
func dockerfilePass(buf *buffer) {
	scanner := &dockerScanner{buf: buf, edits: make([]edit, 0, len(buf.lines))}

	for i := range buf.lines {
		scanner.line = i
		scanner.scanCurrentLine()
	}

	buf.apply(withoutOverlaps(scanner.edits))
}

type dockerScanner struct {
	buf   *buffer
	edits []edit
	line  int
	inEnv bool
}

// scanCurrentLine finds the sensitive values of s.line and updates s.inEnv when the
// instruction continues onto the next line.
func (s *dockerScanner) scanCurrentLine() {
	text := s.buf.lines[s.line].text
	parser := dockerLineParser{text: text, line: s.line}

	isEnv := s.inEnv
	if !isEnv {
		isEnv = parser.startInstruction()
	}

	if isEnv {
		s.edits = append(s.edits, parser.pairs()...)
	} else {
		s.edits = append(s.edits, shellLine(s.buf, s.line)...)
	}

	s.inEnv = isEnv && strings.HasSuffix(strings.TrimRight(text, " \t"), `\`)
}

type dockerLineParser struct {
	text  string
	edits []edit
	pos   int
	line  int
}

// startInstruction checks whether the line starts an ENV or ARG instruction and advances pos to its arguments.
func (p *dockerLineParser) startInstruction() bool {
	trimmed := strings.TrimLeft(p.text, " \t")

	word := dockerWord.FindStringIndex(trimmed)
	if word == nil {
		return false
	}

	p.pos = len(p.text) - len(trimmed) + word[1]

	return true
}

// skipBlanks advances pos past spaces and tabs.
func (p *dockerLineParser) skipBlanks() {
	for p.pos < len(p.text) && isBlank(p.text[p.pos]) {
		p.pos++
	}
}

// pairs finds the sensitive values of `KEY=value ...` and `KEY value` text from p.pos.
func (p *dockerLineParser) pairs() []edit {
	p.edits = make([]edit, 0, 2)

	for {
		p.skipBlanks()

		if p.pos >= len(p.text) || p.text[p.pos] == '\\' {
			return p.edits
		}

		pair := dockerPair.FindStringSubmatchIndex(p.text[p.pos:])
		if pair == nil {
			p.appendLegacyEdit()

			return p.edits
		}

		p.appendPairEdit(pair)
	}
}

// appendPairEdit reads the `KEY=value` pair at p.pos, advances p.pos past it, and records an edit if sensitive.
func (p *dockerLineParser) appendPairEdit(pair []int) {
	name := p.text[p.pos+pair[2] : p.pos+pair[3]]
	start := p.pos + pair[1]
	end := (tokenCursor{text: p.text, pos: start}).end(mode{})
	p.pos = end

	if !sensitiveName(name) || !isRedactable(unquote(p.text[start:end])) {
		return
	}

	p.edits = append(p.edits, edit{line: p.line, start: start, end: end, class: ClassEnvValue, property: name})
}

// appendLegacyEdit reads the legacy form `ENV KEY value with spaces` at p.pos: the first word is the
// name, the rest is the value.
func (p *dockerLineParser) appendLegacyEdit() {
	nameEnd := p.pos
	for nameEnd < len(p.text) && !isBlank(p.text[nameEnd]) {
		nameEnd++
	}

	name := p.text[p.pos:nameEnd]
	p.pos = nameEnd
	p.skipBlanks()

	start := p.pos
	value := strings.TrimRight(p.text[start:], " \t\\")

	if !sensitiveName(name) || !isRedactable(value) {
		return
	}

	p.edits = append(p.edits, edit{line: p.line, start: start, end: start + len(value), class: ClassEnvValue, property: name})
}
