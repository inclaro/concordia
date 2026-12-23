package cli

import (
	"context"
	"fmt"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/prove"
	"github.com/inclaro/concordia/internal/workspace"
)

func policyProve(ctx context.Context, app *Context, ruleIDs []string) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	wsp, err := app.LoadWorkspace()
	if err != nil {
		return err
	}

	model, err := loadAdrModel(ctx, app, wsp)
	if err != nil {
		return err
	}

	input, err := compilePoliciesForProve(wsp, model, ruleIDs)
	if err != nil {
		return err
	}

	return writeProofCard(app, prove.Prove(input))
}

func compilePoliciesForProve(
	wsp *workspace.Workspace, model *intent.ArchitectureModel, ruleIDs []string,
) (*prove.Input, error) {
	files, problems, err := policy.LoadWorkspaceFiles(wsp)
	if err != nil {
		return nil, err
	}

	if err := policy.ThrowOnErrors(problems); err != nil {
		return nil, err
	}

	caps := policy.ProviderCaps{SupportedCanonicalKinds: observation.SupportedCanonicalKinds()}
	overrides := &policy.CompileOverrides{RuleIDs: ruleIDs}

	compiled, err := policy.CompilePolicies(files, model, caps, overrides)
	if err != nil {
		return nil, err
	}

	if err := policy.ThrowOnErrors(compiled.Diagnostics); err != nil {
		return nil, err
	}

	return &prove.Input{Model: model, Plans: compiled.Plans}, nil
}

func writeProofCard(app *Context, card *prove.ProofCard) error {
	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(card)
		if err != nil {
			return fmt.Errorf("encode proof card: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	return app.WriteOutput(prove.FormatPretty(card), "")
}
