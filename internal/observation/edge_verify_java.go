package observation

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

const javaFileSuffix = ".java"

var (
	javaPkgPattern    = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z_][A-Za-z0-9_.]*)\s*;`)
	javaImportPattern = regexp.MustCompile(`(?m)^\s*import\s+(?:static\s+)?([A-Za-z_][A-Za-z0-9_.*]*)\s*;`)
)

type javaFilePath struct {
	path string
}

type javaBodyQuery struct {
	filePath string
	dstPkg   string
}

type javaQuotedScan struct {
	rest          string
	delim         string
	stopAtNewline bool
}

type javaTokenizer struct {
	src      string
	tokens   []string
	idx      int
	skipStmt bool
	prevDot  bool
}

type javaRetargetCtx struct {
	nodes     map[string]ObservedNode
	edge      *EvidenceEdge
	srcPath   string
	dstPath   string
	srcIsTest bool
}

type javaExplicitImportQuery struct {
	nodes     map[string]ObservedNode
	imp       string
	localName string
	srcIsTest bool
}

type javaCandidateQuery struct {
	nodes     map[string]ObservedNode
	ids       []string
	srcIsTest bool
}

func (v *edgeVerifier) verifyJavaImport(endpoints *edgeEndpoints) string {
	dstPkg := v.javaPackage(&javaFilePath{path: endpoints.dstPath})
	if dstPkg == "" {
		return ""
	}

	// Same package in Java requires no import statement.
	if v.javaPackage(&javaFilePath{path: endpoints.srcPath}) == dstPkg {
		return ""
	}

	imports := v.javaImports(&javaFilePath{path: endpoints.srcPath})
	if len(imports) == 0 {
		return ""
	}

	prefix := dstPkg + "."

	for _, imp := range imports {
		if imp == dstPkg || strings.HasPrefix(imp, prefix) {
			return ""
		}
	}

	// Java files can reference types by fully-qualified name without an `import`.
	if v.javaBodyMentionsPkg(&javaBodyQuery{filePath: endpoints.srcPath, dstPkg: dstPkg}) {
		return ""
	}

	return "external-java-package-homonym"
}

func (v *edgeVerifier) javaBodyMentionsPkg(query *javaBodyQuery) bool {
	text, ok := v.readText(&javaFilePath{path: query.filePath})
	if !ok {
		return false
	}

	segs := strings.Split(strings.TrimSpace(query.dstPkg), ".")
	if len(segs) == 0 || segs[0] == "" {
		return false
	}

	stripped := stripJavaCommentsAndLiterals(&javaFilePath{path: text})
	tokenizer := javaTokenizer{src: stripped}
	tokens := tokenizer.run()
	want := make([]string, 0, len(segs)*2)

	for _, seg := range segs {
		want = append(want, seg, ".")
	}

	return matchQualifiedPrefix(tokens, want)
}

func stripJavaCommentsAndLiterals(src *javaFilePath) string {
	var out strings.Builder
	out.Grow(len(src.path))

	for i := 0; i < len(src.path); {
		if step, skipped := skipJavaCommentOrLiteral(&javaFilePath{path: src.path[i:]}); skipped {
			out.WriteByte(' ')

			i += step

			continue
		}

		out.WriteByte(src.path[i])
		i++
	}

	return out.String()
}

func skipJavaCommentOrLiteral(rest *javaFilePath) (step int, skipped bool) {
	text := rest.path

	switch {
	case strings.HasPrefix(text, "//"):
		return advanceUntil(&javaQuotedScan{rest: text, delim: "\n"}), true
	case strings.HasPrefix(text, "/*"):
		return advanceUntil(&javaQuotedScan{rest: text, delim: "*/"}), true
	case strings.HasPrefix(text, `"""`):
		return advanceQuoted(&javaQuotedScan{rest: text, delim: `"""`, stopAtNewline: false}), true
	case text[0] == '"':
		return advanceQuoted(&javaQuotedScan{rest: text, delim: `"`, stopAtNewline: true}), true
	case text[0] == '\'':
		return advanceQuoted(&javaQuotedScan{rest: text, delim: `'`, stopAtNewline: true}), true
	default:
		return 0, false
	}
}

func advanceUntil(scan *javaQuotedScan) int {
	const commentPrefixLen = 2
	if idx := strings.Index(scan.rest[commentPrefixLen:], scan.delim); idx >= 0 {
		return commentPrefixLen + idx + len(scan.delim)
	}

	return len(scan.rest)
}

func advanceQuoted(scan *javaQuotedScan) int {
	rest := scan.rest

	for idx := len(scan.delim); idx < len(rest); idx++ {
		if rest[idx] == '\\' && idx+1 < len(rest) {
			idx++

			continue
		}

		if scan.stopAtNewline && isLineBreak(rest[idx]) {
			return idx + 1
		}

		if strings.HasPrefix(rest[idx:], scan.delim) {
			return idx + len(scan.delim)
		}
	}

	return len(rest)
}

func isLineBreak(ch byte) bool {
	return ch == '\n' || ch == '\r'
}

func (t *javaTokenizer) run() []string {
	for t.idx < len(t.src) {
		char := t.src[t.idx]
		if isJavaIdentStart(char) {
			t.stepIdent()

			continue
		}

		t.idx++
		t.stepPunctuation(char)
	}

	return t.tokens
}

func (t *javaTokenizer) stepIdent() {
	start := t.idx
	end := start + 1

	for end < len(t.src) && isJavaIdentPart(t.src[end]) {
		end++
	}

	tok := t.src[start:end]
	t.idx = end

	if t.startsSkippedStatement(&javaFilePath{path: tok}) {
		t.skipStmt = true
	} else if !t.skipStmt {
		t.tokens = append(t.tokens, tok)
	}

	t.prevDot = false
}

func (t *javaTokenizer) startsSkippedStatement(tok *javaFilePath) bool {
	if t.skipStmt || t.prevDot {
		return false
	}

	return tok.path == "package" || tok.path == "import"
}

func (t *javaTokenizer) stepPunctuation(char byte) {
	switch char {
	case ';':
		t.skipStmt = false
		t.prevDot = false
	case '.':
		if !t.skipStmt {
			t.tokens = append(t.tokens, ".")
		}

		t.prevDot = true
	default:
		t.prevDot = false
	}
}

func isJavaIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_' || b == '$'
}

func isJavaIdentPart(b byte) bool {
	return isJavaIdentStart(b) || (b >= '0' && b <= '9')
}

func matchQualifiedPrefix(tokens, want []string) bool {
	if len(tokens) < len(want) {
		return false
	}

	for i := 0; i <= len(tokens)-len(want); i++ {
		if i > 0 && tokens[i-1] == "." {
			continue
		}

		if slices.Equal(tokens[i:i+len(want)], want) {
			return true
		}
	}

	return false
}

func (v *edgeVerifier) javaPackage(file *javaFilePath) string {
	if cached, ok := v.javaPkgCache[file.path]; ok {
		return cached
	}

	text, ok := v.readText(file)
	if !ok {
		v.javaPkgCache[file.path] = ""

		return ""
	}

	pkg := ""
	if match := javaPkgPattern.FindStringSubmatch(text); match != nil {
		pkg = match[1]
	}

	v.javaPkgCache[file.path] = pkg

	return pkg
}

func (v *edgeVerifier) javaImports(file *javaFilePath) []string {
	if cached, ok := v.javaImpCache[file.path]; ok {
		return cached
	}

	text, ok := v.readText(file)
	if !ok {
		v.javaImpCache[file.path] = nil

		return nil
	}

	matches := javaImportPattern.FindAllStringSubmatch(text, -1)
	out := make([]string, 0, len(matches))

	for _, match := range matches {
		out = append(out, match[1])
	}

	v.javaImpCache[file.path] = out

	return out
}

func isJavaTestPath(file *javaFilePath) bool {
	filePath := file.path

	return strings.Contains("/"+filePath, "/src/test/") ||
		strings.HasPrefix(filePath, "test/") ||
		strings.HasPrefix(filePath, "tests/") ||
		strings.HasPrefix(filePath, "systemtest/") ||
		strings.HasSuffix(filePath, "Test.java") ||
		strings.HasSuffix(filePath, "Tests.java") ||
		strings.HasSuffix(filePath, "IT.java")
}

func (v *edgeVerifier) loadJavaFiles(nodes map[string]ObservedNode) {
	if v.javaLoaded {
		return
	}

	v.javaLoaded = true

	for nodeID := range nodes {
		if nodes[nodeID].Label != "File" || !strings.HasSuffix(nodes[nodeID].FilePath, javaFileSuffix) {
			continue
		}

		filePath := nodes[nodeID].FilePath

		pkg := v.javaPackage(&javaFilePath{path: filePath})
		if pkg == "" {
			continue
		}

		cls := strings.TrimSuffix(path.Base(filePath), javaFileSuffix)
		v.javaFilesByPkgClass[pkg+"."+cls] = append(v.javaFilesByPkgClass[pkg+"."+cls], nodeID)
		v.javaFilesByPkg[pkg] = append(v.javaFilesByPkg[pkg], nodeID)
	}

	for key := range v.javaFilesByPkgClass {
		sortJavaFileCandidates(nodes, v.javaFilesByPkgClass[key])
	}

	for key := range v.javaFilesByPkg {
		sortJavaFileCandidates(nodes, v.javaFilesByPkg[key])
	}
}

func sortJavaFileCandidates(nodes map[string]ObservedNode, ids []string) {
	slices.SortFunc(ids, func(leftID, rightID string) int {
		leftPath := nodes[leftID].FilePath
		rightPath := nodes[rightID].FilePath
		leftTest := isJavaTestPath(&javaFilePath{path: leftPath})
		rightTest := isJavaTestPath(&javaFilePath{path: rightPath})

		if leftTest != rightTest {
			if !leftTest {
				return -1
			}

			return 1
		}

		if order := cmp.Compare(leftPath, rightPath); order != 0 {
			return order
		}

		return cmp.Compare(leftID, rightID)
	})
}

func (v *edgeVerifier) retargetJavaImport(ep *edgeEndpoints) {
	v.loadJavaFiles(ep.nodes)

	ctx := &javaRetargetCtx{
		nodes:     ep.nodes,
		edge:      ep.edge,
		srcPath:   ep.srcPath,
		dstPath:   ep.dstPath,
		srcIsTest: isJavaTestPath(&javaFilePath{path: ep.srcPath}),
	}

	if v.retargetExplicitJavaImport(ctx) {
		return
	}

	v.retargetTestTargetedJavaImport(ctx)
}

func (v *edgeVerifier) retargetExplicitJavaImport(ctx *javaRetargetCtx) bool {
	localName := strings.TrimSpace(ctx.edge.Properties["local_name"])
	if localName == "" {
		return false
	}

	for _, imp := range v.javaImports(&javaFilePath{path: ctx.srcPath}) {
		query := &javaExplicitImportQuery{
			nodes:     ctx.nodes,
			imp:       imp,
			localName: localName,
			srcIsTest: ctx.srcIsTest,
		}
		if targetID := v.matchExplicitJavaImport(query); targetID != "" {
			ctx.edge.To = targetID

			return true
		}
	}

	return false
}

func (v *edgeVerifier) retargetTestTargetedJavaImport(ctx *javaRetargetCtx) {
	if ctx.srcIsTest || !isJavaTestPath(&javaFilePath{path: ctx.dstPath}) {
		return
	}

	dstPkg := v.javaPackage(&javaFilePath{path: ctx.dstPath})
	targetID := pickJavaCandidate(&javaCandidateQuery{
		nodes:     ctx.nodes,
		ids:       v.javaFilesByPkg[dstPkg],
		srcIsTest: ctx.srcIsTest,
	})

	if targetID != "" && !isJavaTestPath(&javaFilePath{path: ctx.nodes[targetID].FilePath}) {
		ctx.edge.To = targetID
	}
}

func pickJavaCandidate(query *javaCandidateQuery) string {
	if len(query.ids) == 0 {
		return ""
	}

	if !query.srcIsTest {
		for _, id := range query.ids {
			if !isJavaTestPath(&javaFilePath{path: query.nodes[id].FilePath}) {
				return id
			}
		}
	}

	return query.ids[0]
}

func (v *edgeVerifier) matchExplicitJavaImport(query *javaExplicitImportQuery) string {
	suffix := "." + query.localName
	if !strings.HasSuffix(query.imp, suffix) {
		return ""
	}

	direct := &javaCandidateQuery{
		nodes:     query.nodes,
		ids:       v.javaFilesByPkgClass[query.imp],
		srcIsTest: query.srcIsTest,
	}
	if targetID := pickJavaCandidate(direct); targetID != "" {
		return targetID
	}

	owner := strings.TrimSuffix(query.imp, suffix)

	return pickJavaCandidate(&javaCandidateQuery{
		nodes:     query.nodes,
		ids:       v.javaFilesByPkgClass[owner],
		srcIsTest: query.srcIsTest,
	})
}
