package e2e_test

import (
	"strings"
	"testing"
)

const (
	viewsFixtureDir   = "../fixtures/views"
	viewsProjectOld   = "concordia-fixture-views"
	viewsProject      = "e2e-views"
	viewDSL           = "docs/architecture/views/payments-container.dsl"
	viewMermaid       = "docs/architecture/views/payments-container.mmd"
	viewManifest      = "docs/architecture/views/payments-container.dsl.manifest.json"
	viewCALMFile      = "architecture/payments.calm.json"
	viewDiagramFile   = "docs/arch/payments.md"
	viewFreshnessRule = "VIEW-FRESH-001"
)

type viewSnapshot struct {
	dsl      string
	mermaid  string
	manifest string
}

func (r *repo) readViewSnapshot() viewSnapshot {
	r.t.Helper()

	return viewSnapshot{
		dsl:      r.read(viewDSL),
		mermaid:  r.read(viewMermaid),
		manifest: r.read(viewManifest),
	}
}

// The commands of docs/how-to/keep-diagrams-current.md on test/fixtures/views, against the real CBM and the real,
// pinned Structurizr CLI: validate, index, render --views, commit, check.
func TestViewsDocumentedCommands(t *testing.T) {
	requireE2E(t)

	repo := newRepo(t, repoSpec{source: viewsFixtureDir, oldName: viewsProjectOld, project: viewsProject, dirName: "views"})

	repo.mustCLI(0, "model", "validate")
	repo.mustCLI(0, "index")

	// Declare, render.
	res := repo.mustCLI(0, "render", "--views")
	snap := repo.readViewSnapshot()
	requireRenderedViews(t, res, snap)

	// Two runs on identical inputs write the same bytes.
	repo.mustCLI(0, "render", "--views")

	if repo.readViewSnapshot() != snap {
		t.Error("a second render changed a file")
	}

	// Commit, then check: check does not write a view file.
	repo.commitAll("docs: render the payments views")
	repo.mustCLI(0, "index")
	repo.mustCLI(0, "check")

	if repo.readViewSnapshot() != snap {
		t.Error("check changed a view file")
	}

	requirePostCommitRender(t, repo, snap)
}

func requireRenderedViews(t *testing.T, res cliResult, snap viewSnapshot) {
	t.Helper()

	for _, path := range []string{viewDSL, viewMermaid, viewManifest} {
		if !strings.Contains(res.stderr, "view written: "+path) {
			t.Errorf("render --views did not report %s: %s", path, res.stderr)
		}
	}

	if !strings.Contains(snap.dsl, `container gu_payments_system "payments-container"`) {
		t.Errorf("the Structurizr view is not named with the view ID:\n%s", snap.dsl)
	}

	if !strings.Contains(snap.mermaid, "Orders") {
		t.Errorf("the Mermaid export does not show the orders service:\n%s", snap.mermaid)
	}

	for _, want := range []string{`"id": "payments-container"`, `"version": "2025.11.09"`, `"confinement": "scrubbed-env"`, `"schema": "concordia-view-manifest/1"`} {
		if !strings.Contains(snap.manifest, want) {
			t.Errorf("the manifest lacks %s:\n%s", want, snap.manifest)
		}
	}
}

func requirePostCommitRender(t *testing.T, r *repo, snap viewSnapshot) {
	t.Helper()

	// Render again after the commit, limited to the view: the artifacts are the same bytes; only the revision in the
	// manifest is new.
	r.mustCLI(0, "render", "--views", "--view-id", "payments-container")

	if r.read(viewDSL) != snap.dsl || r.read(viewMermaid) != snap.mermaid {
		t.Error("a render after the commit changed an artifact")
	}

	if again := r.read(viewManifest); differingLines(snap.manifest, again) != 1 || !strings.Contains(again, `"revision"`) {
		t.Errorf("only the revision of the manifest should change after the commit:\n%s\n---\n%s", snap.manifest, again)
	}

	// An output path that is not valid stops the command before it writes a file (exit code 2).
	r.write(workspaceFile, strings.Replace(r.read(workspaceFile), "path: docs/architecture/views/payments-container.dsl", "path: build/concordia/structurizr/views/payments-container.dsl", 1))

	bad := r.gu("render", "--views")
	if bad.code != 2 || !strings.Contains(bad.stderr, "CO-DGM-002") {
		t.Errorf("an output path under projection.output: exit %d, stderr %s", bad.code, bad.stderr)
	}
}

// A view stays current while the architecture is the same, and goes stale when the architecture changes: render, commit,
// check passes; a CALM edit makes the freshness rule fail; a layout-only edit of a diagram leaves check passing.
func TestViewsFreshnessFollowsTheArchitectureNotTheLayout(t *testing.T) {
	requireE2E(t)

	repo := newRepo(t, repoSpec{source: viewsFixtureDir, oldName: viewsProjectOld, project: viewsProject + "-fresh", dirName: "views-fresh"})

	repo.mustCLI(0, "index")
	repo.mustCLI(0, "render", "--views")
	repo.commitAll("docs: render the payments views")
	repo.mustCLI(0, "index")

	requireViewsFresh(t, repo)

	calm := requireViewStaleAfterCALMEdit(t, repo)

	// Back to the committed architecture, then a layout-only edit of the authored diagram.
	repo.write(viewCALMFile, calm)
	requireViewFreshAfterLayoutEdit(t, repo)
}

func countFreshnessFindings(doc *checkDoc) int {
	count := 0

	for _, f := range doc.Findings {
		if f.RuleID == viewFreshnessRule {
			count++
		}
	}

	return count
}

func requireViewsFresh(t *testing.T, r *repo) {
	t.Helper()

	doc, res := r.checkJSON(nil)
	if res.code != 0 || countFreshnessFindings(doc) != 0 {
		t.Fatalf("check (%d, %d freshness findings): %s", res.code, countFreshnessFindings(doc), res.output())
	}
}

func requireViewStaleAfterCALMEdit(t *testing.T, r *repo) string {
	t.Helper()

	// The architecture changes: the protocol of a relationship in the scope of the view.
	calm := r.read(viewCALMFile)
	if !strings.Contains(calm, `"protocol": "TCP"`) {
		t.Fatalf("the CALM of the fixture has no TCP protocol:\n%s", calm)
	}

	r.write(viewCALMFile, strings.Replace(calm, `"protocol": "TCP"`, `"protocol": "HTTPS"`, 1))

	doc, res := r.checkJSON(nil)
	// The fixture view has severity warning, so the freshness findings are violations that do not set the exit code.
	if countFreshnessFindings(doc) == 0 {
		t.Fatalf("check after a CALM edit (%d): no %s finding: %s", res.code, viewFreshnessRule, res.output())
	}

	for _, f := range doc.Findings {
		if f.RuleID == viewFreshnessRule && f.Kind != "view-stale" {
			t.Errorf("freshness finding kind = %s, want view-stale", f.Kind)
		}
	}

	return calm
}

func requireViewFreshAfterLayoutEdit(t *testing.T, r *repo) {
	t.Helper()

	const (
		layoutFrom = "flowchart LR"
		layoutTo   = "flowchart TB"
	)

	source := r.read(viewDiagramFile)
	if !strings.Contains(source, layoutFrom) {
		t.Fatalf("%s has no %q:\n%s", viewDiagramFile, layoutFrom, source)
	}

	r.write(viewDiagramFile, strings.Replace(source, layoutFrom, layoutTo, 1))
	requireViewsFresh(t, r)
}

// differingLines counts the lines of a that are not in b at the same place. The texts must have the same number of lines.
func differingLines(a, b string) int {
	left, right := strings.Split(a, "\n"), strings.Split(b, "\n")
	if len(left) != len(right) {
		return len(left) + len(right)
	}

	count := 0

	for i := range left {
		if left[i] != right[i] {
			count++
		}
	}

	return count
}
