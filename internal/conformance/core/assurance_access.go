package core

import (
	"github.com/inclaro/concordia/internal/assurance"
)

// EvaluatorIdentity is the identity of a built-in evaluator that the run used: the manifest toolchain and the bundle
// record it, so that an evaluator upgrade that changes results is visible.
type EvaluatorIdentity struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	// ContractDigest is the digest of the evaluator contract (`sha256:<hex>`).
	ContractDigest string `json:"contractDigest"`
}

// EvaluationEntry is one effective-policy evaluation of `assurance.evaluations`: one query that a rule used, with the
// evaluator that answered it and what the answer rests on.
type EvaluationEntry struct {
	Environment string `json:"environment"`
	// Kind is the evaluator kind: `network-policy`, `rbac`, or `cloud-firewall`.
	Kind string `json:"kind"`
	// Query says what was asked, for example `tcp/8080 from shop/web to shop/db` or
	// `get secrets/db in shop for ServiceAccount shop/api`.
	Query string `json:"query"`
	// Verdict is the answer of the evaluator: `allowed`, `denied`, `granted`, `not-granted`, or `unknown`.
	Verdict string `json:"verdict"`
	// Reason is the reason of the evaluator for an `unknown` answer.
	Reason string `json:"reason,omitempty"`
	// Evaluator, EvaluatorVersion, and InputDigest identify the evaluator and the rendered input that it read.
	Evaluator        string `json:"evaluator"`
	EvaluatorVersion string `json:"evaluatorVersion"`
	InputDigest      string `json:"inputDigest"`
	// Integrity is the integrity of the input binding (`cloud-firewall` only): `content not verified`, or `producer
	// authenticated` when a verified statement binds the plan.
	Integrity string `json:"integrity,omitempty"`
	// Policies are the policies, bindings, and roles that decided the answer, sorted.
	Policies []string `json:"policies"`
	// Assumptions are the enforcement assumptions that the answer rests on, and DeclaredAssumptions the ones of them that
	// the workspace declares for the environment.
	Assumptions         []string `json:"assumptions"`
	DeclaredAssumptions []string `json:"declaredAssumptions"`
	// Limits are what the evaluator does not evaluate.
	Limits []string        `json:"limits"`
	Gaps   []assurance.Gap `json:"gaps"`
}
