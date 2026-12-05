package main

import "context"

const (
	// adrFixtureDir and adrOutputFile are relative to the module root.
	adrFixtureDir  = "test/fixtures/adr"
	adrOutputFile  = "test/fixtures/cbm-recordings/adr.json"
	adrCommitTitle = "adr fixture"
	// adrProject is the CBM project name of the decision recording.
	adrProject = "concordia-fixture-adr"
)

// recordADR records the decision fixture (test/fixtures/adr): the index call, the adapter (freeze, file list, all
// edges, the `ADR` nodes), the whole-graph probe, and the `index` and `check` commands of the workspace. The
// recording holds the `ADR` nodes and `SUPERSEDES` edges of the decision files and the supersession variants (O12).
func recordADR(ctx context.Context, root string) error {
	return recordFixture(ctx, root, &fixtureSpec{
		fixture: adrFixtureDir, project: adrProject, message: adrCommitTitle,
		output: adrOutputFile, record: recordAdapterCommands,
	})
}
