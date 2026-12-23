package conformance

import (
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/inclaro/concordia/internal/fsutil"
)

type dirProbeRequest struct {
	rawPattern string
	dir        string
	dirSegs    []string
	knownDir   bool
}

type variantSpec struct {
	text          string
	patSegs       []string
	trailingSlash bool
}

type pathTemplate struct {
	segs          []string
	trailingSlash bool
}

type globPathText struct {
	value string
}

type prefixMatcher struct {
	patSegs []string
	dirSegs []string
}

type matchCursor struct {
	patIdx int
	dirIdx int
}

type braceExpansion struct {
	pattern string
	limit   int
}

type braceScanner struct {
	text    string
	idx     int
	depth   int
	openIdx int
}

type charClassScanner struct {
	seg string
	pos int
}

type charClassBody struct {
	text string
	pos  int
}

type segmentMaterializer struct {
	seg string
	buf strings.Builder
	idx int
}

func descendantProbeForPattern(req *dirProbeRequest) (string, bool) {
	cleaned := strings.TrimPrefix(fsutil.ToPosix(strings.TrimSpace(req.rawPattern)), "./")
	if cleaned == "" {
		return "", false
	}

	req.dirSegs = globPathText{value: req.dir}.splitSegments()
	variants := braceExpansion{pattern: cleaned, limit: maxBraceVariants}.expand()

	for _, variant := range variants {
		spec := variantSpec{
			text:          variant,
			patSegs:       globPathText{value: variant}.splitSegments(),
			trailingSlash: strings.HasSuffix(variant, "/"),
		}
		if probe, ok := req.probeVariant(&spec); ok {
			return probe, true
		}
	}

	return "", false
}

func (p *dirProbeRequest) probeVariant(spec *variantSpec) (string, bool) {
	if len(spec.patSegs) == 0 {
		return "", false
	}

	if p.dir == "." {
		return p.probeRootVariant(spec)
	}

	if !p.knownDir && spec.hasWildcardRoot() {
		return "", false
	}

	matcher := prefixMatcher{patSegs: spec.patSegs, dirSegs: p.dirSegs}

	remIdx, ok := matcher.match(matchCursor{})
	if !ok || remIdx >= len(spec.patSegs) {
		return "", false
	}

	tmpl := pathTemplate{segs: spec.patSegs[remIdx:], trailingSlash: spec.trailingSlash}
	candidate := globPathText{value: strings.TrimSuffix(p.dir, "/") + "/" + tmpl.materialize()}

	if p.matchesCandidate(candidate) {
		return candidate.value, true
	}

	return "", false
}

func (p *dirProbeRequest) probeRootVariant(spec *variantSpec) (string, bool) {
	tmpl := pathTemplate{segs: spec.patSegs, trailingSlash: spec.trailingSlash}
	candidate := globPathText{value: tmpl.materialize()}

	if p.matchesCandidate(candidate) {
		return candidate.value, true
	}

	return "", false
}

func (v *variantSpec) hasWildcardRoot() bool {
	return v.patSegs[0] == globDoubleStar || v.patSegs[0] == "*"
}

func (t globPathText) splitSegments() []string {
	trimmed := strings.Trim(t.value, "/")
	if trimmed == "" || trimmed == "." {
		return nil
	}

	return strings.Split(trimmed, "/")
}

func (m *prefixMatcher) match(cur matchCursor) (int, bool) {
	if cur.dirIdx == len(m.dirSegs) {
		return cur.patIdx, true
	}

	if cur.patIdx >= len(m.patSegs) {
		return 0, false
	}

	if m.patSegs[cur.patIdx] == globDoubleStar {
		return m.matchDoubleStar(cur)
	}

	matched, err := doublestar.Match(m.patSegs[cur.patIdx], m.dirSegs[cur.dirIdx])
	if err != nil || !matched {
		return 0, false
	}

	return m.match(matchCursor{patIdx: cur.patIdx + 1, dirIdx: cur.dirIdx + 1})
}

func (m *prefixMatcher) matchDoubleStar(cur matchCursor) (int, bool) {
	if nextIdx, ok := m.match(matchCursor{patIdx: cur.patIdx + 1, dirIdx: cur.dirIdx}); ok {
		return nextIdx, true
	}

	return m.match(matchCursor{patIdx: cur.patIdx, dirIdx: cur.dirIdx + 1})
}

func (p *dirProbeRequest) matchesCandidate(candidate globPathText) bool {
	cleanedPattern := strings.TrimPrefix(fsutil.ToPosix(p.rawPattern), "./")
	ok, err := doublestar.Match(cleanedPattern, candidate.value)

	return err == nil && ok
}

func (t pathTemplate) materialize() string {
	parts := make([]string, 0, len(t.segs))
	for _, seg := range t.segs {
		mat := segmentMaterializer{seg: seg}
		parts = append(parts, mat.materialize())
	}

	joined := strings.Join(parts, "/")
	if t.trailingSlash && joined != "" {
		return joined + "/"
	}

	return joined
}

func (m *segmentMaterializer) materialize() string {
	if m.seg == globDoubleStar {
		return probePlaceholder
	}

	for m.idx = 0; m.idx < len(m.seg); m.idx++ {
		m.step()
	}

	if m.buf.Len() == 0 {
		return probePlaceholder
	}

	return m.buf.String()
}

func (m *segmentMaterializer) step() {
	char := m.seg[m.idx]
	switch char {
	case '*', '?':
		m.buf.WriteString(probePlaceholder)
	case '\\':
		m.writeEscaped()
	case '[':
		m.writeCharClass()
	default:
		m.buf.WriteByte(char)
	}
}

func (m *segmentMaterializer) writeEscaped() {
	if m.idx+1 < len(m.seg) {
		m.idx++
		m.buf.WriteByte(m.seg[m.idx])
	}
}

func (m *segmentMaterializer) writeCharClass() {
	scanner := charClassScanner{seg: m.seg, pos: m.idx + 1}

	end := scanner.findEnd()
	if end >= len(m.seg) {
		m.buf.WriteByte('[')

		return
	}

	body := charClassBody{text: m.seg[m.idx+1 : end]}
	m.buf.WriteByte(body.pickByte())
	m.idx = end
}

func (c *charClassScanner) findEnd() int {
	c.skipHeader()

	for c.pos < len(c.seg) {
		if c.skipEscape() {
			continue
		}

		if c.seg[c.pos] == ']' {
			return c.pos
		}

		c.pos++
	}

	return len(c.seg)
}

func (c *charClassScanner) skipHeader() {
	if c.pos < len(c.seg) && c.isNegationAtPos() {
		c.pos++
	}

	if c.pos < len(c.seg) && c.seg[c.pos] == ']' {
		c.pos++
	}
}

func (c *charClassScanner) isNegationAtPos() bool {
	return c.seg[c.pos] == '!' || c.seg[c.pos] == '^'
}

func (c *charClassScanner) skipEscape() bool {
	if c.seg[c.pos] == '\\' && c.pos+1 < len(c.seg) {
		c.pos += 2

		return true
	}

	return false
}

func (b *charClassBody) pickByte() byte {
	if b.isNegated() {
		return b.pickNegated()
	}

	return b.pickPositive()
}

func (b *charClassBody) isNegated() bool {
	if b.text == "" {
		return false
	}

	return b.text[0] == '!' || b.text[0] == '^'
}

func (b *charClassBody) pickNegated() byte {
	excluded := b.text[1:]
	for _, candidate := range []byte{'_', 'a', '0'} {
		if !strings.ContainsRune(excluded, rune(candidate)) {
			return candidate
		}
	}

	return 'z'
}

func (b *charClassBody) pickPositive() byte {
	for b.pos = 0; b.pos < len(b.text); b.pos++ {
		if picked, ok := b.positiveAtPos(); ok {
			return picked
		}
	}

	return '_'
}

func (b *charClassBody) positiveAtPos() (byte, bool) {
	if b.text[b.pos] == '\\' && b.pos+1 < len(b.text) {
		return b.text[b.pos+1], true
	}

	if b.text[b.pos] != '-' {
		return b.text[b.pos], true
	}

	return 0, false
}

func (e braceExpansion) expand() []string {
	scanner := braceScanner{text: e.pattern, openIdx: -1}

	openIdx, closeIdx := scanner.findGroup()
	if openIdx < 0 {
		return []string{e.pattern}
	}

	prefix := e.pattern[:openIdx]
	inner := e.pattern[openIdx+1 : closeIdx]
	suffix := e.pattern[closeIdx+1:]
	altScanner := braceScanner{text: inner}
	alts := altScanner.splitAlts()

	out := make([]string, 0, len(alts))
	for _, alt := range alts {
		next := braceExpansion{pattern: prefix + alt + suffix, limit: e.limit - len(out)}
		out = append(out, next.expand()...)

		if len(out) >= e.limit {
			return out[:e.limit]
		}
	}

	return out
}

func (s *braceScanner) findGroup() (openIdx, closeIdx int) {
	s.openIdx = -1

	for s.idx = 0; s.idx < len(s.text); s.idx++ {
		if s.skipEscape() {
			continue
		}

		if s.stepGroup() {
			return s.openIdx, s.idx
		}
	}

	return -1, -1
}

func (s *braceScanner) stepGroup() bool {
	switch s.text[s.idx] {
	case '{':
		s.recordOpenBrace()
	case '}':
		return s.recordCloseBrace()
	}

	return false
}

func (s *braceScanner) recordOpenBrace() {
	if s.depth == 0 {
		s.openIdx = s.idx
	}

	s.depth++
}

func (s *braceScanner) recordCloseBrace() bool {
	if s.depth == 0 {
		return false
	}

	s.depth--

	return s.depth == 0 && s.openIdx >= 0
}

func (s *braceScanner) splitAlts() []string {
	var alts []string

	start := 0

	for s.idx = 0; s.idx < len(s.text); s.idx++ {
		if s.skipEscape() {
			continue
		}

		if s.stepAlt() {
			alts = append(alts, s.text[start:s.idx])
			start = s.idx + 1
		}
	}

	return append(alts, s.text[start:])
}

func (s *braceScanner) stepAlt() bool {
	switch s.text[s.idx] {
	case '{':
		s.depth++
	case '}':
		s.depth = max(0, s.depth-1)
	case ',':
		return s.depth == 0
	}

	return false
}

func (s *braceScanner) skipEscape() bool {
	if s.text[s.idx] == '\\' && s.idx+1 < len(s.text) {
		s.idx++

		return true
	}

	return false
}
