package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// fixtureDirs are the upstream directories with test fixtures.
var fixtureDirs = []string{"cli/test_fixtures", "shared/test_fixtures"}

// Document kinds of Classify.
const (
	KindNone         = ""
	KindArchitecture = ModeArchitecture
	KindPattern      = ModePattern
	KindTimeline     = ModeTimeline
)

type fixtureDoc map[string]any

func (d fixtureDoc) hasMoments() bool {
	_, ok := d["moments"]

	return ok
}

func (d fixtureDoc) properties() fixtureDoc {
	props, _ := d["properties"].(map[string]any)

	return fixtureDoc(props)
}

func (d fixtureDoc) hasNodesOrRelationships() bool {
	if _, ok := d["nodes"]; ok {
		return true
	}

	_, ok := d["relationships"]

	return ok
}

// Classify gives the validation mode of a fixture file, or KindNone.
func Classify(data []byte) string {
	var doc fixtureDoc
	if json.Unmarshal(data, &doc) != nil || doc == nil {
		return KindNone
	}

	switch {
	case doc.hasMoments():
		return KindTimeline
	case doc.properties().hasNodesOrRelationships():
		return KindPattern
	case doc.hasNodesOrRelationships():
		return KindArchitecture
	default:
		return KindNone
	}
}

// CaseName gives the case name of an upstream fixture directory ("/" path in the checkout).
func CaseName(upstreamPath string) string {
	return strings.ReplaceAll(upstreamPath, "/", "__")
}

// RunName gives the run name of a file ("/" path in the case).
func RunName(file string) string {
	return strings.ReplaceAll(strings.TrimSuffix(file, ".json"), "/", "__")
}

type fixtureImporter struct {
	opts *RecordOptions
	root string
}

type fixtureDirSpec struct {
	rel string
}

type fixtureCaseSpec struct {
	keep         func(rel string) bool
	dst          string
	src          string
	upstreamPath string
}

type fixtureFile struct {
	rel string
}

// importFixtures makes a case for each upstream fixture directory.
func importFixtures(opts *RecordOptions) error {
	root := filepath.Join(opts.Cases, CasesDir, upstreamCase)
	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("remove %s: %w", root, err)
	}

	importer := &fixtureImporter{opts: opts, root: root}

	for _, fixture := range fixtureDirs {
		if err := importer.importDir(fixtureDirSpec{rel: fixture}); err != nil {
			return err
		}
	}

	return nil
}

// importDir makes a case for the JSON files of an upstream fixture
// directory and a case for each of its subdirectories.
func (imp *fixtureImporter) importDir(spec fixtureDirSpec) error {
	src := filepath.Join(imp.opts.Upstream, filepath.FromSlash(spec.rel))

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", spec.rel, err)
	}

	topCase := &fixtureCaseSpec{
		dst:          filepath.Join(imp.root, CaseName(spec.rel)),
		src:          src,
		upstreamPath: spec.rel,
		keep:         func(rel string) bool { return !strings.Contains(rel, "/") && strings.HasSuffix(rel, ".json") },
	}
	if err := topCase.importCase(); err != nil {
		return err
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		subCase := &fixtureCaseSpec{
			dst:          filepath.Join(imp.root, CaseName(spec.rel+"/"+e.Name())),
			src:          filepath.Join(src, e.Name()),
			upstreamPath: spec.rel + "/" + e.Name(),
			keep:         func(rel string) bool { return strings.HasSuffix(rel, ".json") },
		}
		if err := subCase.importCase(); err != nil {
			return err
		}
	}

	return nil
}

func (spec *fixtureCaseSpec) importCase() error {
	if err := CopyDir(spec.src, spec.dst, spec.keep); err != nil {
		return err
	}

	files, err := spec.copiedFiles()
	if err != nil {
		return err
	}

	fixtureCase := Case{Origin: "upstream:" + spec.upstreamPath, Runs: []Run{}}

	for _, file := range files {
		run, ok, err := spec.buildRun(fixtureFile{rel: file})
		if err != nil {
			return err
		}

		if ok {
			fixtureCase.Runs = append(fixtureCase.Runs, run)
		}
	}

	if len(fixtureCase.Runs) == 0 {
		return os.RemoveAll(spec.dst)
	}

	return writeJSON(filepath.Join(spec.dst, CaseFile), fixtureCase)
}

// copiedFiles gives the sorted slash paths of the files below spec.dst.
func (spec *fixtureCaseSpec) copiedFiles() ([]string, error) {
	var files []string

	err := filepath.WalkDir(spec.dst, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		rel, err := filepath.Rel(spec.dst, p)
		if err != nil {
			return err
		}

		files = append(files, filepath.ToSlash(rel))

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", spec.dst, err)
	}

	slices.Sort(files)

	return files, nil
}

// buildRun makes the run of a copied fixture file. It gives false when the
// file is not a fixture of a validation run.
func (spec *fixtureCaseSpec) buildRun(file fixtureFile) (Run, bool, error) {
	base := path.Base(file.rel)
	if base == urlMappingFile || strings.HasSuffix(base, "_output.json") {
		return Run{}, false, nil
	}

	data, err := os.ReadFile(filepath.Join(spec.dst, filepath.FromSlash(file.rel)))
	if err != nil {
		return Run{}, false, fmt.Errorf("read fixture: %w", err)
	}

	run := Run{Name: RunName(file.rel), Mode: Classify(data)}

	switch run.Mode {
	case KindNone:
		return Run{}, false, nil
	case KindTimeline:
		run.Timeline = file.rel
	case KindPattern:
		run.Pattern = file.rel
	case KindArchitecture:
		run.Architecture = file.rel
	}

	run.URLMapping = nearestURLMapping(spec.dst, file.rel)

	return run, true, nil
}

// nearestURLMapping gives the url mapping file in the directory of file or the
// nearest parent (up to the case directory), or "".
func nearestURLMapping(caseDir, file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		candidate := path.Join(dir, urlMappingFile)
		if _, err := os.Stat(filepath.Join(caseDir, filepath.FromSlash(candidate))); err == nil {
			return candidate
		}

		if path.Dir(dir) == dir {
			return ""
		}
	}
}
