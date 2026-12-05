package core

import (
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

// IndexResultState is the index result of one project as the run found it.
type IndexResultState struct {
	// Record is the index result (excluded directories, files not indexed, partly parsed files).
	Record  *observation.IndexRecord `json:"record,omitempty"`
	Project string                   `json:"project"`
	// Reason says why it is not available.
	Reason string `json:"reason,omitempty"`
	// Available is false when no index result is available to the run.
	Available bool `json:"available"`
}

// RunLimits are the limits of a run and the ones that it went above.
type RunLimits struct {
	// Breaches are sorted by limit. Never nil.
	Breaches   []LimitBreach    `json:"breaches"`
	Configured workspace.Limits `json:"configured"`
}

// CrossCheckSummary says what the manifest cross-check read.
type CrossCheckSummary struct {
	// Environments are the environments whose sources were cross-checked.
	Environments []string `json:"environments"`
	// FilesSkipped are the templated files that the cross-check did not read (gap `unrendered-template`).
	FilesSkipped []string `json:"filesSkipped"`
	FilesChecked int      `json:"filesChecked"`
}

// RunCoverage is the coverage section of a run: the predicate records, the scopes that failed, the index results, the facts that no evaluation read,
// the limits, and the manifest cross-check. It shows a failure on a scope that no rule uses.
type RunCoverage struct {
	Predicates    []observation.PredicateCoverage `json:"predicates"`
	ScopeFailures []observation.ScopeFailure      `json:"scopeFailures"`
	IndexResults  []IndexResultState              `json:"indexResults"`
	SkipReasons   map[string]string               `json:"skipReasons"`
	CrossCheck    CrossCheckSummary               `json:"crossCheck"`
	Limits        RunLimits                       `json:"limits"`
	// Skipped counts, over all fact kinds, the edges that no evaluation can read. Facts are never removed.
	Skipped SkipCounts `json:"skipped"`
}
