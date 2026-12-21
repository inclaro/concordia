package calibrate_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/intent"
)

func sampleCalibrationPlan() *calibrate.Plan {
	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:             "Q-01",
				Kind:           calibrate.QuestionBoundaryForbid,
				Prompt:         "Should analytics read from billing?",
				ObservedReveal: "Observed 2 imports from analytics -> billing",
				Subjects:       []string{"analytics"},
				Targets:        []string{"billing"},
				Options: []calibrate.Option{
					{Key: "A", Label: "Forbid and baseline existing drift", RuleIntent: calibrate.IntentForbidBaseline},
					{Key: "B", Label: "Allow (ratify relationship)", RuleIntent: calibrate.IntentAllowDeclared},
				},
			},
		},
		TotalCandidates: 1,
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	return plan
}

func TestPatchCALMAddsProvenanceAndRelationships(t *testing.T) {
	t.Parallel()

	calmRaw := []byte(`{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "analytics", "node-type": "service", "name": "Analytics", "description": "Analytics"},
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"}
  ],
  "relationships": []
}`)

	plan := sampleCalibrationPlan()
	answers := []calibrate.Answer{{QuestionID: "Q-01", Choice: "B"}}
	att := &calibrate.ScenarioAttestation{ID: "ATT-2026-001", RatifiedBy: "alice@example.com"}

	patched, changes, err := calibrate.PatchCALM(calmRaw, plan, answers, att)
	if err != nil {
		t.Fatalf("PatchCALM: %v", err)
	}

	if changes != 3 {
		t.Fatalf("changes = %d, want 3 (2 nodes + 1 new rel)", changes)
	}

	outStr := string(patched)
	if !strings.Contains(outStr, intent.OriginHumanRatified) || !strings.Contains(outStr, "ATT-2026-001") {
		t.Fatalf("missing provenance in patched CALM:\n%s", outStr)
	}

	if !strings.Contains(outStr, `"cal-rel-analytics-to-billing"`) {
		t.Fatalf("missing added relationship in patched CALM:\n%s", outStr)
	}
}

func TestWriteBaselineEntriesProducesValidBaseline(t *testing.T) {
	t.Parallel()

	plan := sampleCalibrationPlan()
	answers := []calibrate.Answer{{QuestionID: "Q-01", Choice: "A", Rationale: "Legacy drift accepted"}}
	att := &calibrate.ScenarioAttestation{
		ID:         "ATT-001",
		RatifiedBy: "alice@example.com",
		PlanDigest: plan.Digest,
	}

	out, added, err := calibrate.WriteBaselineEntries(&calibrate.BaselineWriteInput{
		Plan:        plan,
		Answers:     answers,
		Attestation: att,
		Now:         "2026-12-16T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("WriteBaselineEntries: %v", err)
	}

	if added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}

	parsed, err := exceptions.ParseBaselineJSON(out, "exceptions/concordia.baseline.json")
	if err != nil {
		t.Fatalf("ParseBaselineJSON: %v", err)
	}

	if len(parsed.Findings) != 1 {
		t.Fatalf("unexpected parsed baseline entries: %+v", parsed.Findings)
	}

	if parsed.Findings[0].RuleID != "CAL-001" {
		t.Fatalf("unexpected parsed baseline entries: %+v", parsed.Findings)
	}

	if parsed.Findings[0].PartialFingerprint == "" {
		t.Fatalf("unexpected parsed baseline entries: %+v", parsed.Findings)
	}
}

func TestRunInteractivePredictThenReveal(t *testing.T) {
	t.Parallel()

	plan := sampleCalibrationPlan()

	var stdout bytes.Buffer

	answers, err := calibrate.RunInteractive(strings.NewReader("Z\nA\n"), &stdout, plan)
	if err != nil {
		t.Fatalf("RunInteractive: %v", err)
	}

	if len(answers) != 1 {
		t.Fatalf("unexpected answers: %+v", answers)
	}

	if answers[0].QuestionID != "Q-01" || answers[0].Choice != "A" {
		t.Fatalf("unexpected answers: %+v", answers)
	}

	output := stdout.String()
	choiceIdx := strings.Index(output, "Choice [A/B]:")
	revealIdx := strings.Index(output, "Observed 2 imports from analytics -> billing")

	if choiceIdx < 0 || revealIdx < 0 {
		t.Fatalf("Predict-Then-Reveal order violated: choiceIdx=%d revealIdx=%d output:\n%s", choiceIdx, revealIdx, output)
	}

	if revealIdx <= choiceIdx {
		t.Fatalf("Predict-Then-Reveal order violated: choiceIdx=%d revealIdx=%d output:\n%s", choiceIdx, revealIdx, output)
	}
}
