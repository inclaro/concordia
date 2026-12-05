package export

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/redact"
	"github.com/inclaro/concordia/internal/workspace"
)

const sourceContextLines = 2

// SourceLine is one line of source text.
type SourceLine struct {
	Text string `json:"text"`
	Line int    `json:"line"`
}

// SourceContext is the lines of source text around a location. The text is read from the working tree and never stored.
// The lines are redacted (internal/redact); Redactions are the records of the values removed from the window.
type SourceContext struct {
	Location   conformance.Location `json:"location"`
	Lines      []SourceLine         `json:"lines"`
	Redactions []redact.Record      `json:"-"`
}

// SourceRoots are the absolute roots of the workspace projects. Paths that confinement refused
// are collected for TakeRefusals.
type SourceRoots struct {
	projects map[string]string
	refused  map[string]string
	primary  string
}

func NewSourceRoots(primary string) SourceRoots {
	return SourceRoots{primary: primary, projects: map[string]string{}, refused: map[string]string{}}
}

func SourceRootsOf(wsp *workspace.Workspace) SourceRoots {
	roots := NewSourceRoots(wsp.ProjectRoot())
	for _, p := range wsp.Observation.Projects {
		roots.projects[p.Name] = wsp.AbsProjectRoot(&p)
	}

	return roots
}

// TakeRefusals returns skipped paths in path order and clears the collected notices.
func (r SourceRoots) TakeRefusals() []PathRefusalError {
	out := make([]PathRefusalError, 0, len(r.refused))
	for _, path := range slices.Sorted(maps.Keys(r.refused)) {
		out = append(out, PathRefusalError{Path: path, Cause: errors.New(r.refused[path])})
	}

	clear(r.refused)

	return out
}

// resolve gives the root and the relative path of a workspace path. A path with the
// prefix @<name>/ is below the root of the project <name>.
func (r SourceRoots) resolve(p string) (root, rel string) {
	name, rest := workspace.SplitProjectPath(p)
	if name == "" {
		return r.primary, p
	}

	projectRoot, known := r.projects[name]
	if !known {
		return r.primary, p
	}

	return projectRoot, rest
}

// ReadContext reads the lines around a location. It gives nil when the file is missing or the
// location has no line. A path that leaves the root (absolute, "..", or a symbolic link out of
// it) gives nil, no content, and is recorded for TakeRefusals.
func ReadContext(roots SourceRoots, location *conformance.Location) *SourceContext {
	if location.Line <= 0 {
		return nil
	}

	root, path := roots.resolve(location.Path)

	abs, err := fsutil.Confine(root, path)
	if err != nil {
		if errors.Is(err, fsutil.ErrOutsideRoot) && roots.refused != nil {
			roots.refused[location.Path] = err.Error()
		}

		return nil
	}

	data, err := os.ReadFile(abs) //nolint:gosec // Confine resolved the path below the source root.
	if err != nil {
		return nil
	}

	lines, records := redact.Default().RedactLines(path, string(data))

	return sourceWindow(location, lines, records)
}

// sourceWindow selects the redacted lines and records around the requested location.
func sourceWindow(location *conformance.Location, lines []redact.Line, records []redact.Record) *SourceContext {
	from := max(1, location.Line-sourceContextLines)
	to := location.Line + sourceContextLines
	ctxt := &SourceContext{Location: *location, Lines: []SourceLine{}}

	for _, l := range lines {
		if l.Number >= from && l.Number <= to {
			ctxt.Lines = append(ctxt.Lines, SourceLine{Line: l.Number, Text: l.Text})
		}
	}

	ctxt.addRedactions(records, from, to)

	return ctxt
}

func (c *SourceContext) addRedactions(records []redact.Record, from, to int) {
	for _, record := range records {
		if record.Line >= from && record.Line <= to {
			record.File = c.Location.Path
			c.Redactions = append(c.Redactions, record)
		}
	}
}

// LocationText formats a file location with its optional line number.
func LocationText(l *conformance.Location) string {
	if l.Line > 0 {
		return l.Path + ":" + strconv.Itoa(l.Line)
	}

	return l.Path
}

// HexOf removes the algorithm prefix from a fingerprint.
func HexOf(fingerprint string) string { return strings.TrimPrefix(fingerprint, "sha256:") }
