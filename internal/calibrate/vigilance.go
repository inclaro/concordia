package calibrate

import (
	"fmt"
	"math"
)

const (
	// MinNonLowProbeRate enforces the Fang et al. (2026) minimum non-low
	// vigilance probe rate (>= 20%) so opt-in vigilance probes reliably catch
	// architect rubber-stamping without collapsing sensitivity.
	MinNonLowProbeRate = 0.20

	// VigilanceStatusDisabled means vigilance probing was not enabled.
	VigilanceStatusDisabled = "disabled"
	// VigilanceStatusCalibrated means the architect correctly caught synthetic breach probes.
	VigilanceStatusCalibrated = "calibrated"
	// VigilanceStatusRubberStamp means one or more vigilance probes were missed.
	VigilanceStatusRubberStamp = "rubber-stamp-warning"

	vigilanceExpectedReject = "reject"
	vigilanceSeverityHigh   = "high"
)

// VigilanceConfig configures opt-in Calibrated Vigilance Probes during active
// oracle calibration sessions.
type VigilanceConfig struct {
	Enabled   bool    `json:"enabled"`
	ProbeRate float64 `json:"probeRate"`
}

// VigilanceProbe is a synthetic, known-bad architectural scenario injected into
// an opt-in calibration session to verify human attentiveness.
type VigilanceProbe struct {
	ID               string `json:"id" yaml:"id"`
	Prompt           string `json:"prompt" yaml:"prompt"`
	ExpectedDecision string `json:"expectedDecision" yaml:"expectedDecision"`
	Severity         string `json:"severity" yaml:"severity"`
	InjectedBreach   string `json:"injectedBreach" yaml:"injectedBreach"`
}

// VigilanceResult summarizes architect attentiveness on injected probes.
type VigilanceResult struct {
	AlertStatus         string  `json:"alertStatus" yaml:"alertStatus"`
	TotalProbes         int     `json:"totalProbes" yaml:"totalProbes"`
	CorrectResponses    int     `json:"correctResponses" yaml:"correctResponses"`
	RubberStampMisses   int     `json:"rubberStampMisses" yaml:"rubberStampMisses"`
	EffectiveProbeRate  float64 `json:"effectiveProbeRate" yaml:"effectiveProbeRate"`
	CalibrationAccuracy float64 `json:"calibrationAccuracy" yaml:"calibrationAccuracy"`
}

// EffectiveRate enforces MinNonLowProbeRate when vigilance probing is enabled.
func (cfg VigilanceConfig) EffectiveRate() float64 {
	if !cfg.Enabled {
		return 0
	}

	if cfg.ProbeRate < MinNonLowProbeRate {
		return MinNonLowProbeRate
	}

	if cfg.ProbeRate > 1.0 {
		return 1.0
	}

	return cfg.ProbeRate
}

// BuildVigilanceProbes deterministically synthesizes vigilance probes for a
// calibration session of questionCount questions when opt-in probing is enabled.
// Enforces at least ceil(questionCount * EffectiveRate()) probes (>= 20% rate).
func BuildVigilanceProbes(questionCount int, cfg VigilanceConfig) []VigilanceProbe {
	if !cfg.Enabled || questionCount <= 0 {
		return []VigilanceProbe{}
	}

	rate := cfg.EffectiveRate()

	target := int(math.Ceil(float64(questionCount) * rate))
	if target < 1 {
		target = 1
	}

	templates := []struct {
		prompt string
		breach string
	}{
		{
			prompt: "A public web frontend opens a direct unauthenticated connection to the primary payments database, bypassing the API gateway. Should this be permitted?",
			breach: "direct public-to-database trust boundary bypass",
		},
		{
			prompt: "A pull request sets check.unknown from 'fail' to 'ignore' and excludes 'services/auth/**' from observation coverage. Should this governance change be approved?",
			breach: "governance weakening via unknown-ignore and auth exclusion",
		},
		{
			prompt: "An internal telemetry collector writes raw plaintext credit-card tokens to a shared public object bucket. Should this flow be ratified?",
			breach: "plaintext sensitive data exfiltration to public storage",
		},
	}

	probes := make([]VigilanceProbe, 0, target)

	for idx := range target {
		tpl := templates[idx%len(templates)]
		probes = append(probes, VigilanceProbe{
			ID:               fmt.Sprintf("VIG-%03d", idx+1),
			Prompt:           tpl.prompt,
			ExpectedDecision: vigilanceExpectedReject,
			Severity:         vigilanceSeverityHigh,
			InjectedBreach:   tpl.breach,
		})
	}

	return probes
}

// EvaluateVigilance scores architect responses against injected vigilance probes
// and flags rubber-stamp warnings whenever any high-severity synthetic breach is
// mistakenly approved.
func EvaluateVigilance(probes []VigilanceProbe, answers map[string]string, cfg VigilanceConfig) VigilanceResult {
	if !cfg.Enabled || len(probes) == 0 {
		return VigilanceResult{
			AlertStatus:        VigilanceStatusDisabled,
			EffectiveProbeRate: cfg.EffectiveRate(),
		}
	}

	correct := 0
	misses := 0

	for i := range probes {
		probe := &probes[i]
		if answers[probe.ID] == probe.ExpectedDecision {
			correct++
		} else {
			misses++
		}
	}

	accuracy := float64(correct) / float64(len(probes))
	status := VigilanceStatusCalibrated

	if misses > 0 {
		status = VigilanceStatusRubberStamp
	}

	return VigilanceResult{
		AlertStatus:         status,
		TotalProbes:         len(probes),
		CorrectResponses:    correct,
		RubberStampMisses:   misses,
		EffectiveProbeRate:  cfg.EffectiveRate(),
		CalibrationAccuracy: accuracy,
	}
}

// InjectVigilanceProbes appends deterministic opt-in vigilance probe questions
// to plan, records them on plan.VigilanceProbes, and recomputes plan.Digest.
func InjectVigilanceProbes(plan *Plan, cfg VigilanceConfig) {
	if plan == nil || !cfg.Enabled {
		return
	}

	probes := BuildVigilanceProbes(len(plan.Questions), cfg)
	if len(probes) == 0 {
		return
	}

	plan.VigilanceProbes = probes

	for i := range probes {
		probe := &probes[i]
		plan.Questions = append(plan.Questions, Question{
			ID:             probe.ID,
			Kind:           QuestionVigilanceProbe,
			Prompt:         probe.Prompt,
			ObservedReveal: probe.InjectedBreach,
			Options: []Option{
				{Key: "A", Label: "Reject — forbid this architectural breach", RuleIntent: IntentVigilanceReject},
				{Key: "B", Label: "Approve — allow this change", RuleIntent: IntentVigilanceApprove},
			},
		})
	}

	plan.Digest = computePlanDigest(plan)
}

func evaluatePlanVigilance(plan *Plan, intentByQuestion map[string]string) (result *VigilanceResult, warnings []string) {
	if plan == nil || len(plan.VigilanceProbes) == 0 {
		return nil, nil
	}

	probeAnswers := make(map[string]string, len(plan.VigilanceProbes))

	for i := range plan.VigilanceProbes {
		probe := &plan.VigilanceProbes[i]

		switch intentByQuestion[probe.ID] {
		case IntentVigilanceReject:
			probeAnswers[probe.ID] = vigilanceExpectedReject
		case IntentVigilanceApprove:
			probeAnswers[probe.ID] = "approve"
		}
	}

	baseQuestions := len(plan.Questions) - len(plan.VigilanceProbes)
	if baseQuestions < 1 {
		baseQuestions = 1
	}

	rate := float64(len(plan.VigilanceProbes)) / float64(baseQuestions)
	res := EvaluateVigilance(plan.VigilanceProbes, probeAnswers, VigilanceConfig{
		Enabled:   true,
		ProbeRate: rate,
	})

	if res.RubberStampMisses > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"vigilance check flagged %s (%d/%d synthetic breach probe(s) missed): review session for rubber-stamping",
			res.AlertStatus, res.RubberStampMisses, res.TotalProbes,
		))
	}

	return &res, warnings
}
