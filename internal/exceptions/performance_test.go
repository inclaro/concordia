package exceptions_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/exceptions"
)

type anchorContentVerifier struct {
	contents [][]byte
	next     int
}

func (v *anchorContentVerifier) Verify(_ context.Context, rec assessment.Record) (assessment.VerifyResult, error) { //nolint:gocritic // hugeParam: the Verifier contract takes the record by value.
	content := v.contents[v.next%len(v.contents)]
	v.next++

	anchored, err := rec.ParseAt(content)

	var result assessment.VerifyResult
	if err != nil {
		result = assessment.VerifyResult{Reason: assessment.DigestMismatch, Detail: err.Error()}
	} else {
		result = assessment.VerifyResult{Applied: anchored.Digest == rec.Digest, Authority: anchored.Reviewer.Authority}
	}

	return result, nil
}

func performanceRegister(n int) string {
	var text strings.Builder
	text.WriteString(registerHead)

	for i := range n {
		text.WriteString(strings.ReplaceAll(scopedCommon+scopedBody, "WV-9", fmt.Sprintf("WV-%d", i)))
	}

	return text.String()
}

func BenchmarkVerifyApprovers2000(b *testing.B) {
	const items = 2000

	text := performanceRegister(items)

	waivers, err := exceptions.ParseWaivers(text, registerPath)
	if err != nil {
		b.Fatal(err)
	}

	v := &anchorContentVerifier{contents: [][]byte{[]byte(text)}}

	b.ReportAllocs()

	for b.Loop() {
		if _, err := exceptions.VerifyApprovers(b.Context(), v, registerPath, waivers); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkApplyDispositions2000(b *testing.B) {
	const (
		items = 2000
		rules = 100
	)

	waivers := make([]exceptions.Waiver, items)
	findings := make([]exceptions.Key, items)

	for i := range waivers {
		rule := fmt.Sprintf("RULE-%d", i%rules)
		waivers[i] = scopedWaiver(fmt.Sprintf("WV-%d", i), exceptions.Scope{}, "2026-12-31")
		waivers[i].Rule = rule
		findings[i] = exceptions.Key{RuleID: rule}
	}

	now := performanceNow()

	b.ReportAllocs()

	for b.Loop() {
		exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: findings, Waivers: waivers, Now: now})
	}
}

func TestVerifyApproversContentAndCallIsolation(t *testing.T) {
	const items = 6

	text := performanceRegister(items)
	waivers := candidateWaiver(t, text)
	contents := [][]byte{[]byte(text), []byte("waivers: []\n"), []byte("waivers: [")}
	v := &anchorContentVerifier{contents: contents}

	got := verifyAll(t, v, waivers)
	want := make([]exceptions.Verification, 0, len(waivers))

	for i := range waivers {
		one := verifyAll(t, &anchorContentVerifier{contents: [][]byte{contents[i%len(contents)]}}, waivers[i:i+1])
		want = append(want, one[0])
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("batch differs from separate invocations: %#v != %#v", got, want)
	}

	v.contents = [][]byte{[]byte(text)}
	fresh := verifyAll(t, v, waivers)
	wantFresh := verifyAll(t, &anchorContentVerifier{contents: v.contents}, waivers)

	if !reflect.DeepEqual(fresh, wantFresh) || !fresh[0].Verified {
		t.Fatalf("fresh invocation reused stale results: %#v", fresh)
	}
}

func TestDispositionSelectionPreservesOrderAndOrphans(t *testing.T) {
	now := performanceNow()
	waivers := []exceptions.Waiver{
		scopedWaiver("invalid", exceptions.Scope{}, "bad"),
		scopedWaiver("expired", exceptions.Scope{}, "2026-12-03"),
		scopedWaiver("z", exceptions.Scope{}, "2026-12-31"),
		scopedWaiver("a", exceptions.Scope{}, "2026-12-31"),
		scopedWaiver("other", exceptions.Scope{}, "2027-01-01"),
	}
	waivers[len(waivers)-1].Rule = "other"
	found := []exceptions.Key{{RuleID: ruleOne}, {RuleID: "other"}, {RuleID: "absent"}}
	want := []exceptions.Assignment{{Disposition: exceptions.DispositionWaived, Ref: "a"}, {Disposition: exceptions.DispositionWaived, Ref: "other"}, {Disposition: exceptions.DispositionActive}}

	got := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: found, Waivers: waivers, Now: now})
	if !reflect.DeepEqual(got.Assignments, want) {
		t.Fatalf("unexpected assignments: %#v", got.Assignments)
	}

	if len(got.OrphanedWaivers) != 0 {
		t.Fatalf("matching waivers reported as orphaned: %v", got.OrphanedWaivers)
	}

	if len(got.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", got.Diagnostics)
	}

	slices.Reverse(waivers)

	reversed := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: found, Waivers: waivers, Now: now})
	if !reflect.DeepEqual(got, reversed) {
		t.Fatalf("input order changed result: %#v", reversed)
	}
}

func performanceNow() time.Time {
	return time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC)
}
