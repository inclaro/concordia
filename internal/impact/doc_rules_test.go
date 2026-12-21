package impact_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/impact"
)

type reviewDoc struct {
	text string
}

func loadReviewDoc(t *testing.T) reviewDoc {
	t.Helper()

	return reviewDoc{text: readDoc(t)}
}

// TestDocumentedRuleIDsExist keeps the rule IDs of docs/explanation/review-currency.md equal to
// impact.RuleIDs. The policy pack that carries the same IDs is checked against impact.RuleIDs by
// the pack test, so the document, this package, and the pack name one list.
func TestDocumentedRuleIDsExist(t *testing.T) {
	named := loadReviewDoc(t).ruleIDs()
	known := impact.RuleIDs()

	assertRuleIDsInKnown(t, named, known)
	assertKnownRuleIDsDocumented(t, known, named)
}

func (d reviewDoc) ruleIDs() []string {
	var named []string

	for _, id := range regexp.MustCompile(`REV-[A-Z]+-\d{3}`).FindAllString(d.text, -1) {
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}

	return named
}

func assertRuleIDsInKnown(t *testing.T, named, known []string) {
	t.Helper()

	for _, id := range named {
		if !slices.Contains(known, id) {
			t.Errorf("the document names rule %s, which impact.RuleIDs does not list", id)
		}
	}
}

func assertKnownRuleIDsDocumented(t *testing.T, known, named []string) {
	t.Helper()

	for _, id := range known {
		if !slices.Contains(named, id) {
			t.Errorf("the document does not name rule %s", id)
		}
	}
}

// TestDocumentedDiagnosticCodesExist checks every diagnostic code of the document against the
// diagnostic catalog.
func TestDocumentedDiagnosticCodesExist(t *testing.T) {
	codes := regexp.MustCompile(`CO-[A-Z]+-\d{3}`).FindAllString(readDoc(t), -1)
	if len(codes) == 0 {
		t.Fatal("the document names no diagnostic code")
	}

	for _, code := range codes {
		if _, ok := diag.Lookup(code); !ok {
			t.Errorf("the document names %s, which is not in the diagnostic catalog", code)
		}
	}
}

// TestDocumentedTriggerClassesMatchCode keeps the class table equal to the classification.
func TestDocumentedTriggerClassesMatchCode(t *testing.T) {
	section := loadReviewDoc(t).reviewTriggersSection(t)
	table := section.parseTriggerClassTable()

	section.assertClassesPresent(t)
	assertKindsInTriggerTable(t, table)
}

func (d reviewDoc) reviewTriggersSection(t *testing.T) reviewDoc {
	t.Helper()

	_, section, ok := strings.Cut(d.text, "## Review triggers")
	if !ok {
		t.Fatal("section `Review triggers` missing")
	}

	section, _, _ = strings.Cut(section, "\n## ")

	return reviewDoc{text: section}
}

func (d reviewDoc) parseTriggerClassTable() map[impact.Class][]impact.Kind {
	row := regexp.MustCompile("(?m)^\\| `([a-z-]+)` \\| (.+) \\|$")
	table := map[impact.Class][]impact.Kind{}

	for _, m := range row.FindAllStringSubmatch(d.text, -1) {
		class := impact.Class(m[1])
		table[class] = append(table[class], reviewDoc{text: m[2]}.validKinds()...)
	}

	return table
}

func (d reviewDoc) validKinds() []impact.Kind {
	var kinds []impact.Kind

	for _, match := range regexp.MustCompile("`([a-z-]+)`").FindAllStringSubmatch(d.text, -1) {
		if kind := impact.Kind(match[1]); kind.Valid() {
			kinds = append(kinds, kind)
		}
	}

	return kinds
}

func (d reviewDoc) assertClassesPresent(t *testing.T) {
	t.Helper()

	for _, class := range impact.Classes() {
		if !strings.Contains(d.text, "| `"+string(class)+"` |") {
			t.Errorf("class %s is not in the table", class)
		}
	}
}

func assertKindsInTriggerTable(t *testing.T, table map[impact.Class][]impact.Kind) {
	t.Helper()

	for _, kind := range impact.Kinds() {
		want, _ := impact.ClassOfKind(kind)
		if !slices.Contains(table[want], kind) {
			t.Errorf("the table does not list %s under %s", kind, want)
		}
	}
}

// TestDocumentedLimitDefaultsMatchCode checks the default limits that the document states.
func TestDocumentedLimitDefaultsMatchCode(t *testing.T) {
	want := "(64, 100000, and 120 seconds)"
	gotLimits := impact.Limits{
		MaxDepth:   impact.DefaultMaxDepth,
		MaxVisited: impact.DefaultMaxVisited,
		MaxSeconds: impact.DefaultMaxSeconds,
	}
	wantLimits := impact.Limits{MaxDepth: 64, MaxVisited: 100000, MaxSeconds: 120}

	if gotLimits != wantLimits {
		t.Fatalf("defaults changed: update the document text %q", want)
	}

	if !strings.Contains(readDoc(t), want) {
		t.Errorf("the document does not state the defaults %q", want)
	}
}
