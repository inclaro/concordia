package core

import (
	"github.com/inclaro/concordia/internal/trust"
)

// TrustResult is the `trust` object of results.json: the boundary crossings of the
// evaluated relationships, flow steps and observed flows. The key is left out when
// the workspace declares no trust value, so the result of such a run is the one of
// before (schemaVersion stays 1.1).
type TrustResult struct {
	// Crossings has one entry for each flow and dimension, sorted by (flow, dimension). Never nil.
	Crossings []trust.Crossing `json:"crossings"`
}
