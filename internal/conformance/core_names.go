package conformance

import (
	"time"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// Public result contracts retain their existing import path while engines use core.
type (
	ScopeContext             = core.ScopeContext
	Snapshot                 = core.Snapshot
	EvaluateInput            = core.EvaluateInput
	EvaluateOutput           = core.EvaluateOutput
	ExternalOutcome          = core.ExternalOutcome
	ExternalRuleFunc         = core.ExternalRuleFunc
	ExternalCheck            = core.ExternalCheck
	ExternalEvaluation       = core.ExternalEvaluation
	TypedContext             = core.TypedContext
	EnforcementConfig        = core.EnforcementConfig
	EnforcementGuarantees    = core.EnforcementGuarantees
	ModeSource               = core.ModeSource
	ResolvedMode             = core.ResolvedMode
	AnalysisReport           = core.AnalysisReport
	AppliedWaiver            = core.AppliedWaiver
	Area                     = core.Area
	AreaResult               = core.AreaResult
	AreaVerdict              = core.AreaVerdict
	Areas                    = core.Areas
	AssessmentCurrencyReport = core.AssessmentCurrencyReport
	AssessmentEntry          = core.AssessmentEntry
	AssuranceEvidence        = core.AssuranceEvidence
	AssuranceReport          = core.AssuranceReport
	AssuranceToolchain       = core.AssuranceToolchain
	BindingRef               = core.BindingRef
	BoundEdge                = core.BoundEdge
	CandidateSuccessor       = core.CandidateSuccessor
	CbmProfile               = core.CbmProfile
	CbmToolchain             = core.CbmToolchain
	CheckResultEntry         = core.CheckResultEntry
	Classification           = core.Classification
	ControlResult            = core.ControlResult
	Coverage                 = core.Coverage
	CoverageInputs           = core.CoverageInputs
	CrossCheckSummary        = core.CrossCheckSummary
	CurrencyAnalysis         = core.CurrencyAnalysis
	CurrencyApproval         = core.CurrencyApproval
	CurrencyCause            = core.CurrencyCause
	CurrencyNotApplied       = core.CurrencyNotApplied
	DecisionApplicability    = core.DecisionApplicability
	DecisionCandidate        = core.DecisionCandidate
	DecisionEnforcement      = core.DecisionEnforcement
	DecisionEntry            = core.DecisionEntry
	DecisionHistory          = core.DecisionHistory
	DecisionState            = core.DecisionState
	DecisionSummary          = core.DecisionSummary
	DispositionEntry         = core.DispositionEntry
	EdgeCoverage             = core.EdgeCoverage
	EdgeRef                  = core.EdgeRef
	Endpoint                 = core.Endpoint
	EvaluationEntry          = core.EvaluationEntry
	EvaluatorIdentity        = core.EvaluatorIdentity
	EvidenceSet              = core.EvidenceSet
	EvidenceStep             = core.EvidenceStep
	FamilyLimit              = core.FamilyLimit
	Finding                  = core.Finding
	FindingDecision          = core.FindingDecision
	FindingDelta             = core.FindingDelta
	FindingKind              = core.FindingKind
	GovernanceChange         = core.GovernanceChange
	GovernanceReport         = core.GovernanceReport
	HistoryLink              = core.HistoryLink
	IndexResultState         = core.IndexResultState
	InputRef                 = core.InputRef
	LimitBreach              = core.LimitBreach
	LineageDeployment        = core.LineageDeployment
	LineageEntry             = core.LineageEntry
	Location                 = core.Location
	Obligation               = core.Obligation
	ObligationResult         = core.ObligationResult
	Observability            = core.Observability
	ObservedRef              = core.ObservedRef
	OccurrenceClass          = core.OccurrenceClass
	OccurrenceResult         = core.OccurrenceResult
	Parts                    = core.Parts
	Placement                = core.Placement
	PlanEntry                = core.PlanEntry
	ProviderLimits           = core.ProviderLimits
	QualityAreaEntry         = core.QualityAreaEntry
	QualityAreaScenario      = core.QualityAreaScenario
	QualityEntry             = core.QualityEntry
	QualityEvidence          = core.QualityEvidence
	QualityFinding           = core.QualityFinding
	QualityLink              = core.QualityLink
	Reason                   = core.Reason
	ReconcileInput           = core.ReconcileInput
	ReconciliationEntry      = core.ReconciliationEntry
	RelatedRef               = core.RelatedRef
	RenderedEntry            = core.RenderedEntry
	RequiredEntry            = core.RequiredEntry
	ReviewEvidence           = core.ReviewEvidence
	RuleCounts               = core.RuleCounts
	RuleJustification        = core.RuleJustification
	RuleResult               = core.RuleResult
	RuleVerdict              = core.RuleVerdict
	Run                      = core.Run
	RunChanged               = core.RunChanged
	RunCoverage              = core.RunCoverage
	RunEnvironments          = core.RunEnvironments
	RunExceptions            = core.RunExceptions
	RunHost                  = core.RunHost
	RunInfo                  = core.RunInfo
	RunInputs                = core.RunInputs
	RunLimits                = core.RunLimits
	RunProject               = core.RunProject
	RunRollback              = core.RunRollback
	RunSummary               = core.RunSummary
	RunToolchain             = core.RunToolchain
	ScopedWaiver             = core.ScopedWaiver
	SkipCounts               = core.SkipCounts
	StepEdge                 = core.StepEdge
	TestCandidate            = core.TestCandidate
	TriggerResult            = core.TriggerResult
	TrustResult              = core.TrustResult
	TypedParts               = core.TypedParts
	UnknownReason            = core.UnknownReason
	UnresolvedEvidence       = core.UnresolvedEvidence
	ViewArtifact             = core.ViewArtifact
	ViewAssessment           = core.ViewAssessment
	ViewAssessmentCurrency   = core.ViewAssessmentCurrency
	ViewCorrespondence       = core.ViewCorrespondence
	ViewDepicts              = core.ViewDepicts
	ViewDifference           = core.ViewDifference
	ViewFreshness            = core.ViewFreshness
	ViewGeneratedFrom        = core.ViewGeneratedFrom
	ViewInput                = core.ViewInput
	ViewLocation             = core.ViewLocation
	ViewLostCoverage         = core.ViewLostCoverage
	ViewPresence             = core.ViewPresence
	ViewPresenceFile         = core.ViewPresenceFile
	ViewResult               = core.ViewResult
	ViewUnknownReason        = core.ViewUnknownReason
)

const (
	AnalysisFull                   = core.AnalysisFull
	AnalysisIncremental            = core.AnalysisIncremental
	AreaADRGovernance              = core.AreaADRGovernance
	AreaAssessmentCurrency         = core.AreaAssessmentCurrency
	AreaConformance                = core.AreaConformance
	AreaDeploymentTrace            = core.AreaDeploymentTrace
	AreaDiagramCurrency            = core.AreaDiagramCurrency
	AreaNotConfigured              = core.AreaNotConfigured
	AreaQualityEvaluation          = core.AreaQualityEvaluation
	AssessmentCurrencyNotEvaluated = core.AssessmentCurrencyNotEvaluated
	ClassConforming                = core.ClassConforming
	ClassContradiction             = core.ClassContradiction
	ClassUndeclared                = core.ClassUndeclared
	ClassUnknown                   = core.ClassUnknown
	ClassUnobserved                = core.ClassUnobserved
	KindBindingGap                 = core.KindBindingGap
	KindBudgetExceeded             = core.KindBudgetExceeded
	KindContradiction              = core.KindContradiction
	KindCycle                      = core.KindCycle
	KindDisallowedDep              = core.KindDisallowedDep
	KindForbiddenDependency        = core.KindForbiddenDependency
	KindForbiddenPath              = core.KindForbiddenPath
	KindLayerViolation             = core.KindLayerViolation
	KindMissingEdge                = core.KindMissingEdge
	KindMissingEntity              = core.KindMissingEntity
	KindNonPublicAPI               = core.KindNonPublicAPI
	KindObligationAbsent           = core.KindObligationAbsent
	KindObligationUnknown          = core.KindObligationUnknown
	KindObligationViolation        = core.KindObligationViolation
	KindOwnershipViolation         = core.KindOwnershipViolation
	KindPeerDependency             = core.KindPeerDependency
	KindUndeclared                 = core.KindUndeclared
	KindUnobserved                 = core.KindUnobserved
	LimitEvidenceMaxFacts          = core.LimitEvidenceMaxFacts
	LimitGraphMaxEdges             = core.LimitGraphMaxEdges
	LimitGraphMaxNodes             = core.LimitGraphMaxNodes
	LimitTraversalMaxVisit         = core.LimitTraversalMaxVisit
	OccurrenceAbsent               = core.OccurrenceAbsent
	OccurrenceBindingGap           = core.OccurrenceBindingGap
	OccurrenceConflict             = core.OccurrenceConflict
	OccurrenceMatching             = core.OccurrenceMatching
	OccurrenceNotPermitted         = core.OccurrenceNotPermitted
	OccurrenceRoleMismatch         = core.OccurrenceRoleMismatch
	OccurrenceWrongDirection       = core.OccurrenceWrongDirection
	OccurrenceWrongEnvironment     = core.OccurrenceWrongEnvironment
	ReasonAmbiguousBinding         = core.ReasonAmbiguousBinding
	ReasonBindingGap               = core.ReasonBindingGap
	ReasonCapabilityRegression     = core.ReasonCapabilityRegression
	ReasonClaimNotEnabled          = core.ReasonClaimNotEnabled
	ReasonCoverageIncomplete       = core.ReasonCoverageIncomplete
	ReasonEnforcementNotDeclared   = core.ReasonEnforcementNotDeclared
	ReasonEnvironmentUnresolved    = core.ReasonEnvironmentUnresolved
	ReasonEvidenceConflict         = core.ReasonEvidenceConflict
	ReasonLimitExceeded            = core.ReasonLimitExceeded
	ReasonNoEvaluatorAvailable     = core.ReasonNoEvaluatorAvailable
	ReasonNoEvidenceSupplied       = core.ReasonNoEvidenceSupplied
	ReasonReferenceUnresolved      = core.ReasonReferenceUnresolved
	ReasonRenderedEvidenceMissing  = core.ReasonRenderedEvidenceMissing
	ReasonReviewedModeNotAvailable = core.ReasonReviewedModeNotAvailable
	ReasonSelectorPropertyUnknown  = core.ReasonSelectorPropertyUnknown
	ReasonTargetNotDeclared        = core.ReasonTargetNotDeclared
	ReasonTrustAnchorUnreadable    = core.ReasonTrustAnchorUnreadable
	ReasonUnsupportedFamily        = core.ReasonUnsupportedFamily
	ReasonVerificationUnavailable  = core.ReasonVerificationUnavailable
	ResultSchemaVersion            = core.ResultSchemaVersion
	SkipEndpointMissing            = core.SkipEndpointMissing
	SkipOutOfScope                 = core.SkipOutOfScope
	SkipUnbound                    = core.SkipUnbound
	SkipUnsupported                = core.SkipUnsupported
	VerdictError                   = core.VerdictError
	VerdictNotApplicable           = core.VerdictNotApplicable
	VerdictPass                    = core.VerdictPass
	VerdictUnknown                 = core.VerdictUnknown
	VerdictViolation               = core.VerdictViolation
	qualityRulePrefix              = core.QualityRulePrefix
)

func AreaOrder() []Area                                    { return core.AreaOrder() }
func AreaOfFamily(family policy.PredicateFamily) Area      { return core.AreaOfFamily(family) }
func AreaOfRule(rule *RuleResult) Area                     { return core.AreaOfRule(rule) }
func NewCbmProfile(ref *observation.ProfileRef) CbmProfile { return core.NewCbmProfile(ref) }
func UnknownReasons() []UnknownReason                      { return core.UnknownReasons() }
func unknownReasonOrder(reason UnknownReason) int          { return core.UnknownReasonOrder(reason) }
func Fingerprint(parts Parts) string                       { return core.Fingerprint(parts) } //nolint:gocritic // the stored contract accepts parts by value.
func TypedFingerprint(parts *TypedParts) string            { return core.TypedFingerprint(parts) }
func CycleFingerprint(ruleID string, cycleIDs []string) string {
	return core.CycleFingerprint(ruleID, cycleIDs)
}
func UnobservedFingerprint(ruleID, sourceID string, targetIDs []string, relationshipID string) string {
	return core.UnobservedFingerprint(ruleID, sourceID, targetIDs, relationshipID)
}
func ViewAssessmentCurrencyOf(ev *assessment.Evaluation, subjects []string) ViewAssessmentCurrency {
	return core.ViewAssessmentCurrencyOf(ev, subjects)
}
func SortViews(views []ViewResult) { core.SortViews(views) }
func AreaOfViews(views []ViewResult, findings []Finding) AreaResult {
	return core.AreaOfViews(views, findings)
}
func WorstVerdict(verdicts []RuleVerdict) RuleVerdict { return core.WorstVerdict(verdicts) }
func nonNilStrings(values []string) []string          { return core.NonNilStrings(values) }
func isQualityRule(ruleID string) bool                { return core.IsQualityRule(ruleID) }

const (
	SourceRollback  = core.SourceRollback
	SourceWorkspace = core.SourceWorkspace
	SourceRule      = core.SourceRule
	SourceDefault   = core.SourceDefault
)

func NewEnforcementConfig(ws *workspace.Workspace, at time.Time) (EnforcementConfig, error) {
	return core.NewEnforcementConfig(ws, at)
}
func Stronger(a, b policy.Enforcement) policy.Enforcement { return core.Stronger(a, b) }
func RuleFamilies(plan *policy.RulePlan) []string         { return core.RuleFamilies(plan) }
func FamilyMaturity(families map[string]observation.FamilyState, kind observation.CanonicalEdgeKind) (string, observation.FamilyMaturity, bool) {
	return core.FamilyMaturity(families, kind)
}
func Visible(f *Finding) bool                               { return core.Visible(f) }
func RuleVisible(r *RuleResult) bool                        { return core.RuleVisible(r) }
func isReview(plan *policy.RulePlan) bool                   { return core.IsReview(plan) }
func isExternal(plan *policy.RulePlan) bool                 { return core.IsExternal(plan) }
func declaredEnvironments(ws *workspace.Workspace) []string { return core.DeclaredEnvironments(ws) }
func authorityCount(ws *workspace.Workspace) int            { return core.AuthorityCount(ws) }
