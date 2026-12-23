package e2e_test

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/jsonschema"
)

var (
	shaValue   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	generation = regexp.MustCompile(`^(cbm:[^:]+:)[0-9a-f]{16}$`)
	gitSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	shaInText  = regexp.MustCompile(`sha256:[0-9a-f]{64}`)
	stepPrefix = regexp.MustCompile(`^\d\d-`)
)

func readGolden(t tester, p string) string {
	t.Helper()

	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// goldenComparison is one golden file and the Go output to compare against it.
type goldenComparison struct {
	name   string
	golden string
	got    string
}

// namedContent is a named text payload (golden or generated) parsed during comparison.
type namedContent struct {
	name string
	text string
}

// goldenComparer compares one golden file with the file of the Go tool.
type goldenComparer func(t tester, cmp goldenComparison)

// goldenSuffixComparers picks the comparison by the end of the file name; the first match wins.
var goldenSuffixComparers = []struct {
	compare goldenComparer
	suffix  string
}{
	{compareSARIF, ".sarif"},
	{compareJUnit, ".xml"},
	{compareDSL, ".dsl"},
	{compareJSON, ".json"},
	{compareYAML, ".yaml"},
	{compareLock, ".lock"},
}

// goldenUnchecked tells whether a golden file is not compared on purpose.
func goldenUnchecked(base string) bool {
	switch {
	case strings.HasSuffix(base, ".github_workflows_concordia.yml"),
		strings.HasSuffix(base, ".gitlab_concordia.gitlab-ci.yml"),
		base == "ci_concordia.sh":
		// The CI templates changed on purpose (Go in place of Node.js): compare only that the file exists.
		return true
	case base == "bindings_concordia.bindings.yaml":
		// The TypeScript starter file lacked apiVersion and kind and failed its own schema: the Go file is valid on purpose.
		return true
	}

	return false
}

// goldenResultJSON tells whether a golden file is JSON with the volatile keys and the digests to normalize.
func goldenResultJSON(base string) bool {
	switch base {
	case "build_concordia_results.json", "build_concordia_coverage.json", "manifest.json":
		return true
	}

	return strings.HasSuffix(base, "exceptions_concordia.baseline.json")
}

// compareFile compares one golden file with the file of the Go tool. cmp.name is
// "NN-<path with / replaced by _>".
func compareFile(t tester, cmp goldenComparison) {
	t.Helper()

	base := stepPrefix.ReplaceAllString(cmp.name, "")

	if goldenUnchecked(base) {
		return
	}

	if goldenResultJSON(base) {
		compareResultJSON(t, cmp)

		return
	}

	for _, entry := range goldenSuffixComparers {
		if strings.HasSuffix(base, entry.suffix) {
			entry.compare(t, cmp)

			return
		}
	}

	if cmp.golden != cmp.got {
		t.Errorf("%s: text differs\n--- golden\n%s\n--- go\n%s", cmp.name, cmp.golden, cmp.got)
	}
}

func compareDSL(t tester, cmp goldenComparison) {
	t.Helper()

	if a, b := shaInText.ReplaceAllString(cmp.golden, "sha256:X"), shaInText.ReplaceAllString(cmp.got, "sha256:X"); a != b {
		t.Errorf("%s: DSL text differs\n--- golden\n%s\n--- go\n%s", cmp.name, a, b)
	}
}

// normalize replaces the values that depend on the exact bytes of the repository:
// every sha256 digest becomes "sha256:X", the hash of a graph generation becomes
// "X" and a git commit id becomes "git:X". The golden files were recorded before
// the rename, so their repository trees (and so their commit ids and CBM
// generations) and their GU- fingerprints differ from the Go run.
// An array of objects with a "fingerprint" key is sorted after the replacement,
// because the tool sorts findings by fingerprint and the hash values differ.
func normalize(v any) any {
	switch value := v.(type) {
	case map[string]any:
		return normalizeMap(value)
	case []any:
		return normalizeList(value)
	case string:
		return normalizeString(value)
	default:
		return v
	}
}

func normalizeMap(value map[string]any) map[string]any {
	out := make(map[string]any, len(value))
	for k, item := range value {
		out[k] = normalize(item)
	}

	return out
}

func normalizeList(value []any) []any {
	out := make([]any, len(value))
	for i, item := range value {
		out[i] = normalize(item)
	}

	if slices.ContainsFunc(out, hasFingerprint) {
		slices.SortFunc(out, func(a, b any) int { return strings.Compare(compactJSON(a), compactJSON(b)) })
	}

	return out
}

func normalizeString(value string) string {
	switch {
	case shaValue.MatchString(value):
		return "sha256:X"
	case gitSHA.MatchString(value):
		return "git:X"
	default:
		return generation.ReplaceAllString(value, "${1}X")
	}
}

type diffCursor struct {
	left  any
	right any
	path  string
}

// firstDiff gives a description of the first difference of two parsed values, or an empty string.
func (c diffCursor) firstDiff() string {
	if reflect.DeepEqual(c.left, c.right) {
		return ""
	}

	if d := c.firstNestedDiff(); d != "" {
		return d
	}

	return fmt.Sprintf("%s: golden %s, Go output %s", c.path, shorten(compactJSON(c.left)), shorten(compactJSON(c.right)))
}

// firstNestedDiff looks into two objects or two lists of the same kind for the first difference.
func (c diffCursor) firstNestedDiff() string {
	switch left := c.left.(type) {
	case map[string]any:
		if right, ok := c.right.(map[string]any); ok {
			return (mapDiff{path: c.path, left: left, right: right}).firstDiff()
		}
	case []any:
		if right, ok := c.right.([]any); ok {
			return (listDiff{path: c.path, left: left, right: right}).firstDiff()
		}
	}

	return ""
}

type mapDiff struct {
	left  map[string]any
	right map[string]any
	path  string
}

func (m mapDiff) firstDiff() string {
	if d := m.firstLeftDiff(); d != "" {
		return d
	}

	return m.firstExtraRightKey()
}

func (m mapDiff) firstLeftDiff() string {
	for _, k := range slices.Sorted(maps.Keys(m.left)) {
		if d := m.firstKeyDiff(k); d != "" {
			return d
		}
	}

	return ""
}

func (m mapDiff) firstExtraRightKey() string {
	for _, k := range slices.Sorted(maps.Keys(m.right)) {
		if _, present := m.left[k]; !present {
			return fmt.Sprintf("%s.%s: only in Go output", m.path, k)
		}
	}

	return ""
}

// firstKeyDiff compares the value of one key of the golden object with the one of the Go object.
func (m mapDiff) firstKeyDiff(key string) string {
	other, present := m.right[key]
	if !present {
		return fmt.Sprintf("%s.%s: only in golden", m.path, key)
	}

	return (diffCursor{path: m.path + "." + key, left: m.left[key], right: other}).firstDiff()
}

type listDiff struct {
	path  string
	left  []any
	right []any
}

func (l listDiff) firstDiff() string {
	for i := range min(len(l.left), len(l.right)) {
		if d := (diffCursor{path: fmt.Sprintf("%s[%d]", l.path, i), left: l.left[i], right: l.right[i]}).firstDiff(); d != "" {
			return d
		}
	}

	if len(l.left) != len(l.right) {
		return fmt.Sprintf("%s: golden has %d items, Go output has %d", l.path, len(l.left), len(l.right))
	}

	return ""
}

func hasFingerprint(v any) bool {
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}

	_, present := obj["fingerprint"]

	return present
}

// compactJSON is the one-line JSON text of a parsed value.
func compactJSON(v any) string {
	out, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}

	return string(out)
}

// shorten cuts a long text for an error message.
func shorten(text string) string {
	const limit = 300
	if len(text) > limit {
		return text[:limit] + "..."
	}

	return text
}

func (c namedContent) parseJSON(t tester) any {
	t.Helper()

	var v any
	if err := json.Unmarshal([]byte(c.text), &v); err != nil {
		t.Fatalf("%s: invalid JSON: %v", c.name, err)
	}

	return v
}

// compareJSON compares parsed JSON.
func compareJSON(t tester, cmp goldenComparison) {
	t.Helper()

	a := (namedContent{name: cmp.name, text: cmp.golden}).parseJSON(t)
	b := (namedContent{name: cmp.name, text: cmp.got}).parseJSON(t)

	if d := (diffCursor{path: "$", left: a, right: b}).firstDiff(); d != "" {
		t.Errorf("%s: %s", cmp.name, d)
	}
}

// compareResultJSON compares parsed JSON after it removes the keys run, toolchain and inputs and
// normalizes the sha256 values.
func compareResultJSON(t tester, cmp goldenComparison) {
	t.Helper()

	a := (namedContent{name: cmp.name, text: cmp.golden}).parseJSON(t)
	b := (namedContent{name: cmp.name, text: cmp.got}).parseJSON(t)

	if d := (diffCursor{path: "$", left: normalize(dropVolatile(a)), right: normalize(dropVolatile(b))}).firstDiff(); d != "" {
		t.Errorf("%s: %s", cmp.name, d)
	}
}

func dropVolatile(v any) any {
	if obj, ok := v.(map[string]any); ok {
		for _, key := range []string{"run", "toolchain", "inputs"} {
			delete(obj, key)
		}
	}

	return v
}

// compareYAML compares parsed YAML with the sha256 values normalized (waivers contain a fingerprint).
func compareYAML(t tester, cmp goldenComparison) {
	t.Helper()

	var a, b any

	if err := yaml.Unmarshal([]byte(cmp.golden), &a); err != nil {
		t.Fatalf("%s: golden is not YAML: %v", cmp.name, err)
	}

	if err := yaml.Unmarshal([]byte(cmp.got), &b); err != nil {
		t.Fatalf("%s: invalid YAML: %v", cmp.name, err)
	}

	if d := (diffCursor{path: "$", left: normalize(a), right: normalize(b)}).firstDiff(); d != "" {
		t.Errorf("%s: %s", cmp.name, d)
	}
}

// compareLock compares a lockfile like compareYAML. The Go tool also pins the digest of the CBM executable
// (`resolved.cbm.sha256`), which depends on the machine, so that key is not compared. It is removed from both
// sides, so a golden written in update mode with the key still compares.
func compareLock(t tester, cmp goldenComparison) {
	t.Helper()

	compareYAML(t, goldenComparison{
		name:   cmp.name,
		golden: (namedContent{name: cmp.name, text: cmp.golden}).withoutCbmDigest(t),
		got:    (namedContent{name: cmp.name, text: cmp.got}).withoutCbmDigest(t),
	})
}

// withoutCbmDigest gives the lockfile text without `resolved.cbm.sha256`.
func (c namedContent) withoutCbmDigest(t tester) string {
	t.Helper()

	var lock map[string]any
	if err := yaml.Unmarshal([]byte(c.text), &lock); err != nil {
		t.Fatalf("%s: invalid YAML: %v", c.name, err)
	}

	if resolved, ok := lock["resolved"].(map[string]any); ok {
		if cbm, ok := resolved["cbm"].(map[string]any); ok {
			delete(cbm, "sha256")
		}
	}

	trimmed, err := yaml.Marshal(lock)
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}

	return string(trimmed)
}

type sarifResult struct {
	RuleID        string `json:"ruleId"`
	Level         string `json:"level"`
	BaselineState string `json:"baselineState"`
	Locations     []struct {
		PhysicalLocation struct {
			ArtifactLocation struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
		} `json:"physicalLocation"`
	} `json:"locations"`
}

type sarifLog struct {
	Runs []struct {
		Results []sarifResult `json:"results"`
	} `json:"runs"`
}

// key is the line of (ruleId, level, baselineState, uri) of a result.
func (r sarifResult) key() string {
	uris := make([]string, 0, len(r.Locations))
	for _, l := range r.Locations {
		uris = append(uris, l.PhysicalLocation.ArtifactLocation.URI)
	}

	return strings.Join([]string{r.RuleID, r.Level, r.BaselineState, strings.Join(uris, ",")}, " | ")
}

// sarifKeys is the sorted multiset of (ruleId, level, baselineState, uri).
func (c namedContent) sarifKeys(t tester) []string {
	t.Helper()

	var log sarifLog
	if err := json.Unmarshal([]byte(c.text), &log); err != nil {
		t.Fatalf("%s: invalid SARIF: %v", c.name, err)
	}

	var keys []string

	for _, run := range log.Runs {
		for _, r := range run.Results {
			keys = append(keys, r.key())
		}
	}

	slices.Sort(keys)

	return keys
}

func compareSARIF(t tester, cmp goldenComparison) {
	t.Helper()

	schemaDoc, err := os.ReadFile(sarifSchemaPath)
	if err != nil {
		t.Fatal(err)
	}

	schema, err := jsonschema.Compile(sarifSchemaID, schemaDoc)
	if err != nil {
		t.Fatal(err)
	}

	if errs := schema.ValidateJSON([]byte(cmp.got)); len(errs) > 0 {
		t.Errorf("%s: SARIF is not valid: %+v", cmp.name, errs)
	}

	a := (namedContent{name: cmp.name, text: cmp.golden}).sarifKeys(t)
	b := (namedContent{name: cmp.name, text: cmp.got}).sarifKeys(t)

	if !slices.Equal(a, b) {
		t.Errorf("%s: SARIF results differ\n--- golden\n%s\n--- go\n%s", cmp.name, strings.Join(a, "\n"), strings.Join(b, "\n"))
	}
}

type junitCase struct {
	Name    string   `xml:"name,attr"`
	Failure []string `xml:"failure"`
	Error   []string `xml:"error"`
	Skipped []string `xml:"skipped"`
}

type junitReport struct {
	Suites []struct {
		Cases []junitCase `xml:"testcase"`
	} `xml:"testsuite"`
}

// junitKeys is the sorted list of "name | failures | errors | skipped".
func (c namedContent) junitKeys(t tester) []string {
	t.Helper()

	var report junitReport
	if err := xml.Unmarshal([]byte(c.text), &report); err != nil {
		t.Fatalf("%s: invalid JUnit XML: %v", c.name, err)
	}

	var keys []string

	for _, suite := range report.Suites {
		for _, tc := range suite.Cases {
			keys = append(keys, fmt.Sprintf("%s | %d | %d | %d", tc.Name, len(tc.Failure), len(tc.Error), len(tc.Skipped)))
		}
	}

	slices.Sort(keys)

	return keys
}

func compareJUnit(t tester, cmp goldenComparison) {
	t.Helper()

	a := (namedContent{name: cmp.name, text: cmp.golden}).junitKeys(t)
	b := (namedContent{name: cmp.name, text: cmp.got}).junitKeys(t)

	if !slices.Equal(a, b) {
		t.Errorf("%s: JUnit test cases differ\n--- golden\n%s\n--- go\n%s", cmp.name, strings.Join(a, "\n"), strings.Join(b, "\n"))
	}
}
