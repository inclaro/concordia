package conformance

import (
	"context"
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func primaryFrozenProject(include ...string) *frozenProject {
	return &frozenProject{
		project: workspace.Project{Name: "app", Include: include},
	}
}

func secondaryPayProject(include ...string) *frozenProject {
	return &frozenProject{
		prefix:  "@pay/",
		project: workspace.Project{Name: "pay", Include: include},
	}
}

func sourceRootBinding(values ...string) binding.Binding {
	matches := make([]binding.Match, len(values))
	for i, val := range values {
		matches[i] = binding.Match{Kind: binding.MatchSourceRoot, Value: val}
	}

	return binding.Binding{Match: matches}
}

func assertPathPrefixes(t *testing.T, got, want []string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Fatalf("PathPrefixes = %#v, want %#v", got, want)
	}
}

func TestCodeFetchOptionsIncludeAndSourceRoot(t *testing.T) {
	t.Parallel()

	proj := primaryFrozenProject(`./services/api/**`, `packages\shared\src\lib*.go`, `/cmd/server/main.go`)
	bindings := []binding.Binding{
		sourceRootBinding("internal/billing/**", "internal/ledger/entry.go"),
	}

	got := codeFetchOptions(nil, proj, bindings, nil)
	want := []string{"services/api/", "packages/shared/src/", "cmd/server/main.go", "internal/billing/", "internal/ledger/entry.go"}
	assertPathPrefixes(t, got.PathPrefixes, want)
}

func TestCodeFetchOptionsRequiresStaticInclude(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		include []string
	}{
		{"empty include", nil},
		{"double star leading", []string{"**/*.go"}},
		{"star extension leading", []string{"*.py"}},
		{"root wildcard file", []string{"src*.go"}},
		{"question leading", []string{"?src/a.go"}},
		{"bracket leading", []string{"[a-z]/a.go"}},
		{"brace leading", []string{"{src,lib}/**/*.go"}},
		{"empty glob", []string{""}},
		{"mixed static and dynamic", []string{"src/**", "**/*.go"}},
	}

	bindings := []binding.Binding{sourceRootBinding("src/**")}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := codeFetchOptions(&workspace.Workspace{}, primaryFrozenProject(test.include...), bindings, nil)
			assertPathPrefixes(t, got.PathPrefixes, nil)
		})
	}
}

func TestCodeFetchOptionsNonPathMatchersDisableScoping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		kind binding.MatchKind
	}{
		{"package", binding.MatchPackage},
		{"qualifiedName", binding.MatchQualifiedName},
		{"buildTarget", binding.MatchBuildTarget},
		{"otelService", binding.MatchOtelService},
		{"unknown kind", binding.MatchKind("futureKind")},
	}

	proj := primaryFrozenProject("services/**")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			bindings := []binding.Binding{
				sourceRootBinding("services/api/**"),
				{Match: []binding.Match{{Kind: test.kind, Value: "example"}}},
			}

			got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
			assertPathPrefixes(t, got.PathPrefixes, nil)
		})
	}
}

func TestCodeFetchOptionsDeployedMatchersKeepScoping(t *testing.T) {
	t.Parallel()

	proj := primaryFrozenProject("services/**")
	bindings := []binding.Binding{
		sourceRootBinding("packages/core/**"),
		{Match: []binding.Match{
			{Kind: binding.MatchWorkload, Name: "api"},
			{Kind: binding.MatchInfraResource, Address: "core/Namespace/_/prod"},
			{Kind: binding.MatchRoute, Name: "api-route"},
			{Kind: binding.MatchComposeService, File: "compose.yaml", Service: "api"},
			{Kind: binding.MatchImage, Repository: "ghcr.io/acme/api"},
			{Kind: binding.MatchImage, Repository: "ghcr.io/acme/api", Digest: "sha256:deadbeef"},
		}},
	}

	got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
	assertPathPrefixes(t, got.PathPrefixes, []string{"services/", "packages/core/"})
}

func TestCodeFetchOptionsWildcardSourceRootDisablesScoping(t *testing.T) {
	t.Parallel()

	proj := primaryFrozenProject("services/**")

	for _, glob := range []string{"**/*.go", "*.py", "src*.go"} {
		t.Run(glob, func(t *testing.T) {
			t.Parallel()

			got := codeFetchOptions(&workspace.Workspace{}, proj, []binding.Binding{sourceRootBinding(glob)}, nil)
			assertPathPrefixes(t, got.PathPrefixes, nil)
		})
	}
}

func TestCodeFetchOptionsMultiProjectPrefixes(t *testing.T) {
	t.Parallel()

	t.Run("primary ignores prefixed bindings", func(t *testing.T) {
		t.Parallel()

		proj := primaryFrozenProject("api/**")
		bindings := []binding.Binding{sourceRootBinding("core/**", "@other/lib/**", "@pay/src/**")}

		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
		assertPathPrefixes(t, got.PathPrefixes, []string{"api/", "core/"})
	})

	t.Run("secondary strips own prefix and ignores others", func(t *testing.T) {
		t.Parallel()

		proj := secondaryPayProject("src/**")
		bindings := []binding.Binding{sourceRootBinding("@pay/internal/billing/**", "@other/lib/**")}

		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
		assertPathPrefixes(t, got.PathPrefixes, []string{"src/", "internal/billing/"})
	})

	t.Run("secondary bails out on unprefixed sourceRoot", func(t *testing.T) {
		t.Parallel()

		proj := secondaryPayProject("src/**")
		bindings := []binding.Binding{sourceRootBinding("@pay/internal/**", "shared/**")}

		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})

	t.Run("secondary bails out on wildcard after stripping prefix", func(t *testing.T) {
		t.Parallel()

		proj := secondaryPayProject("src/**")
		bindings := []binding.Binding{sourceRootBinding("@pay/*.go")}

		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, nil)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})
	t.Run("secondary bails out on wildcard project segment", func(t *testing.T) {
		t.Parallel()

		proj := secondaryPayProject("src/**")
		for _, glob := range []string{"@*/lib/**", "@p?y/lib/**", "@[a-z]/lib/**"} {
			got := codeFetchOptions(&workspace.Workspace{}, proj, []binding.Binding{sourceRootBinding(glob)}, nil)
			assertPathPrefixes(t, got.PathPrefixes, nil)
		}
	})
}

func TestCodeFetchOptionsADRTriggerPaths(t *testing.T) {
	t.Parallel()

	t.Run("includes static trigger paths", func(t *testing.T) {
		t.Parallel()

		wspace := &workspace.Workspace{
			ADR: &workspace.ADR{
				Triggers: []workspace.ADRTrigger{
					{ID: "auth", Paths: []string{"auth/**", "@other/ignored/**"}},
					{ID: "schema", Paths: []string{"db/migrations/001.sql"}},
				},
			},
		}

		got := codeFetchOptions(wspace, primaryFrozenProject("services/**"), nil, nil)
		assertPathPrefixes(t, got.PathPrefixes, []string{"services/", "auth/", "db/migrations/001.sql"})
	})

	t.Run("strips secondary project trigger prefix", func(t *testing.T) {
		t.Parallel()

		wspace := &workspace.Workspace{
			ADR: &workspace.ADR{
				Triggers: []workspace.ADRTrigger{
					{ID: "pay", Paths: []string{"@pay/ledger/**", "@other/ignored/**"}},
				},
			},
		}

		got := codeFetchOptions(wspace, secondaryPayProject("src/**"), nil, nil)
		assertPathPrefixes(t, got.PathPrefixes, []string{"src/", "ledger/"})
	})

	t.Run("wildcard trigger path disables scoping", func(t *testing.T) {
		t.Parallel()

		wspace := &workspace.Workspace{
			ADR: &workspace.ADR{
				Triggers: []workspace.ADRTrigger{
					{ID: "any-go", Paths: []string{"**/*.go"}},
				},
			},
		}

		got := codeFetchOptions(wspace, primaryFrozenProject("services/**"), nil, nil)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})

	t.Run("unprefixed trigger path disables secondary scoping", func(t *testing.T) {
		t.Parallel()

		wspace := &workspace.Workspace{
			ADR: &workspace.ADR{
				Triggers: []workspace.ADRTrigger{
					{ID: "root", Paths: []string{"auth/**"}},
				},
			},
		}

		got := codeFetchOptions(wspace, secondaryPayProject("src/**"), nil, nil)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})
	t.Run("wildcard project trigger path disables secondary scoping", func(t *testing.T) {
		t.Parallel()

		for _, glob := range []string{"@*/lib/**", "@p?y/lib/**", "@[a-z]/lib/**"} {
			wspace := &workspace.Workspace{
				ADR: &workspace.ADR{
					Triggers: []workspace.ADRTrigger{
						{ID: "any-proj", Paths: []string{glob}},
					},
				},
			}

			got := codeFetchOptions(wspace, secondaryPayProject("src/**"), nil, nil)
			assertPathPrefixes(t, got.PathPrefixes, nil)
		}
	})
}

func TestCodeFetchOptionsTransitivePlansDisableScoping(t *testing.T) {
	t.Parallel()

	proj := primaryFrozenProject("services/**")
	bindings := []binding.Binding{sourceRootBinding("services/api/**")}

	t.Run("denyPath disables scoping", func(t *testing.T) {
		t.Parallel()

		plans := []policy.RulePlan{{Predicate: policy.Predicate{Family: policy.FamilyDenyPath}}}
		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, plans)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})

	t.Run("multi-hop traversal disables scoping", func(t *testing.T) {
		t.Parallel()

		plans := []policy.RulePlan{{
			Predicate: policy.Predicate{Family: policy.FamilyBoundary},
			Traversal: policy.Traversal{MaximumDepth: 2},
		}}
		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, plans)
		assertPathPrefixes(t, got.PathPrefixes, nil)
	})

	t.Run("single-hop boundary keeps scoping", func(t *testing.T) {
		t.Parallel()

		plans := []policy.RulePlan{{
			Predicate: policy.Predicate{Family: policy.FamilyBoundary},
			Traversal: policy.Traversal{MaximumDepth: 1},
		}}
		got := codeFetchOptions(&workspace.Workspace{}, proj, bindings, plans)
		assertPathPrefixes(t, got.PathPrefixes, []string{"services/", "services/api/"})
	})
}

type recordingFetchProvider struct {
	observation.Provider
	gotOpts observation.FetchOptions
	called  bool
}

func (p *recordingFetchProvider) FetchEdgesWithOptions(_ context.Context, _ *observation.GraphSnapshotRef, _ []string, opts observation.FetchOptions) (observation.EvidenceQueryResult, error) {
	p.called = true
	p.gotOpts = opts

	return observation.EvidenceQueryResult{Nodes: map[string]observation.ObservedNode{}}, nil
}

func (p *recordingFetchProvider) ListFiles(_ context.Context, _ *observation.GraphSnapshotRef) ([]string, error) {
	return nil, nil
}

func (p *recordingFetchProvider) VerifyFrozen(_ context.Context, _ *observation.GraphSnapshotRef) error {
	return nil
}

func TestFetchProjectPassesOptions(t *testing.T) {
	t.Parallel()

	provider := &recordingFetchProvider{}
	proj := primaryFrozenProject("services/**")
	proj.ref = &observation.GraphSnapshotRef{Project: "app"}
	want := observation.FetchOptions{PathPrefixes: []string{"services/", "packages/core/"}}

	req := &projectFetch{provider: provider, project: proj, nativeKinds: []string{"DEFINES"}, opts: want}
	if _, _, err := fetchProject(t.Context(), req); err != nil {
		t.Fatalf("fetchProject error: %v", err)
	}

	if !provider.called {
		t.Fatal("FetchEdgesWithOptions was not called")
	}

	assertPathPrefixes(t, provider.gotOpts.PathPrefixes, want.PathPrefixes)
}
