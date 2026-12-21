package views

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/edgekind"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/workspace"
)

// ManifestSuffix is appended to `output.path` to give the path of the view manifest.
const ManifestSuffix = workspace.ViewManifestSuffix

// ValidateAgainst checks the definitions of the workspace against the inputs that
// ValidateDefinitions does not have:
//
//   - the environment of a view against the `environments` of the workspace;
//   - the CALM IDs in `scope`, `coverage` and `mapping.elements` against the model (skipped
//     when model is nil, for example when the architecture did not load);
//   - the edge kinds of `projection.edgeKinds` against the edge vocabulary;
//   - the paths of a generated view (`output.path`, the exports and the manifest): inside the
//     workspace, not under `projection.output`, not written by another view, and not matched by
//     a Git ignore rule (skipped when git is nil).
//
// Each problem is a CO-DGM-001 (definition) or CO-DGM-002 (output path) diagnostic with exit
// code 2, sorted. The error is a Git failure (CO-WRK-012).
func ValidateAgainst(ctx context.Context, wsp *workspace.Workspace, model *intent.ArchitectureModel, git workspace.GitPort) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic

	ids := calmIDs(model)
	for i := range wsp.Views {
		out = append(out, validateView(wsp, i, model, ids)...)
	}

	pathProblems, err := outputPathProblems(ctx, wsp, git)
	if err != nil {
		return nil, err
	}

	out = append(out, pathProblems...)

	return diag.Sort(out), nil
}

func validateView(wsp *workspace.Workspace, index int, model *intent.ArchitectureModel, ids calmIDSet) []diag.Diagnostic {
	view := &wsp.Views[index]
	details := viewProblems(view, wsp.Environments, model, ids)
	src := diag.Source{URI: workspaceURI(wsp), Pointer: fmt.Sprintf("/views/%d", index)}

	out := make([]diag.Diagnostic, 0, len(details))
	for _, detail := range details {
		out = append(out, diag.New(diag.DGM001, diag.Params{"view": view.ID, "detail": detail}, diag.WithSource(src)))
	}

	return out
}

func viewProblems(view *Definition, envs []workspace.Environment, model *intent.ArchitectureModel, ids calmIDSet) []string {
	details := slices.Concat(
		environmentProblems(view, envs),
		edgeKindProblems(view),
		semanticProblems(view),
	)

	if model != nil {
		details = append(details, calmProblems(view, ids)...)
	}

	return details
}

// Diagnose gives the diagnostics of the views for `model validate`, `check` and `render --views`:
// the problems of ValidateAgainst and the suggestions of SuggestDefaults, sorted. A workspace
// that declares neither views nor environments has not adopted them and gets no suggestion,
// so that its `check` output stays as it was. It matches conformance.ViewDiagnosticsFunc.
func Diagnose(ctx context.Context, wsp *workspace.Workspace, model *intent.ArchitectureModel, git workspace.GitPort) ([]diag.Diagnostic, error) {
	problems, err := ValidateAgainst(ctx, wsp, model, git)
	if err != nil {
		return nil, err
	}

	if len(wsp.Views) == 0 && len(wsp.Environments) == 0 {
		return diag.Sort(problems), nil
	}

	return diag.Sort(append(problems, SuggestDefaults(model, wsp)...)), nil
}

// workspaceURI is the workspace file relative to the workspace root, so that diagnostics do not
// depend on where the workspace is checked out.
func workspaceURI(wsp *workspace.Workspace) string {
	rel, err := filepath.Rel(wsp.Root, wsp.Path)
	if err != nil {
		return filepath.Base(wsp.Path)
	}

	return filepath.ToSlash(rel)
}

type calmIDSet struct {
	nodes         map[string]bool
	relationships map[string]bool
}

func calmIDs(model *intent.ArchitectureModel) calmIDSet {
	ids := calmIDSet{nodes: map[string]bool{}, relationships: map[string]bool{}}

	if model == nil {
		return ids
	}

	for i := range model.Nodes {
		ids.nodes[model.Nodes[i].ID] = true
	}

	for i := range model.Relationships {
		ids.relationships[model.Relationships[i].ID] = true
	}

	return ids
}

func environmentProblems(view *Definition, environments []workspace.Environment) []string {
	if view.Environment == "" || slices.ContainsFunc(environments, func(e workspace.Environment) bool { return e.ID == view.Environment }) {
		return nil
	}

	declared := make([]string, len(environments))
	for i, e := range environments {
		declared[i] = e.ID
	}

	listed := "the workspace declares no environment"
	if len(declared) > 0 {
		listed = "declared environments: " + strings.Join(declared, ", ")
	}

	return []string{fmt.Sprintf("environment '%s' is not declared (%s)", view.Environment, listed)}
}

func edgeKindProblems(v *Definition) []string {
	if v.Projection == nil {
		return nil
	}

	var problems []string

	for _, token := range v.Projection.EdgeKinds {
		if _, ok := edgekind.Resolve(token); !ok {
			problems = append(problems, fmt.Sprintf("projection.edgeKinds names the kind '%s', which the edge vocabulary does not contain", token))
		}
	}

	return problems
}

func semanticProblems(v *Definition) []string {
	if v.Projection == nil {
		return nil
	}

	var problems []string

	for _, token := range v.Projection.Semantic {
		switch token {
		case SemanticName, SemanticDescription, SemanticTags:
		default:
			problems = append(problems, fmt.Sprintf("projection.semantic names '%s', which is not one of %s, %s, %s", token, SemanticName, SemanticDescription, SemanticTags))
		}
	}

	return problems
}

func calmProblems(view *Definition, ids calmIDSet) []string {
	return slices.Concat(
		missingNodeIDs(view.Scope, ids.nodes, "scope"),
		coverageProblems(view.Coverage, ids),
		mappingProblems(view.Mapping, ids.nodes),
	)
}

func coverageProblems(coverage *Coverage, ids calmIDSet) []string {
	if coverage == nil {
		return nil
	}

	return slices.Concat(
		missingNodeIDs(coverage.Elements, ids.nodes, "coverage.elements"),
		missingRelationshipIDs(coverage.Relationships, ids.relationships, "coverage.relationships"),
	)
}

func missingNodeIDs(values []string, known map[string]bool, field string) []string {
	var problems []string

	for _, id := range values {
		if !known[id] {
			problems = append(problems, fmt.Sprintf("%s names '%s', which is not a CALM node ID", field, id))
		}
	}

	return problems
}

func missingRelationshipIDs(values []string, known map[string]bool, field string) []string {
	var problems []string

	for _, id := range values {
		if !known[id] {
			problems = append(problems, fmt.Sprintf("%s names '%s', which is not a CALM relationship ID", field, id))
		}
	}

	return problems
}

func mappingProblems(mapping *Mapping, nodes map[string]bool) []string {
	if mapping == nil {
		return nil
	}

	keys := make([]string, 0, len(mapping.Elements))
	for key := range mapping.Elements {
		keys = append(keys, key)
	}

	slices.SortFunc(keys, canonjson.CompareUTF16)

	var problems []string

	for _, key := range keys {
		if id := mapping.Elements[key]; !nodes[id] {
			problems = append(problems, fmt.Sprintf("mapping.elements key '%s' maps to '%s', which is not a CALM node ID", key, id))
		}
	}

	return problems
}

// viewPath is one path that a generated view writes.
type viewPath struct {
	view, path string
}

// refusedPaths gives a CO-DGM-002 for each path of view i that a view may not write.
func refusedPaths(wsp *workspace.Workspace, i int, paths []string, projectionOutput string) []diag.Diagnostic {
	var out []diag.Diagnostic

	for _, p := range paths {
		if detail := pathRefusal(p, projectionOutput); detail != "" {
			out = append(out, pathDiagnostic(wsp, i, p, detail))
		}
	}

	return out
}

type pathClaimer struct {
	wsp              *workspace.Workspace
	claimed          map[string]string
	projectionOutput string
	out              []diag.Diagnostic
	allowed          []viewPath
}

func (c *pathClaimer) checkView(index int) {
	view := &c.wsp.Views[index]

	paths := generatedPaths(view)
	if len(paths) == 0 {
		return
	}

	if refusals := refusedPaths(c.wsp, index, paths, c.projectionOutput); len(refusals) > 0 {
		c.out = append(c.out, refusals...)

		return
	}

	c.claimPaths(index, view.ID, append(paths, manifestPath(view)))
}

func (c *pathClaimer) claimPaths(index int, viewID string, paths []string) {
	for _, target := range paths {
		clean := cleanRelative(target)

		if owner, taken := c.claimed[clean]; taken {
			c.out = append(c.out, pathDiagnostic(c.wsp, index, target, "the path is already written by view '"+owner+"'"))

			continue
		}

		c.claimed[clean] = viewID
		c.allowed = append(c.allowed, viewPath{view: viewID, path: clean})
	}
}

// outputPathProblems checks the paths of the generated views.
func outputPathProblems(ctx context.Context, wsp *workspace.Workspace, git workspace.GitPort) ([]diag.Diagnostic, error) {
	claimer := &pathClaimer{
		wsp:              wsp,
		claimed:          map[string]string{},
		projectionOutput: cleanRelative(wsp.Projection.Output),
	}

	for i := range wsp.Views {
		claimer.checkView(i)
	}

	if git == nil || len(claimer.allowed) == 0 {
		return claimer.out, nil
	}

	ignored, err := ignoredPathProblems(ctx, wsp, git, claimer.allowed)
	if err != nil {
		return nil, err
	}

	return append(claimer.out, ignored...), nil
}

func ignoredPathProblems(ctx context.Context, wsp *workspace.Workspace, git workspace.GitPort, allowed []viewPath) ([]diag.Diagnostic, error) {
	paths := make([]string, len(allowed))
	for i, item := range allowed {
		paths[i] = item.path
	}

	ignored, err := git.IsIgnored(ctx, paths)
	if err != nil {
		return nil, fmt.Errorf("git ignore check of the view outputs: %w", err)
	}

	var out []diag.Diagnostic

	for _, item := range allowed {
		if !ignored[item.path] {
			continue
		}

		index := slices.IndexFunc(wsp.Views, func(v Definition) bool { return v.ID == item.view })
		out = append(out, pathDiagnostic(wsp, index, item.path, "the path is ignored by Git: a committed view needs a tracked path"))
	}

	return out, nil
}

// generatedPaths are the output and the exports of a generated view.
func generatedPaths(v *Definition) []string {
	if v.Origin != OriginGenerated || v.Output == nil {
		return nil
	}

	if v.Output.Path == "" {
		return nil
	}

	return v.OutputPaths()
}

// manifestPath is the manifest of a generated view with an output.
func manifestPath(v *Definition) string {
	return v.Output.Path + ManifestSuffix
}

func pathDiagnostic(wsp *workspace.Workspace, index int, p, detail string) diag.Diagnostic {
	return diag.New(diag.DGM002, diag.Params{"view": wsp.Views[index].ID, "path": p, "detail": detail},
		diag.WithSource(diag.Source{URI: workspaceURI(wsp), Pointer: fmt.Sprintf("/views/%d/output", index)}))
}

// cleanRelative gives the "/" form of a workspace-relative path with "." and ".." resolved.
func cleanRelative(p string) string {
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}

func isAbsoluteOrHomePath(given, slash string) bool {
	if path.IsAbs(slash) || filepath.IsAbs(given) {
		return true
	}

	return strings.HasPrefix(slash, "~") || (len(slash) > 1 && slash[1] == ':')
}

func isWithinDir(clean, dir string) bool {
	return clean == dir || strings.HasPrefix(clean, dir+"/")
}

// pathRefusal says why a path may not be written by a view, or "" when it may.
func pathRefusal(given, projectionOutput string) string {
	slash := strings.ReplaceAll(given, `\`, "/")
	clean := path.Clean(slash)

	switch {
	case isAbsoluteOrHomePath(given, slash):
		return "the path is outside the workspace: it must be relative to the workspace root"
	case isWithinDir(clean, ".."):
		return "the path is outside the workspace"
	case clean == ".":
		return "the path names the workspace root"
	case isWithinDir(clean, projectionOutput):
		return "the path is under projection.output (" + projectionOutput + "), which Git ignores by default: use a tracked directory"
	case clean != given:
		return "the path is not in canonical form, use " + clean
	}

	return ""
}
