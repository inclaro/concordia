package observation

import (
	"path"
	"regexp"
	"strings"
)

const (
	tomlWorkspaceKey    = "workspace"
	tomlDependenciesKey = "dependencies"
	tomlTargetKey       = "target"
	wsDepsHeaderParts   = 2
	wsDepSubHeaderParts = 3
)

var (
	rustUsePattern           = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+(?:::)?([A-Za-z_][A-Za-z0-9_]*)\s*::`)
	rustExternPattern        = regexp.MustCompile(`(?m)^\s*extern\s+crate\s+([A-Za-z_][A-Za-z0-9_]*)`)
	rustPkgNamePattern       = regexp.MustCompile(`(?m)^\s*name\s*=\s*"([^"]+)"`)
	rustPackageAttrPattern   = regexp.MustCompile(`(?:^|[,{.\s])(?:"package"|'package'|package)\s*=\s*["']([^"']+)["']`)
	rustPathAttrPattern      = regexp.MustCompile(`(?:^|[,{.\s])(?:"path"|'path'|path)\s*=\s*["']([^"']+)["']`)
	rustWorkspaceAttrPattern = regexp.MustCompile(`(?:^|[,{.\s])(?:"workspace"|'workspace'|workspace)\s*=\s*true(?:\s*[,}]|\s*$)`)

	rustDepSectionNames = map[string]bool{
		tomlDependenciesKey:  true,
		"dev-dependencies":   true,
		"build-dependencies": true,
	}

	rustNonAliasKeys = map[string]bool{
		"":               true,
		"package":        true,
		"path":           true,
		tomlWorkspaceKey: true,
	}
)

type rustWorkspaceDep struct {
	pkg  string
	raw  string
	path string
}

type rustDeclaredDeps struct {
	names            map[string]bool
	workspaceAliases map[string]bool
	paths            []string
}

type rustDepQuery struct {
	aliases  map[string]bool
	srcDir   string
	dstNorm  string
	rawName  string
	dstClean string
}

type rustCratePath struct {
	baseDir  string
	depPath  string
	dstClean string
}

type rustWorkspaceCheck struct {
	query *rustDepQuery
	dep   *rustWorkspaceDep
	wsDir string
}

type tomlLine struct {
	text string
}

type tomlHeader struct {
	parts []string
}

type rustCrateMatch struct {
	dir   string
	crate string
}

type rustUseCollector struct {
	seen  map[string]bool
	text  string
	roots []string
}

func (v *edgeVerifier) verifyRustImport(endpoints *edgeEndpoints) string {
	v.loadRustCrates()

	src := v.crateDirAndName(&tomlLine{text: endpoints.srcPath})
	dst := v.crateDirAndName(&tomlLine{text: endpoints.dstPath})

	// Same crate or unknown Cargo layout: cannot prove external homonym.
	if dst.crate == "" || src.crate == dst.crate {
		return ""
	}

	// If the source crate's Cargo.toml explicitly declares a dependency on the
	// destination crate (including renamed or `[lib] name` overrides), never prune.
	if v.rustManifestDeclaresDep(&src, &dst) {
		return ""
	}

	roots := v.rustUseRoots(&tomlLine{text: endpoints.srcPath})
	if len(roots) == 0 {
		return ""
	}

	for _, root := range roots {
		if root == dst.crate {
			return ""
		}
	}

	return "external-rust-crate-homonym"
}

func (v *edgeVerifier) rustManifestDeclaresDep(src, dst *rustCrateMatch) bool {
	manifest := v.rustCrateManifests[src.dir]
	if manifest == "" {
		return false
	}

	deps := extractRustDeclaredDeps(&tomlLine{text: manifest})
	query := &rustDepQuery{
		srcDir:   src.dir,
		dstNorm:  normalizeRustCrate(&tomlLine{text: dst.crate}),
		rawName:  normalizeRustCrate(&tomlLine{text: v.rustCrateRawNames[dst.dir]}),
		dstClean: path.Clean(dst.dir),
		aliases:  deps.workspaceAliases,
	}

	if query.matchesDeclaredNames(deps.names) {
		return true
	}

	for _, depPath := range deps.paths {
		if pathMatchesCrateDir(&rustCratePath{baseDir: src.dir, depPath: depPath, dstClean: query.dstClean}) {
			return true
		}
	}

	return v.workspaceInheritsDep(query)
}

func (q *rustDepQuery) matchesDeclaredNames(names map[string]bool) bool {
	if names[q.dstNorm] {
		return true
	}

	return q.rawName != "" && names[q.rawName]
}

func (q *rustDepQuery) matchesPkgName(pkg string) bool {
	if pkg == q.dstNorm {
		return true
	}

	return q.rawName != "" && pkg == q.rawName
}

func (v *edgeVerifier) workspaceInheritsDep(query *rustDepQuery) bool {
	if len(query.aliases) == 0 {
		return false
	}

	wsDir, wsDeps, hasWS := v.workspaceDepsFor(&tomlLine{text: query.srcDir})
	if !hasWS {
		return true
	}

	for alias := range query.aliases {
		wsDep, ok := wsDeps[alias]
		if !ok {
			return true
		}

		if matchesWorkspaceDep(&rustWorkspaceCheck{query: query, wsDir: wsDir, dep: &wsDep}) {
			return true
		}
	}

	return false
}

func matchesWorkspaceDep(check *rustWorkspaceCheck) bool {
	if check.query.matchesPkgName(check.dep.pkg) {
		return true
	}

	if check.dep.path == "" {
		return false
	}

	return pathMatchesCrateDir(&rustCratePath{
		baseDir:  check.wsDir,
		depPath:  check.dep.path,
		dstClean: check.query.dstClean,
	})
}

func (v *edgeVerifier) workspaceDepsFor(srcDir *tomlLine) (wsDir string, deps map[string]rustWorkspaceDep, ok bool) {
	cur := cleanRelDir(srcDir.text)

	for {
		if deps, found := v.rustWorkspaceDeps[cur]; found {
			return cur, deps, true
		}

		if cur == "" {
			return "", nil, false
		}

		parent := path.Dir(cur)
		if parent == "." || parent == cur {
			parent = ""
		}

		cur = parent
	}
}

func cleanRelDir(dir string) string {
	cleaned := path.Clean(dir)
	if cleaned == "." {
		return ""
	}

	return cleaned
}

func normalizeRustCrate(input *tomlLine) string {
	return strings.ReplaceAll(strings.TrimSpace(input.text), "-", "_")
}

func pathMatchesCrateDir(spec *rustCratePath) bool {
	cleaned := path.Clean(spec.depPath)
	if cleaned == "." || cleaned == "" {
		return false
	}

	if spec.baseDir != "" {
		return path.Clean(path.Join(spec.baseDir, cleaned)) == spec.dstClean
	}

	return cleaned == spec.dstClean
}

type rustDepParser struct {
	deps         *rustDeclaredDeps
	headerCrate  string
	pendingCrate string
	braceDepth   int
	inDeps       bool
}

func extractRustDeclaredDeps(manifest *tomlLine) rustDeclaredDeps {
	deps := rustDeclaredDeps{
		names:            map[string]bool{},
		workspaceAliases: map[string]bool{},
	}
	parser := rustDepParser{deps: &deps}

	for rawLine := range strings.SplitSeq(manifest.text, "\n") {
		line := tomlLine{text: strings.TrimSpace(stripTomlComment(&tomlLine{text: rawLine}))}
		if line.text == "" {
			continue
		}

		if strings.HasPrefix(line.text, "[") {
			parser.resetBlock()
			parser.inDeps, parser.headerCrate = handleRustTomlHeader(&line, parser.deps)

			continue
		}

		if !parser.inDeps {
			continue
		}

		parser.stepLine(&line)
	}

	return deps
}

func (p *rustDepParser) resetBlock() {
	p.pendingCrate = ""
	p.braceDepth = 0
}

func (p *rustDepParser) stepLine(line *tomlLine) {
	if p.braceDepth > 0 && p.pendingCrate != "" {
		p.stepPendingBlock(line)

		return
	}

	p.stepNormalLine(line)
}

func (p *rustDepParser) stepPendingBlock(line *tomlLine) {
	recordRustDepAttrs(line, p.deps)

	if rustWorkspaceAttrPattern.MatchString(line.text) {
		p.deps.workspaceAliases[p.pendingCrate] = true
	}

	p.braceDepth += countTomlBraceDelta(line)
	if p.braceDepth <= 0 {
		p.resetBlock()
	}
}

func (p *rustDepParser) stepNormalLine(line *tomlLine) {
	crateAlias := p.resolveLineAlias(line)
	recordRustDepAttrs(line, p.deps)

	if crateAlias == "" {
		return
	}

	if rustWorkspaceAttrPattern.MatchString(line.text) {
		p.deps.workspaceAliases[crateAlias] = true
	}

	p.maybeStartBlock(line, &tomlLine{text: crateAlias})
}

func (p *rustDepParser) maybeStartBlock(line, crateAlias *tomlLine) {
	if p.headerCrate != "" {
		return
	}

	if delta := countTomlBraceDelta(line); delta > 0 {
		p.braceDepth = delta
		p.pendingCrate = crateAlias.text
	}
}

func (p *rustDepParser) resolveLineAlias(line *tomlLine) string {
	if p.headerCrate != "" {
		return normalizeRustCrate(&tomlLine{text: p.headerCrate})
	}

	eqIdx := strings.IndexByte(line.text, '=')
	if eqIdx <= 0 {
		return ""
	}

	firstSeg := firstTomlKeySegment(&tomlLine{text: strings.TrimSpace(line.text[:eqIdx])})
	if rustNonAliasKeys[firstSeg] {
		return ""
	}

	norm := normalizeRustCrate(&tomlLine{text: firstSeg})
	p.deps.names[norm] = true

	return norm
}

func handleRustTomlHeader(line *tomlLine, deps *rustDeclaredDeps) (inDeps bool, crateKey string) {
	header, ok := extractTomlHeaderBody(line)
	if !ok {
		return false, ""
	}

	inDeps, crateKey = classifyRustDepHeader(&header)
	if inDeps && crateKey != "" {
		deps.names[normalizeRustCrate(&tomlLine{text: crateKey})] = true
	}

	return inDeps, crateKey
}

func extractTomlHeaderBody(line *tomlLine) (tomlHeader, bool) {
	if strings.HasPrefix(line.text, "[[") {
		return tomlHeader{}, false
	}

	end := strings.LastIndexByte(line.text, ']')
	if end <= 0 {
		return tomlHeader{}, false
	}

	parts := splitTomlDottedKeys(&tomlLine{text: line.text[1:end]})
	if len(parts) == 0 {
		return tomlHeader{}, false
	}

	return tomlHeader{parts: parts}, true
}

func recordRustDepAttrs(line *tomlLine, deps *rustDeclaredDeps) {
	recordRustPackageAttrs(line, deps)
	recordRustPathAttrs(line, deps)
}

func recordRustPackageAttrs(line *tomlLine, deps *rustDeclaredDeps) {
	for _, match := range rustPackageAttrPattern.FindAllStringSubmatch(line.text, -1) {
		if norm := normalizeRustCrate(&tomlLine{text: match[1]}); norm != "" {
			deps.names[norm] = true
		}
	}
}

func recordRustPathAttrs(line *tomlLine, deps *rustDeclaredDeps) {
	for _, match := range rustPathAttrPattern.FindAllStringSubmatch(line.text, -1) {
		if depPath := strings.TrimSpace(match[1]); depPath != "" {
			deps.paths = append(deps.paths, depPath)
		}
	}
}

func countTomlBraceDelta(line *tomlLine) int {
	var (
		scanner tomlQuoteScanner
		delta   int
	)

	for idx := range len(line.text) {
		quoted, _ := scanner.step(line.text[idx])
		if quoted {
			continue
		}

		switch line.text[idx] {
		case '{':
			delta++
		case '}':
			delta--
		}
	}

	return delta
}

func classifyRustDepHeader(header *tomlHeader) (inDeps bool, crateKey string) {
	if header.isDirectDepTable() {
		return true, ""
	}

	if header.isCrateDepSubtable() {
		return true, header.last()
	}

	return false, ""
}

func (h *tomlHeader) last() string {
	return h.parts[len(h.parts)-1]
}

func (h *tomlHeader) isDirectDepTable() bool {
	if !rustDepSectionNames[h.last()] {
		return false
	}

	if len(h.parts) == 1 {
		return true
	}

	return h.parts[0] == tomlTargetKey
}

func (h *tomlHeader) isCrateDepSubtable() bool {
	if len(h.parts) < wsDepsHeaderParts {
		return false
	}

	if !rustDepSectionNames[h.parts[len(h.parts)-wsDepsHeaderParts]] {
		return false
	}

	if len(h.parts) == wsDepsHeaderParts {
		return true
	}

	return h.parts[0] == tomlTargetKey
}

type tomlQuoteScanner struct {
	quote   byte
	escaped bool
}

func (s *tomlQuoteScanner) step(char byte) (quoted, isDelimiterQuote bool) {
	if s.escaped {
		s.escaped = false

		return true, false
	}

	if s.quote != 0 {
		return s.stepInsideQuote(char)
	}

	if char == '"' || char == '\'' {
		s.quote = char

		return true, true
	}

	return false, false
}

func (s *tomlQuoteScanner) stepInsideQuote(char byte) (quoted, isDelimiterQuote bool) {
	if s.quote == '"' && char == '\\' {
		s.escaped = true

		return true, false
	}

	if char == s.quote {
		s.quote = 0

		return true, true
	}

	return true, false
}

func splitTomlDottedKeys(input *tomlLine) []string {
	var (
		parts   []string
		cur     strings.Builder
		scanner tomlQuoteScanner
	)

	flush := func() {
		if tok := strings.TrimSpace(cur.String()); tok != "" {
			parts = append(parts, tok)
		}

		cur.Reset()
	}

	for idx := range len(input.text) {
		char := input.text[idx]

		quoted, isQuote := scanner.step(char)
		if isQuote {
			continue
		}

		if !quoted && char == '.' {
			flush()

			continue
		}

		cur.WriteByte(char)
	}

	flush()

	return parts
}

func firstTomlKeySegment(key *tomlLine) string {
	parts := splitTomlDottedKeys(key)
	if len(parts) == 0 {
		return ""
	}

	return parts[0]
}

func stripTomlComment(line *tomlLine) string {
	var scanner tomlQuoteScanner

	for idx := range len(line.text) {
		char := line.text[idx]

		quoted, _ := scanner.step(char)
		if !quoted && char == '#' {
			return line.text[:idx]
		}
	}

	return line.text
}

func (v *edgeVerifier) crateDirAndName(filePath *tomlLine) rustCrateMatch {
	bestLen := -1

	var best rustCrateMatch

	for candidateDir, name := range v.rustCrates {
		if !isPathInCrateDir(filePath, &tomlLine{text: candidateDir}) {
			continue
		}

		if len(candidateDir) > bestLen {
			bestLen = len(candidateDir)
			best = rustCrateMatch{dir: candidateDir, crate: name}
		}
	}

	return best
}

func isPathInCrateDir(filePath, candidateDir *tomlLine) bool {
	if candidateDir.text == "" || filePath.text == candidateDir.text {
		return true
	}

	return strings.HasPrefix(filePath.text, candidateDir.text+"/")
}

func (v *edgeVerifier) loadRustCrates() {
	if v.rustLoaded {
		return
	}

	v.rustLoaded = true

	for _, file := range v.files {
		if path.Base(file) != "Cargo.toml" {
			continue
		}

		v.loadCargoManifest(&tomlLine{text: file})
	}
}

func (v *edgeVerifier) loadCargoManifest(file *tomlLine) {
	data, err := v.read(file.text)
	if err != nil {
		return
	}

	dir := cleanRelDir(path.Dir(file.text))
	text := string(data)
	pkgSection := extractTomlPackageSection(&tomlLine{text: text})

	if match := rustPkgNamePattern.FindStringSubmatch(pkgSection); match != nil {
		v.rustCrates[dir] = strings.ReplaceAll(match[1], "-", "_")
		v.rustCrateRawNames[dir] = match[1]
		v.rustCrateManifests[dir] = text
	}

	if isWS, wsDeps := extractRustWorkspaceDeps(&tomlLine{text: text}); isWS {
		v.rustWorkspaceDeps[dir] = wsDeps
	}
}

type rustWorkspaceDepParser struct {
	deps         map[string]rustWorkspaceDep
	headerAlias  string
	pendingAlias string
	braceDepth   int
	isWorkspace  bool
	inWSDeps     bool
	inWSTable    bool
}

func extractRustWorkspaceDeps(manifest *tomlLine) (isWorkspace bool, deps map[string]rustWorkspaceDep) {
	parser := rustWorkspaceDepParser{deps: map[string]rustWorkspaceDep{}}

	for rawLine := range strings.SplitSeq(manifest.text, "\n") {
		line := tomlLine{text: strings.TrimSpace(stripTomlComment(&tomlLine{text: rawLine}))}
		if line.text == "" {
			continue
		}

		if strings.HasPrefix(line.text, "[") {
			parser.handleHeader(&line)

			continue
		}

		parser.stepLine(&line)
	}

	return parser.isWorkspace, parser.deps
}

func (p *rustWorkspaceDepParser) resetHeaderState() {
	p.inWSDeps = false
	p.inWSTable = false
	p.headerAlias = ""
	p.pendingAlias = ""
	p.braceDepth = 0
}

func (p *rustWorkspaceDepParser) handleHeader(line *tomlLine) {
	p.resetHeaderState()

	header, ok := extractTomlHeaderBody(line)
	if !ok || header.parts[0] != tomlWorkspaceKey {
		return
	}

	p.isWorkspace = true
	p.applyWorkspaceHeaderParts(header.parts)
}

func (p *rustWorkspaceDepParser) applyWorkspaceHeaderParts(parts []string) {
	if len(parts) == 1 {
		p.inWSTable = true

		return
	}

	if parts[1] != tomlDependenciesKey {
		return
	}

	if len(parts) == wsDepsHeaderParts {
		p.inWSDeps = true
	} else if len(parts) == wsDepSubHeaderParts {
		p.inWSDeps = true
		p.headerAlias = parts[2]
		ensureWorkspaceDep(p.deps, &tomlLine{text: p.headerAlias})
	}
}

func (p *rustWorkspaceDepParser) stepLine(line *tomlLine) {
	if p.braceDepth > 0 && p.pendingAlias != "" {
		p.stepPendingBlock(line)

		return
	}

	if p.inWSTable {
		p.stepWorkspaceTableLine(line)

		return
	}

	if !p.inWSDeps {
		return
	}

	if p.headerAlias != "" {
		applyWorkspaceDepAttrs(p.deps, &tomlLine{text: p.headerAlias}, line)

		return
	}

	p.stepDepEntryLine(line)
}

func (p *rustWorkspaceDepParser) stepPendingBlock(line *tomlLine) {
	applyWorkspaceDepAttrs(p.deps, &tomlLine{text: p.pendingAlias}, line)

	p.braceDepth += countTomlBraceDelta(line)
	if p.braceDepth <= 0 {
		p.braceDepth = 0
		p.pendingAlias = ""
	}
}

func (p *rustWorkspaceDepParser) stepDepEntryLine(line *tomlLine) {
	eqIdx := strings.IndexByte(line.text, '=')
	if eqIdx <= 0 {
		return
	}

	alias := firstTomlKeySegment(&tomlLine{text: strings.TrimSpace(line.text[:eqIdx])})
	if alias == "" {
		return
	}

	p.recordWorkspaceDepEntry(&tomlLine{text: alias}, line)
}

func (p *rustWorkspaceDepParser) stepWorkspaceTableLine(line *tomlLine) {
	eqIdx := strings.IndexByte(line.text, '=')
	if eqIdx <= 0 {
		return
	}

	keySegs := splitTomlDottedKeys(&tomlLine{text: strings.TrimSpace(line.text[:eqIdx])})
	if len(keySegs) < wsDepsHeaderParts || keySegs[0] != tomlDependenciesKey {
		return
	}

	p.recordWorkspaceDepEntry(&tomlLine{text: keySegs[1]}, line)
}

func (p *rustWorkspaceDepParser) recordWorkspaceDepEntry(alias, line *tomlLine) {
	applyWorkspaceDepLine(p.deps, alias, line)

	if delta := countTomlBraceDelta(line); delta > 0 {
		p.braceDepth = delta
		p.pendingAlias = alias.text
	}
}

func ensureWorkspaceDep(deps map[string]rustWorkspaceDep, alias *tomlLine) string {
	norm := normalizeRustCrate(alias)
	if norm == "" {
		return ""
	}

	if _, exists := deps[norm]; !exists {
		deps[norm] = rustWorkspaceDep{pkg: norm, raw: strings.TrimSpace(alias.text)}
	}

	return norm
}

func applyWorkspaceDepLine(deps map[string]rustWorkspaceDep, alias, line *tomlLine) {
	if ensureWorkspaceDep(deps, alias) == "" {
		return
	}

	applyWorkspaceDepAttrs(deps, alias, line)
}

func applyWorkspaceDepAttrs(deps map[string]rustWorkspaceDep, alias, line *tomlLine) {
	norm := ensureWorkspaceDep(deps, alias)
	if norm == "" {
		return
	}

	entry := deps[norm]
	applyWorkspacePackageAttrs(&entry, line)
	applyWorkspacePathAttrs(&entry, line)
	deps[norm] = entry
}

func applyWorkspacePackageAttrs(entry *rustWorkspaceDep, line *tomlLine) {
	for _, match := range rustPackageAttrPattern.FindAllStringSubmatch(line.text, -1) {
		if pkg := normalizeRustCrate(&tomlLine{text: match[1]}); pkg != "" {
			entry.pkg = pkg
			entry.raw = strings.TrimSpace(match[1])
		}
	}
}

func applyWorkspacePathAttrs(entry *rustWorkspaceDep, line *tomlLine) {
	for _, match := range rustPathAttrPattern.FindAllStringSubmatch(line.text, -1) {
		if depPath := strings.TrimSpace(match[1]); depPath != "" {
			entry.path = depPath
		}
	}
}

func extractTomlPackageSection(manifest *tomlLine) string {
	idx := strings.Index(manifest.text, "[package]")
	if idx < 0 {
		return ""
	}

	rest := manifest.text[idx+len("[package]"):]
	if next := strings.Index(rest, "\n["); next >= 0 {
		return rest[:next]
	}

	return rest
}

func (v *edgeVerifier) rustUseRoots(filePath *tomlLine) []string {
	if cached, ok := v.rustUseCache[filePath.text]; ok {
		return cached
	}

	data, err := v.read(filePath.text)
	if err != nil {
		v.rustUseCache[filePath.text] = nil

		return nil
	}

	collector := rustUseCollector{text: string(data), seen: map[string]bool{}}
	collector.collect(rustUsePattern)
	collector.collect(rustExternPattern)

	v.rustUseCache[filePath.text] = collector.roots

	return collector.roots
}

func (c *rustUseCollector) collect(pattern *regexp.Regexp) {
	for _, match := range pattern.FindAllStringSubmatch(c.text, -1) {
		root := match[1]
		if !c.seen[root] {
			c.seen[root] = true
			c.roots = append(c.roots, root)
		}
	}
}
