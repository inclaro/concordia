package intent

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/workspace"
)

// ruleNodeDetails is the rule ID of the node-details rule of the CALM CLI.
const ruleNodeDetails = "node-details-validation"

// nodeDetails ports validate-node-details.ts: each `details.detailed-architecture`
// of a node is validated again with the CALM CLI rules, below the pointer of the
// reference. A reference is validated once per load; a reference that could not
// be read is reported at each node that names it.
func (l *loader) nodeDetails() {
	if !calmCoreParses(l.doc) {
		return
	}

	for i, raw := range asArr(l.doc["nodes"]) {
		l.validateNodeDetail(i, raw)
	}
}

// detailSource identifies a detailed-architecture document referenced from a node.
type detailSource struct {
	doc     obj
	details obj
	file    string
	pointer string
	data    []byte
}

// detailRef identifies a detailed-architecture reference and its JSON Pointer.
type detailRef struct {
	ref     string
	pointer string
}

func (r detailRef) key() string {
	if httpURL.MatchString(r.ref) || filepath.IsAbs(r.ref) {
		return r.ref
	}

	return path.Clean(r.ref)
}

func (l *loader) validateNodeDetail(index int, raw any) {
	node, _ := raw.(obj)
	details, _ := node["details"].(obj)

	ref, _ := details["detailed-architecture"].(string)
	if ref == "" {
		return
	}

	target := detailRef{
		ref:     ref,
		pointer: "/nodes/" + strconv.Itoa(index) + "/details/detailed-architecture",
	}

	key := target.key()
	if read, seen := l.visited[key]; seen && read {
		return
	}

	// As in the CALM CLI, a relative reference is relative to the working
	// directory: the workspace root.
	file, ok := l.rootFile(target)
	if !ok {
		l.visited[key] = false

		return
	}

	data, sub, err := readObjectFile(file)
	if err != nil {
		l.visited[key] = false
		l.add(diag.INT014, diag.Detail(fmt.Sprintf("Could not load detailed-architecture '%s': %s", target.ref, err)), target.pointer,
			diag.WithRule(ruleNodeDetails))

		return
	}

	l.visited[key] = true
	l.runDetailLoader(&detailSource{file: file, pointer: target.pointer, data: data, doc: sub, details: details})
}

func (l *loader) runDetailLoader(src *detailSource) {
	child := &loader{
		ctx: l.ctx, abs: src.file, uri: l.uri, doc: src.doc, set: l.set, remote: l.remote,
		prefix: l.prefix + src.pointer, visited: l.visited,
	}

	version, pattern := child.detailPattern(src.details)

	var patterns []patternFile
	if pattern != nil {
		patterns = append(patterns, *pattern)
	}

	child.calmRules(src.data, version, patterns, pattern != nil)
	l.diagnostics = append(l.diagnostics, child.diagnostics...)
}

// detailPattern finds the pattern of a detailed architecture: the
// `details.required-pattern` of the node, else the `$schema` of the document.
// A CALM release (or no `$schema`) gives the release and no pattern. As in the CALM
// CLI, only an http(s) pattern loads; a pattern that cannot be read is skipped
// without a diagnostic.
func (l *loader) detailPattern(details obj) (string, *patternFile) {
	for _, ref := range l.detailPatternRefs(details) {
		if version, pattern, ok := l.resolveDetailPatternRef(schemaURL(ref)); ok {
			return version, pattern
		}
	}

	return workspace.DefaultCalmSchemaVersion, nil
}

func (l *loader) detailPatternRefs(details obj) []string {
	var refs []string

	if required, ok := details["required-pattern"].(string); ok && required != "" {
		refs = append(refs, required)
	}

	if declared, ok := l.doc[keySchema].(string); ok && declared != "" {
		refs = append(refs, declared)
	}

	return refs
}

func (l *loader) resolveDetailPatternRef(ref schemaURL) (string, *patternFile, bool) {
	raw := string(ref)
	if ref.isCalm() {
		version, ok := SchemaVersionOf(obj{keySchema: raw})

		return version, nil, ok
	}

	if !httpURL.MatchString(raw) {
		return "", nil, false
	}

	file, ok := l.remoteFileQuiet(ref)
	if !ok {
		return "", nil, false
	}

	_, tree, err := readObjectFile(file)
	if err != nil {
		return "", nil, false
	}

	return PatternRelease(tree), &patternFile{URI: raw, AbsPath: file}, true
}

// rootFile is localFile with a relative path from the workspace root.
func (l *loader) rootFile(target detailRef) (string, bool) {
	if httpURL.MatchString(target.ref) || filepath.IsAbs(target.ref) {
		return l.localFile(target.ref, target.pointer, nil, nil)
	}

	return l.localFile(filepath.Join(l.ctx.Root, filepath.FromSlash(path.Clean(target.ref))), target.pointer, nil, nil)
}

// remoteFileQuiet resolves a remote URL like resolveRemote, without a diagnostic.
func (l *loader) remoteFileQuiet(ref schemaURL) (string, bool) {
	raw := string(ref)
	if p, ok := l.mapped(raw); ok {
		return p, true
	}

	if l.ctx.Remote == nil {
		return "", false
	}

	base, _, _ := strings.Cut(raw, "#")
	p, _, _ := l.ctx.Remote(base)

	return p, p != ""
}

// readObjectFile reads a JSON file whose value is an object.
func readObjectFile(file string) (data []byte, tree obj, err error) {
	value, err := readJSONFile(file)
	if err != nil {
		return nil, nil, err
	}

	tree, ok := value.(obj)
	if !ok {
		return nil, nil, errNotObject
	}

	data, err = json.Marshal(tree)
	if err != nil {
		return nil, nil, err
	}

	return data, tree, nil
}
