package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/inclaro/concordia/internal/bundle"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/redact"
	"github.com/inclaro/concordia/internal/remote"
	"github.com/inclaro/concordia/internal/reporting"
	"github.com/inclaro/concordia/internal/workspace"
)

const resultsBundlePath = "results/results.json"

// bundleFiles collects the files of a bundle by their path in it.
type bundleFiles struct {
	wsp      *workspace.Workspace
	run      *conformance.Run
	byPath   map[string][]byte
	refusals []PathRefusalError
}

// readConfined reads the workspace-relative "/" path of a bundle input. A path that leaves the
// workspace root (absolute, "..", or a symbolic link out of it) is refused: it gives no content
// and a returned path refusal, and ok is false. A path that is not a file of the
// workspace (a built-in pack) is skipped silently.
func (f *bundleFiles) readConfined(rel, what string) (data []byte, ok bool, err error) {
	if rel == "" || strings.HasPrefix(rel, "builtin:") {
		return nil, false, nil
	}

	abs, err := fsutil.Confine(f.wsp.Root, rel)
	if errors.Is(err, fsutil.ErrOutsideRoot) {
		f.refusals = append(f.refusals, PathRefusalError{Path: rel, Cause: err})

		return nil, false, nil
	}

	if err != nil {
		return nil, false, fmt.Errorf("read %s %s: %w", what, rel, err)
	}

	data, err = os.ReadFile(abs) //nolint:gosec // Confine resolved the path below the workspace root.
	if err != nil {
		return nil, false, fmt.Errorf("read %s %s: %w", what, rel, err)
	}

	return data, true, nil
}

// addConfined adds the confined file of a bundle input as `inputs/<path>`, unless it is refused or skipped.
func (f *bundleFiles) addConfined(rel, what string) error {
	data, ok, err := f.readConfined(rel, what)
	if err != nil {
		return err
	}

	if ok {
		f.byPath["inputs/"+rel] = data
	}

	return nil
}

// addInputs adds the inputs of the run, the URL mapping of the architecture with its mapped files, and the locked
// cache files as `inputs/<path>` entries. A path that leaves the workspace root is refused (CO-REP-006) and left out.
func (f *bundleFiles) addInputs(run *conformance.Run) error {
	for _, ref := range inputRefsOf(&run.Inputs) {
		if err := f.addConfined(ref.Path, "input"); err != nil {
			return err
		}
	}

	if err := f.addURLMapping(); err != nil {
		return err
	}

	if err := f.addLockedResources(); err != nil {
		return err
	}

	redactInputFiles(run.Inputs.Traces, f.byPath)
	redactInputFiles(run.Inputs.Decisions, f.byPath)

	return nil
}

// redactInputFiles removes secrets from the recorded trace and decision files held by the bundle.
func redactInputFiles(refs []conformance.InputRef, byPath map[string][]byte) {
	for _, ref := range refs {
		name := "inputs/" + ref.Path
		if data, ok := byPath[name]; ok {
			text, _ := redact.Default().Redact(ref.Path, string(data))
			byPath[name] = []byte(text)
		}
	}
}

// addURLMapping adds the URL mapping file (architecture.urlMapping) and each file that it maps inside the workspace as
// `inputs/<path>`, so that `diff` loads the architecture of the bundle with the same mapping. An entry resolves
// against the directory of the mapping file, as intent.LoadURLMapping does. An absolute entry, an entry that leaves
// the workspace, and a mapped file that does not exist are left out.
func (f *bundleFiles) addURLMapping() error {
	name := f.wsp.Architecture.URLMapping
	if name == "" {
		return nil
	}

	name = path.Clean(filepath.ToSlash(name))

	data, ok, err := f.readConfined(name, "url mapping")
	if err != nil || !ok {
		return err
	}

	f.byPath["inputs/"+name] = data

	var entries map[string]string
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("parse url mapping %s: %w", name, err)
	}

	for _, entry := range entries {
		rel, ok := mappedPath(path.Dir(name), entry)
		if !ok {
			continue
		}

		if err := f.addMappedFile(rel); err != nil {
			return err
		}
	}

	return nil
}

// mappedPath gives the workspace-relative path of a mapping entry, resolved against the directory of the mapping
// file. An absolute entry (checked before the join, which would make it relative) or one that leaves the workspace
// gives false.
func mappedPath(dir, entry string) (string, bool) {
	slashed := filepath.ToSlash(entry)
	if filepath.IsAbs(entry) || path.IsAbs(slashed) {
		return "", false
	}

	rel := path.Join(dir, slashed)

	return rel, filepath.IsLocal(filepath.FromSlash(rel))
}

// addMappedFile adds one mapped file of the URL mapping; a file that does not exist is left out.
func (f *bundleFiles) addMappedFile(rel string) error {
	err := f.addConfined(rel, "mapped file")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

// addLockedResources adds the cache files that the lock lists as `inputs/<path>` entries.
func (f *bundleFiles) addLockedResources() error {
	lock, found, err := workspace.ReadLock(workspace.LockPathFor(f.wsp.Root))
	if err != nil {
		return err
	}

	if !found {
		return nil
	}

	for _, res := range lock.Resources {
		if !strings.HasPrefix(res.Path, remote.CacheDir) {
			continue
		}

		if err := f.addConfined(res.Path, "locked resource"); err != nil {
			return err
		}
	}

	return nil
}

// Collect gives the files of the bundle of the job, the records of the values that were removed from them, and
// the views of the bundle.
func Collect(ctx context.Context, input *Input) (Contents, error) {
	files := &bundleFiles{wsp: input.Workspace, run: input.Run, byPath: map[string][]byte{}}
	contents, err := files.collect(ctx, input)
	contents.Refusals = files.refusals

	return contents, err
}

func (f *bundleFiles) collect(ctx context.Context, input *Input) (Contents, error) {
	if err := f.addResultFiles(); err != nil {
		return Contents{}, err
	}

	viewEntries, err := f.addViews(ctx, input.Git)
	if err != nil {
		return Contents{}, err
	}

	records, err := f.addEvaluationFiles()
	if err != nil {
		return Contents{}, err
	}

	optional, err := f.addOptionalFiles(&input.Options)
	if err != nil {
		return Contents{}, err
	}

	return Contents{Entries: f.entries(), Records: append(records, optional...), Views: viewEntries}, nil
}

// addResultFiles adds the results, the coverage files, the inputs, and the scoped waivers of the run.
func (f *bundleFiles) addResultFiles() error {
	results, err := conformance.CanonicalJSON(f.run)
	if err != nil {
		return fmt.Errorf("encode results: %w", err)
	}

	f.byPath[resultsBundlePath] = results

	sarif, err := reporting.Render(reporting.FormatSARIF, f.run, reporting.PrettyOptions{})
	if err != nil {
		return fmt.Errorf("encode sarif: %w", err)
	}

	f.byPath["results/results.sarif"] = sarif

	if err := f.addCoverage(); err != nil {
		return err
	}

	if err := f.addInputs(f.run); err != nil {
		return err
	}

	return f.addScopedWaivers()
}

// addCoverage adds the coverage files that `index` wrote as `coverage/<name>`.
func (f *bundleFiles) addCoverage() error {
	coverage, err := os.ReadDir(filepath.Join(f.wsp.Root, "build", "concordia"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("find coverage files: %w", err)
	}

	for _, entry := range coverage {
		name := entry.Name()
		if !strings.HasPrefix(name, "coverage") || !strings.HasSuffix(name, ".json") {
			continue
		}

		data, ok, err := f.readConfined("build/concordia/"+name, "coverage file")
		if err != nil {
			return err
		}

		if ok {
			f.byPath["coverage/"+name] = data
		}
	}

	return nil
}

// addScopedWaivers adds the scoped waivers of the run, when it has any.
func (f *bundleFiles) addScopedWaivers() error {
	if len(f.run.Exceptions.ScopedWaivers) == 0 {
		return nil
	}

	scopedWaivers, err := conformance.ScopedWaiversJSON(f.run)
	if err != nil {
		return err
	}

	f.byPath[bundle.ScopedWaiversPath] = scopedWaivers

	return nil
}

// addEvaluationFiles adds the review and assurance files of the run and gives the records of the values that were
// removed from them, after those of the decision titles.
func (f *bundleFiles) addEvaluationFiles() ([]redact.Record, error) {
	reviewRecords, err := f.addReview()
	if err != nil {
		return nil, err
	}

	assuranceFiles, assuranceRecords, err := conformance.AssuranceBundleFiles(f.run)
	if err != nil {
		return nil, err
	}

	for _, file := range assuranceFiles {
		f.byPath[file.Path] = file.Data
	}

	return append(append(decisionRedactions(f.run), reviewRecords...), assuranceRecords...), nil
}

// addOptionalFiles adds the evidence graph and the source snippets that the options ask for.
func (f *bundleFiles) addOptionalFiles(opts *Options) ([]redact.Record, error) {
	var records []redact.Record

	if opts.IncludeGraph {
		data, recs, err := graphJSON(f.run)
		if err != nil {
			return nil, err
		}

		f.byPath[graphEvidencePath] = data
		records = recs
	}

	if opts.Snippets == SnippetsViolations {
		roots := SourceRootsOf(f.wsp)
		records = append(records, addSnippets(f.byPath, roots, f.run)...)
		f.refusals = append(f.refusals, roots.TakeRefusals()...)
	}

	return records, nil
}

// entries gives the files as bundle entries.
func (f *bundleFiles) entries() []bundle.Entry {
	entries := make([]bundle.Entry, 0, len(f.byPath))
	for p, data := range f.byPath {
		entries = append(entries, bundle.Entry{Path: p, Data: data})
	}

	return entries
}

// addSnippets adds the redacted snippet of each live violation as `snippets/<fingerprint>.txt` and gives
// the records of the values that it removed (with the output set).
func addSnippets(byPath map[string][]byte, roots SourceRoots, run *conformance.Run) []redact.Record {
	violating := violatingRuleIDs(run)

	var records []redact.Record

	for i := range run.Findings {
		if fnd := &run.Findings[i]; hasLiveViolation(violating, fnd) {
			records = append(records, addSnippet(byPath, roots, fnd)...)
		}
	}

	return records
}

// addSnippet adds the snippet of a finding with a location, when its source can be read, and gives the records of
// the values that it removed (with the output set).
func addSnippet(byPath map[string][]byte, roots SourceRoots, fnd *conformance.Finding) []redact.Record {
	snip := ReadContext(roots, fnd.Location)
	if snip == nil {
		return nil
	}

	output := "snippets/" + HexOf(fnd.Fingerprint) + ".txt"
	byPath[output] = []byte(snippetText(fnd.Location, snip))

	records := make([]redact.Record, 0, len(snip.Redactions))

	for _, r := range snip.Redactions {
		r.Output = output
		records = append(records, r)
	}

	return records
}

// violatingRuleIDs gives the IDs of the rules whose verdict is a violation.
func violatingRuleIDs(run *conformance.Run) map[string]struct{} {
	violating := map[string]struct{}{}

	for i := range run.Rules {
		if run.Rules[i].Verdict == conformance.VerdictViolation {
			violating[run.Rules[i].RuleID] = struct{}{}
		}
	}

	return violating
}

// hasLiveViolation says whether a finding is live, has a location, and belongs to a rule that violates.
func hasLiveViolation(violating map[string]struct{}, fnd *conformance.Finding) bool {
	_, ok := violating[fnd.RuleID]

	return ok && conformance.IsLive(fnd) && fnd.Location != nil
}

// snippetText renders the numbered source lines of a snippet below the text of its location.
func snippetText(loc *conformance.Location, snip *SourceContext) string {
	var b strings.Builder

	b.WriteString(LocationText(loc) + "\n")

	for _, l := range snip.Lines {
		fmt.Fprintf(&b, "%*d  %s\n", snippetNumberWidth, l.Line, l.Text)
	}

	return b.String()
}

// decisionRedactions gives the redactions of the ADR titles in the findings and the decision summary, which the
// bundle holds in results/results.json: the output of each record is that bundle path.
func decisionRedactions(run *conformance.Run) []redact.Record {
	out := make([]redact.Record, 0, len(run.DecisionRedactions))

	for _, r := range run.DecisionRedactions {
		r.Output = resultsBundlePath
		out = append(out, r)
	}

	return out
}
