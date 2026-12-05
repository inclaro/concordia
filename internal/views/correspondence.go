package views

import (
	"cmp"
	"slices"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

// Methods of a correspondence result (spec view-currency, "Correspondence reports its method").
const (
	// MethodGeneratedSource compares the diagram that Concordia generated, which is the declared projection.
	MethodGeneratedSource = "generated-source"
	// MethodStructuredSource compares the structure of an authored diagram that the provider kept.
	MethodStructuredSource = "structured-source"
	// MethodSupplementalMapping compares the `mapping.depicts` claim that is bound to the digest of a raster image.
	MethodSupplementalMapping = "supplemental-mapping"
	// MethodPresenceOnly means that nothing but the presence of the artifact is known: no automated pass.
	MethodPresenceOnly = "presence-only"
	// MethodReviewed is reserved for add-review-currency, which supplies an authorized result. Concordia never
	// emits it in this release.
	MethodReviewed = "reviewed"
)

// The basis of a correspondence result: which diagram content was compared.
const (
	// CorrespondenceBasisRegenerated says that a generated view was compared as a fresh render shows it,
	// because freshness is not `pass`: the committed artifact may differ.
	CorrespondenceBasisRegenerated = "regenerated-projection"
	// CorrespondenceBasisCommitted says that the committed artifact equals a fresh render.
	CorrespondenceBasisCommitted = "committed-artifact"
)

// Kinds of difference between a diagram and a projection (spec view-currency, "Correspondence compares typed topology").
const (
	// DifferenceMissing is in the projection and not in the diagram.
	DifferenceMissing = "missing"
	// DifferenceExtra is in the diagram and in no selected projection.
	DifferenceExtra = "extra"
	// DifferenceIncorrect has the same endpoints in both, with another direction or protocol.
	DifferenceIncorrect = "incorrect"
	// DifferenceUnmapped is a diagram element that no mapping key reaches. Arrows of it are not compared.
	DifferenceUnmapped = "unmapped"
)

// What a difference is about.
const (
	SubjectElement      = "element"
	SubjectRelationship = "relationship"
)

// Reasons of an `unknown` correspondence. The text is the reason that the view result reports.
const (
	ReasonAmbiguousMapping    = "ambiguous mapping"
	ReasonAmbiguousMappingKey = "ambiguous mapping key"
	ReasonMappingGap          = "mapping gap"
	ReasonNoBinding           = "no binding for necessary element"
	ReasonCoverageLost        = "coverage lost"
	ReasonAmbiguousBinding    = "ambiguous binding"
	ReasonUnboundEvidence     = "unbound evidence for necessary element"
	ReasonSupplementalStale   = "supplemental mapping stale"
	ReasonPresenceOnly        = "raster image without supplemental mapping"
	ReasonObservedUnavailable = "observed projection not available"
	ReasonDeclaredUnavailable = "declared projection not available"
	ReasonImageUnavailable    = "image digest not available"
	ReasonDepictedUnknown     = "depicted relationship not in model"
)

// The next-action categories of a view check (design D10). The category of a binding problem is
// conformance.NextActionResolveBinding.
const (
	NextActionRegenerateView = "regenerate view"
	NextActionCorrectIntent  = "correct intent"
	NextActionSupplyEvidence = "supply evidence"
	NextActionFixAnalysis    = "fix analysis configuration"
)

// Difference is one difference between the diagram and a projection.
type Difference struct {
	// Kind is DifferenceMissing, DifferenceExtra, DifferenceIncorrect or DifferenceUnmapped.
	Kind string `json:"kind"`
	// Subject is SubjectElement or SubjectRelationship.
	Subject string `json:"subject"`
	// Basis is the projection that holds the subject (BasisDeclared or BasisObserved) for `missing` and
	// `incorrect`. It is empty for `extra` (no selected projection holds it) and `unmapped`.
	Basis string `json:"basis,omitempty"`
	// From is the CALM element ID of the element, or of the tail of the relationship. For `unmapped` it is the
	// diagram element identifier.
	From string `json:"from"`
	// To is the CALM element ID of the head of a relationship.
	To string `json:"to,omitempty"`
	// Detail says what is incorrect: `direction` or `protocol <diagram> <projection>`.
	Detail string `json:"detail,omitempty"`
	// Locations are the places in the diagram source that show the subject; none for `missing`.
	Locations []Location `json:"locations,omitempty"`
}

// Key gives the subject key of the difference: the element ID, or `from>to`. The finding fingerprint of a
// difference uses it (design D3).
func (d *Difference) Key() string {
	if d.To == "" {
		return d.From
	}

	return d.From + ">" + d.To
}

// UnknownReason is one reason that correspondence cannot say pass or violation for a subject.
type UnknownReason struct {
	// Reason is one of the Reason constants, or the reason of the diagram reader (ReasonStructureNotAvailable).
	Reason string `json:"reason"`
	// Subject is the element, mapping key, edge kind or entity that the reason is about.
	Subject string `json:"subject,omitempty"`
	// Candidates are the elements that an ambiguous entity could be.
	Candidates []string `json:"candidates,omitempty"`
	// Locations are the places in the diagram source that cause the reason.
	Locations []Location `json:"locations,omitempty"`
}

// CorrespondenceResult is the result of the correspondence check of one view.
type CorrespondenceResult struct {
	// Source is the diagram file (authored) or the generated output (generated).
	Source Location `json:"source"`
	// Status is `violation` when a difference exists, else `unknown` when a reason exists, else `pass`.
	Status Status `json:"status"`
	// Method is one of the Method constants.
	Method string `json:"method"`
	// Basis is set for a generated view: CorrespondenceBasisRegenerated or CorrespondenceBasisCommitted.
	Basis string `json:"basis,omitempty"`
	// NextAction is the next-action category of a non-pass result.
	NextAction string `json:"nextAction,omitempty"`
	// Section and QualifiedName name the diagram block of a structured source. The qualified name carries the
	// provider ordinal: it is for display, never an identity.
	Section       string `json:"section,omitempty"`
	QualifiedName string `json:"qualifiedName,omitempty"`
	// Against are the projections that the view compares with (`comparison.against`).
	Against []string `json:"against"`
	// Compared are the projections that the check compared. A projection that is not available is not in it.
	Compared []string `json:"compared"`
	// ByConstruction are the projections that the diagram equals by construction: the declared projection of
	// a generated view. Whether the committed file equals a fresh render is freshness, not correspondence.
	ByConstruction []string `json:"byConstruction"`
	// Differences are sorted. Empty for `pass`.
	Differences []Difference `json:"differences"`
	// Unknown are the reasons of an `unknown` result, and the reasons that hold back a subject while another
	// subject has a difference.
	Unknown []UnknownReason `json:"unknown"`
	// Lost is the coverage that the observed projection lost (design D5).
	Lost []LostCoverage `json:"lost"`
	// Reasons are the distinct reason texts, sorted: the Unknown reasons and `<kind> <subject>` of each difference.
	Reasons []string `json:"reasons"`
}

// CorrespondenceInput is the input of Correspond.
type CorrespondenceInput struct {
	// Declared is the model projection and Observed the observed projection of the view. Observed is nil when
	// no observation is available; Declared is nil only when the model is not available.
	Declared *Projection
	Observed *Projection
	// Evidence is the kept provider evidence for an authored structured view: it must hold the `Diagram` and
	// `DiagramElement` nodes and the `diagram-arrow` edges (see DiagramEvidenceOf).
	Evidence *DiagramEvidence
	// Model and Bindings resolve the `mapping.depicts.relationships` of a raster view.
	Model *intent.ArchitectureModel
	View  *Definition
	// ImageDigest is the `sha256:` digest of the committed raster image, read from Git. Empty when unavailable.
	ImageDigest string
	// Freshness is the freshness verdict of a generated view; it decides the basis of the result.
	Freshness Status
	Bindings  []binding.Binding
}

// DiagramEvidenceOf gives the diagram evidence of a fetch of the provider (observation.EvidenceQueryResult).
func DiagramEvidenceOf(res *observation.EvidenceQueryResult) *DiagramEvidence {
	return &DiagramEvidence{Nodes: res.Nodes, Edges: res.Edges}
}

// selection is one projection that the view compares with.
type selection struct {
	proj  *Projection
	basis string
}

// Correspond runs the correspondence check of one view (design D10).
//
// A generated view is the declared projection (method `generated-source`); it is compared with the observed
// projection, so a fresh render of stale intent still shows implementation drift. An authored structured view
// is read from the kept diagram evidence and mapped by `mapping.elements`. A raster view is `presence-only`, or
// `supplemental-mapping` when `mapping.depicts` is bound to the digest of the committed image.
//
// An arrow is the same relationship as a projection row when both connect the same two CALM elements in the
// same direction; protocols are compared when both sides carry one. A diagram element or an arrow that is
// unmapped, ambiguous, or held back by lost coverage is not compared: it has an `unknown` reason and no
// difference.
func Correspond(input *CorrespondenceInput) CorrespondenceResult {
	res := CorrespondenceResult{
		Against:        slices.Clone(input.View.EffectiveAgainst()),
		Compared:       []string{},
		ByConstruction: []string{},
		Differences:    []Difference{},
		Unknown:        []UnknownReason{},
		Lost:           []LostCoverage{},
	}

	switch {
	case input.View.Origin == OriginGenerated:
		generatedCorrespondence(input, &res)
	case input.View.IsRaster():
		rasterCorrespondence(input, &res)
	default:
		structuredCorrespondence(input, &res)
	}

	res.finish()

	return res
}

// generatedCorrespondence compares the declared projection, as a fresh render shows it, with the selected
// projections. The declared comparison holds by construction.
func generatedCorrespondence(input *CorrespondenceInput, res *CorrespondenceResult) {
	res.Method = MethodGeneratedSource
	res.Basis = CorrespondenceBasisRegenerated

	if input.Freshness == StatusPass {
		res.Basis = CorrespondenceBasisCommitted
	}

	if input.View.Output != nil {
		res.Source = Location{Path: input.View.Output.Path}
	}

	if input.Declared == nil {
		res.Unknown = append(res.Unknown, UnknownReason{Reason: ReasonDeclaredUnavailable, Subject: input.View.ID})

		return
	}

	if slices.Contains(res.Against, BasisDeclared) {
		res.ByConstruction = append(res.ByConstruction, BasisDeclared)
	}

	drawn := newDrawn()

	for i := range input.Declared.Elements {
		drawn.elements[input.Declared.Elements[i].ID] = []Location{res.Source}
	}

	for i := range input.Declared.Relationships {
		row := &input.Declared.Relationships[i]
		drawn.arrows = append(drawn.arrows, arrowFact{
			from: row.From, to: row.To, protocol: deref(row.Protocol), loc: res.Source,
		})
	}

	drawn.run(input, res)
}

// structuredCorrespondence reads the diagram of an authored view from the provider evidence and compares it.
func structuredCorrespondence(input *CorrespondenceInput, res *CorrespondenceResult) {
	res.Method = MethodStructuredSource

	if input.View.Source == nil {
		res.Unknown = append(res.Unknown, UnknownReason{Reason: ReasonStructureNotAvailable, Subject: input.View.ID})

		return
	}

	res.Source = Location{Path: input.View.Source.Path}

	var selector DiagramSelector

	if input.View.Source.Selector != nil {
		selector = DiagramSelector{Title: input.View.Source.Selector.Title, Anchor: input.View.Source.Selector.Anchor}
	}

	evidence := input.Evidence
	if evidence == nil {
		evidence = &DiagramEvidence{}
	}

	read := ReadDiagram(input.View.Source.Path, selector, evidence)
	if !read.Available() {
		res.Unknown = append(res.Unknown, UnknownReason{Reason: read.Reason, Subject: input.View.Source.Path})

		return
	}

	res.Section, res.QualifiedName = read.Structure.Section, read.Structure.QualifiedName

	var mapping map[string]string
	if input.View.Mapping != nil {
		mapping = input.View.Mapping.Elements
	}

	drawn := resolveMapping(&read.Structure, mapping)
	drawn.gaps(requiredElements(input, res.Against), mapping)
	drawn.run(input, res)
}

// arrowFact is a diagram arrow between two CALM elements.
type arrowFact struct {
	from, to string
	protocol string
	loc      Location
}

// drawn is a diagram as CALM identities: the elements that it shows (with the places of their boxes), its
// arrows between mapped elements, the CALM elements that it cannot compare, and what the mapping found.
type drawn struct {
	elements    map[string][]Location
	skip        map[string]bool
	arrows      []arrowFact
	differences []Difference
	unknown     []UnknownReason
}

func newDrawn() *drawn {
	return &drawn{elements: map[string][]Location{}, skip: map[string]bool{}}
}

// pair is the identity of a relationship for the comparison: tail and head.
type pair struct{ from, to string }

func elementLocation(e *DiagramElement) Location {
	return Location{Path: e.ID.File, Line: e.Line}
}

func locationsOf(elements []DiagramElement) []Location {
	out := make([]Location, 0, len(elements))

	for i := range elements {
		out = append(out, elementLocation(&elements[i]))
	}

	return sortedLocations(out)
}

func arrowLocations(arrows []arrowFact) []Location {
	out := make([]Location, 0, len(arrows))
	for _, a := range arrows {
		out = append(out, a.loc)
	}

	return sortedLocations(out)
}

func sortedLocations(locations []Location) []Location {
	out := slices.Clone(locations)
	slices.SortFunc(out, func(a, b Location) int { return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line)) })

	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}
