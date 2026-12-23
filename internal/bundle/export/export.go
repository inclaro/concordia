// Package export collects reproducible conformance bundle content and provenance.
package export

import (
	"github.com/inclaro/concordia/internal/bundle"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/redact"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	SnippetsNone       = "none"
	SnippetsViolations = "violations"
	snippetNumberWidth = 4
	graphEvidencePath  = "graph/evidence.json"
)

// Options controls optional bundle content and signing requested by the caller.
type Options struct {
	Snippets     string
	SignKey      string
	IncludeGraph bool
	Sign         bool
}

// Input supplies the evaluated run and the workspace services needed to collect it.
// Git is required only when the workspace declares views.
type Input struct {
	Git       workspace.GitPort
	Workspace *workspace.Workspace
	Run       *conformance.Run
	Profile   string
	Options   Options
}

// Contents holds collected files and notices, including refusals before a fatal error.
type Contents struct {
	Entries  []bundle.Entry
	Records  []redact.Record
	Views    []bundle.View
	Refusals []PathRefusalError
}

// PathRefusalError records a skipped unsafe path without aborting the export.
type PathRefusalError struct {
	Cause error
	Path  string
}

func (e PathRefusalError) Error() string { return e.Cause.Error() }
func (e PathRefusalError) Unwrap() error { return e.Cause }
