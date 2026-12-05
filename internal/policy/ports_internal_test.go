package policy

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestEffectiveAccessCompactsPorts(t *testing.T) {
	var rule rawRule
	if err := json.Unmarshal([]byte(`{"require":{"effectiveAccess":{"dimension":"network","expect":"denied","from":{"calmNodes":["a"]},"to":{"calmNodes":["b"]},"ports":[443,80,443]}}}`), &rule); err != nil {
		t.Fatal(err)
	}

	c := compiler{modelFree: true}

	got, problem := c.effectiveAccessShape(&rule, "")
	if problem != nil {
		t.Fatal(problem)
	}

	if !slices.Equal(got.predicate.EffectiveAccess.Ports, []int{80, 443}) {
		t.Fatalf("ports=%v", got.predicate.EffectiveAccess.Ports)
	}
}
