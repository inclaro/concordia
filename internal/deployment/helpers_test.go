package deployment_test

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/deployment"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

const (
	infraRecording = "../../test/fixtures/cbm-recordings/infra.json"
	infraProject   = "concordia-fixture-infra"
	prodDeployment = "k8s/prod/deployment.yaml"
	apiRepository  = "registry.example.com/payments/api"
)

// infraEnvironments are the environments of the infra recording tests: production (cluster prod-eu) and staging.
func infraEnvironments() []deployment.Environment {
	return []deployment.Environment{{ID: "production", Cluster: "prod-eu"}, {ID: "staging"}}
}

func infraSources() map[string][]string {
	return map[string][]string{
		"production": {"k8s/prod/**", "charts/**", "scripts/**"},
		"staging":    {"k8s/staging/**"},
	}
}

// infraEvidence replays the infra recording and normalizes it as a check does: environment attribution, the
// possibly-lossy mark, scoped identities, and the derived placement facts.
func infraEvidence(t *testing.T) *observation.EvidenceQueryResult {
	t.Helper()

	client, err := observation.LoadReplayClient(infraRecording)
	if err != nil {
		t.Fatal(err)
	}

	provider := observation.NewCbmProvider(observation.CbmProviderOptions{Client: client, ExecutableVersion: "0.12.1"})

	ref, err := provider.Freeze(t.Context(), observation.FreezeRequest{Project: infraProject, GitRevision: client.HeadSHA()})
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}

	kinds := make([]string, 0, len(ref.Schema.EdgeTypes))
	for _, edgeType := range ref.Schema.EdgeTypes {
		kinds = append(kinds, edgeType.Type)
	}

	result, err := provider.FetchEdges(t.Context(), ref, kinds)
	if err != nil {
		t.Fatalf("fetch edges: %v", err)
	}

	sources := infraSources()
	clusters := map[string]string{"production": "prod-eu"}

	observation.AttributeEnvironments(&result, func(path string) []string {
		var out []string

		for _, env := range infraEnvironments() {
			if fsutil.GlobMatcher(sources[env.ID])(path) {
				out = append(out, env.ID)
			}
		}

		return out
	})

	if profile, ok := observation.ProfileFor("0.12.1", observation.AdapterSchema); ok {
		observation.MarkPossiblyLossy(result.Edges, profile)
	}

	observation.AnnotateScopedIDs(result.Nodes, func(env string) string { return clusters[env] })
	observation.DerivePlacement(&result, func(env string) string { return clusters[env] })

	return &result
}

// infraBindings binds the production and staging `api` workloads, its image repository, and its source root to
// api-service, and the staging worker to worker-service.
func infraBindings() []binding.Binding {
	return []binding.Binding{
		{
			ID: "bind-api-workload", ArchitectureRef: "api-service", Status: binding.StatusActive,
			Match: []binding.Match{
				{Kind: binding.MatchWorkload, Environment: "production", ResourceKind: "Deployment", Name: "api", Namespace: "payments"},
				{Kind: binding.MatchWorkload, Environment: "staging", ResourceKind: "Deployment", Name: "api", Namespace: "payments-staging"},
			},
		},
		{ID: "bind-api-image", ArchitectureRef: "api-service", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchImage, Repository: apiRepository}}},
		{ID: "bind-api-source", ArchitectureRef: "api-service", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "app/**"}}},
		{
			ID: "bind-worker-workload", ArchitectureRef: "worker-service", Status: binding.StatusActive,
			Match: []binding.Match{{Kind: binding.MatchWorkload, Environment: "staging", ResourceKind: "Deployment", Name: "worker", Namespace: "payments"}},
		},
	}
}

func deployableModel(ids ...string) *intent.ArchitectureModel {
	model := &intent.ArchitectureModel{}

	for _, id := range ids {
		model.Nodes = append(model.Nodes, intent.NodeDeclaration{ID: id, NodeType: "service", Name: id, Tags: []string{"deployable"}, Bindings: []intent.ExtBinding{}})
	}

	return model
}

// infraInput is the input of a trace on the infra recording with the bindings of infraBindings.
func infraInput(t *testing.T) *deployment.Input {
	t.Helper()

	evidence := infraEvidence(t)

	observed := slices.Collect(maps.Values(evidence.Nodes))
	observed = append(observed, evidence.Entities...)
	observed = append(observed, binding.ImageDigestNodes(evidence.Edges)...)

	clusters := map[string]string{"production": "prod-eu"}
	bindings := infraBindings()
	set := binding.Resolve(bindings, observed, nil, binding.WithClusterOf(func(env string) string { return clusters[env] }))

	return &deployment.Input{
		Model: deployableModel("api-service", "worker-service"), Evidence: evidence, BindingSet: &set, Bindings: bindings,
		Declared: infraEnvironments(),
	}
}

// world is a small hand-made evidence graph: the nodes and facts of the test, with the binding set that maps the
// workloads to services.
type world struct {
	nodes    map[string]observation.ObservedNode
	subjects map[string][]string
	used     map[string][]string
	edges    []*observation.EvidenceEdge
	next     int
}

func newWorld() *world {
	return &world{nodes: map[string]observation.ObservedNode{}, subjects: map[string][]string{}, used: map[string][]string{}}
}

type (
	worldNode   string
	testEnv     string
	testService string
	testPath    string
	testImage   string
	testLabel   string
	testLine    int
)

type worldEdge struct {
	props map[string]string
	kind  observation.CanonicalEdgeKind
	from  string
	to    string
	file  string
	line  int
}

// workload adds a Deployment resource. key is `apps/Deployment/<namespace>/<name>`.
func (w *world) workload(id worldNode, env testEnv, file testPath, key testLabel) worldNode {
	rawID := string(id)
	w.nodes[rawID] = observation.ObservedNode{
		ObservedID: rawID, Label: "Resource", QualifiedName: "k8s::" + string(key), FilePath: string(file), StartLine: 1, Environment: string(env),
		Properties: map[string]string{"obj_key": string(key)},
	}

	return id
}

// bind maps an observed ID to a service through a binding.
func (w *world) bind(observed worldNode, service testService, bindingID testLabel) {
	rawObs := string(observed)
	w.subjects[rawObs] = append(w.subjects[rawObs], string(service))
	w.used[rawObs] = append(w.used[rawObs], string(bindingID))
}

func (w *world) image(id worldNode, repository testImage) worldNode {
	rawID := string(id)
	w.nodes[rawID] = observation.ObservedNode{ObservedID: rawID, Label: observation.LabelImage, QualifiedName: "__image__" + string(repository)}

	return id
}

func (w *world) dockerfile(id worldNode, file testPath) worldNode {
	rawID := string(id)
	w.nodes[rawID] = observation.ObservedNode{ObservedID: rawID, Label: "Module", QualifiedName: "docker.Dockerfile", FilePath: string(file)}

	return id
}

func (w *world) edge(spec *worldEdge) {
	w.next++

	edge := &observation.EvidenceEdge{
		ID: "edge-" + strconv.Itoa(w.next), From: spec.from, To: spec.to, Kind: spec.kind, Properties: spec.props,
		Environment: w.nodes[spec.from].Environment,
		SourceSpan:  &observation.SourceSpan{Path: spec.file, Line: spec.line},
	}
	w.edges = append(w.edges, edge)
}

// uses adds a `uses-image` fact of a container.
func (w *world) uses(workload, image worldNode, container testLabel, ref testImage) {
	node := w.nodes[string(workload)]

	w.edge(&worldEdge{
		kind: observation.KindUsesImage, from: string(workload), to: string(image), file: node.FilePath, line: 1,
		props: map[string]string{"container": string(container), "image": string(ref), "ref": "image"},
	})
}

// builtFrom adds a `built-from` fact from an image to a Dockerfile, named by a build command at file:line.
func (w *world) builtFrom(image, dockerfile worldNode, line testLine) {
	w.edge(&worldEdge{
		kind: observation.KindBuiltFrom, from: string(image), to: string(dockerfile),
		props: map[string]string{
			"via": "build", "tool": "docker-build", "file": "Makefile", "line": strconv.Itoa(int(line)),
		},
	})
}

func (w *world) baseImage(dockerfile worldNode, stage testLabel, ref testImage, line testLine) {
	w.edge(&worldEdge{
		kind: observation.KindBaseImage, from: string(dockerfile), file: w.nodes[string(dockerfile)].FilePath, line: int(line),
		props: map[string]string{"image": string(ref), "stage": string(stage), "via": "from"},
	})
}

func (w *world) input(declared []deployment.Environment, ids ...string) *deployment.Input {
	set := binding.Set{ByObserved: w.subjects, UsedBy: w.used}

	return &deployment.Input{
		Model: deployableModel(ids...), Evidence: &observation.EvidenceQueryResult{Nodes: w.nodes, Edges: w.edges}, BindingSet: &set, Declared: declared,
	}
}

func envs(ids ...string) []deployment.Environment {
	out := make([]deployment.Environment, 0, len(ids))
	for _, id := range ids {
		out = append(out, deployment.Environment{ID: id})
	}

	return out
}

// complete is a coverage record with the status complete.
func record(predicate, env string, status observation.CoverageStatus, modes ...string) observation.PredicateCoverage {
	rec := observation.PredicateCoverage{
		Predicate: predicate, Scope: observation.CoverageScope{Environment: env}, Status: status,
		LossModes: []observation.LossMode{}, Reasons: []string{},
	}

	for _, mode := range modes {
		rec.LossModes = append(rec.LossModes, observation.LossMode{ID: mode})
	}

	if status != observation.CoverageComplete {
		rec.Reasons = []string{"test: " + strings.Join(modes, ",")}
	}

	return rec
}

func entitiesOf(step *deployment.StepTrace, kind string) []deployment.Entity {
	var out []deployment.Entity

	for i := range step.Entities {
		if step.Entities[i].Kind == kind {
			out = append(out, step.Entities[i])
		}
	}

	return out
}

func stepOf(t *testing.T, trace *deployment.SubjectTrace, step deployment.Step) *deployment.StepTrace {
	t.Helper()

	for i := range trace.Steps {
		if trace.Steps[i].Step == step {
			return &trace.Steps[i]
		}
	}

	t.Fatalf("no step %s", step)

	return nil
}

func gapsWith(gaps []deployment.Gap, reason deployment.Reason) []deployment.Gap {
	return slices.DeleteFunc(slices.Clone(gaps), func(g deployment.Gap) bool { return g.Reason != reason })
}

func subjectOf(t *testing.T, trace *deployment.Trace, id, env string) *deployment.SubjectTrace {
	t.Helper()

	sub := trace.Subject(id, env)
	if sub == nil {
		t.Fatalf("no trace of %s in %s", id, env)
	}

	return sub
}

// nodeOf is a service node with no tag.
func nodeOf(id testService) intent.NodeDeclaration {
	raw := string(id)

	return intent.NodeDeclaration{ID: raw, NodeType: "service", Name: raw, Tags: []string{}, Bindings: []intent.ExtBinding{}}
}

// deployedIn is a deployed-in relationship that lists the nodes.
func deployedIn(nodes ...testService) intent.RelationshipDeclaration {
	raw := make([]string, len(nodes))
	for i, n := range nodes {
		raw[i] = string(n)
	}

	return intent.RelationshipDeclaration{ID: "placement", Kind: intent.RelDeployedIn, Container: "cluster", Targets: raw}
}
