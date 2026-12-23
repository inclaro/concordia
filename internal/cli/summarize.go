package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	defaultSummaryGitCommits = 200
	defaultSummaryMaxStrata  = 25
	edgeKindCalls            = "CALLS"
)

type summarizeOptions struct {
	gitCommits int
	maxStrata  int
}

func newSummarizeCmd(host *Host) *cobra.Command {
	opts := summarizeOptions{gitCommits: defaultSummaryGitCommits, maxStrata: defaultSummaryMaxStrata}

	cmd := &cobra.Command{
		Use:   "summarize",
		Short: "Compress observed code/infrastructure facts and Git history into risk-ranked architectural strata",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, summarizeHandler(ctx, app, &opts)
		}),
	}
	cmd.Flags().IntVar(&opts.gitCommits, "git-commits", defaultSummaryGitCommits, "number of recent Git commits to scan for ArchLint co-change outliers (0 disables)")
	cmd.Flags().IntVar(&opts.maxStrata, "max-strata", defaultSummaryMaxStrata, "maximum number of risk-ranked strata to emit")

	return cmd
}

func summarizeHandler(ctx context.Context, app *Context, opts *summarizeOptions) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	summary, err := buildWorkspaceSummary(ctx, app, opts)
	if err != nil {
		return err
	}

	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(summary)
		if err != nil {
			return fmt.Errorf("encode summary: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	return app.WriteOutput(summarize.FormatPretty(summary), "")
}

func buildWorkspaceSummary(ctx context.Context, app *Context, opts *summarizeOptions) (*summarize.Summary, error) {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return nil, err
	}

	evidence, bset, err := fetchSummaryEvidence(ctx, app, wsp)
	if err != nil {
		return nil, err
	}

	var matrix *summarize.CoChangeMatrix
	if opts.gitCommits > 0 {
		matrix = summarize.MineGitHistoryWithResolver(ctx, wsp.Root, opts.gitCommits, summarize.ModuleResolver(evidence, bset))
	}

	return summarize.Build(&summarize.Input{
		Evidence:   evidence,
		BindingSet: bset,
		CoChanges:  matrix,
		MaxStrata:  opts.maxStrata,
	}), nil
}

type summaryEvidenceFetcher struct {
	app         *Context
	wsp         *workspace.Workspace
	conn        *observation.Connection
	nativeKinds []string
}

func fetchSummaryEvidence(
	ctx context.Context, app *Context, wsp *workspace.Workspace,
) (*observation.EvidenceQueryResult, *binding.Set, error) {
	conn, err := app.Connect(ctx, wsp)
	if err != nil {
		return nil, nil, err
	}

	fetcher := &summaryEvidenceFetcher{
		app:         app,
		wsp:         wsp,
		conn:        conn,
		nativeKinds: []string{edgeKindImports, edgeKindCalls, "INHERITS", "IMPLEMENTS", "HTTP_CALLS", "USAGE"},
	}

	merged, err := fetcher.fetchAll(ctx)
	if err != nil {
		return nil, nil, err
	}

	return merged, resolveSummaryBindings(ctx, app, wsp, merged), nil
}

func (f *summaryEvidenceFetcher) fetchAll(ctx context.Context) (*observation.EvidenceQueryResult, error) {
	merged := &observation.EvidenceQueryResult{Nodes: map[string]observation.ObservedNode{}}

	for i := range f.wsp.Observation.Projects {
		part, err := f.fetchProject(ctx, i)
		if err != nil {
			return nil, err
		}

		mergeEvidencePart(merged, part)
	}

	return merged, nil
}

func (f *summaryEvidenceFetcher) fetchProject(ctx context.Context, index int) (*observation.EvidenceQueryResult, error) {
	proj := &f.wsp.Observation.Projects[index]
	revision, _ := f.app.Git(f.wsp.AbsProjectRoot(proj)).Revision(ctx)

	ref, err := f.conn.Provider.Freeze(ctx, observation.FreezeRequest{
		Project:         proj.Name,
		GitRevision:     revision,
		IndexedRevision: conformance.ReadIndexedRevision(f.wsp.Root, conformance.CoverageFileFor(index == 0, proj.Name), proj.Name),
	})
	if err != nil {
		return nil, err
	}

	part, err := f.conn.Provider.FetchEdgesWithOptions(ctx, ref, f.nativeKinds, observation.FetchOptions{MappedOnly: true})
	if err != nil {
		return nil, err
	}

	conformance.PrefixEvidence(&part, f.wsp.PathPrefix(proj))

	return &part, nil
}

func mergeEvidencePart(dst, src *observation.EvidenceQueryResult) {
	for id := range src.Nodes {
		dst.Nodes[id] = src.Nodes[id]
	}

	dst.Edges = append(dst.Edges, src.Edges...)
}

func resolveSummaryBindings(
	ctx context.Context, app *Context, wsp *workspace.Workspace, evidence *observation.EvidenceQueryResult,
) *binding.Set {
	model, err := loadAdrModel(ctx, app, wsp)
	if err != nil || model == nil {
		return nil
	}

	loaded, err := binding.Load(wsp, model)
	if err != nil || len(loaded.Bindings) == 0 {
		return nil
	}

	nodes := make([]observation.ObservedNode, 0, len(evidence.Nodes))
	for id := range evidence.Nodes {
		nodes = append(nodes, evidence.Nodes[id])
	}

	resolved := binding.Resolve(loaded.Bindings, nodes, nil)

	return &resolved
}
