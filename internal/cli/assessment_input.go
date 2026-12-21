package cli

import (
	"context"
	"path/filepath"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/impact"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// assessmentEvalInput builds the input of assessment.Evaluate and assessment.Bind for the workspace: the loaded
// set, the verifier (authority configuration and records read from the trust anchor), the required assessments
// (from the trust anchor when one is configured and readable, else from the workspace), the fact source, the
// analysis limits, and the evaluation clock.
//
// A trust anchor that cannot be read is not an error here: the verifier reports every record as `unknown`.
// The only errors are a failing git or a failing fact source.
func assessmentEvalInput(ctx context.Context, app *Context, wsp *workspace.Workspace, set *assessment.Set) (*assessment.EvalInput, error) {
	cfg := assessmentConfig(wsp)
	git := app.Git(wsp.Root)
	ref := trustAnchorRef(cfg)
	anchor := assessment.ReadAnchor(ctx, &assessment.AnchorSource{
		Git: git, Ref: ref, WorkspacePath: wsp.Path, Profile: wsp.Profile,
	})

	policyDigest, err := loadWorkspacePolicyDigest(wsp)
	if err != nil {
		return nil, err
	}

	input := &assessment.EvalInput{
		Set: set,
		Verifier: assessment.NewAuthorities(&assessment.AuthorityOptions{
			Git: git, Anchor: anchor, Root: wsp.Root, Getenv: app.IO.Getenv, Offline: app.Opts.Offline,
		}),
		Limits: impact.Limits{
			MaxDepth: cfg.AnalysisLimits.MaxDepth, MaxVisited: cfg.AnalysisLimits.MaxVisited, MaxSeconds: cfg.AnalysisLimits.MaxSeconds,
		},
		Now:          app.Now,
		PolicyDigest: policyDigest,
	}

	applyAssessmentConfig(input, cfg, ref, anchor)

	if err := attachReviewDeps(ctx, app, wsp, input); err != nil {
		return nil, err
	}

	return input, nil
}

func assessmentConfig(wsp *workspace.Workspace) *workspace.Assessments {
	if wsp.Assessments != nil {
		return wsp.Assessments
	}

	return &workspace.Assessments{
		Paths:       workspace.DefaultAssessmentPaths(),
		Authorities: []workspace.Authority{},
		Required:    []workspace.RequiredAssessment{},
	}
}

func trustAnchorRef(cfg *workspace.Assessments) string {
	if cfg.TrustAnchor == nil {
		return ""
	}

	return cfg.TrustAnchor.Ref
}

func applyAssessmentConfig(input *assessment.EvalInput, cfg *workspace.Assessments, ref string, anchor *assessment.Anchor) {
	required := cfg.Required
	digestMode := cfg.DigestMode
	envelopes := cfg.PreAuthorizedEnvelopes
	authorities := cfg.Authorities

	if hasReadableAnchor(ref, anchor) {
		required = anchor.Required()
		digestMode = anchor.DigestMode()
		envelopes = anchor.PreAuthorizedEnvelopes()

		// The authority digest is of the configuration that verification uses: the anchor's when one is readable.
		if anchor.Config != nil {
			authorities = anchor.Config.Authorities
		}
	}

	input.Required = required
	input.DigestMode = digestMode
	input.AuthorityDigest = assessment.AuthorityDigest(authorities)
	input.PreAuthorizedEnvelopes = assessment.PreAuthorizedEnvelopesFrom(envelopes)
}

func hasReadableAnchor(ref string, anchor *assessment.Anchor) bool {
	return ref != "" && anchor.Readable()
}

func loadWorkspacePolicyDigest(wsp *workspace.Workspace) (string, error) {
	files, problems, err := policy.LoadWorkspaceFiles(wsp)
	if err != nil {
		return "", err
	}

	if err := policy.ThrowOnErrors(problems); err != nil {
		return "", err
	}

	return assessment.PolicyDigest(files), nil
}

func attachReviewDeps(ctx context.Context, app *Context, wsp *workspace.Workspace, input *assessment.EvalInput) error {
	if contracts := app.Deps.ReviewContracts; contracts != nil {
		input.Contract, input.Contracts = contracts.Current, contracts.Known
	}

	if app.Deps.ReviewFacts == nil {
		return nil
	}

	facts, err := app.Deps.ReviewFacts(ctx, app, wsp)
	if err != nil {
		return err
	}

	input.Facts = facts

	return nil
}

// assessmentBase gives the directory below which `assessment approve` and `revoke` write records: the first
// plain directory of `assessments.paths` (the default is `assessments`).
func assessmentBase(wsp *workspace.Workspace) string {
	paths := assessmentPaths(wsp)

	for _, p := range paths {
		if !hasGlob(p) && filepath.Ext(p) == "" {
			return p
		}
	}

	return workspace.DefaultAssessmentPaths()[0]
}

func hasGlob(p string) bool {
	for _, r := range p {
		switch r {
		case '*', '?', '[', '{':
			return true
		}
	}

	return false
}

// refuse is the CO-ASM-005 error (exit 2) of an approve or revoke that must not write.
func refuse(detail string) *diag.Error {
	return diag.Fail(diag.ASM005, diag.Detail(detail))
}
