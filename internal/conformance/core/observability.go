package core

// Observability holds the counters of one run (PRD §15). They are plain integers with fixed names: they contain
// no text, path, name, or value from the repository. The run manifest has the same object.
type Observability struct {
	// IngestedFacts counts the facts that the provider returned: the evidence edges and the unsupported facts of all projects.
	IngestedFacts int `json:"ingestedFacts"`
	// NormalizedFacts counts the evidence edges with a canonical kind (not `ambiguous`, not `unsupported`).
	NormalizedFacts int `json:"normalizedFacts"`
	// UnresolvedFacts counts the facts that could not be fully identified: edges with an unbound endpoint or an
	// endpoint that the graph query did not return, and edges whose resolution is `ambiguous` or `unresolved`.
	UnresolvedFacts int `json:"unresolvedFacts"`
	// UnsupportedFacts counts the native edges of types that Concordia does not map (kept as evidence of kind `unsupported`).
	UnsupportedFacts int `json:"unsupportedFacts"`
	// CoverageGaps counts the predicate coverage records of the run whose status is not `complete`.
	CoverageGaps int `json:"coverageGaps"`
	// Conflicts counts the competing declarations of one resource identity, the observed entities that several
	// non-exclusive bindings map to different CALM elements, and the evidence conflicts of obligation results.
	Conflicts int `json:"conflicts"`
	// CacheHits counts the remote resources that the run took from the resource cache.
	CacheHits int `json:"cacheHits"`
	// StageFailures counts the projects whose query failed and whose coverage is therefore `failed` (CO-OBS-018).
	StageFailures int `json:"stageFailures"`
}
