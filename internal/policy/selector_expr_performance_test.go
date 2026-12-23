package policy_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/inclaro/concordia/internal/policy"
)

func BenchmarkSelectorExprEval2000(b *testing.B) {
	const count = 2000

	expr := policy.MatchProperties(policy.DimensionWorkload, map[string][]string{
		"namespace": {"production"},
		"kind":      {"Deployment"},
		"cluster":   {"primary"},
	})

	contexts := make([]policy.StaticValues, count)
	for i := range contexts {
		contexts[i] = policy.StaticValues{policy.DimensionWorkload: {
			"namespace": "production",
			"kind":      "Deployment",
			"cluster":   "primary",
			"name":      "service-" + strconv.Itoa(i),
		}}
	}

	b.ReportAllocs()

	for b.Loop() {
		for _, ctx := range contexts {
			if expr.Eval(ctx).Value != policy.TriTrue {
				b.Fatal("matching workload was rejected")
			}
		}
	}
}

func TestSelectorExprJSONLeafEvaluatesEveryProperty(t *testing.T) {
	t.Parallel()

	var expr policy.SelectorExpr
	if err := json.Unmarshal([]byte(`{"op":"match","dimension":"workload","match":{"namespace":["production"],"kind":["Deployment"]}}`), &expr); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		kind string
		want policy.Tri
	}{
		{name: "matched", kind: "Deployment", want: policy.TriTrue},
		{name: "rejected", kind: "Job", want: policy.TriFalse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := policy.StaticValues{policy.DimensionWorkload: {"namespace": "production", "kind": tc.kind}}
			if got := expr.Eval(ctx).Value; got != tc.want {
				t.Errorf("Eval = %s, want %s", got, tc.want)
			}
		})
	}

	if got := expr.Eval(nil); got.Value != policy.TriUnknown || len(got.Unknown) != 2 {
		t.Errorf("missing properties = %+v, want unknown with both properties", got)
	}
}
