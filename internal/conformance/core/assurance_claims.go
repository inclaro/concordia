package core

import (
	"github.com/inclaro/concordia/internal/assurance/provenance"
)

// LineageEntry is one container occurrence of `assurance.lineage` (spec artifact-provenance, "Provenance results are
// reported and bundled"). It is the result of the exact lineage claim for the occurrence, with the deployment evidence
// next to it, kept as separate facts: the rendered digest, the deployment record, and the workload observation.
type LineageEntry struct {
	// Environment is the declared environment of the rendered occurrence.
	Environment string `json:"environment"`
	// Occurrence names the workload, the container, and the image parts. A tag is shown as written and is never a
	// version.
	Occurrence provenance.OccurrenceRef `json:"occurrence"`
	// Verdict is the result of the exact lineage claim: pass, violation, or unknown.
	Verdict RuleVerdict `json:"verdict"`
	// Reason is the closed reason of an unknown result.
	Reason UnknownReason `json:"reason,omitempty"`
	// Missing lists what an unknown result lacks (`digest`, `provenance`, `source-repository`).
	Missing []string `json:"missing"`
	Detail  string   `json:"detail"`
	// Builder and Source are the builder and the declared source repository of the statement that decided the result.
	// For a violation the builder is the observed evidence.
	Builder string                `json:"builder,omitempty"`
	Source  *provenance.SourceRef `json:"source,omitempty"`
	// Statement is the provenance statement that decided the result.
	Statement *provenance.Ref `json:"statement,omitempty"`
	// TrustContract names the trust contract that the result was reached under, for every verdict.
	TrustContract provenance.ContractRef `json:"trustContract"`
	// Rejected are the statements that name the digest and cannot support the claim, with their reasons.
	Rejected []provenance.Rejected `json:"rejected"`
	// Deployment is what the admissible deployment records and workload observations say about the container.
	Deployment LineageDeployment `json:"deployment"`
}

// LineageDeployment is the deployment evidence of one occurrence.
type LineageDeployment struct {
	DeployedDigest      provenance.DeployedDigest      `json:"deployedDigest"`
	DeploymentSucceeded provenance.DeploymentSucceeded `json:"deploymentSucceeded"`
	RuntimeDrift        provenance.RuntimeDrift        `json:"runtimeDrift"`
	// Rejected are the records and observations of this container that cannot support a claim, with their reasons.
	Rejected []provenance.Rejected `json:"rejected"`
}
