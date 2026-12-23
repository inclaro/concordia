package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/adr"
	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func newContextCmd(host *Host) *cobra.Command {
	return &cobra.Command{
		Use:   "context <path-or-node>...",
		Short: "Print a compact Architecture Card for the given files, directories, or CALM nodes",
		Long: "Print a deterministic Architecture Card summarizing bound CALM nodes, allowed outbound " +
			"relationships, policy constraints, public API boundaries, governing ADRs, watched assessments, " +
			"and protected governance paths. Runs offline without requiring a CBM index.",
		Args: cobra.MinimumNArgs(1),
		RunE: host.Action(func(ctx context.Context, app *Context, args []string) (int, error) {
			return diag.OK, contextHandler(ctx, app, args)
		}),
	}
}

func contextHandler(ctx context.Context, app *Context, targets []string) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	card, err := buildContextCard(ctx, app, targets)
	if err != nil {
		return err
	}

	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(card)
		if err != nil {
			return fmt.Errorf("encode architecture card: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	return app.WriteOutput(conformance.FormatArchitectureCard(card), "")
}

func buildContextCard(ctx context.Context, app *Context, targets []string) (*conformance.ArchitectureCard, error) {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return nil, err
	}

	model, err := loadAdrModel(ctx, app, wsp)
	if err != nil {
		return nil, err
	}

	loadedBindings, err := binding.Load(wsp, model)
	if err != nil {
		return nil, err
	}

	files, problems, err := policy.LoadWorkspaceFiles(wsp)
	if err != nil {
		return nil, err
	}

	if err := policy.ThrowOnErrors(problems); err != nil {
		return nil, err
	}

	caps := policy.ProviderCaps{SupportedCanonicalKinds: observation.SupportedCanonicalKinds()}

	compiled, err := policy.CompilePolicies(files, model, caps, nil)
	if err != nil {
		return nil, err
	}

	cardADRs := loadCardADRs(wsp, model, &compiled)
	cardAssessments := loadCardAssessments(wsp)

	return conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace:   wsp,
		Model:       model,
		Bindings:    loadedBindings.Bindings,
		Plans:       compiled.Plans,
		ADRs:        cardADRs,
		Assessments: cardAssessments,
		Targets:     targets,
	}), nil
}

func loadCardADRs(wsp *workspace.Workspace, model *intent.ArchitectureModel, compiled *policy.CompileResult) []conformance.CardADR {
	if wsp.ADR == nil || len(wsp.ADR.Files) == 0 {
		return nil
	}

	decl, err := adr.LoadDeclarations(wsp, model, compiled)
	if err != nil {
		return nil
	}

	if decl == nil || decl.Register == nil {
		return nil
	}

	out := make([]conformance.CardADR, 0, len(decl.Register.Entries))
	for i := range decl.Register.Entries {
		out = append(out, cardADRFromEntry(&decl.Register.Entries[i]))
	}

	return out
}

func cardADRFromEntry(entry *adr.Entry) conformance.CardADR {
	enforcedBy := make([]string, 0, len(entry.EnforcedBy))
	for _, ruleRef := range entry.EnforcedBy {
		enforcedBy = append(enforcedBy, ruleRef.Rule)
	}

	return conformance.CardADR{
		ID:          entry.ID,
		Path:        entry.Path,
		Governs:     collectADRGoverns(entry.Governs),
		EnforcedBy:  enforcedBy,
		Categories:  slices.Clone(entry.Categories),
		Enforcement: string(entry.Enforcement),
	}
}

func collectADRGoverns(refs []adr.GovernsRef) []string {
	var governs []string

	for i := range refs {
		governs = appendGovernsRef(governs, &refs[i])
	}

	return governs
}

func appendGovernsRef(governs []string, ref *adr.GovernsRef) []string {
	if ref.Ref != "" {
		governs = append(governs, ref.Ref)
	}

	if ref.Select != nil {
		governs = append(governs, ref.Select.CalmNodes...)
	}

	return governs
}

func loadCardAssessments(wsp *workspace.Workspace) []assessment.Assessment {
	if wsp.Assessments == nil || len(wsp.Assessments.Paths) == 0 {
		return nil
	}

	set, err := assessment.Load(wsp.Root, wsp.Assessments.Paths)
	if err != nil || set == nil {
		return nil
	}

	out := make([]assessment.Assessment, 0, len(set.Assessments))
	for _, item := range set.Assessments {
		if item != nil {
			out = append(out, *item)
		}
	}

	return out
}
