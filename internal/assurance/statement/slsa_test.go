package statement_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/assurance/statement"
	"github.com/inclaro/concordia/internal/redact"
)

func slsaStatement(t *testing.T, extra map[string]any) statement.Loaded {
	t.Helper()

	predicate := provenanceWithSecrets()

	for key, value := range extra {
		predicate[key] = value
	}

	details, _ := predicate["runDetails"].(map[string]any)
	metadata, _ := details["metadata"].(map[string]any)
	metadata["buildLevel"] = 3

	return mustParse(t, "build/attestations/shop.json", statementJSON(t, statement.PredicateSLSAProvenance, predicate,
		statement.Subject{Name: "registry.example/shop", Digest: map[string]string{"sha256": "aaa"}}))
}

func TestParseSLSAKeepsTheFourFactsAndTheVerification(t *testing.T) {
	t.Parallel()

	verification := statement.Verification{Signature: statement.SignatureVerified, ProducerID: "ci", Subject: statement.SubjectUnchecked}

	loaded := slsaStatement(t, nil)

	got, err := statement.ParseSLSA(&loaded.Statement, verification)
	if err != nil {
		t.Fatal(err)
	}

	assertSLSASubjects(t, got.Subjects)
	assertSLSADependencies(t, got.ResolvedDependencies)
	assertSLSAMetadata(t, &got, verification)
}

func assertSLSASubjects(t *testing.T, subjects []statement.Subject) {
	t.Helper()

	if len(subjects) != 1 || subjects[0].Digest["sha256"] != "aaa" {
		t.Errorf("subjects = %+v", subjects)
	}
}

func assertSLSADependencies(t *testing.T, deps []statement.ResourceDescriptor) {
	t.Helper()

	if len(deps) != 1 {
		t.Errorf("resolved dependencies = %+v", deps)

		return
	}

	dep := deps[0]
	if dep.Digest["gitCommit"] == "" || !strings.HasPrefix(dep.URI, "git+https://") {
		t.Errorf("resolved dependencies = %+v", deps)
	}
}

func assertSLSAMetadata(t *testing.T, got *statement.SLSA, verification statement.Verification) {
	t.Helper()

	expectEqual(t, "build type", got.BuildType, "https://actions.github.io/buildtypes/workflow/v1")
	expectEqual(t, "builder", got.BuilderID, "https://github.com/acme/shop/.github/workflows/build.yml@refs/heads/main")

	if !got.Time().Equal(time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)) || got.InvocationID != "run-1" {
		t.Errorf("time = %v, invocation = %q", got.Time(), got.InvocationID)
	}

	if got.Verification != verification || len(got.Missing) != 0 {
		t.Errorf("verification = %+v, missing = %v", got.Verification, got.Missing)
	}
}

func TestParseSLSAListsMissingRequiredFields(t *testing.T) {
	t.Parallel()

	loaded := mustParse(t, "x.json", statementJSON(t, statement.PredicateSLSAProvenance, map[string]any{"buildDefinition": map[string]any{}}))

	got, err := statement.ParseSLSA(&loaded.Statement, statement.Verification{})
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"buildDefinition.buildType", "runDetails.builder.id"}; !reflect.DeepEqual(got.Missing, want) {
		t.Errorf("missing = %v, want %v", got.Missing, want)
	}

	plan := mustParse(t, "y.json", statementJSON(t, statement.PredicatePlan, map[string]any{}))
	if _, err = statement.ParseSLSA(&plan.Statement, statement.Verification{}); err == nil {
		t.Error("a predicate of another type must be an error")
	}
}

// TestSLSALevelIsIgnored: a producer may state a level; Concordia neither reads nor shows it.
func TestSLSALevelIsIgnored(t *testing.T) {
	t.Parallel()

	loaded := slsaStatement(t, map[string]any{"slsaLevel": 3, "verificationSummary": map[string]any{"verifiedLevels": []any{"SLSA_BUILD_LEVEL_3"}}})

	got, err := statement.ParseSLSA(&loaded.Statement, statement.Verification{})
	if err != nil {
		t.Fatal(err)
	}

	assertNoLevelFields(t, reflect.TypeOf(got), "SLSA")
	assertNoLevelFields(t, reflect.TypeOf(got.ResolvedDependencies).Elem(), "ResourceDescriptor")

	persisted, err := statement.Persist(&loaded, redact.Default())
	if err != nil {
		t.Fatal(err)
	}

	out, err := json.Marshal(persisted.Predicate)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(strings.ToLower(string(out)), "level") {
		t.Errorf("the persisted provenance shows a level: %s", out)
	}

	// The producer's field is removed and the removal is recorded, not shown as a claim.
	if !hasRemovedLevelRecord(persisted.Redactions) {
		t.Errorf("no record of the removed level fields: %+v", persisted.Redactions)
	}
}

func assertNoLevelFields(t *testing.T, typ reflect.Type, name string) {
	t.Helper()

	for i := range typ.NumField() {
		if strings.Contains(strings.ToLower(typ.Field(i).Name), "level") {
			t.Errorf("%s has the field %s: Concordia claims no SLSA level", name, typ.Field(i).Name)
		}
	}
}

func hasRemovedLevelRecord(records []redact.Record) bool {
	removed := []string{"slsaLevel", "verificationSummary", "runDetails.metadata.buildLevel"}

	return slices.ContainsFunc(records, func(rec redact.Record) bool {
		return slices.Contains(removed, rec.Property)
	})
}

// levelKey finds the keys that state a SLSA level: `slsaLevel`, `slsa_level`, `slsa-build-level`, `buildLevel`.
var levelKey = regexp.MustCompile(`(?im)(?:"[^"\s]*(?:slsa[^"\s]*level|level[^"\s]*slsa|build[-_]?level)[^"\s]*"\s*:|^\s*[\w.-]*(?:slsa[\w.-]*level|level[\w.-]*slsa|build[-_]?level)[\w.-]*\s*:)`)

func TestLevelKeyScannerFindsLevels(t *testing.T) {
	t.Parallel()

	for _, text := range []string{`{"slsaLevel": 3}`, `{"x":{"buildLevel":"3"}}`, "slsa_level: 3", `{"slsa-build-level" : 2}`} {
		if !levelKey.MatchString(text) {
			t.Errorf("the scanner misses %q", text)
		}
	}

	for _, text := range []string{`{"level": "declared"}`, `{"evidenceLevel": "x"}`, "the rule says no SLSA level is claimed"} {
		if levelKey.MatchString(text) {
			t.Errorf("the scanner flags %q", text)
		}
	}
}

// TestNoOutputSchemaOrGoldenStatesASLSALevel scans every output schema and every golden file of the repository: no
// output carries a SLSA level (spec artifact-provenance, "no output field states a SLSA level").
func TestNoOutputSchemaOrGoldenStatesASLSALevel(t *testing.T) {
	t.Parallel()

	scanner := slsaLevelScanner{t: t, root: filepath.Join("..", "..", "..")}
	if err := filepath.WalkDir(scanner.root, scanner.visit); err != nil {
		t.Fatal(err)
	}

	if scanner.scanned < 10 {
		t.Fatalf("scanned %d files; the walk does not reach the schemas and goldens", scanner.scanned)
	}
}

type slsaLevelScanner struct {
	t       *testing.T
	root    string
	scanned int
}

func (s *slsaLevelScanner) visit(path string, entry fs.DirEntry, walkErr error) error {
	s.t.Helper()

	if walkErr != nil {
		return walkErr
	}

	rel, _ := filepath.Rel(s.root, path)
	rel = filepath.ToSlash(rel)

	if entry.IsDir() {
		return skipScanDir(rel)
	}

	if !isSchemaOrGolden(rel) {
		return nil
	}

	data, readErr := os.ReadFile(path)
	if readErr != nil {
		return readErr
	}

	s.scanned++

	if loc := levelKey.FindIndex(data); loc != nil {
		s.t.Errorf("%s states a SLSA level: %q", rel, data[loc[0]:loc[1]])
	}

	return nil
}

func skipScanDir(rel string) error {
	switch rel {
	case ".", "internal", "test":
		return nil
	}

	if strings.HasPrefix(rel, "internal/") || strings.HasPrefix(rel, "test/") {
		return nil
	}

	return filepath.SkipDir
}

func isSchemaOrGolden(rel string) bool {
	if strings.HasPrefix(rel, "test/golden/") {
		return true
	}

	return strings.HasPrefix(rel, "internal/") && strings.Contains(rel, "/schemas/") && strings.HasSuffix(rel, ".json")
}
