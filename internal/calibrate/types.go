// Package calibrate implements Active Oracle Calibration (Stage 3 P3):
// generating Predict-Then-Reveal multiple-choice questions from stratified
// architectural summaries, detecting rubber-stamping via consistency pairs,
// and deterministically compiling architect answers into PolicyPack rules and
// signed ScenarioAttestation records.
package calibrate

import "github.com/inclaro/concordia/internal/summarize"

const (
	// PlanSchemaVersion is the JSON schema version of Plan.
	PlanSchemaVersion = "1.0"
	// AttestationAPIVersion is the apiVersion written to ScenarioAttestation YAML files.
	AttestationAPIVersion = "concordia.io/v1alpha1"
	// AttestationKind is the kind written to ScenarioAttestation YAML files.
	AttestationKind = "ScenarioAttestation"
)

// QuestionKind identifies the architectural pattern tested by a calibration question.
type QuestionKind string

const (
	QuestionCycle            QuestionKind = "acyclic"
	QuestionAPIBoundary      QuestionKind = "public-api-only"
	QuestionBoundaryForbid   QuestionKind = "boundary-forbid"
	QuestionConsistencyCheck QuestionKind = "consistency-check"
	QuestionVigilanceProbe   QuestionKind = "vigilance-probe"
)

// RuleIntent identifies the deterministic compilation intent of a chosen option.
const (
	IntentForbid           = "forbid"
	IntentForbidBaseline   = "forbid-and-baseline"
	IntentAcyclic          = "acyclic"
	IntentPublicAPIOnly    = "public-api-only"
	IntentAllowDeclared    = "allow-declared"
	IntentConfirmForbidden = "confirm-forbidden"
	IntentConfirmPermitted = "confirm-permitted"
	IntentVigilanceReject  = "vigilance-reject"
	IntentVigilanceApprove = "vigilance-approve"
)

// Option is one multiple-choice answer to a calibration question.
type Option struct {
	Key        string `json:"key" yaml:"key"`
	Label      string `json:"label" yaml:"label"`
	RuleIntent string `json:"ruleIntent" yaml:"ruleIntent"`
}

// Question is one Predict-Then-Reveal calibration question posed to an architect.
// Prompt asks for the architect's intended policy before ObservedReveal is shown.
type Question struct {
	ID             string                  `json:"id" yaml:"id"`
	Kind           QuestionKind            `json:"kind" yaml:"kind"`
	Prompt         string                  `json:"prompt" yaml:"prompt"`
	ObservedReveal string                  `json:"observedReveal" yaml:"observedReveal"`
	PairedWith     string                  `json:"pairedWith,omitempty" yaml:"pairedWith,omitempty"`
	Subjects       []string                `json:"subjects,omitempty" yaml:"subjects,omitempty"`
	Targets        []string                `json:"targets,omitempty" yaml:"targets,omitempty"`
	EdgeKinds      []string                `json:"edgeKinds,omitempty" yaml:"edgeKinds,omitempty"`
	Examples       []summarize.ExampleEdge `json:"examples,omitempty" yaml:"examples,omitempty"`
	Options        []Option                `json:"options" yaml:"options"`
	InfoGain       int                     `json:"infoGain" yaml:"infoGain"`
}

// Plan is a ranked set of calibration questions generated from a Summary.
type Plan struct {
	SchemaVersion   string           `json:"schemaVersion" yaml:"schemaVersion"`
	Digest          string           `json:"digest" yaml:"digest"`
	Questions       []Question       `json:"questions" yaml:"questions"`
	VigilanceProbes []VigilanceProbe `json:"vigilanceProbes,omitempty" yaml:"vigilanceProbes,omitempty"`
	TotalCandidates int              `json:"totalCandidates" yaml:"totalCandidates"`
}

// Answer records one architect choice for a Question.
type Answer struct {
	QuestionID string `json:"questionId" yaml:"questionId"`
	Choice     string `json:"choice" yaml:"choice"`
	Rationale  string `json:"rationale,omitempty" yaml:"rationale,omitempty"`
}

// AttestedAnswer records a resolved Q&A pair inside a ScenarioAttestation.
type AttestedAnswer struct {
	QuestionID     string       `json:"questionId" yaml:"questionId"`
	Kind           QuestionKind `json:"kind" yaml:"kind"`
	Prompt         string       `json:"prompt" yaml:"prompt"`
	Choice         string       `json:"choice" yaml:"choice"`
	RuleIntent     string       `json:"ruleIntent" yaml:"ruleIntent"`
	ObservedReveal string       `json:"observedReveal" yaml:"observedReveal"`
	Rationale      string       `json:"rationale,omitempty" yaml:"rationale,omitempty"`
}

// ScenarioAttestation is the auditable, canonical record of an architect calibration session.
type ScenarioAttestation struct {
	APIVersion           string           `json:"apiVersion" yaml:"apiVersion"`
	Kind                 string           `json:"kind" yaml:"kind"`
	ID                   string           `json:"id" yaml:"id"`
	RatifiedBy           string           `json:"ratifiedBy" yaml:"ratifiedBy"`
	CreatedAt            string           `json:"createdAt" yaml:"createdAt"`
	PlanDigest           string           `json:"planDigest" yaml:"planDigest"`
	ProofDigest          string           `json:"proofDigest,omitempty" yaml:"proofDigest,omitempty"`
	Vigilance            *VigilanceResult `json:"vigilance,omitempty" yaml:"vigilance,omitempty"`
	Answers              []AttestedAnswer `json:"answers" yaml:"answers"`
	ConsistencyWarnings  []string         `json:"consistencyWarnings,omitempty" yaml:"consistencyWarnings,omitempty"`
	GeneratedRules       []string         `json:"generatedRules" yaml:"generatedRules"`
	BaselinePendingRules []string         `json:"baselinePendingRules,omitempty" yaml:"baselinePendingRules,omitempty"`
}

// CompileOptions configures deterministic compilation of calibration answers.
type CompileOptions struct {
	KnownCALMNodes  map[string]struct{}
	NodeSourceRoots map[string][]string
	AttestationID   string
	RatifiedBy      string
	CreatedAt       string
	PackID          string
	ProofDigest     string
}

// CompiledOutput holds the deterministically compiled attestation and PolicyPack YAML.
type CompiledOutput struct {
	PolicyYAML      string              `json:"policyYaml"`
	AttestationYAML string              `json:"attestationYaml"`
	Attestation     ScenarioAttestation `json:"attestation"`
}
