package intent //nolint:testpackage // the tests use the unexported timelineParseDate and timelineRules.

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/diag"
)

func TestTimelineParseDate(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.UTC

	t.Cleanup(func() { time.Local = oldLocal })

	tests := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"2023-01-01", 1672531200000, true},
		{"2024-02-30", 1709251200000, true}, // V8 overflows the day
		{"2024-01-01T10:00:00.5+02:00", 1704096000500, true},
		{"2024-01-01T10:00:00", 1704103200000, true},
		{"2024-01-01T10:00:00.5", 1704103200500, true},
		{"2024-01-01T24:01Z", 0, false},
		{"2024-13-01", 0, false},
		{"not-a-date", 0, false},
		{"", 0, false},
	}

	for _, tt := range tests {
		got, ok := timelineParseDate(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("timelineParseDate(%q) = %v, %v; want %v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func runTimelineRulesJSON(t *testing.T, raw string) []diag.Diagnostic {
	t.Helper()

	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}

	return timelineRules(doc).diagnostics("timeline.json", "")
}

func hasRuleAt(diags []diag.Diagnostic, rule, code, pointer string) bool {
	for _, d := range diags {
		if d.Rule != rule || d.Code != code {
			continue
		}

		if pointer == "" {
			return true
		}

		if d.Source != nil && d.Source.Pointer == pointer {
			return true
		}
	}

	return false
}

type timelineRuleCase struct {
	name        string
	doc         string
	wantRule    string
	wantCode    string
	wantPointer string
}

func branchedTimelineCases() []timelineRuleCase {
	return []timelineRuleCase{
		{
			name: "valid tree with current listed before root",
			doc: `{"current-moment":"a","moments":[
				{"unique-id":"a","predecessor":"r","valid-from":"2026-02-01","details":{}},
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"b","predecessor":"r","valid-from":"2026-01-15","details":{}}
			]}`,
		},
		{
			name: "child date before root predecessor",
			doc: `{"current-moment":"r","moments":[
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"a","predecessor":"r","valid-from":"2025-12-01","details":{}}
			]}`,
			wantRule: ruleMomentsSorted,
			wantCode: diag.INT014,
		},
		{
			name: "grandchild date before dated ancestor through undated parent",
			doc: `{"current-moment":"c","moments":[
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"mid","predecessor":"r","details":{}},
				{"unique-id":"c","predecessor":"mid","valid-from":"2025-12-15","details":{}}
			]}`,
			wantRule: ruleMomentsSorted,
			wantCode: diag.INT014,
		},
		{
			name: "descendant of current with valid-from warns",
			doc: `{"current-moment":"r","moments":[
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"child","predecessor":"r","valid-from":"2026-02-01","details":{}}
			]}`,
			wantRule: ruleValidFromAfterCurrent,
			wantCode: diag.INT015,
		},
		{
			name: "linear timeline still rejects unsorted array order",
			doc: `{"current-moment":"a","moments":[
				{"unique-id":"a","valid-from":"2026-02-01","details":{}},
				{"unique-id":"b","valid-from":"2026-01-01","details":{}}
			]}`,
			wantRule: ruleMomentsSorted,
			wantCode: diag.INT014,
		},
		{
			name: "linear timeline still warns on valid-from after current",
			doc: `{"current-moment":"a","moments":[
				{"unique-id":"a","valid-from":"2026-01-01","details":{}},
				{"unique-id":"b","valid-from":"2026-02-01","details":{}}
			]}`,
			wantRule: ruleValidFromAfterCurrent,
			wantCode: diag.INT015,
		},
	}
}

func branchedCycleTimelineCases() []timelineRuleCase {
	return []timelineRuleCase{
		{
			name: "unknown predecessor id fails",
			doc: `{"current-moment":"r","moments":[
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"b","predecessor":"missing","valid-from":"2026-02-01","details":{}}
			]}`,
			wantRule:    rulePredecessorExists,
			wantCode:    diag.INT014,
			wantPointer: "/moments/1/predecessor",
		},
		{
			name: "disconnected equal-date cycle fails",
			doc: `{"current-moment":"r","moments":[
				{"unique-id":"r","valid-from":"2026-01-01","details":{}},
				{"unique-id":"x","predecessor":"y","valid-from":"2026-01-01","details":{}},
				{"unique-id":"y","predecessor":"x","valid-from":"2026-01-01","details":{}}
			]}`,
			wantRule:    rulePredecessorAcyclic,
			wantCode:    diag.INT014,
			wantPointer: "/moments/1/predecessor",
		},
		{
			name: "cyclic predecessor links terminate cleanly",
			doc: `{"current-moment":"a","moments":[
				{"unique-id":"a","predecessor":"b","valid-from":"2026-01-01","details":{}},
				{"unique-id":"b","predecessor":"a","valid-from":"2026-01-01","details":{}}
			]}`,
			wantRule:    rulePredecessorAcyclic,
			wantCode:    diag.INT014,
			wantPointer: "/moments/0/predecessor",
		},
	}
}

func TestTimelineRulesBranchedPredecessorTrees(t *testing.T) {
	t.Parallel()

	for _, tc := range slices.Concat(branchedTimelineCases(), branchedCycleTimelineCases()) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			diags := runTimelineRulesJSON(t, tc.doc)
			if tc.wantRule == "" {
				if len(diags) != 0 {
					t.Fatalf("diagnostics = %+v, want none", diags)
				}

				return
			}

			if !hasRuleAt(diags, tc.wantRule, tc.wantCode, tc.wantPointer) {
				t.Fatalf("diagnostics = %+v, want rule %s (%s) at %q", diags, tc.wantRule, tc.wantCode, tc.wantPointer)
			}
		})
	}
}
