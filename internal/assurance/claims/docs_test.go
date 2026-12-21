package claims_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance/claims"
)

func quoteAll(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = "`" + item + "`"
	}

	return strings.Join(quoted, ", ")
}

type assuranceDoc struct {
	text string
}

func contractRow(contract *claims.Contract) string {
	enabled := make([]string, len(contract.Enabled))
	for i, entry := range contract.Enabled {
		enabled[i] = string(entry.Claim)
	}

	experimental := "no"
	if contract.Experimental {
		experimental = "yes"
	}

	return fmt.Sprintf("| %#q (%s) | %s | %s | %s | %s |", contract.ID, contract.Version, contract.Kind, quoteAll(enabled), quoteAll(contract.NotEnabled), experimental)
}

func (d assuranceDoc) checkContracts(t *testing.T, registry *claims.Registry) {
	t.Helper()

	contracts := registry.Contracts()
	for i := range contracts {
		row := contractRow(&contracts[i])
		if !strings.Contains(d.text, row+"\n") {
			t.Errorf("contract row missing from the page:\n%s", row)
		}
	}
}

func (d assuranceDoc) checkClaims(t *testing.T, registry *claims.Registry) {
	t.Helper()

	for _, id := range claims.IDs() {
		out := registry.Lookup(string(id))
		row := fmt.Sprintf("| %#q | %#q | %#q | %#q | %s |", id, out.Contract, out.Requires.Level, out.Requires.Completeness, out.Requires.Integrity.Text())

		if !strings.Contains(d.text, row+"\n") {
			t.Errorf("claim row missing from the page:\n%s", row)
		}
	}
}

func (d assuranceDoc) checkReasons(t *testing.T) {
	t.Helper()

	reasons := []string{
		"claim-not-enabled", "no-evidence-supplied", "no-evaluator-available", "rendered-evidence-missing",
		"enforcement-not-declared", "reviewed-mode-not-available",
	}

	for _, reason := range reasons {
		if !strings.Contains(d.text, "| `"+reason+"` |") {
			t.Errorf("reason %s missing from the page", reason)
		}
	}
}

// The tables of docs/reference/assurance.md are the registry: a contract or claim that changes changes the page.
func TestAssuranceReferenceListsTheRegistry(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../../docs/reference/assurance.md")
	if err != nil {
		t.Fatal(err)
	}

	doc := assuranceDoc{text: string(raw)}
	registry := claims.Default()

	doc.checkContracts(t, registry)
	doc.checkClaims(t, registry)
	doc.checkReasons(t)
}
