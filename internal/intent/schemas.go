package intent

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/jsonschema"
	"github.com/inclaro/concordia/internal/workspace"
)

//go:embed schemas
var schemaFS embed.FS

// Schema IDs.
const (
	// ExtSchemaID is the ID of the Concordia extension schema.
	ExtSchemaID = "https://concordia.io/schemas/extensions.schema.json"
)

const (
	extFile           = "schemas/concordia-extensions.schema.json"
	extPrefix         = ExtSchemaID + "#/$defs/"
	calmReleasePrefix = "https://calm.finos.org/release/"
	calmDraftPrefix   = "https://calm.finos.org/draft/"
	standardsDir      = "schemas/standards/deployment-1.0"
)

// CalmSchemaID is the ID of the CALM schema of a release version.
func CalmSchemaID(version string) string {
	return calmReleasePrefix + version + "/meta/calm.json"
}

// CalmDecoratorID is the ID of the decorator definition of a CALM release.
func CalmDecoratorID(version string) string {
	return calmReleasePrefix + version + "/meta/decorators.json#/defs/decorator"
}

// standardIDs are the IDs of the built-in decorator standards.
var standardIDs = []string{
	"https://calm.finos.org/standards/deployment/1.0/deployment.decorator.standard.json",
	"https://calm.finos.org/standards/deployment/1.0/kubernetes.decorator.standard.json",
}

// SchemaVersionOf gives the CALM release that the `$schema` of a document names.
// A document without `$schema` is workspace.DefaultCalmSchemaVersion. ok is false
// when `$schema` names no supported release.
func SchemaVersionOf(doc map[string]any) (version string, ok bool) {
	declared, present := doc["$schema"]
	if !present {
		return workspace.DefaultCalmSchemaVersion, true
	}

	for _, v := range workspace.CalmSchemaVersions {
		if declared == CalmSchemaID(v) {
			return v, true
		}
	}

	return "", false
}

// schemaURL is a `$schema` or `$ref` URL string inside a CALM document or pattern.
type schemaURL string

// schemaDocRef identifies a schema-bearing document on disk and its workspace context.
type schemaDocRef struct {
	root     string
	path     string
	uri      string
	declared schemaURL
}

// ReadSchemaVersion reads the CALM document at path and gives its release.
// A read or JSON error, or a document that is not an object, is a CO-INT-001
// *diag.Error. An unsupported CALM release `$schema` is a CO-INT-003 *diag.Error.
// A `$schema` that names a pattern gives the PatternRelease of a local pattern,
// and workspace.DefaultCalmSchemaVersion for a remote pattern or a pattern that
// cannot be read (the loader reports those problems). uri is the diagnostic source.
func ReadSchemaVersion(root, path, uri string) (string, error) {
	ref := schemaDocRef{root: root, path: path, uri: uri}

	doc, err := ref.read()
	if err != nil {
		return "", err
	}

	if declared, ok := doc["$schema"].(string); ok && !schemaURL(declared).isCalm() {
		ref.declared = schemaURL(declared)

		return ref.patternRelease(), nil
	}

	version, ok := SchemaVersionOf(doc)
	if !ok {
		return "", diag.Fail(diag.INT003, diag.Params{paramSchema: declaredSchemaText(doc["$schema"])},
			diag.WithSource(diag.Source{URI: uri, Pointer: "/$schema"}))
	}

	return version, nil
}

// read reads the JSON object at r.path. Any failure is a CO-INT-001
// *diag.Error with r.uri as the diagnostic source.
func (r schemaDocRef) read() (map[string]any, error) {
	failure := func(detail string) error {
		return diag.Fail(diag.INT001, diag.Detail(detail), diag.WithSource(diag.Source{URI: r.uri}))
	}

	data, err := os.ReadFile(r.path)
	if err != nil {
		return nil, failure(err.Error())
	}

	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, failure(err.Error())
	}

	doc, isObj := parsed.(map[string]any)
	if !isObj {
		return nil, failure("document is not a JSON object")
	}

	return doc, nil
}

// patternRelease gives the release of the pattern that a document at
// r.path names in `$schema`. A remote pattern or a pattern that cannot be read
// gives workspace.DefaultCalmSchemaVersion.
func (r schemaDocRef) patternRelease() string {
	declared := string(r.declared)
	if httpURL.MatchString(declared) {
		return workspace.DefaultCalmSchemaVersion
	}

	file := declared
	if !filepath.IsAbs(file) {
		file = filepath.Join(filepath.Dir(r.path), filepath.FromSlash(pathpkg.Clean(declared)))
	}

	rel, err := filepath.Rel(r.root, file)
	if err != nil {
		return workspace.DefaultCalmSchemaVersion
	}

	file, err = fsutil.Confine(r.root, filepath.ToSlash(rel))
	if err != nil {
		return workspace.DefaultCalmSchemaVersion
	}

	_, pattern, err := readObjectFile(file)
	if err != nil {
		return workspace.DefaultCalmSchemaVersion
	}

	return PatternRelease(pattern)
}

// PatternRelease gives the CALM release that a pattern builds on: the release of
// the first `$ref` or `$schema` string (keys in sorted order, depth first) of the
// form https://calm.finos.org/release/<r>/meta/… with a supported <r>. A pattern
// without one gives workspace.DefaultCalmSchemaVersion.
func PatternRelease(pattern map[string]any) string {
	if r, ok := firstSchemaRef(pattern, schemaURL.release); ok {
		return r
	}

	return workspace.DefaultCalmSchemaVersion
}

// firstSchemaRef gives the first result of pick on a `$ref` or `$schema` string
// of a document (keys in sorted order, depth first).
func firstSchemaRef(value any, pick func(schemaURL) (string, bool)) (string, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return firstSchemaRefInMap(typed, pick)
	case []any:
		for _, item := range typed {
			if r, ok := firstSchemaRef(item, pick); ok {
				return r, true
			}
		}
	}

	return "", false
}

type schemaEntry struct {
	value any
	key   string
}

func schemaRefURL(entry schemaEntry) (schemaURL, bool) {
	if entry.key != keyRef && entry.key != keySchema {
		return "", false
	}

	text, isStr := entry.value.(string)

	return schemaURL(text), isStr
}

func firstSchemaRefInMap(tree map[string]any, pick func(schemaURL) (string, bool)) (string, bool) {
	for _, key := range sortedKeys(tree) {
		if ref, isRef := schemaRefURL(schemaEntry{key: key, value: tree[key]}); isRef {
			if r, ok := pick(ref); ok {
				return r, true
			}
		}

		if r, ok := firstSchemaRef(tree[key], pick); ok {
			return r, true
		}
	}

	return "", false
}

// release gives the supported CALM release of a URL https://calm.finos.org/release/<r>/meta/….
func (u schemaURL) release() (string, bool) {
	rest, ok := strings.CutPrefix(string(u), calmReleasePrefix)
	if !ok {
		return "", false
	}

	release, tail, ok := strings.Cut(rest, "/")
	if !ok || !strings.HasPrefix(tail, "meta/") {
		return "", false
	}

	if !slices.Contains(workspace.CalmSchemaVersions, release) {
		return "", false
	}

	return release, true
}

// isCalm says whether a URL names a schema of a CALM release or draft (and not a pattern).
func (u schemaURL) isCalm() bool {
	raw := string(u)

	return strings.HasPrefix(raw, calmReleasePrefix) || strings.HasPrefix(raw, calmDraftPrefix)
}

// declaredSchemaText gives a `$schema` value as text for CO-INT-003.
func declaredSchemaText(v any) string {
	if text, ok := v.(string); ok {
		return text
	}

	return canonjson.MustString(v)
}

// unsupportedRelease finds the first `$ref` or `$schema` string of a document
// (keys in sorted order, depth first) that names a CALM release schema that
// Concordia does not support.
func unsupportedRelease(value any) (string, bool) {
	return firstSchemaRef(value, schemaURL.unsupported)
}

// unsupported gives the URL when it names a CALM release schema that
// Concordia does not support.
func (u schemaURL) unsupported() (string, bool) {
	if !u.isCalm() {
		return "", false
	}

	if _, ok := u.release(); ok {
		return "", false
	}

	return string(u), true
}

// newRegistry shares immutable documents, but never compiler state.
func newRegistry() (*jsonschema.Registry, error) {
	docs, err := baseDocs()
	if err != nil {
		return nil, err
	}

	reg := jsonschema.NewRegistry()
	for _, doc := range docs.documents {
		if err := reg.AddParsed(doc.id, doc.tree); err != nil {
			return nil, err
		}
	}

	for _, v := range workspace.CalmSchemaVersions {
		// CALM CLI (AJV) does not assert this vocabulary either.
		reg.AllowVocabulary(calmReleasePrefix + v + "/meta/core.json")
	}

	return reg, nil
}

type schemaSet struct {
	calm                        map[string]*jsonschema.Schema
	decorator                   map[string]*jsonschema.Schema // key: CALM release
	timeline                    map[string]*jsonschema.Schema // key: CALM release
	standards                   map[string]*jsonschema.Schema // key: $id
	node, relationship, control *jsonschema.Schema
}

var schemas = sync.OnceValues(func() (*schemaSet, error) {
	reg, err := newRegistry()
	if err != nil {
		return nil, err
	}

	return compileSchemaSet(reg)
})

func compileSchemaSet(reg *jsonschema.Registry) (*schemaSet, error) {
	set := &schemaSet{
		calm:      map[string]*jsonschema.Schema{},
		decorator: map[string]*jsonschema.Schema{},
		timeline:  map[string]*jsonschema.Schema{},
		standards: map[string]*jsonschema.Schema{},
	}

	if err := set.compileExtensions(reg); err != nil {
		return nil, err
	}

	if err := set.compileReleases(reg); err != nil {
		return nil, err
	}

	if err := set.compileStandards(reg); err != nil {
		return nil, err
	}

	return set, nil
}

func (s *schemaSet) compileExtensions(reg *jsonschema.Registry) error {
	for _, item := range []struct {
		dst **jsonschema.Schema
		id  string
	}{
		{&s.node, extPrefix + "node"},
		{&s.relationship, extPrefix + "relationship"},
		{&s.control, extPrefix + "controlConfig"},
	} {
		compiled, err := reg.Compile(item.id)
		if err != nil {
			return fmt.Errorf("compile %s: %w", item.id, err)
		}

		*item.dst = compiled
	}

	return nil
}

func (s *schemaSet) compileReleases(reg *jsonschema.Registry) error {
	for _, release := range workspace.CalmSchemaVersions {
		compiled, err := reg.Compile(CalmSchemaID(release))
		if err != nil {
			return fmt.Errorf("compile CALM %s: %w", release, err)
		}

		s.calm[release] = compiled

		decorator, err := reg.Compile(CalmDecoratorID(release))
		if err != nil {
			return fmt.Errorf("compile CALM %s decorator: %w", release, err)
		}

		s.decorator[release] = decorator

		timeline, err := reg.Compile(CalmTimelineID(release))
		if err != nil {
			return fmt.Errorf("compile CALM %s timeline: %w", release, err)
		}

		s.timeline[release] = timeline
	}

	return nil
}

func (s *schemaSet) compileStandards(reg *jsonschema.Registry) error {
	for _, id := range standardIDs {
		compiled, err := reg.Compile(id)
		if err != nil {
			return fmt.Errorf("compile decorator standard %s: %w", id, err)
		}

		s.standards[id] = compiled
	}

	return nil
}
