package core

import (
	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/claims"
	"github.com/inclaro/concordia/internal/assurance/evidence"
)

// AssuranceReport is the `assurance` object of results.json (design D16). Every list is sorted.
type AssuranceReport struct {
	Rendered     []RenderedEntry             `json:"rendered"`
	Plans        []PlanEntry                 `json:"plans"`
	Statements   []evidence.StatementSummary `json:"statements"`
	Lineage      []LineageEntry              `json:"lineage"`
	Evaluations  []EvaluationEntry           `json:"evaluations"`
	CheckResults []CheckResultEntry          `json:"checkResults"`
	Quality      []QualityEntry              `json:"quality"`
	// QualityAreas is the coverage of each of the six quality areas with its scenarios and its findings.
	QualityAreas []QualityAreaEntry `json:"qualityAreas"`
	// Candidates are the TESTS and TESTS_FILE edges that name a CALM element. They are candidates for a check and are
	// never evidence that a check ran.
	Candidates []TestCandidate `json:"candidates"`
}

// RenderedEntry is one rendered source of `assurance.rendered`: what rendered it, what it read and gave, and how
// complete the result is. It holds digests and counts, never a rendered value.
type RenderedEntry struct {
	Environment string `json:"environment"`
	// Source is the declared source path (the chart directory, the overlay directory, or the plain manifests).
	Source string `json:"source"`
	// Tool is `helm`, `kustomize`, or `plain`.
	Tool string `json:"tool"`
	// ToolVersion and RendererDigest identify the renderer executable that ran; both are empty for `plain`, which
	// starts no program.
	ToolVersion    string `json:"toolVersion,omitempty"`
	RendererDigest string `json:"rendererDigest,omitempty"`
	// Confinement is `none`, `process`, or `process+os`.
	Confinement string `json:"confinement"`
	// InputDigest and OutputDigest are `sha256:<hex>` values. The output digest is empty when the render failed.
	InputDigest  string `json:"inputDigest,omitempty"`
	OutputDigest string `json:"outputDigest,omitempty"`
	// Coverage is `complete`, `partial`, or `failed`.
	Coverage assurance.Coverage `json:"coverage"`
	// Level is always `rendered-or-evaluated`.
	Level         string          `json:"level"`
	Gaps          []assurance.Gap `json:"gaps"`
	ResourceCount int             `json:"resourceCount"`
}

// PlanEntry is one plan of `assurance.plans`. A plan stays visible whatever its binding says; Admissible and Details
// say whether a mandatory claim may rest on it.
type PlanEntry struct {
	Environment string `json:"environment"`
	// Tool is `terraform` or `opentofu`.
	Tool string `json:"tool"`
	// File is the declared plan file.
	File string `json:"file"`
	// Digest is the digest of the plan file; empty when the file could not be read.
	Digest string `json:"digest,omitempty"`
	// FormatVersion is the `format_version` of the plan; empty when the plan was not read.
	FormatVersion string              `json:"formatVersion,omitempty"`
	Integrity     assurance.Integrity `json:"integrity"`
	Coverage      assurance.Coverage  `json:"coverage"`
	// Level is always `rendered-or-evaluated`.
	Level   string             `json:"level"`
	Details []assurance.Detail `json:"details"`
	Gaps    []assurance.Gap    `json:"gaps"`
	// ResourceCount is the number of resources of the plan.
	ResourceCount int  `json:"resourceCount"`
	Admissible    bool `json:"admissible"`
}

// AssuranceEvidence is the evidence that the assurance report of a run was made from: what the evaluation bundle
// writes (see AssuranceBundleFiles).
type AssuranceEvidence struct {
	Evidence *evidence.Evidence
	// Contracts are the claim contracts that the run loaded.
	Contracts []claims.Contract
}
