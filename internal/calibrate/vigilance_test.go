package calibrate_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/summarize"
)

func TestVigilanceProbesEnforceMinimumRateAndDetectRubberStamping(t *testing.T) {
	t.Parallel()

	// Disabled by default -> 0 probes.
	if disabled := calibrate.BuildVigilanceProbes(10, calibrate.VigilanceConfig{Enabled: false}); len(disabled) != 0 {
		t.Fatalf("disabled probes = %d, want 0", len(disabled))
	}

	// Enabled with too-low rate (0.05) -> clamped up to MinNonLowProbeRate (0.20) -> 2 probes for 10 questions.
	cfg := calibrate.VigilanceConfig{Enabled: true, ProbeRate: 0.05}
	probes := calibrate.BuildVigilanceProbes(10, cfg)

	if len(probes) != 2 {
		t.Fatalf("len(probes) = %d, want 2 (enforcing >= 20%% rate)", len(probes))
	}

	// Architect catches all synthetic breaches -> calibrated.
	goodAnswers := map[string]string{
		probes[0].ID: "reject",
		probes[1].ID: "reject",
	}

	good := calibrate.EvaluateVigilance(probes, goodAnswers, cfg)
	if good.AlertStatus != calibrate.VigilanceStatusCalibrated || good.CalibrationAccuracy != 1.0 {
		t.Fatalf("good evaluation = %+v, want calibrated 1.0", good)
	}

	// Architect rubber-stamps one breach -> rubber-stamp-warning.
	rubberStamp := calibrate.EvaluateVigilance(probes, map[string]string{
		probes[0].ID: "reject",
		probes[1].ID: "approve",
	}, cfg)

	if rubberStamp.AlertStatus != calibrate.VigilanceStatusRubberStamp || rubberStamp.RubberStampMisses != 1 {
		t.Fatalf("rubber-stamp evaluation = %+v, want warning with 1 miss", rubberStamp)
	}
}

func TestInjectVigilanceProbesAndCompileScoring(t *testing.T) {
	t.Parallel()

	plan, probe := buildVigilanceTestPlan(t)

	assertCalibratedCompile(t, plan, probe.ID)
	assertRubberStampCompile(t, plan, probe.ID)
}

func buildVigilanceTestPlan(t *testing.T) (*calibrate.Plan, calibrate.VigilanceProbe) {
	t.Helper()

	plan := calibrate.BuildPlan(&summarize.Summary{
		Strata: []summarize.Stratum{{
			ID: "edge:api->db", Kind: summarize.StratumGitOutlier,
			From: "api", To: "db", EdgeCount: 2, RiskScore: 80,
		}},
	}, 5)
	beforeDigest := plan.Digest
	beforeLen := len(plan.Questions)

	calibrate.InjectVigilanceProbes(plan, calibrate.VigilanceConfig{Enabled: true, ProbeRate: 0.25})

	if len(plan.VigilanceProbes) == 0 || len(plan.Questions) != beforeLen+len(plan.VigilanceProbes) {
		t.Fatalf("expected injected probes, got probes=%d questions=%d (was %d)", len(plan.VigilanceProbes), len(plan.Questions), beforeLen)
	}

	if plan.Digest == beforeDigest {
		t.Fatalf("expected plan.Digest to update after InjectVigilanceProbes")
	}

	return plan, plan.VigilanceProbes[0]
}

func assertCalibratedCompile(t *testing.T, plan *calibrate.Plan, probeID string) {
	t.Helper()

	// Rejecting the synthetic breach yields calibrated status with no warning.
	goodOut, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: probeID, Choice: "A"},
	}, &calibrate.CompileOptions{RatifiedBy: "alice", CreatedAt: "2026-12-09T12:00:00Z"})
	if err != nil {
		t.Fatalf("Compile good: %v", err)
	}

	if goodOut.Attestation.Vigilance == nil || goodOut.Attestation.Vigilance.AlertStatus != calibrate.VigilanceStatusCalibrated {
		t.Fatalf("expected calibrated attestation, got %+v", goodOut.Attestation.Vigilance)
	}

	if len(goodOut.Attestation.ConsistencyWarnings) != 0 {
		t.Fatalf("expected no warnings on calibrated session, got %v", goodOut.Attestation.ConsistencyWarnings)
	}
}

func assertRubberStampCompile(t *testing.T, plan *calibrate.Plan, probeID string) {
	t.Helper()

	// Approving the synthetic breach triggers rubber-stamp-warning + ConsistencyWarnings and emits no extra rule.
	badOut, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: probeID, Choice: "B"},
	}, &calibrate.CompileOptions{RatifiedBy: "alice", CreatedAt: "2026-12-09T12:00:00Z"})
	if err != nil {
		t.Fatalf("Compile rubber stamp: %v", err)
	}

	vigilance := badOut.Attestation.Vigilance
	if vigilance == nil {
		t.Fatalf("expected rubber-stamp-warning with 1 miss, got nil")
	}

	if vigilance.AlertStatus != calibrate.VigilanceStatusRubberStamp || vigilance.RubberStampMisses != 1 {
		t.Fatalf("expected rubber-stamp-warning with 1 miss, got %+v", vigilance)
	}

	if !strings.Contains(strings.Join(badOut.Attestation.ConsistencyWarnings, "\n"), calibrate.VigilanceStatusRubberStamp) {
		t.Fatalf("expected rubber-stamp warning in ConsistencyWarnings, got %v", badOut.Attestation.ConsistencyWarnings)
	}

	if len(badOut.Attestation.GeneratedRules) != 1 {
		t.Fatalf("vigilance probe must not emit PolicyPack rules, got %v", badOut.Attestation.GeneratedRules)
	}
}
