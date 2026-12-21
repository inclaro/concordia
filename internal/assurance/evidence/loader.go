package evidence

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/admit"
	"github.com/inclaro/concordia/internal/assurance/checkresult"
	"github.com/inclaro/concordia/internal/assurance/checkresult/verdict"
	"github.com/inclaro/concordia/internal/assurance/plan"
	"github.com/inclaro/concordia/internal/assurance/quality"
	"github.com/inclaro/concordia/internal/assurance/render"
	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/assurance/sarif"
	"github.com/inclaro/concordia/internal/assurance/statement"
	"github.com/inclaro/concordia/internal/assurance/telemetry"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/redact"
	"github.com/inclaro/concordia/internal/workspace"
)

// paramPath is the parameter key for CO-PRV-002 and CO-PRV-011 diagnostics.
const paramPath = "path"

// loader is the state of one Load.
type loader struct {
	ev       *Evidence
	opts     *Options
	cfg      *workspace.Assurance
	getenv   func(string) string
	run      renderer.Runner
	verifier *statement.Verifier
	// abs holds the resolved OS path of each statement file that was read, by workspace-relative path: cosign needs a
	// file path.
	abs         map[string]string
	trustedRoot string
	diags       []diag.Diagnostic
	cosignUsed  bool
}

// predicateTypes are the predicate types that each evidence kind accepts.
var predicateTypes = map[string]string{
	KindProvenance:  statement.PredicateSLSAProvenance,
	KindDeployment:  statement.PredicateDeploymentRecord,
	KindObservation: statement.PredicateWorkloadObservation,
	KindCheckResult: statement.PredicateCheckResult,
	KindMeasurement: statement.PredicateMeasurement,
	KindPlan:        statement.PredicatePlan,
}

// configure checks everything that is a configuration error before a process starts: the scenario files and the
// trusted root. Every scenario error is reported, not only the first.
func (l *loader) configure() error {
	var errs []*diag.Error

	if q := l.cfg.Quality; q != nil && !l.opts.DeferScenarios {
		set, qerrs := quality.Load(l.opts.Root, q.Scenarios, l.opts.Known)
		errs = append(errs, qerrs...)
		l.ev.Scenarios = set
	}

	if v := l.cfg.Verification; v != nil && v.TrustedRoot != "" {
		abs, err := fsutil.Confine(l.opts.Root, trimDot(v.TrustedRoot))

		switch {
		case errors.Is(err, fsutil.ErrOutsideRoot):
			errs = append(errs, diag.Fail(diag.PRV002, diag.Params{paramPath: v.TrustedRoot}))
		case err != nil:
			errs = append(errs, diag.Fail(diag.PRV001, diag.Detail("assurance.verification.trustedRoot "+v.TrustedRoot+" cannot be read: "+err.Error()),
				diag.WithSource(diag.Source{URI: v.TrustedRoot})))
		default:
			l.trustedRoot = abs
		}
	}

	if len(errs) > 0 {
		return &ConfigError{Errors: errs}
	}

	l.abs = map[string]string{}

	return nil
}

// loadScanners ingests every declared SARIF 2.1.0 scanner artifact under
// `assurance.scanners`, attributing findings to CALM nodes and recording
// diagnostics for missing files, digest mismatches, or scanner violations.
func (l *loader) loadScanners(ctx context.Context) error {
	for i := range l.cfg.Scanners {
		if err := ctx.Err(); err != nil {
			return err
		}

		scanner := &l.cfg.Scanners[i]
		if _, err := fsutil.Confine(l.opts.Root, trimDot(scanner.File)); errors.Is(err, fsutil.ErrOutsideRoot) {
			l.diags = append(l.diags, diag.New(diag.PRV002, diag.Params{paramPath: scanner.File}))
			l.ev.Scanners = append(l.ev.Scanners, unknownScannerReport(scanner, err))

			continue
		}

		report, err := sarif.IngestFile(l.opts.Root, scanner, l.opts.Bindings)
		if err != nil {
			l.ev.Scanners = append(l.ev.Scanners, unknownScannerReport(scanner, err))
			l.diags = append(l.diags, evidenceReadDiag(evidenceSource{section: "scanners", id: scanner.ID, file: scanner.File}, err))

			continue
		}

		l.ev.Scanners = append(l.ev.Scanners, report)

		if report.Status == sarif.StatusViolation {
			l.diags = append(l.diags, diag.New(diag.PRV013,
				diag.Detail(fmt.Sprintf("assurance.scanners[%s] (%s) reported %d violation(s) for claim %s",
					scanner.ID, report.Tool, len(report.Findings), scanner.MapsToClaim)),
				diag.WithSource(diag.Source{URI: scanner.File}),
			))
		}
	}

	return nil
}

func unknownScannerReport(scanner *workspace.AssuranceScanner, err error) *sarif.Report {
	return &sarif.Report{
		ScannerID:   scanner.ID,
		Tool:        scanner.Tool,
		File:        scanner.File,
		MapsToClaim: scanner.MapsToClaim,
		Environment: scanner.Environment,
		Status:      sarif.StatusUnknown,
		Integrity:   assurance.IntegrityNotVerified,
		Findings:    []sarif.Finding{},
		Error:       err.Error(),
	}
}

type evidenceSource struct {
	section string
	id      string
	file    string
}

func evidenceReadDiag(src evidenceSource, err error) diag.Diagnostic {
	source := diag.WithSource(diag.Source{URI: src.file})
	if errors.Is(err, os.ErrNotExist) {
		return diag.New(diag.PRV011, diag.Params{paramPath: src.file}, source)
	}

	return diag.New(diag.PRV009, diag.Detail(fmt.Sprintf("assurance.%s[%s]: %v", src.section, src.id, err)), source)
}

// loadTelemetry ingests every declared runtime topology snapshot under
// `assurance.telemetry`, recording diagnostics for unreadable or malformed
// exports and plaintext runtime edges.
func (l *loader) loadTelemetry(ctx context.Context) error {
	for i := range l.cfg.Telemetry {
		if err := ctx.Err(); err != nil {
			return err
		}

		cfg := &l.cfg.Telemetry[i]
		if _, err := fsutil.Confine(l.opts.Root, trimDot(cfg.File)); errors.Is(err, fsutil.ErrOutsideRoot) {
			l.diags = append(l.diags, diag.New(diag.PRV002, diag.Params{paramPath: cfg.File}))

			continue
		}

		snapshot, err := telemetry.IngestFile(l.opts.Root, cfg)
		if err != nil {
			l.diags = append(l.diags, evidenceReadDiag(evidenceSource{section: "telemetry", id: cfg.ID, file: cfg.File}, err))

			continue
		}

		l.ev.Telemetry = append(l.ev.Telemetry, snapshot)

		if plaintext := telemetry.InsecurePlaintextEdges(snapshot); len(plaintext) > 0 {
			l.diags = append(l.diags, diag.New(diag.PRV013,
				diag.Detail(fmt.Sprintf("assurance.telemetry[%s] observed %d plaintext runtime edge(s) with tls=false",
					cfg.ID, len(plaintext))),
				diag.WithSource(diag.Source{URI: cfg.File}),
			))
		}
	}

	return nil
}

// loadRenders renders every declared source. A source that fails is a failed result and a diagnostic; the sources of
// the other environments are rendered all the same. Only a toolchain error or a canceled context stops the loop.
func (l *loader) loadRenders(ctx context.Context) error {
	cfg := l.cfg.Rendering
	if cfg == nil {
		return nil
	}

	sources := slices.Clone(cfg.Sources)
	slices.SortStableFunc(sources, func(a, b workspace.RenderSource) int {
		return compareKeys(sortKeys{[]string{a.Environment, a.Path, a.Tool}}, sortKeys{[]string{b.Environment, b.Path, b.Tool}})
	})

	limits := render.LimitsFrom(cfg.Limits)

	for i := range sources {
		if err := ctx.Err(); err != nil {
			return err
		}

		renderOpts := &render.Options{
			Pins: l.opts.Pins, Run: l.opts.Run, Locate: l.opts.Locate, Root: l.opts.Root,
			Cluster: l.opts.Environments[sources[i].Environment], Source: sources[i], Limits: limits,
			RequireOsSandbox: cfg.RequireOsSandbox,
		}

		if err := l.renderSource(ctx, renderOpts); err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) renderSource(ctx context.Context, renderOpts *render.Options) error {
	res, err := render.Render(ctx, renderOpts)
	if err != nil {
		return err
	}

	if err := l.compareSecondRender(ctx, renderOpts, res); err != nil {
		return err
	}

	l.diags = append(l.diags, res.Diagnostics...)
	l.ev.Renders = append(l.ev.Renders, res)

	if res.Renderer != nil {
		l.ev.Toolchain.Renderers = append(l.ev.Toolchain.Renderers, *res.Renderer)
	}

	return nil
}

func (l *loader) compareSecondRender(ctx context.Context, renderOpts *render.Options, first *render.Result) error {
	if !l.opts.RenderTwice {
		return nil
	}

	again, err := render.Render(ctx, renderOpts)
	if err != nil {
		return err
	}

	l.diags = append(l.diags, render.CompareRenders(first, again)...)

	return nil
}

// readFile reads a statement file below the root and remembers its resolved path for cosign.
func (l *loader) readFile(rel string) ([]byte, error) {
	abs, err := fsutil.Confine(l.opts.Root, rel)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}

	data, err := os.ReadFile(abs) //nolint:gosec // Confine resolved the path inside the root.
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}

	l.abs[rel] = abs

	return data, nil
}

// readDeclaredPlan reads a declared plan file. A path outside the root is a configuration error; a file that is
// missing is for the caller to report.
func (l *loader) readDeclaredPlan(declared *workspace.AssurancePlan) ([]byte, error) {
	data, err := l.readFile(trimDot(declared.File))
	if errors.Is(err, fsutil.ErrOutsideRoot) {
		return nil, diag.Fail(diag.PRV002, diag.Params{paramPath: declared.File})
	}

	return data, err
}

// verified is one statement file after parsing and signature verification.
type verified struct {
	kind         string
	verification statement.Verification
	loaded       statement.Loaded
	persisted    statement.Persisted
}

type statementBatch struct {
	kind       string
	paths      []string
	maxAgeDays int
}

type admitRequest struct {
	item       *verified
	facts      *admit.Facts
	maxAgeDays int
}

type statedSpec[T any] struct {
	parse   func(*statement.Statement) (T, error)
	factsOf func(*T) (admit.Facts, string)
	into    *[]Statement
	batch   *statementBatch
}

type globGroup struct {
	kind     string
	patterns []string
}

type globExpansion struct {
	paths    map[string][]string
	declared []Glob
	files    []string
}

// verifyAll reads the statement files, drops those that are malformed or of the wrong predicate type for the kind
// (a CO-PRV-009 warning each), verifies the signature of the others, and persists their redacted form. A cosign that
// is needed and missing is the only error.
func (l *loader) verifyAll(ctx context.Context, batch *statementBatch) ([]verified, error) {
	loaded, diags := statement.LoadAll(batch.paths, l.readFile)
	l.diags = append(l.diags, diags...)

	out := make([]verified, 0, len(loaded))

	for i := range loaded {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		item := &loaded[i]

		if want := predicateTypes[batch.kind]; item.Statement.PredicateType != want {
			bad := &statement.MalformedError{Path: item.Path, Reason: fmt.Sprintf("the predicate type is %q, want %q for %s", item.Statement.PredicateType, want, batch.kind)}
			l.diags = append(l.diags, bad.Diagnostic())

			continue
		}

		ver, err := l.verifier.Verify(ctx, &statement.VerifyInput{
			Path: l.abs[item.Path], Root: l.opts.Root, TrustedRoot: l.trustedRoot, Loaded: *item,
			Producers: l.cfg.Producers, Offline: l.opts.Context.Offline,
		})
		if err != nil {
			return nil, err
		}

		if ver.Signature == statement.SignatureVerified || ver.Signature == statement.SignatureFailed {
			l.cosignUsed = true
		}

		l.diags = append(l.diags, ver.Diagnostics(item.Path)...)

		persisted, err := statement.Persist(item, redact.Default())
		if err != nil {
			bad := &statement.MalformedError{Path: item.Path, Reason: err.Error()}
			l.diags = append(l.diags, bad.Diagnostic())

			continue
		}

		out = append(out, verified{kind: batch.kind, loaded: *item, verification: ver, persisted: persisted})
	}

	return out, nil
}

// add records a statement in the lists that every kind shares.
func (l *loader) add(item *verified, admission assurance.Admission) Statement {
	st := Statement{
		Kind: item.kind, Loaded: item.loaded, Verification: item.verification, Admission: admission, Persisted: item.persisted,
	}

	l.ev.Persisted = append(l.ev.Persisted, item.persisted)
	l.ev.Statements = append(l.ev.Statements, summarize(&st))

	return st
}

// summarize builds the results line of a statement.
func summarize(st *Statement) StatementSummary {
	subjects := st.Loaded.Statement.Digests()
	if subjects == nil {
		subjects = []string{}
	}

	return StatementSummary{
		Kind: st.Kind, Path: st.Loaded.Path, Digest: st.Loaded.Digest, SubjectDigests: subjects,
		Producer: st.Verification.ProducerID, Integrity: st.Admission.Integrity, Signature: st.Verification.Signature,
		Details: st.Admission.Details, Admissible: st.Admission.Admissible,
	}
}

// inadmissible adds the CO-PRV-010 info of a statement that cannot support a claim.
func (l *loader) inadmissible(item *verified, admission assurance.Admission) {
	if admission.Admissible {
		return
	}

	reasons := make([]string, len(admission.Details))
	for i, detail := range admission.Details {
		reasons[i] = string(detail)
	}

	path := item.loaded.Path
	l.diags = append(l.diags, diag.New(diag.PRV010, diag.Detail(path+": "+strings.Join(reasons, ", ")),
		diag.WithSource(diag.Source{URI: path})))
}

// context is the evaluation context that statements are admitted against: the environment is left to the statement
// itself, so that no environment of the run decides the admission of a statement of another.
func (l *loader) context() assurance.Context {
	ctx := l.opts.Context
	ctx.Environment = ""

	return ctx
}

// expandGlobs expands every declared glob once and records each with its files. A glob that matches no file is a
// CO-PRV-011 warning.
func (l *loader) expandGlobs() (map[string][]string, error) {
	declared := l.declaredGlobs()
	paths := map[string][]string{}

	if len(declared) == 0 {
		return paths, nil
	}

	patterns := make([]string, len(declared))
	for i := range declared {
		patterns[i] = trimDot(declared[i].Pattern)
	}

	files, err := binding.ExpandFileGlobs(l.opts.Root, patterns)
	if err != nil {
		return nil, fmt.Errorf("expand evidence globs: %w", err)
	}

	expansion := &globExpansion{declared: declared, files: files, paths: paths}
	l.assignGlobMatches(expansion)
	sortGlobPaths(paths)

	l.ev.Globs = declared

	return paths, nil
}

func (l *loader) declaredGlobs() []Glob {
	var groups []globGroup

	if prov := l.cfg.Provenance; prov != nil {
		groups = append(groups, globGroup{kind: KindProvenance, patterns: prov.Statements})
	}

	if rec := l.cfg.Records; rec != nil {
		groups = append(groups,
			globGroup{kind: KindDeployment, patterns: rec.Deployments},
			globGroup{kind: KindObservation, patterns: rec.Observations},
		)
	}

	if ver := l.cfg.Verification; ver != nil {
		groups = append(groups, globGroup{kind: KindCheckResult, patterns: ver.Results})
	}

	if qual := l.cfg.Quality; qual != nil {
		groups = append(groups, globGroup{kind: KindMeasurement, patterns: qual.Measurements})
	}

	return flattenGlobGroups(groups)
}

func flattenGlobGroups(groups []globGroup) []Glob {
	var declared []Glob

	for _, group := range groups {
		for _, pattern := range group.patterns {
			declared = append(declared, Glob{Kind: group.kind, Pattern: pattern})
		}
	}

	return declared
}

func (l *loader) assignGlobMatches(expansion *globExpansion) {
	for i := range expansion.declared {
		glob := &expansion.declared[i]
		matchGlobPaths(glob, expansion)

		if len(glob.Paths) == 0 {
			l.diags = append(l.diags, diag.New(diag.PRV011, diag.Params{paramPath: glob.Pattern},
				diag.WithSource(diag.Source{URI: glob.Pattern})))
		}

		expansion.paths[glob.Kind] = append(expansion.paths[glob.Kind], glob.Paths...)
	}
}

func matchGlobPaths(glob *Glob, expansion *globExpansion) {
	match := fsutil.GlobMatcher([]string{glob.Pattern})
	glob.Paths = []string{}

	for _, file := range expansion.files {
		if match(file) {
			glob.Paths = append(glob.Paths, file)
		}
	}
}

func sortGlobPaths(paths map[string][]string) {
	for kind, list := range paths {
		slices.SortFunc(list, canonjson.CompareUTF16)
		paths[kind] = slices.Compact(list)
	}
}

// loadStatements loads the statements of every declared glob.
func (l *loader) loadStatements(ctx context.Context) error {
	paths, err := l.expandGlobs()
	if err != nil {
		return err
	}

	provenanceAge, recordAge, checkAge := 0, 0, 0

	if l.cfg.Provenance != nil {
		provenanceAge = l.cfg.Provenance.MaxAgeDays
	}

	if l.cfg.Records != nil {
		recordAge = l.cfg.Records.MaxAgeDays
	}

	if l.cfg.Verification != nil {
		checkAge = l.cfg.Verification.MaxAgeDays
	}

	steps := []struct {
		fn   func(context.Context, *statementBatch) error
		kind string
		age  int
	}{
		{l.loadProvenance, KindProvenance, provenanceAge},
		{l.loadDeployments, KindDeployment, recordAge},
		{l.loadObservations, KindObservation, recordAge},
		{l.loadCheckResults, KindCheckResult, checkAge},
		{l.loadMeasurements, KindMeasurement, 0},
	}

	for _, step := range steps {
		if len(paths[step.kind]) == 0 {
			continue
		}

		batch := &statementBatch{kind: step.kind, paths: paths[step.kind], maxAgeDays: step.age}
		if err := step.fn(ctx, batch); err != nil {
			return err
		}
	}

	return nil
}

// admitStatement runs the engine for a typed fact set of a statement kind.
func (l *loader) admitStatement(req *admitRequest) assurance.Admission {
	return admit.Admit(&admit.Input{
		Verification: req.item.verification, Kind: req.item.kind, Context: l.context(), Producers: l.cfg.Producers,
		Facts: *req.facts, MaxAge: verdict.MaxAge(req.maxAgeDays),
	})
}

// malformed records a statement whose predicate cannot be read.
func (l *loader) malformed(item *verified, err error) {
	bad := &statement.MalformedError{Path: item.loaded.Path, Reason: err.Error()}
	l.diags = append(l.diags, bad.Diagnostic())
}

func (l *loader) loadProvenance(ctx context.Context, batch *statementBatch) error {
	items, err := l.verifyAll(ctx, batch)
	if err != nil {
		return err
	}

	for i := range items {
		slsa, perr := statement.ParseSLSA(&items[i].loaded.Statement, items[i].verification)
		if perr != nil {
			l.malformed(&items[i], perr)

			continue
		}

		facts := admit.SLSAFacts(&slsa)
		admission := l.admitStatement(&admitRequest{item: &items[i], facts: &facts, maxAgeDays: batch.maxAgeDays})
		l.inadmissible(&items[i], admission)
		l.ev.Provenance = append(l.ev.Provenance, l.add(&items[i], admission))
	}

	return nil
}

func (l *loader) loadDeployments(ctx context.Context, batch *statementBatch) error {
	return loadStated(ctx, l, &statedSpec[statement.DeploymentRecord]{
		batch: batch,
		parse: statement.ParseDeploymentRecord,
		factsOf: func(rec *statement.DeploymentRecord) (admit.Facts, string) {
			return admit.DeploymentRecordFacts(rec), rec.Digest
		},
		into: &l.ev.Deployments,
	})
}

func (l *loader) loadObservations(ctx context.Context, batch *statementBatch) error {
	return loadStated(ctx, l, &statedSpec[statement.WorkloadObservation]{
		batch: batch,
		parse: statement.ParseWorkloadObservation,
		factsOf: func(obs *statement.WorkloadObservation) (admit.Facts, string) {
			return admit.WorkloadObservationFacts(obs), obs.Digest
		},
		into: &l.ev.Observations,
	})
}

// loadStated verifies and admits deployment records or workload observations: statements whose predicate states the
// digest of a container. A statement that names no subject with that digest is an integrity failure, the same check
// as provenance.NewRecord and NewObservation, so both admissions of one statement agree.
func loadStated[T any](ctx context.Context, run *loader, spec *statedSpec[T]) error {
	items, err := run.verifyAll(ctx, spec.batch)
	if err != nil {
		return err
	}

	for i := range items {
		parsed, perr := spec.parse(&items[i].loaded.Statement)
		if perr != nil {
			run.malformed(&items[i], perr)

			continue
		}

		facts, stated := spec.factsOf(&parsed)
		if items[i].loaded.Statement.Contradicts(stated) {
			facts.Extra = append(facts.Extra, assurance.DetailIntegrityFailure)
		}

		admission := run.admitStatement(&admitRequest{item: &items[i], facts: &facts, maxAgeDays: spec.batch.maxAgeDays})
		run.inadmissible(&items[i], admission)
		*spec.into = append(*spec.into, run.add(&items[i], admission))
	}

	return nil
}

// loadCheckResults admits the check results, then groups them by check and environment and gives each group its
// verdict.
func (l *loader) loadCheckResults(ctx context.Context, batch *statementBatch) error {
	items, err := l.verifyAll(ctx, batch)
	if err != nil {
		return err
	}

	ids := map[string]struct{}{}

	for i := range items {
		result, perr := checkresult.Parse(&items[i].loaded.Statement)
		if perr != nil {
			l.malformed(&items[i], perr)

			continue
		}

		admitted := verdict.Admit(&verdict.Input{
			Result: &result, Verification: items[i].verification, Path: items[i].loaded.Path, Digest: items[i].loaded.Digest,
			Context: l.context(), Producers: l.cfg.Producers, MaxAge: verdict.MaxAge(batch.maxAgeDays),
		})

		l.inadmissible(&items[i], admitted.Admission)
		l.add(&items[i], admitted.Admission)
		l.ev.CheckResults = append(l.ev.CheckResults, admitted)

		if result.Check != "" {
			ids[result.Check] = struct{}{}
		}
	}

	for id := range ids {
		l.ev.CheckIDs = append(l.ev.CheckIDs, id)
	}

	slices.SortFunc(l.ev.CheckIDs, canonjson.CompareUTF16)

	l.groupChecks()

	return nil
}

// groupChecks gives the verdict of every check in every environment that its results name.
func (l *loader) groupChecks() {
	type key struct{ check, environment string }

	groups := map[key][]verdict.Admitted{}

	for i := range l.ev.CheckResults {
		res := l.ev.CheckResults[i].Result
		k := key{check: res.Check, environment: res.Environment}
		groups[k] = append(groups[k], l.ev.CheckResults[i])
	}

	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}

	slices.SortFunc(keys, func(a, b key) int {
		return compareKeys(sortKeys{[]string{a.check, a.environment}}, sortKeys{[]string{b.check, b.environment}})
	})

	for _, k := range keys {
		outcome := verdict.Evaluate(k.check, groups[k])
		l.diags = append(l.diags, outcome.Diagnostics...)
		l.ev.CheckOutcomes = append(l.ev.CheckOutcomes, CheckOutcome{Environment: k.environment, Outcome: outcome})
	}
}

func (l *loader) loadMeasurements(ctx context.Context, batch *statementBatch) error {
	items, err := l.verifyAll(ctx, batch)
	if err != nil {
		return err
	}

	for i := range items {
		measurement, diags := quality.ReadMeasurement(&items[i].loaded, items[i].verification)
		l.diags = append(l.diags, diags...)

		if measurement.Path == "" {
			continue
		}

		// The age and the criterion belong to the scenario, so the evaluation of the scenario decides them; the
		// line in the results shows what the statement alone says (signature, producer trust, revision, run).
		facts := admit.MeasurementFacts(&measurement.Predicate)
		admission := l.admitStatement(&admitRequest{item: &items[i], facts: &facts, maxAgeDays: 0})
		l.add(&items[i], admission)
		l.ev.Measurements = append(l.ev.Measurements, measurement)
	}

	return nil
}

// loadPlans reads each declared plan, verifies its binding statement, and binds the plan to the revision.
func (l *loader) loadPlans(ctx context.Context) error {
	declared := slices.Clone(l.cfg.Plans)
	slices.SortStableFunc(declared, func(a, b workspace.AssurancePlan) int {
		return compareKeys(sortKeys{[]string{a.Environment, a.File, a.Statement}}, sortKeys{[]string{b.Environment, b.File, b.Statement}})
	})

	for i := range declared {
		if err := ctx.Err(); err != nil {
			return err
		}

		one, err := l.loadPlan(ctx, &declared[i])
		if err != nil {
			return err
		}

		l.ev.Plans = append(l.ev.Plans, one)
	}

	return nil
}

// unbound is the binding of a plan that has no readable plan or no statement: content not verified.
func unbound() plan.Binding {
	return plan.Binding{Admission: assurance.NewAdmission(assurance.IntegrityNotVerified, []assurance.Detail{assurance.DetailNotAuthenticated})}
}

func (l *loader) loadPlan(ctx context.Context, declared *workspace.AssurancePlan) (Plan, error) {
	out := Plan{Declared: *declared, Coverage: assurance.CoverageFailed, Binding: unbound(), Gaps: []assurance.Gap{}}

	data, err := l.readPlanBytes(declared, &out)
	if err != nil {
		return Plan{}, err
	}

	if data == nil {
		return out, nil
	}

	read, diags := plan.Read(data, declared.File)
	l.diags = append(l.diags, diags...)

	if read == nil {
		out.Gaps = append(out.Gaps, assurance.Gap{Kind: GapPlanUnusable, Detail: "the plan file is not a supported plan", Path: declared.File})

		return out, nil
	}

	if err := l.bindLoadedPlan(ctx, declared, read, &out); err != nil {
		return Plan{}, err
	}

	return out, nil
}

func (l *loader) readPlanBytes(declared *workspace.AssurancePlan, out *Plan) ([]byte, error) {
	data, err := l.readDeclaredPlan(declared)

	var configErr *diag.Error
	if errors.As(err, &configErr) {
		return nil, configErr
	}

	if err == nil {
		return data, nil
	}

	detail := "the plan file cannot be read: " + err.Error()
	if errors.Is(err, fs.ErrNotExist) {
		detail = "the plan file does not exist"
	}

	source := diag.WithSource(diag.Source{URI: declared.File})
	out.Gaps = append(out.Gaps, assurance.Gap{Kind: GapPlanMissing, Detail: detail, Path: declared.File})
	l.diags = append(l.diags, diag.New(diag.PRV008, diag.Detail(declared.File+": "+detail), source))

	return nil, nil
}

func (l *loader) bindLoadedPlan(ctx context.Context, declared *workspace.AssurancePlan, read *plan.Plan, out *Plan) error {
	out.Plan, out.Coverage = read, read.Coverage

	bindCtx := l.context()
	bindCtx.Environment = declared.Environment

	input := &plan.BindInput{
		Plan: read, File: declared.File, Context: bindCtx, Producers: l.cfg.Producers, MaxAge: verdict.MaxAge(declared.MaxAgeDays),
	}

	bound, hasBound, err := l.verifyPlanStatement(ctx, declared)
	if err != nil {
		return err
	}

	if hasBound {
		input.Statement, input.Verification = &bound.loaded, bound.verification
	}

	out.Binding = plan.Bind(input)
	l.diags = append(l.diags, out.Binding.Diagnostics...)

	if hasBound {
		l.inadmissible(bound, out.Binding.Admission)

		stmt := l.add(bound, out.Binding.Admission)
		out.Statement = &stmt
	}

	return nil
}

func (l *loader) verifyPlanStatement(ctx context.Context, declared *workspace.AssurancePlan) (*verified, bool, error) {
	if declared.Statement == "" {
		return nil, false, nil
	}

	if _, err := fsutil.Confine(l.opts.Root, trimDot(declared.Statement)); errors.Is(err, fsutil.ErrOutsideRoot) {
		return nil, false, diag.Fail(diag.PRV002, diag.Params{paramPath: declared.Statement})
	}

	// The subject is compared by Bind, which also gives the warning: the verification gets no expected digest, so
	// a mismatch is not reported twice.
	items, err := l.verifyAll(ctx, &statementBatch{kind: KindPlan, paths: []string{trimDot(declared.Statement)}})
	if err != nil {
		return nil, false, err
	}

	if len(items) == 1 {
		return &items[0], true, nil
	}

	return nil, false, nil
}

// trimDot removes the leading "./" of a declared path or glob.
func trimDot(path string) string { return strings.TrimPrefix(path, "./") }
