package intent

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/jsonschema"
	"github.com/inclaro/concordia/internal/workspace"
)

// idParam is the diagnostic parameter of a unique-id.
const idParam = "id"

// decoratorCheck is the state of one checkDecorators call.
type decoratorCheck struct {
	l       *loader
	seen    map[string]struct{}
	ids     map[string]struct{} // decorator unique-ids
	known   map[string]struct{} // architecture unique-ids, computed once
	version string
	out     []workspace.ResourceRef
}

// decoratorFile is one decorator document and its diagnostic source.
type decoratorFile struct {
	doc  obj
	path string
	uri  string
	data []byte
}

func (f *decoratorFile) src(pointer string) diag.Option {
	return diag.WithSource(diag.Source{URI: f.uri, Pointer: pointer})
}

// checkDecorators validates the decorator documents of ctx.Decorators against the
// decorator definition of the CALM release, against their declared standard, and
// against the architecture. It gives the remote standards that it resolved.
func (l *loader) checkDecorators(version string, seen map[string]struct{}) []workspace.ResourceRef {
	check := &decoratorCheck{l: l, seen: seen, ids: map[string]struct{}{}, version: version, out: []workspace.ResourceRef{}}

	for _, file := range l.ctx.Decorators {
		check.file(file)
	}

	return check.out
}

// decoratorDiag holds the details of one diagnostic emitted against a decorator file.
type decoratorDiag struct {
	code    string
	params  diag.Params
	pointer string
}

// standardRef identifies a decorator standard schema and its local file path.
type standardRef struct {
	local string
	std   string
}

func (c *decoratorCheck) add(f *decoratorFile, d decoratorDiag) {
	c.l.diagnostics = append(c.l.diagnostics, diag.New(d.code, d.params, f.src(d.pointer)))
}

func (c *decoratorCheck) file(file string) {
	uri, err := fsutil.ToPosixRelative(c.l.ctx.Root, file)
	if err != nil {
		uri = fsutil.ToPosix(file)
	}

	dec := &decoratorFile{path: file, uri: uri}

	if problem := dec.read(); problem != "" {
		c.add(dec, decoratorDiag{code: diag.INT001, params: diag.Detail("decorator " + uri + ": " + problem)})

		return
	}

	c.schemas(dec)

	// unique-id among decorators
	if decoratorID, ok := dec.doc["unique-id"].(string); ok {
		if _, dup := c.ids[decoratorID]; dup {
			c.add(dec, decoratorDiag{code: diag.INT004, params: diag.Params{idParam: decoratorID}, pointer: "/unique-id"})
		}

		c.ids[decoratorID] = struct{}{}
	}

	c.architecture(dec)
}

// schemas validates the decorator against the CALM decorator definition, then against
// its declared standard.
func (c *decoratorCheck) schemas(dec *decoratorFile) {
	errs := c.l.set.decorator[c.version].ValidateJSON(dec.data)
	for _, e := range errs {
		c.add(dec, decoratorDiag{code: diag.INT008, params: diag.Detail(e.Message), pointer: e.InstancePath})
	}

	std, _ := dec.doc["$schema"].(string)
	if len(errs) > 0 || std == "" {
		return
	}

	schema := c.decoratorStandard(dec, std)
	if schema == nil {
		return
	}

	for _, e := range schema.ValidateJSON(dec.data) {
		c.add(dec, decoratorDiag{code: diag.INT008, params: diag.Detail(e.Message + " (standard " + std + ")"), pointer: e.InstancePath})
	}
}

// architecture checks target and applies-to against the architecture of this load.
func (c *decoratorCheck) architecture(dec *decoratorFile) {
	targets := strList(dec.doc["target"])
	if len(targets) == 0 {
		return
	}

	if !c.targetsArchitecture(dec, targets) {
		c.add(dec, decoratorDiag{code: diag.INT010, params: diag.Params{"path": c.l.uri}, pointer: "/target"})

		return
	}

	if c.known == nil {
		c.known = map[string]struct{}{}
		collectUniqueIDs(c.l.doc, c.known)
	}

	for i, item := range asArr(dec.doc["applies-to"]) {
		if elementID, ok := item.(string); ok {
			if _, found := c.known[elementID]; !found {
				c.add(dec, decoratorDiag{code: diag.INT009, params: diag.Params{idParam: elementID}, pointer: "/applies-to/" + strconv.Itoa(i)})
			}
		}
	}
}

// read loads and decodes the decorator document into f. It returns "" on success.
func (f *decoratorFile) read() string {
	data, err := os.ReadFile(f.path)
	if err != nil {
		return err.Error()
	}

	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err.Error()
	}

	doc, ok := asObj(parsed)
	if !ok {
		return "document is not a JSON object"
	}

	f.data = data
	f.doc = doc

	return ""
}

// decoratorStandard gives the compiled decorator standard std of the decorator file, or
// nil when there is no standard check or the standard cannot be used (a diagnostic
// is then added).
func (c *decoratorCheck) decoratorStandard(dec *decoratorFile, std string) *jsonschema.Schema {
	if schema, ok := c.l.set.standards[std]; ok {
		return schema
	}

	if strings.HasPrefix(std, calmReleasePrefix) {
		return nil
	}

	src := dec.src("/$schema")

	local, ok := c.decoratorStandardFile(dec, std, src)
	if !ok {
		return nil
	}

	schema, err := (standardRef{local: local, std: std}).compile()
	if err != nil {
		c.l.diagnostics = append(c.l.diagnostics, diag.New(diag.INT001, diag.Detail("decorator standard "+std+": "+err.Error()), src))

		return nil
	}

	return schema
}

// decoratorStandardFile resolves a standard relative to its decorator, preserving its diagnostic source.
func (c *decoratorCheck) decoratorStandardFile(dec *decoratorFile, std string, src diag.Option) (string, bool) {
	if httpURL.MatchString(std) {
		return c.l.noteRemote(std, src, c.seen, &c.out)
	}

	local := std
	if !filepath.IsAbs(local) {
		local = filepath.Join(filepath.Dir(dec.path), filepath.FromSlash(path.Clean(std)))
	}

	resolved, err := c.l.confinedPath(local)
	if errors.Is(err, fsutil.ErrOutsideRoot) {
		c.l.diagnostics = append(c.l.diagnostics, diag.New(diag.INT001, diag.Detail(err.Error()), src))

		return "", false
	}

	if err != nil {
		return local, true
	}

	return resolved, true
}

// compile compiles the JSON Schema file in r. A schema without `$id` gets
// the standard reference r.std (without a fragment) as its ID.
func (r standardRef) compile() (*jsonschema.Schema, error) {
	data, err := os.ReadFile(r.local)
	if err != nil {
		return nil, err
	}

	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, err
	}

	if tree == nil {
		return nil, errNotObject
	}

	id, _, _ := strings.Cut(r.std, "#")

	return compileTree(tree, id)
}

// targetsArchitecture reports whether a target item of the decorator file names the
// architecture of this load.
func (c *decoratorCheck) targetsArchitecture(dec *decoratorFile, targets []string) bool {
	self := filepath.Clean(c.l.abs)

	for _, item := range targets {
		if httpURL.MatchString(item) {
			if c.l.ctx.ArchitectureURL != "" && item == c.l.ctx.ArchitectureURL {
				return true
			}

			continue
		}

		target := filepath.FromSlash(item)
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(dec.path), target)
		}

		if filepath.Clean(target) == self {
			return true
		}
	}

	return false
}

// collectUniqueIDs adds each string value of the key unique-id at any depth.
func collectUniqueIDs(value any, into map[string]struct{}) {
	switch val := value.(type) {
	case []any:
		for _, item := range val {
			collectUniqueIDs(item, into)
		}
	case obj:
		collectObjectUniqueIDs(val, into)
	}
}

func collectObjectUniqueIDs(val obj, into map[string]struct{}) {
	for key, child := range val {
		if s, ok := child.(string); ok && key == "unique-id" {
			into[s] = struct{}{}

			continue
		}

		collectUniqueIDs(child, into)
	}
}
