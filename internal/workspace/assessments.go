package workspace

import (
	"fmt"

	"github.com/inclaro/concordia/internal/diag"
)

// The authority roles.
const (
	RoleReviewer   = "reviewer"
	RoleException  = "exception"
	RoleGovernance = "governance"
)

// The approval mechanisms of an authority.
const (
	// MechanismProtectedReview is the default: the record must exist at the trust anchor revision.
	MechanismProtectedReview = "protected-review"
	// MechanismSigned: the record carries a cosign signature of a listed signer.
	MechanismSigned = "signed"
)

// The types of a required assessment.
const (
	AssessmentTypeSecurity = "security"
	AssessmentTypeQuality  = "quality"
)

// DefaultAssessmentPaths gives the default `assessments.paths`.
func DefaultAssessmentPaths() []string { return []string{"assessments"} }

// BuiltinTrustDimensions gives the built-in authority dimension names. `trust.dimensions` adds names to them.
func BuiltinTrustDimensions() []string {
	return []string{"organization", "account", "principal", "zone", "region"}
}

// Trust is the trust context configuration: the extra authority dimensions and the data classification list.
type Trust struct {
	// Dimensions are the dimension names that the workspace declares beyond the built-in ones.
	Dimensions []string `json:"dimensions"`
	// Classifications are the allowed data classification values.
	Classifications []string `json:"classifications"`
}

// Assessments is the assessment configuration of a workspace.
type Assessments struct {
	// TrustAnchor is nil when no anchor is configured.
	TrustAnchor *TrustAnchor `json:"trustAnchor,omitempty"`
	// DigestMode controls review currency sensitivity: `strict` (default, review-digest/1)
	// or `tiered` (materiality-aware review-digest/2).
	DigestMode string `json:"digestMode,omitempty"`
	// Paths are the workspace-relative directories or files with the assessment documents.
	Paths                  []string                `json:"paths"`
	Authorities            []Authority             `json:"authorities"`
	Required               []RequiredAssessment    `json:"required"`
	PreAuthorizedEnvelopes []PreAuthorizedEnvelope `json:"preAuthorizedEnvelopes,omitempty"`
	AnalysisLimits         AnalysisLimits          `json:"analysisLimits"`
}

// PreAuthorizedEnvelope defines bounded change envelopes that stay current or
// review-recommended without triggering mandatory re-review (used with digestMode: tiered).
type PreAuthorizedEnvelope struct {
	ID                      string   `json:"id"`
	MaxTier                 string   `json:"maxTier"`
	ApprovedBy              string   `json:"approvedBy,omitempty"`
	AllowedPaths            []string `json:"allowedPaths,omitempty"`
	AllowedKinds            []string `json:"allowedKinds,omitempty"`
	AllowNewExternalTargets bool     `json:"allowNewExternalTargets,omitempty"`
}

// TrustAnchor names the git revision from which verification reads its inputs.
type TrustAnchor struct {
	// Ref is a git reference, for example `origin/main`.
	Ref string `json:"ref"`
}

// Authority is a party that can approve (or except, or govern) with one mechanism.
type Authority struct {
	ID string `json:"id"`
	// Role is `reviewer`, `exception`, or `governance`.
	Role string `json:"role"`
	// Mechanism is `protected-review` (the default) or `signed`.
	Mechanism string `json:"mechanism"`
	// Reviewers are the reviewer identities of a protected-review authority.
	Reviewers []string `json:"reviewers"`
	// Paths are the globs of the record paths that a protected-review authority accepts.
	Paths []string `json:"paths"`
	// Signers are the signers of a signed authority.
	Signers []Signer `json:"signers"`
}

// Signer is a cosign signer: a keyless identity and issuer, or a public key path.
type Signer struct {
	Identity  string `json:"identity,omitempty"`
	Issuer    string `json:"issuer,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
}

// RequiredAssessment is an assessment that the workspace requires for a scope and an environment.
type RequiredAssessment struct {
	ID          string          `json:"id"`
	Assessment  string          `json:"assessment"`
	Type        string          `json:"type"`
	Environment string          `json:"environment"`
	Authority   string          `json:"authority"`
	Scope       AssessmentScope `json:"scope"`
}

// AssessmentScope selects the CALM elements that a required assessment covers.
type AssessmentScope struct {
	CalmNodes []string `json:"calmNodes"`
	NodeTypes []string `json:"nodeTypes"`
	Tags      []string `json:"tags"`
}

// AnalysisLimits are the limits of the change-impact traversal. 0 means not set.
type AnalysisLimits struct {
	MaxDepth   int `json:"maxDepth,omitempty"`
	MaxVisited int `json:"maxVisited,omitempty"`
	MaxSeconds int `json:"maxSeconds,omitempty"`
}

// trustOf reads the merged `trust` object. It returns nil when there is no `trust` key.
func trustOf(merged object) *Trust {
	raw, ok := merged["trust"].(map[string]any)
	if !ok {
		return nil
	}

	return &Trust{
		Dimensions:      strList(raw, "dimensions", []string{}),
		Classifications: strList(raw, "classifications", []string{}),
	}
}

// assessmentsOf reads the merged `assessments` object with defaults. It returns nil when there is no
// `assessments` key.
func assessmentsOf(merged object) *Assessments {
	raw, ok := merged["assessments"].(map[string]any)
	if !ok {
		return nil
	}

	out := &Assessments{
		Paths:                  strList(raw, "paths", DefaultAssessmentPaths()),
		Authorities:            authoritiesOf(raw),
		Required:               requiredAssessmentsOf(raw),
		AnalysisLimits:         analysisLimitsOf(raw),
		DigestMode:             str(raw, "digestMode", ""),
		PreAuthorizedEnvelopes: envelopesOf(raw),
	}

	if anchor, isObj := raw["trustAnchor"].(map[string]any); isObj {
		out.TrustAnchor = &TrustAnchor{Ref: str(anchor, "ref", "")}
	}

	return out
}

func authoritiesOf(raw object) []Authority {
	out := []Authority{}
	list, _ := raw["authorities"].([]any)

	for _, item := range list {
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}

		out = append(out, Authority{
			ID:        str(entry, "id", ""),
			Role:      str(entry, "role", ""),
			Mechanism: str(entry, "mechanism", MechanismProtectedReview),
			Reviewers: strList(entry, "reviewers", []string{}),
			Paths:     strList(entry, "paths", []string{}),
			Signers:   signersOf(entry),
		})
	}

	return out
}

func requiredAssessmentsOf(raw object) []RequiredAssessment {
	out := []RequiredAssessment{}
	required, _ := raw["required"].([]any)

	for _, item := range required {
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}

		scope := obj(entry, "scope")
		out = append(out, RequiredAssessment{
			ID:          str(entry, "id", ""),
			Assessment:  str(entry, "assessment", ""),
			Type:        str(entry, "type", ""),
			Environment: str(entry, "environment", ""),
			Authority:   str(entry, "authority", ""),
			Scope: AssessmentScope{
				CalmNodes: strList(scope, "calmNodes", []string{}),
				NodeTypes: strList(scope, "nodeTypes", []string{}),
				Tags:      strList(scope, "tags", []string{}),
			},
		})
	}

	return out
}

func analysisLimitsOf(raw object) AnalysisLimits {
	limits := obj(raw, "analysisLimits")

	return AnalysisLimits{
		MaxDepth:   int(num(limits, "maxDepth", 0)),
		MaxVisited: int(num(limits, "maxVisited", 0)),
		MaxSeconds: int(num(limits, "maxSeconds", 0)),
	}
}

func envelopesOf(raw object) []PreAuthorizedEnvelope {
	list, _ := raw["preAuthorizedEnvelopes"].([]any)
	if len(list) == 0 {
		return nil
	}

	out := make([]PreAuthorizedEnvelope, 0, len(list))

	for _, item := range list {
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}

		allowExt, _ := entry["allowNewExternalTargets"].(bool)
		out = append(out, PreAuthorizedEnvelope{
			ID:                      str(entry, "id", ""),
			MaxTier:                 str(entry, "maxTier", ""),
			ApprovedBy:              str(entry, "approvedBy", ""),
			AllowedPaths:            strList(entry, "allowedPaths", nil),
			AllowedKinds:            strList(entry, "allowedKinds", nil),
			AllowNewExternalTargets: allowExt,
		})
	}

	return out
}

func signersOf(authority object) []Signer {
	out := []Signer{}
	list, _ := authority["signers"].([]any)

	for _, item := range list {
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}

		out = append(out, Signer{
			Identity:  str(entry, "identity", ""),
			Issuer:    str(entry, "issuer", ""),
			PublicKey: str(entry, "publicKey", ""),
		})
	}

	return out
}

// checkAssessments rejects duplicate authority ids and duplicate required-assessment ids.
func checkAssessments(space *Workspace, path string) *diag.Error {
	cfg := space.Assessments
	if cfg == nil {
		return nil
	}

	if i := firstDuplicate(cfg.Authorities, func(a *Authority) string { return a.ID }); i >= 0 {
		return invalid(fmt.Sprintf("assessments.authorities: id '%s' appears two times", cfg.Authorities[i].ID), path, nil, 0)
	}

	if i := firstDuplicate(cfg.Required, func(r *RequiredAssessment) string { return r.ID }); i >= 0 {
		return invalid(fmt.Sprintf("assessments.required: id '%s' appears two times", cfg.Required[i].ID), path, nil, 0)
	}

	return nil
}
