package core

import (
	"github.com/inclaro/concordia/internal/diag"
)

// SkipCounts counts the candidate edges that an evaluation leaves out, by reason.
// The edges stay in the evidence: a skip changes what a rule looks at, never what
// the run knows.
type SkipCounts struct {
	// Unbound counts edges with an endpoint that no binding matches.
	Unbound int `json:"unbound"`
	// EndpointMissing counts edges that refer to a node that the graph query did not return.
	EndpointMissing int `json:"endpointMissing"`
	// OutOfScope counts edges with an endpoint in a file outside the coverage scope (excluded).
	OutOfScope int `json:"outOfScope"`
	// Unsupported counts facts of a kind that the provider build or the adapter does not map.
	Unsupported int `json:"unsupported"`
}

// Total is the number of skipped edges.
func (s SkipCounts) Total() int {
	return s.Unbound + s.EndpointMissing + s.OutOfScope + s.Unsupported
}

// Add gives the sum of two counts.
func (s SkipCounts) Add(other SkipCounts) SkipCounts {
	return SkipCounts{
		Unbound: s.Unbound + other.Unbound, EndpointMissing: s.EndpointMissing + other.EndpointMissing,
		OutOfScope: s.OutOfScope + other.OutOfScope, Unsupported: s.Unsupported + other.Unsupported,
	}
}

// Reasons gives the reason of each count that is not zero, keyed by the name of the count.
// It is never nil.
func (s SkipCounts) Reasons() map[string]string {
	out := map[string]string{}

	for name, entry := range map[string]struct {
		reason string
		count  int
	}{
		SkipUnbound:         {skipReasonUnbound, s.Unbound},
		SkipEndpointMissing: {skipReasonEndpointMissing, s.EndpointMissing},
		SkipOutOfScope:      {skipReasonOutOfScope, s.OutOfScope},
		SkipUnsupported:     {skipReasonUnsupported, s.Unsupported},
	} {
		if entry.count > 0 {
			out[name] = entry.reason
		}
	}

	return out
}

// LimitBreach is one limit that a run went above: the limit key, the configured
// value, and the observed value. A traversal reports the number of nodes visited
// when it stopped, so its observed value is a lower bound.
type LimitBreach struct {
	// Limit is the workspace key, for example `limits.graph.maxNodes`.
	Limit      string `json:"limit"`
	Configured int    `json:"configured"`
	Observed   int    `json:"observed"`
}

// Diagnostic gives the CO-CON-030 warning of a breach.
func (b LimitBreach) Diagnostic() diag.Diagnostic {
	return diag.New(diag.CON030, diag.Params{"limit": b.Limit, "configured": b.Configured, "observed": b.Observed})
}

// Reason gives the rule reason of a breach (CO-CON-030).
func (b LimitBreach) Reason() Reason {
	return Reason{Code: diag.CON030, Message: b.Diagnostic().Message}
}

// Skip reasons: the stable names and texts of the four counts.
const (
	SkipUnbound         = "unbound"
	SkipEndpointMissing = "endpointMissing"
	SkipOutOfScope      = "outOfScope"
	SkipUnsupported     = "unsupported"

	skipReasonUnbound         = "an endpoint has no binding to a CALM element (resolve the binding)"
	skipReasonEndpointMissing = "endpoint missing: the edge refers to a node that the graph query did not return"
	skipReasonOutOfScope      = "an endpoint is in a file outside the coverage scope (excluded by the project settings)"
	skipReasonUnsupported     = "the fact kind is not mapped by the provider profile (kept as evidence, not evaluated)"
)

// Limit keys of the workspace `limits` block.
const (
	LimitGraphMaxNodes     = "limits.graph.maxNodes"
	LimitGraphMaxEdges     = "limits.graph.maxEdges"
	LimitEvidenceMaxFacts  = "limits.evidence.maxFacts"
	LimitTraversalMaxVisit = "limits.traversal.maxVisited"
)
