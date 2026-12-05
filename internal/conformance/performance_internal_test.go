package conformance

import (
	"fmt"
	"testing"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
)

const performanceItems = 2000

func performancePlanRun() *planRun {
	plan := &policy.RulePlan{RuleID: "performance"}
	plan.Predicate.EntityLabels = []string{"Function"}
	plan.Traversal.EdgeKinds = []observation.CanonicalEdgeKind{observation.KindCalls}
	input := &EvaluateInput{ReconcileInput: ReconcileInput{
		Model:                   &intent.ArchitectureModel{},
		Evidence:                EvidenceSet{Nodes: make(map[string]observation.ObservedNode)},
		BindingSet:              binding.Set{ByObserved: make(map[string][]string)},
		SupportedCanonicalKinds: []observation.CanonicalEdgeKind{observation.KindCalls},
	}}
	run := &planRun{plan: plan, input: input, subjects: make(map[string]struct{}), targets: map[string]struct{}{"target": {}}, req: &plan.EvidenceRequirements, coverageOK: true}
	plan.Targets = []string{"target"}
	run.subjects["target"] = struct{}{}
	input.Evidence.Nodes["target"] = observation.ObservedNode{ObservedID: "target", Label: "Function"}
	input.BindingSet.ByObserved["target"] = []string{"target"}

	for i := range performanceItems {
		id := fmt.Sprintf("node-%04d", i)
		plan.Subjects = append(plan.Subjects, id)
		run.subjects[id] = struct{}{}
		input.Evidence.Nodes[id] = observation.ObservedNode{ObservedID: id, Label: "Function", QualifiedName: id}
		input.BindingSet.ByObserved[id] = []string{id}
		edge := &observation.EvidenceEdge{ID: id, From: id, To: "target", Kind: observation.KindCalls, Confidence: observation.ConfidenceResolved}
		input.Evidence.Edges = append(input.Evidence.Edges, edge)
		run.bound = append(run.bound, &BoundEdge{Edge: edge, FromIDs: []string{id}, ToIDs: []string{"target"}})
		input.Model.Relationships = append(input.Model.Relationships, intent.RelationshipDeclaration{
			ID: id, Kind: intent.RelConnects, Source: id, Targets: []string{"target"}, Observation: &intent.RelationshipObservation{Required: true},
		})
	}

	return run
}

func BenchmarkRequireEdge2000(b *testing.B) {
	run := performancePlanRun()
	for b.Loop() {
		if got := run.requireEdge(); len(got) != 0 {
			b.Fatal("unexpected missing edge")
		}
	}
}

func BenchmarkRequireEntity2000(b *testing.B) {
	run := performancePlanRun()
	for b.Loop() {
		got, err := run.requireEntity()
		if err != nil || len(got) != 0 {
			b.Fatal("unexpected missing entity", err)
		}
	}
}

func BenchmarkObservedRequired2000(b *testing.B) {
	run := performancePlanRun()
	for b.Loop() {
		if got := run.observedRequired(); len(got) != 0 {
			b.Fatal("unexpected missing relationship")
		}
	}
}

func BenchmarkWarnEvaluatorGaps2000(b *testing.B) {
	report := &AssuranceReport{}
	for i := range performanceItems {
		report.Evaluations = append(report.Evaluations, EvaluationEntry{
			Environment: fmt.Sprintf("env-%04d", i), Kind: "network-policy", Gaps: []assurance.Gap{{Kind: "unsupported", Detail: "first gap"}},
		})
	}

	for b.Loop() {
		run := &assuranceRun{report: report}
		diagnostics := warnEvaluatorGaps(run)
		diagnostics = append(diagnostics, warnEvaluatorGaps(run)...)

		if len(diagnostics) != performanceItems {
			b.Fatal("unexpected warning count")
		}
	}
}

func TestWarnEvaluatorGapsReportsRepeatedGapOnce(t *testing.T) {
	run := &assuranceRun{report: &AssuranceReport{Evaluations: []EvaluationEntry{{
		Environment: "production", Kind: "network-policy", Gaps: []assurance.Gap{{Kind: "unsupported", Detail: "first gap"}},
	}}}}
	diagnostics := warnEvaluatorGaps(run)
	run.report.Evaluations = append(run.report.Evaluations, EvaluationEntry{
		Environment: "production", Kind: "network-policy", Gaps: []assurance.Gap{{Kind: "unsupported", Detail: "second gap"}},
	})
	diagnostics = append(diagnostics, warnEvaluatorGaps(run)...)

	if len(diagnostics) != 1 || diagnostics[0].Code != diag.PRV013 {
		t.Fatalf("wanted one CO-PRV-013 warning, got %+v", diagnostics)
	}

	want := diag.New(diag.PRV013, diag.Detail("environment production, evaluator network-policy: unsupported: first gap"))
	if diagnostics[0].Message != want.Message {
		t.Fatalf("warning changed: %s", diagnostics[0].Message)
	}
}
