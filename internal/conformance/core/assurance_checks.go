package core

import (
	"github.com/inclaro/concordia/internal/assurance"
)

// CheckResultEntry is one check result of `assurance.checkResults`: what the result says and why it is, or is not,
// admissible. An inadmissible result stays in the list with every reason, and never gives a verdict.
type CheckResultEntry struct {
	Check string `json:"check"`
	// Outcome is `passed`, `failed`, `errored`, or `skipped` as the producer wrote it. An invalid or missing value is
	// kept as written (empty when missing); the reasons say so.
	Outcome     string `json:"outcome"`
	Revision    string `json:"revision"`
	Environment string `json:"environment"`
	// Evaluator and EvaluatorVersion name the program that ran the check.
	Evaluator        string `json:"evaluator"`
	EvaluatorVersion string `json:"evaluatorVersion"`
	// Time is when the check ran (RFC 3339 UTC; the end of the window when the result gives a window).
	Time string `json:"time,omitempty"`
	// Producer is the id of the declared producer whose signature verified; empty when none did.
	Producer  string              `json:"producer,omitempty"`
	Integrity assurance.Integrity `json:"integrity"`
	// Path is the workspace-relative statement file and Digest its `sha256:<hex>` digest.
	Path   string `json:"path"`
	Digest string `json:"statementDigest"`
	// Reasons are every condition that makes the result inadmissible, sorted.
	Reasons []assurance.Detail `json:"reasons"`
	// Covers lists the control, node, and scenario ids that the result covers. CoversNothing is true when the producer
	// stated an empty list, which is different from a missing field.
	Covers []string `json:"covers,omitempty"`
	// Admissible is true when the result may support a verdict. Reasons then is empty.
	Admissible    bool `json:"admissible"`
	CoversNothing bool `json:"coversNothing,omitempty"`
}
