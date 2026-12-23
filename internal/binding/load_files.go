package binding

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/jsonschema"
	"github.com/inclaro/concordia/internal/yamlparse"
)

var skipDirs = []string{".git", "node_modules", ".concordia", "dist"}

// ExpandFileGlobs gives the workspace files (relative "/" paths, sorted) that match the globs.
func ExpandFileGlobs(root string, globs []string) ([]string, error) {
	if len(globs) == 0 {
		return []string{}, nil
	}

	out := []string{}
	walker := &dirWalk{root: root, match: fsutil.GlobMatcher(globs), out: &out}

	err := filepath.WalkDir(root, walker.walk)
	if err != nil {
		return nil, fmt.Errorf("walk workspace %s: %w", root, err)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out, nil
}

type dirWalk struct {
	match func(string) bool
	out   *[]string
	root  string
}

func (w *dirWalk) walk(current string, entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}

	if entry.IsDir() {
		if current != w.root && isSkippedDir(entry) {
			return filepath.SkipDir
		}

		return nil
	}

	if !entry.Type().IsRegular() {
		return nil
	}

	rel, relErr := fsutil.ToPosixRelative(w.root, current)
	if relErr != nil {
		return relErr
	}

	if w.match(rel) {
		*w.out = append(*w.out, rel)
	}

	return nil
}

// isSkippedDir reports whether a directory entry is excluded from workspace traversal.
func isSkippedDir(entry fs.DirEntry) bool {
	return slices.Contains(skipDirs, entry.Name())
}

type bindingFile struct {
	root string
	path string
}

type fileProblem struct {
	detail  string
	pointer string
	line    int
}

// readSet reads and validates one BindingSet file.
func readSet(root, file string) ([]rawBinding, []diag.Diagnostic) {
	return (bindingFile{root: root, path: file}).read()
}

func (f bindingFile) read() ([]rawBinding, []diag.Diagnostic) {
	text, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(f.path)))
	if err != nil {
		return nil, f.cannotParse(err)
	}

	doc, problems := yamlparse.Parse(text)
	if len(problems) > 0 {
		return nil, f.yamlProblems(problems)
	}

	if errs := bindingSchema().Validate(doc); len(errs) > 0 {
		return nil, f.schemaProblems(errs)
	}

	return f.decodeRawSet(doc)
}

// problem makes the CO-BND-002 diagnostic of a BindingSet file.
func (f bindingFile) problem(p fileProblem) diag.Diagnostic {
	return diag.New(diag.BND002, diag.Detail(p.detail),
		diag.WithSource(diag.Source{URI: f.path, Pointer: p.pointer, Line: p.line}))
}

// cannotParse makes the one diagnostic of a BindingSet file that cannot be parsed.
func (f bindingFile) cannotParse(err error) []diag.Diagnostic {
	return []diag.Diagnostic{f.problem(fileProblem{detail: "cannot parse: " + err.Error()})}
}

func (f bindingFile) yamlProblems(problems []yamlparse.Problem) []diag.Diagnostic {
	out := make([]diag.Diagnostic, len(problems))
	for i, p := range problems {
		out[i] = f.problem(fileProblem{detail: "cannot parse: " + p.Message, line: p.Line})
	}

	return out
}

func (f bindingFile) schemaProblems(errs []jsonschema.Error) []diag.Diagnostic {
	out := make([]diag.Diagnostic, len(errs))
	for i, e := range errs {
		out[i] = f.problem(fileProblem{detail: e.Message, pointer: e.InstancePath})
	}

	return out
}

// decodeRawSet decodes the parsed document of a BindingSet file.
func (f bindingFile) decodeRawSet(doc any) ([]rawBinding, []diag.Diagnostic) {
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, f.cannotParse(err)
	}

	var set rawBindingSet
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, f.cannotParse(err)
	}

	return set.Bindings, nil
}
