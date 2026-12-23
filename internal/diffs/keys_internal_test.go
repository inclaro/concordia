package diffs

import (
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/intent"
)

func TestControlKeysDoNotCollide(t *testing.T) {
	model := &intent.ArchitectureModel{Controls: []intent.ControlAttachment{
		{Scope: intent.ControlScope{Level: intent.ScopeNode, ID: "a:b"}, ControlID: "c"},
		{Scope: intent.ControlScope{Level: intent.ScopeNode, ID: "a"}, ControlID: "b:c"},
	}}

	got := Intent(nil, model)
	if len(got.Added) != 2 {
		t.Fatalf("added=%+v", got.Added)
	}
}

func TestWaiverExpirationFromUnknownState(t *testing.T) {
	for _, old := range []string{"", "expired"} {
		t.Run("old="+old, func(t *testing.T) {
			from := &conformance.Run{Exceptions: conformance.RunExceptions{Waivers: []conformance.AppliedWaiver{{ID: "w", State: old}}}}
			to := &conformance.Run{Exceptions: conformance.RunExceptions{Waivers: []conformance.AppliedWaiver{{ID: "w", State: "expired"}}}}
			got := Waivers(from, to)

			want := 1
			if old == "expired" {
				want = 0
			}

			if len(got.Expired) != want {
				t.Fatalf("expired=%v", got.Expired)
			}
		})
	}
}
