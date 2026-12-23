package netpol_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/assurance/evaluate"
	"github.com/inclaro/concordia/internal/assurance/evaluate/netpol"
)

func TestLowerCasePortProtocolMatches(t *testing.T) {
	t.Parallel()
	in := build(t, `metadata: {namespace: shop, name: allow}
spec:
  podSelector: {matchLabels: {app: api}}
  policyTypes: [Ingress]
  ingress:
    - ports: [{protocol: tcp, port: 80}]
`)
	query := q(wl("free", "loner"), wl("shop", "api"), 80)
	query.Protocol = "TCP"

	res := newEval(in).Evaluate(query)
	if res.Verdict != netpol.Allowed {
		t.Fatalf("result = %+v", res)
	}
}

func TestReversedPortRangeIsUnknown(t *testing.T) {
	t.Parallel()
	in := build(t, `metadata: {namespace: shop, name: invalid}
spec:
  podSelector: {matchLabels: {app: api}}
  policyTypes: [Ingress]
  ingress:
    - ports: [{port: 80, endPort: 70}]
`)

	res := newEval(in).Evaluate(q(wl("free", "loner"), wl("shop", "api"), 75))
	if res.Verdict != netpol.Unknown {
		t.Fatalf("result = %+v", res)
	}

	if len(res.Gaps) != 1 {
		t.Fatalf("gaps = %+v", res.Gaps)
	}

	if res.Gaps[0].Kind != evaluate.GapInvalidRange {
		t.Fatalf("result = %+v", res)
	}
}
