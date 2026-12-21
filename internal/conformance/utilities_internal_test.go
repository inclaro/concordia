package conformance

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance/evaluate/rbac"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
)

func TestRBACEvidenceNamesAreSortedAndUnique(t *testing.T) {
	result := rbac.Result{Grants: []rbac.Grant{{Binding: rbac.Ref{Name: "A"}}, {Binding: rbac.Ref{Name: "B"}}, {Binding: rbac.Ref{Name: "A"}}}}

	got := strings.Join(rbacEvidenceNames(&result), ", ")
	if got != " A grants  ,  B grants  " {
		t.Fatalf("evidence=%q", got)
	}
}

func TestSummarizeDispositionCounts(t *testing.T) {
	findings := []Finding{{Disposition: exceptions.DispositionActive}, {Disposition: exceptions.DispositionWaived}, {Disposition: exceptions.DispositionActive}, {Disposition: exceptions.DispositionBaselined}, {Disposition: exceptions.DispositionExpiredWaiver}}

	got := Summarize(nil, findings, diag.SeverityError, "")
	if counts := [4]int{got.Active, got.Waived, got.Baselined, got.ExpiredWaiver}; counts != [4]int{2, 1, 1, 1} {
		t.Fatalf("summary=%+v", got)
	}
}
