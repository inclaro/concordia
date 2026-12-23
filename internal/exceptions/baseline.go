package exceptions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fsutil"
)

// BaselineVersion is the only value of Baseline.SchemaVersion.
const BaselineVersion = "1.0"

// BaselineEntry is one finding in the baseline.
type BaselineEntry struct {
	Fingerprint string `json:"fingerprint"`
	// PartialFingerprint is an optional location-free fallback key for resilient
	// matching across provider re-index symbol shifts (D13).
	PartialFingerprint string `json:"partialFingerprint,omitempty"`
	RuleID             string `json:"ruleId"`
	Owner              string `json:"owner"`
	Reason             string `json:"reason"`
	CreatedAt          string `json:"createdAt"`
	// ExpiresAt is optional. The empty text means no expiry.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// CreatedFrom says which run made the baseline.
type CreatedFrom struct {
	// SourceRevision is null in JSON when the run had no source revision.
	SourceRevision  *string `json:"sourceRevision"`
	GraphGeneration string  `json:"graphGeneration"`
	PolicyDigest    string  `json:"policyDigest"`
}

// Baseline is the content of the baseline file.
type Baseline struct {
	SchemaVersion string          `json:"schemaVersion"`
	CreatedFrom   CreatedFrom     `json:"createdFrom"`
	Findings      []BaselineEntry `json:"findings"`
}

// PolicyDigestOf gives the digest of the policy pack digests: sha256 of the
// sorted digests, joined with a line feed.
func PolicyDigestOf(packDigests []string) string {
	sorted := slices.Clone(packDigests)
	slices.SortFunc(sorted, canonjson.CompareUTF16)

	return digest.Prefix + digest.SHA256HexString(strings.Join(sorted, "\n"))
}

// sortBaseline gives a copy of the baseline with the findings sorted by fingerprint.
func sortBaseline(src *Baseline) Baseline {
	sorted := *src

	sorted.Findings = slices.Clone(sorted.Findings)
	if sorted.Findings == nil {
		sorted.Findings = []BaselineEntry{}
	}

	slices.SortStableFunc(sorted.Findings, func(x, y BaselineEntry) int {
		return canonjson.CompareUTF16(x.Fingerprint, y.Fingerprint)
	})

	return sorted
}

type baselineParser struct {
	uri string
}

type baselineEntryParser struct {
	obj    map[string]any
	parser baselineParser
	where  string
	index  int
}

// fail makes a CO-EXC-001 error for the baseline file.
func (p baselineParser) fail(params diag.Params) *diag.Error {
	return diag.Fail(diag.EXC001, params, diag.WithSource(diag.Source{URI: p.uri}))
}

// ParseBaselineJSON validates the JSON text of a baseline and gives the baseline
// with the findings sorted by fingerprint. Errors are CO-EXC-001 (exit code 2).
func ParseBaselineJSON(data []byte, uri string) (Baseline, error) {
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		return Baseline{}, baselineParser{uri: uri}.fail(diag.Detail("invalid JSON: " + err.Error()))
	}

	return ParseBaseline(tree, uri)
}

// ParseBaseline validates a value that encoding/json decoded to "any" as a
// baseline. The uri is for the diagnostics. The findings are sorted by
// fingerprint. Errors are CO-EXC-001 (exit code 2).
func ParseBaseline(data any, uri string) (Baseline, error) {
	parser := baselineParser{uri: uri}

	root, isObject := data.(map[string]any)
	if !isObject {
		return Baseline{}, parser.fail(diag.Detail("not an object"))
	}

	if version, _ := root["schemaVersion"].(string); version != BaselineVersion {
		return Baseline{}, parser.fail(diag.Detail(`schemaVersion must be "` + BaselineVersion + `"`))
	}

	createdFrom, ok := parseCreatedFrom(root["createdFrom"])
	if !ok {
		return Baseline{}, parser.fail(diag.Detail("createdFrom must have sourceRevision, graphGeneration, policyDigest"))
	}

	list, ok := root["findings"].([]any)
	if !ok {
		return Baseline{}, parser.fail(diag.Detail("findings must be an array"))
	}

	findings, err := parser.parseFindings(list)
	if err != nil {
		return Baseline{}, err
	}

	result := Baseline{SchemaVersion: BaselineVersion, CreatedFrom: createdFrom, Findings: findings}

	return sortBaseline(&result), nil
}

func (p baselineParser) parseFindings(list []any) ([]BaselineEntry, error) {
	seen := make(map[string]struct{}, len(list))
	findings := make([]BaselineEntry, 0, len(list))

	for i, item := range list {
		entry, err := p.parseEntry(item, i)
		if err != nil {
			return nil, err
		}

		if _, dup := seen[entry.Fingerprint]; dup {
			return nil, p.fail(diag.Detail("duplicate fingerprint " + entry.Fingerprint))
		}

		seen[entry.Fingerprint] = struct{}{}

		findings = append(findings, entry)
	}

	return findings, nil
}

func parseCreatedFrom(value any) (CreatedFrom, bool) {
	obj, ok := value.(map[string]any)
	if !ok {
		return CreatedFrom{}, false
	}

	generation, okGeneration := obj["graphGeneration"].(string)
	policy, okPolicy := obj["policyDigest"].(string)

	if !okGeneration || !okPolicy {
		return CreatedFrom{}, false
	}

	out := CreatedFrom{GraphGeneration: generation, PolicyDigest: policy}

	switch revision := obj["sourceRevision"].(type) {
	case nil:
		if _, present := obj["sourceRevision"]; !present {
			return CreatedFrom{}, false
		}
	case string:
		out.SourceRevision = &revision
	default:
		return CreatedFrom{}, false
	}

	return out, true
}

func (p baselineParser) parseEntry(item any, index int) (BaselineEntry, error) {
	where := "findings/" + strconv.Itoa(index)

	obj, ok := item.(map[string]any)
	if !ok {
		return BaselineEntry{}, p.fail(diag.Detail(where + " not an object"))
	}

	entryParser := baselineEntryParser{obj: obj, parser: p, where: where, index: index}

	return entryParser.parse()
}

func (p *baselineEntryParser) parse() (BaselineEntry, error) {
	values, err := p.requiredValues()
	if err != nil {
		return BaselineEntry{}, err
	}

	if !fingerprintPattern.MatchString(values["fingerprint"]) {
		return BaselineEntry{}, p.parser.fail(diag.Detail(p.where + "/fingerprint not a sha256 fingerprint"))
	}

	expires, err := p.parseExpiry()
	if err != nil {
		return BaselineEntry{}, err
	}

	partial, err := p.parsePartialFingerprint()
	if err != nil {
		return BaselineEntry{}, err
	}

	return BaselineEntry{
		Fingerprint:        values["fingerprint"],
		PartialFingerprint: partial,
		RuleID:             values["ruleId"],
		Owner:              values["owner"],
		Reason:             values["reason"],
		CreatedAt:          values["createdAt"],
		ExpiresAt:          expires,
	}, nil
}

func (p *baselineEntryParser) requiredValues() (map[string]string, error) {
	values := make(map[string]string, len(baselineRequiredKeys))

	for _, key := range baselineRequiredKeys {
		text, isText := p.obj[key].(string)
		if !isText || text == "" {
			return nil, p.parser.fail(diag.Detail(p.where + "/" + key + " missing"))
		}

		values[key] = text
	}

	return values, nil
}

// parseExpiry validates the optional expiry date of an entry.
func (p *baselineEntryParser) parseExpiry() (string, error) {
	raw, present := p.obj["expiresAt"]
	if !present {
		return "", nil
	}

	expires, isText := raw.(string)
	if !isText {
		return "", p.parser.fail(diag.Detail(p.where + "/expiresAt must be a string"))
	}

	if _, valid := ParseDay(expires); expires != "" && !valid {
		return "", p.parser.fail(diag.Detail(fmt.Sprintf("entry %d: expiresAt %q is not a date", p.index, expires)))
	}

	return expires, nil
}

func (p *baselineEntryParser) parsePartialFingerprint() (string, error) {
	rawPartial, present := p.obj["partialFingerprint"]
	if !present {
		return "", nil
	}

	partial, valid := parseOptionalFingerprint(rawPartial)
	if !valid {
		return "", p.parser.fail(diag.Detail(p.where + "/partialFingerprint not a sha256 fingerprint"))
	}

	return partial, nil
}

func parseOptionalFingerprint(raw any) (string, bool) {
	partial, isText := raw.(string)
	if !isText {
		return "", false
	}

	if partial == "" {
		return "", true
	}

	return partial, fingerprintPattern.MatchString(partial)
}

// baselineRequiredKeys are the text keys that each baseline entry must have.
var baselineRequiredKeys = []string{"fingerprint", "ruleId", "owner", "reason", "createdAt"}

// ReadBaseline reads and validates a baseline file (an OS path).
func ReadBaseline(path string) (Baseline, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the caller chooses the baseline file: reading it is the function.
	if err != nil {
		return Baseline{}, baselineParser{uri: path}.fail(diag.Detail("cannot read: " + err.Error()))
	}

	return ParseBaselineJSON(data, path)
}

// WriteBaseline writes a baseline file (an OS path) as canonical JSON, with the
// findings sorted by fingerprint. Missing directories are created.
func WriteBaseline(path string, b *Baseline) error {
	text, err := canonjson.Marshal(sortBaseline(b))
	if err != nil {
		return fmt.Errorf("encode baseline: %w", err)
	}

	if err := fsutil.WriteFileAtomic(filepath.Clean(path), text); err != nil {
		return fmt.Errorf("write baseline: %w", err)
	}

	return nil
}
