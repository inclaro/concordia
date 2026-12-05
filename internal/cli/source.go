package cli

import (
	"maps"
	"slices"
	"strconv"

	"github.com/inclaro/concordia/internal/bundle/export"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/redact"
)

// reportPathRefusals reports skipped unsafe paths without failing the command.
func reportPathRefusals(app *Context, refusals []export.PathRefusalError) {
	for _, refusal := range refusals {
		app.Err(diag.FormatDiagnostic(diag.New(diag.REP006, diag.Params{keyPath: refusal.Path, keyDetail: refusal.Error()})) + "\n")
	}
}

// uniqueRecords drops the records that repeat the same place: several findings can share one location.
func uniqueRecords(records []redact.Record) []redact.Record {
	seen := map[redact.Record]struct{}{}
	out := make([]redact.Record, 0, len(records))

	for _, r := range records {
		if _, dup := seen[r]; dup {
			continue
		}

		seen[r] = struct{}{}
		out = append(out, r)
	}

	return out
}

// reportRedactions writes the CO-REP-005 notice to stderr for each output that holds a redaction,
// with the count and never a value, in output order.
func reportRedactions(app *Context, records []redact.Record) {
	counts := map[string]int{}
	for _, r := range records {
		counts[r.Output]++
	}

	for _, output := range slices.Sorted(maps.Keys(counts)) {
		app.Err(diag.FormatDiagnostic(diag.New(diag.REP005, diag.Params{"count": strconv.Itoa(counts[output]), "output": output})) + "\n")
	}
}
