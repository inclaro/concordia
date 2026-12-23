package diffs_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestWitnessesCanonicalConfidenceRemovedMandatoryAndInheritedDefaults(t *testing.T) {
	t.Parallel()

	witnesses := diffs.Witnesses(canonicalReviewWeakeningInput())
	assertReviewWitnessSnippets(t, witnesses, []string{
		"observation.executable",
		"Mandatory enforcement entry removed",
		"severity lowered",
		"minimumConfidence lowered",
	})

	// Setting an explicit warning override on CORE-OBS-001 when it had NO prior override
	// must NOT emit a false weakening witness because builtin:core already defaults CORE-OBS-001 to warning.
	if falseWits := diffs.Witnesses(inheritedBuiltinDefaultInput()); len(falseWits) != 0 {
		t.Fatalf("expected 0 witnesses when override matches inherited builtin default, got %+v", falseWits)
	}
}

func assertReviewWitnessSnippets(
	t *testing.T,
	witnesses []diffs.BehavioralWitness,
	expected []string,
) {
	t.Helper()

	for _, needle := range expected {
		if !witnessListContains(witnesses, needle) {
			t.Fatalf("missing expected witness containing %q\nall=%+v", needle, witnesses)
		}
	}
}

func witnessListContains(witnesses []diffs.BehavioralWitness, needle string) bool {
	for i := range witnesses {
		text := witnesses[i].Summary + " " + strings.Join(witnesses[i].Evidence, " ")
		if strings.Contains(text, needle) {
			return true
		}
	}

	return false
}

func canonicalReviewWeakeningInput() diffs.WitnessInput {
	return diffs.WitnessInput{
		FromWorkspace: &workspace.Workspace{
			Check: workspace.Check{
				Unknown:         workspace.UnknownFail,
				MinimumCoverage: 0.95,
				Enforcement:     []workspace.EnforcementEntry{{Pack: "infrastructure", Mode: "mandatory"}},
			},
			Policies: workspace.Policies{
				Packs: []workspace.PolicyPackUse{
					{
						Use: "builtin:core",
						Rules: map[string]workspace.RuleOverride{
							// CORE-OBS-001 defaults to warning in builtin:core;
							// previously strengthened to error, then override removed in head!
							"CORE-OBS-001": {
								Severity: "error",
								Evidence: &workspace.RuleEvidenceOverride{MinimumConfidence: "syntactic"},
							},
						},
					},
				},
			},
		},
		ToWorkspace: &workspace.Workspace{
			Observation: workspace.Observation{
				Executable: "./evil-cbm",
			},
			Check: workspace.Check{
				Unknown:         workspace.UnknownFail,
				MinimumCoverage: 0.95,
				Enforcement:     []workspace.EnforcementEntry{}, // removed mandatory!
			},
			Policies: workspace.Policies{
				Packs: []workspace.PolicyPackUse{
					{
						Use: "builtin:core",
						Rules: map[string]workspace.RuleOverride{
							// Explicitly setting warning on CORE-OBS-001 (after removing error)
							// lowers error -> warning, and syntactic -> heuristic lowers confidence.
							"CORE-OBS-001": {
								Evidence: &workspace.RuleEvidenceOverride{MinimumConfidence: "heuristic"},
							},
						},
					},
				},
			},
		},
	}
}

func inheritedBuiltinDefaultInput() diffs.WitnessInput {
	return diffs.WitnessInput{
		FromWorkspace: &workspace.Workspace{
			Policies: workspace.Policies{Packs: []workspace.PolicyPackUse{{Use: "builtin:core"}}},
		},
		ToWorkspace: &workspace.Workspace{
			Policies: workspace.Policies{Packs: []workspace.PolicyPackUse{{
				Use:   "builtin:core",
				Rules: map[string]workspace.RuleOverride{"CORE-OBS-001": {Severity: "warning"}},
			}}},
		},
	}
}
