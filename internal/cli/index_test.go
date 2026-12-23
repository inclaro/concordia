package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/testutil"
	"github.com/inclaro/concordia/internal/workspace"
)

const indexWorkspaceYAML = `
apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata:
  name: demo
observation:
  projects:
    - name: demo
      root: .
      include: [services/**]
      exclude: [services/legacy/**]
  indexMode: fast
`

var indexFiles = []string{"services/a/x.ts", "services/a/y.ts", "services/legacy/Old.kt", "README.md"}

type indexCall struct {
	args map[string]any
	tool string
}

type indexCallLog struct {
	calls []indexCall
	mu    sync.Mutex
}

func (l *indexCallLog) add(tool string, args map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.calls = append(l.calls, indexCall{tool: tool, args: args})
}

func (l *indexCallLog) find(tool string) map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, c := range l.calls {
		if c.tool == tool {
			return c.args
		}
	}

	return nil
}

func indexGraph(project string) *testutil.FakeGraph {
	var nodes []testutil.FakeNode

	for i, f := range indexFiles {
		if f != "README.md" {
			nodes = append(nodes, testutil.FileNode(string(rune('0'+i)), f))
		}
	}

	return testutil.NewFakeGraph(project, nodes, nil)
}

func indexDeps(g *testutil.FakeGraph, log *indexCallLog) cli.Deps {
	client := observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
		if log != nil {
			log.add(tool, args)
		}

		if tool == "index_repository" {
			return map[string]any{"project": "demo", "status": "indexed"}, nil
		}

		return g.Handler(tool, args)
	}, "")

	return cli.Deps{
		NewClient:    func(*workspace.Workspace, *cli.Context) observation.Client { return client },
		NewGit:       func(string) workspace.GitPort { return &workspace.FakeGit{Rev: "abc123", Files: indexFiles} },
		PollInterval: time.Millisecond,
	}
}

func indexDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{"concordia.yaml": indexWorkspaceYAML})

	return dir
}

type coverageRecord struct {
	Project         string   `json:"project"`
	GraphGeneration string   `json:"graphGeneration"`
	SourceRevision  string   `json:"sourceRevision"`
	Excluded        []string `json:"excluded"`
	Files           struct {
		Ratio   float64 `json:"ratio"`
		Total   int     `json:"total"`
		Covered int     `json:"covered"`
	} `json:"files"`
}

func readCoverage(t *testing.T, dir string) coverageRecord {
	t.Helper()

	var rec coverageRecord
	if err := json.Unmarshal([]byte(readFile(t, dir, "build/concordia/coverage.json")), &rec); err != nil {
		t.Fatal(err)
	}

	return rec
}

// indexArgsMatch reports whether the call arguments hold every wanted value.
func indexArgsMatch(args, want map[string]any) bool {
	for key, value := range want {
		if args[key] != value {
			return false
		}
	}

	return true
}

// indexFilesCovered reports whether the coverage record counts the files.
func indexFilesCovered(rec *coverageRecord, total, covered int) bool {
	return rec.Files.Total == total && rec.Files.Covered == covered
}

func assertIndexCoverageRecord(t *testing.T, rec *coverageRecord) {
	t.Helper()

	if got := [2]string{rec.Project, rec.SourceRevision}; got != [2]string{"demo", "abc123"} {
		t.Errorf("record = %+v", rec)
	}

	if !regexp.MustCompile(`^cbm:demo:[0-9a-f]{16}$`).MatchString(rec.GraphGeneration) {
		t.Errorf("generation = %q", rec.GraphGeneration)
	}

	if !indexFilesCovered(rec, 3, 2) || math.Abs(rec.Files.Ratio-2.0/3.0) > 1e-9 {
		t.Errorf("files = %+v", rec.Files)
	}

	if !slices.Equal(rec.Excluded, []string{"services/legacy/Old.kt"}) {
		t.Errorf("excluded = %v", rec.Excluded)
	}
}

func TestIndexWritesTheCoverageFile(t *testing.T) {
	t.Parallel()

	dir := indexDir(t)
	log := &indexCallLog{}
	res := runWith(t, &runConfig{Dir: dir, Deps: indexDeps(indexGraph("demo"), log)}, "index", "--persist")

	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	args := log.find("index_repository")
	if !indexArgsMatch(args, map[string]any{"repo_path": filepath.Clean(dir), "mode": "fast", "name": "demo", "persistence": true}) {
		t.Errorf("index_repository args = %v", args)
	}

	rec := readCoverage(t, dir)
	assertIndexCoverageRecord(t, &rec)

	for _, want := range []string{"project: demo", "generation: cbm:demo:", "66.7%", "coverage file: build/concordia/coverage.json"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("stdout lacks %q: %q", want, res.Stdout)
		}
	}
}

// indexResultClient is a client whose index_repository answer lists the excluded and the partly parsed files.
func indexResultClient() observation.Client { //nolint:ireturn // the Client port is the point: tests replace it.
	return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
		if tool != "index_repository" {
			return indexGraph("demo").Handler(tool, args)
		}

		return map[string]any{
			"project": "demo", "status": "indexed",
			"excluded":          map[string]any{"dirs": []string{".git", "deploy"}, "count": 2},
			"not_indexed_files": map[string]any{"files": []map[string]string{{"path": "docs/context.png", "reason": "ignored-suffix"}}, "count": 1},
			"parse_partial":     map[string]any{"files": []map[string]string{{"path": "charts/api/templates/deployment.yaml", "error_ranges": "1-4"}}, "count": 1},
		}, nil
	}, "")
}

func TestIndexWritesTheIndexResultRecord(t *testing.T) {
	t.Parallel()

	dir := indexDir(t)
	deps := indexDeps(indexGraph("demo"), nil)
	client := indexResultClient()
	deps.NewClient = func(*workspace.Workspace, *cli.Context) observation.Client { return client }

	if res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index"); res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	var rec observation.IndexRecord
	if err := json.Unmarshal([]byte(readFile(t, dir, "build/concordia/index-result.json")), &rec); err != nil {
		t.Fatal(err)
	}

	got := [3]string{rec.Project, rec.GraphGeneration, rec.SourceRevision}
	if want := [3]string{"demo", readCoverage(t, dir).GraphGeneration, "abc123"}; got != want {
		t.Errorf("record = %+v", rec)
	}

	if !slices.Equal(rec.ExcludedDirs, []string{".git", "deploy"}) {
		t.Errorf("record = %+v", rec)
	}

	if len(rec.NotIndexedFiles) != 1 {
		t.Errorf("record = %+v", rec)
	}

	if len(rec.ParsePartial) != 1 || rec.ParsePartial[0].ErrorRanges != "1-4" {
		t.Errorf("record = %+v", rec)
	}
}

func TestIndexModeProjectIncludeExcludeOverrideTheWorkspace(t *testing.T) {
	t.Parallel()

	dir := indexDir(t)
	log := &indexCallLog{}
	res := runWith(t, &runConfig{Dir: dir, Deps: indexDeps(indexGraph("demo"), log)},
		"index", "--mode", "full", "--project", "demo", "--exclude", "nothing/**")

	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	args := log.find("index_repository")
	if !indexArgsMatch(args, map[string]any{"mode": "full", "name": "demo", "persistence": false}) {
		t.Errorf("index_repository args = %v", args)
	}

	rec := readCoverage(t, dir)
	if !indexFilesCovered(&rec, 3, 3) {
		t.Errorf("files = %+v", rec.Files)
	}
}

func TestIndexPollsUntilTheProjectIsReady(t *testing.T) {
	t.Parallel()

	graph := indexGraph("demo")
	graph.Status = "indexing"

	var (
		mu    sync.Mutex
		polls int
	)

	base := indexDeps(graph, nil)
	inner := base.NewClient(nil, nil)
	base.NewClient = func(*workspace.Workspace, *cli.Context) observation.Client {
		return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
			mu.Lock()
			defer mu.Unlock()

			if tool == "index_status" {
				polls++
				if polls == 3 {
					graph.Status = "ready"
				}
			}

			raw, err := inner.Call(context.Background(), tool, args)
			if err != nil {
				return nil, err
			}

			return raw, nil
		}, "")
	}

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: base}, "index")
	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	mu.Lock()
	defer mu.Unlock()

	if polls < 3 {
		t.Errorf("polls = %d, want at least 3", polls)
	}
}

func TestIndexProjectThatNeverGetsReadyGivesOBS002AfterTheTimeout(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": strings.Replace(indexWorkspaceYAML, "indexMode: fast", "indexMode: fast\n  indexTimeoutSeconds: 1", 1),
	})

	graph := indexGraph("demo")
	graph.Status = "indexing"

	res := runWith(t, &runConfig{Dir: dir, Deps: indexDeps(graph, nil)}, "index")
	if res.Code != 3 || !strings.Contains(res.Stderr, "CO-OBS-002") {
		t.Errorf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}
}

func TestIndexGraphAtAnotherRevisionGivesOBS008(t *testing.T) {
	t.Parallel()

	graph := indexGraph("demo")
	graph.HeadSHA = "old"

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: indexDeps(graph, nil)}, "index")
	if !strings.Contains(res.Stderr, "CO-OBS-008") || res.Code == 0 {
		t.Errorf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}
}

// Without git, the real git port reads the workspace as a plain directory: every file of every subdirectory
// counts, and the coverage file has no source revision.
func TestIndexWithoutGitReadsAllFilesOfThePlainDirectory(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	dir := indexDir(t)
	testutil.WriteTree(t, dir, map[string]string{
		"services/a/x.ts": "x", "services/a/y.ts": "y", "services/a/deep/z/q.ts": "q", "services/legacy/Old.kt": "k", "README.md": "r",
	})

	deps := indexDeps(indexGraph("demo"), nil)
	deps.NewGit = nil

	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index")
	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	rec := readCoverage(t, dir)
	if rec.SourceRevision != "" || !indexFilesCovered(&rec, 4, 2) {
		t.Errorf("record = %+v", rec)
	}

	if !strings.Contains(readFile(t, dir, "build/concordia/coverage.json"), `"services/a/deep/z/q.ts"`) {
		t.Error("the coverage file lacks the file of the nested directory")
	}
}

func TestIndexPersistMeasuresTheExplicitRepository(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	dir := indexDir(t)
	testutil.WriteTree(t, dir, map[string]string{"services/workspace.ts": "workspace"})
	repo := t.TempDir()
	testutil.WriteTree(t, repo, map[string]string{"services/a/x.ts": "x", "services/a/y.ts": "y"})

	deps := indexDeps(indexGraph("demo"), nil)
	deps.NewGit = nil

	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index", "--persist", repo)
	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	rec := readCoverage(t, dir)
	if rec.SourceRevision != "" || !indexFilesCovered(&rec, 2, 2) {
		t.Errorf("record = %+v", rec)
	}
}

func TestIndexIncompatibleCbmVersionGivesOBS004(t *testing.T) {
	t.Parallel()

	deps := cli.Deps{NewClient: func(*workspace.Workspace, *cli.Context) observation.Client {
		return observation.NewFakeClient(func(string, map[string]any) (any, error) { return map[string]any{}, nil }, "1.2.0")
	}}

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: deps}, "index")
	if res.Code != 5 || !strings.Contains(res.Stderr, "CO-OBS-004") {
		t.Errorf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}
}

func TestIndexFormatJSONPrintsASummary(t *testing.T) {
	t.Parallel()

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: indexDeps(indexGraph("demo"), nil)}, "index", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	var summary struct {
		Project string `json:"project"`
		Files   struct {
			Total int `json:"total"`
		} `json:"files"`
	}

	if err := json.Unmarshal([]byte(res.Stdout), &summary); err != nil {
		t.Fatalf("stdout is not JSON: %v: %q", err, res.Stdout)
	}

	if summary.Project != "demo" || summary.Files.Total != 3 {
		t.Errorf("summary = %+v", summary)
	}
}

func TestIndexUnknownProjectIsAUsageError(t *testing.T) {
	t.Parallel()

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: indexDeps(indexGraph("demo"), nil)}, "index", "--project", "other")
	if res.Code != 2 || !strings.Contains(res.Stderr, "CO-WRK-010") {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}
}

// indexMultiProjectDeps is a workspace of two projects whose second project has no cross-repo support. It gives
// the workspace directory, the dependencies, and the log of the calls.
func indexMultiProjectDeps(t *testing.T) (string, cli.Deps, *indexCallLog) {
	t.Helper()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{"concordia.yaml": strings.Replace(indexWorkspaceYAML, "  indexMode: fast", "    - name: pay\n      root: pay\n  indexMode: fast", 1)})

	log := &indexCallLog{}
	graphs := []*testutil.FakeGraph{indexGraph("demo"), indexGraph("pay")}
	multi := testutil.MultiHandler(graphs...)
	client := observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
		log.add(tool, args)

		if tool != "index_repository" {
			return multi(tool, args)
		}

		if args["mode"] == "cross-repo-intelligence" && args["name"] == "pay" {
			return map[string]any{"status": "error", "hint": "no cross-repo support"}, nil
		}

		return map[string]any{"status": "indexed"}, nil
	}, "")

	deps := indexDeps(graphs[0], nil)
	deps.NewClient = func(*workspace.Workspace, *cli.Context) observation.Client { return client }

	return dir, deps, log
}

// indexCrossRepoTargets gives the target projects of each cross-repo indexing call, in call order.
func indexCrossRepoTargets(log *indexCallLog) []string {
	var targets []string

	for _, c := range log.calls {
		if c.tool != "index_repository" || c.args["mode"] != "cross-repo-intelligence" {
			continue
		}

		list, _ := c.args["target_projects"].([]string)
		targets = append(targets, strings.Join(list, ","))
	}

	return targets
}

func assertMultiProjectSummaries(t *testing.T, stdout string) {
	t.Helper()

	var summaries []map[string]any
	if err := json.Unmarshal([]byte(stdout), &summaries); err != nil || len(summaries) != 2 {
		t.Fatalf("summaries = %v, %v (%q)", summaries, err, stdout)
	}

	if summaries[0]["coverageFile"] != "build/concordia/coverage.json" || summaries[1]["coverageFile"] != "build/concordia/coverage-pay.json" {
		t.Errorf("summaries = %v", summaries)
	}
}

func TestIndexProjectsIndexesEachProjectAndMatchesAcrossProjects(t *testing.T) {
	t.Parallel()

	dir, deps, log := indexMultiProjectDeps(t)

	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	assertMultiProjectSummaries(t, res.Stdout)

	if cross := indexCrossRepoTargets(log); !slices.Equal(cross, []string{"pay", "demo"}) {
		t.Errorf("cross calls = %v", cross)
	}

	if !stderrNames(res.Stderr, "CO-OBS-014", "pay") {
		t.Errorf("stderr = %q", res.Stderr)
	}

	if rec := readFile(t, dir, "build/concordia/coverage-pay.json"); !strings.Contains(rec, `"project": "pay"`) {
		t.Errorf("pay coverage = %s", rec)
	}
}

func (l *indexCallLog) countIndexRepo() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	total := 0

	for _, c := range l.calls {
		if c.tool == "index_repository" {
			total++
		}
	}

	return total
}

func (l *indexCallLog) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.calls = nil
}

type indexCacheFixture struct {
	dir     string
	graph   *testutil.FakeGraph
	git     *workspace.FakeGit
	log     *indexCallLog
	version string
}

func newIndexCacheFixture(t *testing.T) *indexCacheFixture {
	t.Helper()

	return &indexCacheFixture{
		dir:   indexDir(t),
		graph: indexGraph("demo"),
		git:   &workspace.FakeGit{Rev: "rev1", Tree: "tree1", Files: indexFiles},
		log:   &indexCallLog{},
	}
}

func (f *indexCacheFixture) deps() cli.Deps {
	return cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client {
			return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
				f.log.add(tool, args)

				if tool == "index_repository" {
					return map[string]any{
						"project": "demo", "status": "indexed",
						"excluded":          map[string]any{"dirs": []string{".git", "deploy"}, "count": 2},
						"not_indexed_files": map[string]any{"files": []map[string]string{{"path": "docs/logo.png", "reason": "ignored-suffix"}}, "count": 1},
						"parse_partial":     map[string]any{"files": []map[string]string{{"path": "charts/app.yaml", "error_ranges": "1-3"}}, "count": 1},
					}, nil
				}

				return f.graph.Handler(tool, args)
			}, f.version)
		},
		NewGit:       func(string) workspace.GitPort { return f.git },
		PollInterval: time.Millisecond,
	}
}

func (f *indexCacheFixture) run(t *testing.T, args ...string) {
	t.Helper()

	res := runWith(t, &runConfig{Dir: f.dir, Deps: f.deps()}, append([]string{"index"}, args...)...)
	if res.Code != 0 {
		t.Fatalf("index %v exit code = %d, stderr = %q", args, res.Code, res.Stderr)
	}
}

func readIndexRecord(t *testing.T, dir string) observation.IndexRecord {
	t.Helper()

	var rec observation.IndexRecord
	if err := json.Unmarshal([]byte(readFile(t, dir, "build/concordia/index-result.json")), &rec); err != nil {
		t.Fatal(err)
	}

	return rec
}

func hasReusedIndexEvidence(rec *observation.IndexRecord) bool {
	return slices.Equal(rec.ExcludedDirs, []string{".git", "deploy"}) &&
		len(rec.NotIndexedFiles) == 1 &&
		len(rec.ParsePartial) == 1
}

func TestIndexCacheHitReusesResultAndRefreshesRecords(t *testing.T) {
	t.Parallel()

	fix := newIndexCacheFixture(t)
	fix.graph.HeadSHA = "rev1"
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 1 {
		t.Fatalf("first run index_repository calls = %d, want 1", got)
	}

	firstCov := readCoverage(t, fix.dir)
	fix.log.reset()
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 0 {
		t.Fatalf("second run index_repository calls = %d, want 0", got)
	}

	cov := readCoverage(t, fix.dir)
	if cov.SourceRevision != "rev1" || cov.GraphGeneration != firstCov.GraphGeneration {
		t.Errorf("refreshed coverage = %+v, want rev1 and %s", cov, firstCov.GraphGeneration)
	}

	rec := readIndexRecord(t, fix.dir)
	if !hasReusedIndexEvidence(&rec) {
		t.Errorf("reused index record = %+v", rec)
	}
}

func TestIndexCacheHitWhenOnlyBaselineChangedBetweenCommits(t *testing.T) {
	t.Parallel()

	fix := newIndexCacheFixture(t)
	fix.graph.HeadSHA = "rev1"
	fix.run(t)

	firstCov := readCoverage(t, fix.dir)
	fix.log.reset()

	fix.git.Rev = "rev2"
	fix.git.Tree = "tree2"
	fix.git.DiffBetween = map[string][]string{"rev1..rev2": {"exceptions/concordia.baseline.json"}}
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 0 {
		t.Fatalf("second run index_repository calls = %d, want 0", got)
	}

	cov := readCoverage(t, fix.dir)
	if cov.SourceRevision != "rev2" || cov.GraphGeneration != firstCov.GraphGeneration {
		t.Errorf("coverage = %+v, want rev2 and %s", cov, firstCov.GraphGeneration)
	}

	rec := readIndexRecord(t, fix.dir)
	if rec.SourceRevision != "rev2" || rec.GraphGeneration != cov.GraphGeneration {
		t.Errorf("index record = %+v, want rev2 and %s", rec, cov.GraphGeneration)
	}

	fix.log.reset()
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 0 {
		t.Fatalf("third run index_repository calls = %d, want 0", got)
	}
}

func TestIndexCacheHitOnEmptyCommitWithoutUpdatingGraphHead(t *testing.T) {
	t.Parallel()

	fix := newIndexCacheFixture(t)
	fix.graph.HeadSHA = "rev1"
	fix.run(t)

	firstCov := readCoverage(t, fix.dir)
	fix.log.reset()

	fix.git.Rev = "rev2"
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 0 {
		t.Fatalf("second run index_repository calls = %d, want 0", got)
	}

	cov := readCoverage(t, fix.dir)
	if cov.SourceRevision != "rev2" || cov.GraphGeneration != firstCov.GraphGeneration {
		t.Errorf("coverage = %+v, want rev2 and %s", cov, firstCov.GraphGeneration)
	}

	rec := readIndexRecord(t, fix.dir)
	if rec.SourceRevision != "rev2" || rec.GraphGeneration != cov.GraphGeneration {
		t.Errorf("index record = %+v, want rev2 and %s", rec, cov.GraphGeneration)
	}

	fix.log.reset()
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 0 {
		t.Fatalf("third run index_repository calls = %d, want 0", got)
	}
}

func isCrossIndexFor(tool string, args map[string]any, name string) bool {
	return tool == "index_repository" && args["mode"] == "cross-repo-intelligence" && args["name"] == name
}

func newRetryCrossIndexDeps(log *indexCallLog, failPayCross *bool) cli.Deps {
	graphs := []*testutil.FakeGraph{indexGraph("demo"), indexGraph("pay")}
	multi := testutil.MultiHandler(graphs...)
	git := &workspace.FakeGit{Rev: "abc123", Tree: "tree1", Files: indexFiles}

	return cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client {
			return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
				log.add(tool, args)

				if tool != "index_repository" {
					return multi(tool, args)
				}

				if isCrossIndexFor(tool, args, "pay") && *failPayCross {
					return nil, errors.New("transient cross-index failure")
				}

				return map[string]any{"status": "indexed"}, nil
			}, "")
		},
		NewGit:       func(string) workspace.GitPort { return git },
		PollInterval: time.Millisecond,
	}
}

func TestIndexCacheMultiProjectRetriesFailedCrossIndex(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": strings.Replace(indexWorkspaceYAML, "  indexMode: fast", "    - name: pay\n      root: pay\n  indexMode: fast", 1),
	})

	log := &indexCallLog{}
	failPayCross := true
	deps := newRetryCrossIndexDeps(log, &failPayCross)

	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index")
	if res.Code != 0 || !strings.Contains(res.Stderr, "CO-OBS-014") {
		t.Fatalf("first run exit=%d stderr=%q, want 0 with CO-OBS-014", res.Code, res.Stderr)
	}

	failPayCross = false

	log.reset()

	res = runWith(t, &runConfig{Dir: dir, Deps: deps}, "index")
	if res.Code != 0 {
		t.Fatalf("second run exit=%d stderr=%q", res.Code, res.Stderr)
	}

	if reindexed := indexNonCrossProjects(log); len(reindexed) != 0 {
		t.Errorf("second run normal re-indexes = %v, want none", reindexed)
	}

	if cross := indexCrossRepoTargets(log); !slices.Equal(cross, []string{"demo"}) {
		t.Errorf("second run cross calls = %v, want [demo]", cross)
	}

	log.reset()

	res = runWith(t, &runConfig{Dir: dir, Deps: deps}, "index")
	if res.Code != 0 {
		t.Fatalf("third run exit=%d stderr=%q", res.Code, res.Stderr)
	}

	if got := log.countIndexRepo(); got != 0 {
		t.Errorf("third run index_repository calls = %d, want 0", got)
	}
}

func mutatingIndexDeps(fix *indexCacheFixture, onIndex func()) cli.Deps {
	return cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client {
			return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
				fix.log.add(tool, args)

				if tool == "index_repository" {
					onIndex()

					return map[string]any{"status": "indexed"}, nil
				}

				return fix.graph.Handler(tool, args)
			}, "")
		},
		NewGit:       func(string) workspace.GitPort { return fix.git },
		PollInterval: time.Millisecond,
	}
}

func assertNoCacheFile(t *testing.T, dir string) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(dir, "build", "concordia", "index-cache.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache file err = %v, want ErrNotExist", err)
	}
}

func TestIndexCacheSkipsSaveWhenTreeChangesDuringIndex(t *testing.T) {
	t.Parallel()

	t.Run("dirty before index then cleared", func(t *testing.T) {
		t.Parallel()

		fix := newIndexCacheFixture(t)
		fix.graph.HeadSHA = "rev1"
		fix.git.Dirty = []string{"services/a/x.ts"}

		deps := mutatingIndexDeps(fix, func() { fix.git.Dirty = nil })
		if res := runWith(t, &runConfig{Dir: fix.dir, Deps: deps}, "index"); res.Code != 0 {
			t.Fatalf("first run exit=%d stderr=%q", res.Code, res.Stderr)
		}

		assertNoCacheFile(t, fix.dir)
		fix.log.reset()

		if res := runWith(t, &runConfig{Dir: fix.dir, Deps: deps}, "index"); res.Code != 0 {
			t.Fatalf("second run exit=%d stderr=%q", res.Code, res.Stderr)
		}

		if got := fix.log.countIndexRepo(); got != 1 {
			t.Errorf("second run index_repository calls = %d, want 1", got)
		}
	})

	t.Run("tree hash changes during index", func(t *testing.T) {
		t.Parallel()

		fix := newIndexCacheFixture(t)
		fix.graph.HeadSHA = "rev1"

		deps := mutatingIndexDeps(fix, func() { fix.git.Tree = "tree2" })
		if res := runWith(t, &runConfig{Dir: fix.dir, Deps: deps}, "index"); res.Code != 0 {
			t.Fatalf("first run exit=%d stderr=%q", res.Code, res.Stderr)
		}

		assertNoCacheFile(t, fix.dir)
	})
}

func TestIndexCacheMissWhenControlFileIsIndexed(t *testing.T) {
	t.Parallel()

	fix := newIndexCacheFixture(t)
	fix.graph.HeadSHA = "rev1"
	fix.graph.Nodes = append(fix.graph.Nodes, testutil.FileNode("9", "exceptions/concordia.baseline.json"))
	fix.run(t)
	fix.log.reset()

	fix.git.Rev = "rev2"
	fix.git.Tree = "tree2"
	fix.git.DiffBetween = map[string][]string{"rev1..rev2": {"exceptions/concordia.baseline.json"}}
	fix.graph.HeadSHA = "rev2"
	fix.run(t)

	if got := fix.log.countIndexRepo(); got != 1 {
		t.Fatalf("index_repository calls = %d, want 1", got)
	}
}

func TestIndexCacheMissCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		mutate func(*indexCacheFixture)
		name   string
		args   []string
	}{
		{
			name: "source file change",
			mutate: func(f *indexCacheFixture) {
				f.git.Rev = "rev2"
				f.git.Tree = "tree2"
				f.git.DiffBetween = map[string][]string{"rev1..rev2": {"services/a/x.ts"}}
				f.graph.HeadSHA = "rev2"
			},
		},
		{
			name:   "dirty working tree",
			mutate: func(f *indexCacheFixture) { f.git.Dirty = []string{"services/a/x.ts"} },
		},
		{
			name:   "mode change",
			mutate: func(*indexCacheFixture) {},
			args:   []string{"--mode", "full"},
		},
		{
			name:   "force flag",
			mutate: func(*indexCacheFixture) {},
			args:   []string{"--force"},
		},
		{
			name:   "persist flag",
			mutate: func(*indexCacheFixture) {},
			args:   []string{"--persist"},
		},
		{
			name:   "cbm version change",
			mutate: func(f *indexCacheFixture) { f.version = "0.12.2" },
		},
		{
			name:   "structure digest mismatch",
			mutate: func(f *indexCacheFixture) { f.graph.NodeBump = 1 },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fix := newIndexCacheFixture(t)
			fix.graph.HeadSHA = "rev1"
			fix.run(t)
			fix.log.reset()

			tc.mutate(fix)
			fix.run(t, tc.args...)

			if got := fix.log.countIndexRepo(); got != 1 {
				t.Errorf("index_repository calls = %d, want 1", got)
			}
		})
	}
}

func TestIndexCacheMultiProjectSkipsCrossIndexWhenAllHit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": strings.Replace(indexWorkspaceYAML, "  indexMode: fast", "    - name: pay\n      root: pay\n  indexMode: fast", 1),
	})

	log := &indexCallLog{}
	graphs := []*testutil.FakeGraph{indexGraph("demo"), indexGraph("pay")}
	multi := testutil.MultiHandler(graphs...)
	git := &workspace.FakeGit{Rev: "abc123", Tree: "tree1", Files: indexFiles}
	deps := cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client {
			return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
				log.add(tool, args)

				if tool == "index_repository" {
					return map[string]any{"status": "indexed"}, nil
				}

				return multi(tool, args)
			}, "")
		},
		NewGit:       func(string) workspace.GitPort { return git },
		PollInterval: time.Millisecond,
	}

	if res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index"); res.Code != 0 {
		t.Fatalf("first run exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	log.reset()

	if res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index"); res.Code != 0 {
		t.Fatalf("second run exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	if got := log.countIndexRepo(); got != 0 {
		t.Errorf("all-hit index_repository calls = %d, want 0", got)
	}

	// Changing one project's structure digest re-indexes only that project and re-runs cross-index.
	graphs[1].NodeBump = 1

	log.reset()

	if res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "index"); res.Code != 0 {
		t.Fatalf("third run exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	if reindexed := indexNonCrossProjects(log); !slices.Equal(reindexed, []string{"pay"}) {
		t.Errorf("re-indexed projects = %v, want [pay]", reindexed)
	}

	if cross := indexCrossRepoTargets(log); !slices.Equal(cross, []string{"pay", "demo"}) {
		t.Errorf("cross calls = %v, want [pay demo]", cross)
	}
}

func indexNonCrossProjects(log *indexCallLog) []string {
	var names []string

	for _, c := range log.calls {
		if c.tool == "index_repository" && c.args["mode"] != "cross-repo-intelligence" {
			name, _ := c.args["name"].(string)
			names = append(names, name)
		}
	}

	return names
}

type twoCommitSubdirRepo struct {
	git   *workspace.CliGit
	rev1  string
	rev2  string
	tree1 string
	tree2 string
}

func makeTwoCommitSubdirRepo(t *testing.T) twoCommitSubdirRepo {
	t.Helper()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{"ws/a.txt": "1", "ws/b.txt": "1", "other.txt": "o"})
	testutil.Git(t, dir, "init", "-q")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "c1")

	g := workspace.NewCliGit(filepath.Join(dir, "ws"))

	rev1, err := g.Revision(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	tree1, err := g.TreeHash(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "ws", "a.txt"), []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}

	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "c2")

	rev2, err := g.Revision(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	tree2, err := g.TreeHash(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return twoCommitSubdirRepo{git: g, rev1: rev1, rev2: rev2, tree1: tree1, tree2: tree2}
}

func assertEmptyRepoTree(t *testing.T) {
	t.Helper()

	emptyDir := t.TempDir()
	testutil.Git(t, emptyDir, "init", "-q")

	emptyTree, err := workspace.NewCliGit(emptyDir).TreeHash(t.Context())
	if err != nil {
		t.Fatalf("empty repo tree err = %v", err)
	}

	if emptyTree != "" {
		t.Fatalf("empty repo tree = %q, want empty", emptyTree)
	}
}

func assertDistinctTreeHashes(t *testing.T, tree1, tree2 string) {
	t.Helper()

	sha40 := regexp.MustCompile(`^[0-9a-f]{40}$`)
	if !sha40.MatchString(tree1) {
		t.Fatalf("tree1 = %q, want 40-hex SHA", tree1)
	}

	if !sha40.MatchString(tree2) {
		t.Fatalf("tree2 = %q, want 40-hex SHA", tree2)
	}

	if tree2 == tree1 {
		t.Fatalf("tree2 == tree1 (%q)", tree1)
	}
}

func TestGitIndexTreeHelpers(t *testing.T) {
	t.Parallel()

	assertEmptyRepoTree(t)

	repo := makeTwoCommitSubdirRepo(t)
	assertDistinctTreeHashes(t, repo.tree1, repo.tree2)

	diff, err := repo.git.DiffFilesBetween(t.Context(), repo.rev1, repo.rev2)
	if err != nil || !slices.Equal(diff, []string{"a.txt"}) {
		t.Fatalf("diff = %v, err = %v; want [a.txt]", diff, err)
	}

	same, err := repo.git.DiffFilesBetween(t.Context(), repo.rev2, repo.rev2)
	if err != nil || len(same) != 0 {
		t.Fatalf("same diff = %v, err = %v; want empty", same, err)
	}

	if _, err := repo.git.DiffFilesBetween(t.Context(), "--bad", repo.rev2); err == nil {
		t.Error("option-like fromRev returned nil error")
	}
}
