package export

import (
	"maps"
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/bundle"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/testutil"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestBundleHoldsAndReferencesLocalFlows(t *testing.T) {
	t.Parallel()

	const (
		flowPath = "flows/checkout.flow.json"
		flowText = `{"unique-id":"checkout-flow","name":"Checkout","description":"d","transitions":[]}`
	)

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml":                  "apiVersion: concordia.io/v1alpha1\nkind: Workspace\n",
		"architecture/commerce.calm.json": "{}",
		flowPath:                          flowText,
	})

	run := testutil.ADRRun(false)
	run.Inputs.Workspace = conformance.InputRef{Path: "concordia.yaml", Digest: digest.OfBytes([]byte("workspace"))}
	run.Inputs.Policies = []conformance.InputRef{}
	run.Inputs.Decisions = nil
	run.Inputs.Flows = []conformance.InputRef{{Path: flowPath, Digest: digest.OfBytes([]byte(flowText))}}

	byPath := map[string][]byte{}
	if err := (&bundleFiles{wsp: &workspace.Workspace{Root: dir}, run: run, byPath: byPath}).addInputs(run); err != nil {
		t.Fatal(err)
	}

	got, ok := byPath["inputs/"+flowPath]
	if !ok {
		t.Fatalf("bundle missing %s: %v", flowPath, slices.Sorted(maps.Keys(byPath)))
	}

	if digest.OfBytes(got) != run.Inputs.Flows[0].Digest {
		t.Errorf("flow digest = %s, want %s", digest.OfBytes(got), run.Inputs.Flows[0].Digest)
	}

	refs := bundleReferences(run, &Options{}, []bundle.Entry{{Path: "inputs/" + flowPath, Data: got}})
	if !slices.ContainsFunc(refs, func(r bundle.Reference) bool {
		return r.Kind == "flow" && r.Availability == bundle.Included && r.Digest == run.Inputs.Flows[0].Digest
	}) {
		t.Errorf("bundle references missing included flow: %+v", refs)
	}
}
