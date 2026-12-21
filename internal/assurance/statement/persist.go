package statement

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/redact"
)

// shape says which fields of a predicate are persisted. A leaf keeps the whole value (its strings are still
// redacted); an object keeps the listed fields and drops the rest; a list applies its shape to each element.
type shape struct {
	fields map[string]shape
	keep   bool
}

var leaf = shape{keep: true}

func object(fields map[string]shape) shape { return shape{fields: fields} }

var (
	workloadShape = object(map[string]shape{"namespace": leaf, "kind": leaf, fieldName: leaf})
	evaluator     = object(map[string]shape{fieldName: leaf, "version": leaf})
)

// persistedShapes are the adapter contracts of the persisted fields (spec artifact-provenance, "Persisted
// statements keep only declared fields"). Everything not listed is removed and the removal is recorded. For SLSA
// provenance that drops the external, internal, and system build parameters, the byproducts, and the annotations
// and contents of resolved dependencies: they can hold secrets, and Concordia reads none of them.
var persistedShapes = map[string]shape{
	PredicateSLSAProvenance: object(map[string]shape{
		"buildDefinition": object(map[string]shape{
			"buildType": leaf,
			"resolvedDependencies": object(map[string]shape{
				"uri": leaf, fieldName: leaf, fieldDigest: leaf,
			}),
		}),
		"runDetails": object(map[string]shape{
			"builder": object(map[string]shape{"id": leaf, "version": leaf}),
			"metadata": object(map[string]shape{
				"invocationId": leaf, "startedOn": leaf, "finishedOn": leaf,
			}),
		}),
	}),
	PredicateDeploymentRecord: object(map[string]shape{
		fieldEnvironment: leaf, "cluster": leaf, "context": leaf, "workload": workloadShape, fieldContainer: leaf,
		"image": leaf, fieldDigest: leaf, fieldOutcome: leaf, fieldTime: leaf, "deployer": leaf,
	}),
	PredicateWorkloadObservation: object(map[string]shape{
		fieldEnvironment: leaf, "cluster": leaf, "context": leaf, "workload": workloadShape, fieldContainer: leaf,
		fieldDigest: leaf, fieldTime: leaf, "observer": leaf,
	}),
	PredicateCheckResult: object(map[string]shape{
		"check": leaf, fieldOutcome: leaf, fieldRevision: leaf, fieldEnvironment: leaf, "evaluator": evaluator,
		"evidence": object(map[string]shape{fieldName: leaf, "uri": leaf, fieldDigest: leaf}),
		"time":     leaf, "window": object(map[string]shape{"start": leaf, "end": leaf}), "covers": leaf,
	}),
	PredicateMeasurement: object(map[string]shape{
		"scenario": leaf, "metric": leaf, "value": leaf, "unit": leaf, "threshold": leaf, "comparison": leaf,
		"testConditions": leaf, fieldRevision: leaf, fieldEnvironment: leaf, "evaluator": evaluator, fieldOutcome: leaf,
		"window": object(map[string]shape{"start": leaf, "end": leaf}),
	}),
	PredicatePlan: object(map[string]shape{
		fieldEnvironment: leaf, fieldRevision: leaf, "tool": leaf, fieldTime: leaf,
	}),
}

// Persisted is a statement as Concordia stores, logs, and bundles it: the declared fields, the digest of the file,
// and the record of every removal and redaction. It holds no field outside the adapter contract.
type Persisted struct {
	// Digest is the digest of the statement file as it was read, `sha256:<hex>`.
	Digest        string `json:"digest"`
	PredicateType string `json:"predicateType"`
	// Subject is the subject list, with redacted strings.
	Subject []Subject `json:"subject"`
	// Predicate holds the declared predicate fields. It is nil for a predicate type that Concordia does not read.
	Predicate map[string]any `json:"predicate,omitempty"`
	// Redactions say which fields were removed or had a value redacted. They never hold a value.
	Redactions []redact.Record `json:"redactions"`
}

// OutputPath is where the persisted copy of the statement lives in the evaluation bundle.
func OutputPath(statementDigest string) string {
	return "assurance/statements/" + strings.TrimPrefix(statementDigest, digest.Prefix) + ".json"
}

type jsonPath string

func (p jsonPath) join(key string) jsonPath {
	if p == "" {
		return jsonPath(key)
	}

	return p + "." + jsonPath(key)
}

func (p jsonPath) index(i int) jsonPath {
	return p + "[" + jsonPath(strconv.Itoa(i)) + "]"
}

func (p jsonPath) lastKey() string {
	path := string(p)
	if i := strings.LastIndex(path, "."); i >= 0 {
		path = path[i+1:]
	}

	if i := strings.Index(path, "["); i >= 0 {
		path = path[:i]
	}

	return path
}

type fieldTarget struct {
	name string
	path jsonPath
}

type persister struct {
	output     string
	rules      redact.Rules
	redactions []redact.Record
}

func (p *persister) record(rec redact.Record) {
	rec.Output = p.output
	p.redactions = append(p.redactions, rec)
}

// Persist filters the statement to the declared fields of its predicate type and redacts the strings that remain.
// A predicate type that has no contract keeps no predicate field and records the removal of the whole predicate.
func Persist(loaded *Loaded, rules redact.Rules) (Persisted, error) {
	runner := persister{
		output:     OutputPath(loaded.Digest),
		rules:      rules,
		redactions: []redact.Record{},
	}

	persisted := Persisted{
		Digest:        loaded.Digest,
		PredicateType: loaded.Statement.PredicateType,
		Subject:       runner.redactSubjects(loaded.Statement.Subject),
	}

	wanted, known := persistedShapes[loaded.Statement.PredicateType]
	if !known {
		runner.recordUnknownPredicate(loaded.Statement.Predicate)
		persisted.Redactions = runner.redactions

		return persisted, nil
	}

	filtered, err := runner.filterPredicate(loaded, wanted)
	if err != nil {
		return Persisted{}, err
	}

	persisted.Predicate = filtered

	sortRecords(runner.redactions)
	persisted.Redactions = runner.redactions

	return persisted, nil
}

func (p *persister) recordUnknownPredicate(raw json.RawMessage) {
	if len(raw) > 0 {
		p.record(redact.Record{Property: "predicate", Class: redact.ClassOutsideContract})
	}
}

func (p *persister) filterPredicate(loaded *Loaded, wanted shape) (map[string]any, error) {
	var predicate any
	if err := json.Unmarshal(loaded.Statement.Predicate, &predicate); err != nil {
		return nil, fmt.Errorf("persist %s: %w", loaded.Path, err)
	}

	filtered, _ := p.filter(predicate, wanted, "").(map[string]any)

	return filtered, nil
}

func (p *persister) redactSubjects(subjects []Subject) []Subject {
	out := make([]Subject, 0, len(subjects))

	for i, subject := range subjects {
		out = append(out, p.redactSubject(i, subject))
	}

	return out
}

func (p *persister) redactSubject(index int, subject Subject) Subject {
	clean := Subject{
		Name:   p.redactText(fieldTarget{name: "subject.name", path: subjectPath(index, "name")}, subject.Name),
		Digest: make(map[string]string, len(subject.Digest)),
	}

	for alg, value := range subject.Digest {
		target := fieldTarget{name: fieldDigest, path: subjectPath(index, "digest."+alg)}
		clean.Digest[alg] = p.redactText(target, value)
	}

	return clean
}

// JSON gives the canonical JSON text of the persisted statement.
func (persisted *Persisted) JSON() ([]byte, error) {
	data, err := canonjson.Marshal(persisted)
	if err != nil {
		return nil, fmt.Errorf("persisted statement: %w", err)
	}

	return data, nil
}

func subjectPath(index int, field string) jsonPath {
	return jsonPath("subject[" + strconv.Itoa(index) + "]." + field)
}

// filter keeps the fields of value that the shape declares. A removed field is recorded at its path.
func (p *persister) filter(value any, wanted shape, path jsonPath) any {
	switch typed := value.(type) {
	case map[string]any:
		return p.filterObject(typed, wanted, path)
	case []any:
		return p.filterSlice(typed, wanted, path)
	case string:
		return p.redactText(fieldTarget{name: path.lastKey(), path: path}, typed)
	}

	return value
}

func (p *persister) filterObject(obj map[string]any, wanted shape, path jsonPath) map[string]any {
	if wanted.keep {
		return p.redactTree(obj, path)
	}

	out := make(map[string]any, len(obj))

	for _, key := range sortedKeys(obj) {
		sub, ok := wanted.fields[key]
		child := path.join(key)

		if !ok {
			p.record(redact.Record{Property: string(child), Class: redact.ClassOutsideContract})

			continue
		}

		out[key] = p.filter(obj[key], sub, child)
	}

	return out
}

func (p *persister) filterSlice(items []any, wanted shape, path jsonPath) []any {
	out := make([]any, len(items))
	for i, element := range items {
		out[i] = p.filter(element, wanted, path.index(i))
	}

	return out
}

// redactTree redacts the strings of a kept subtree.
func (p *persister) redactTree(tree map[string]any, path jsonPath) map[string]any {
	out := make(map[string]any, len(tree))

	for _, key := range sortedKeys(tree) {
		out[key] = p.redactValue(tree[key], fieldTarget{name: key, path: path.join(key)})
	}

	return out
}

func (p *persister) redactValue(value any, target fieldTarget) any {
	switch typed := value.(type) {
	case map[string]any:
		return p.redactTree(typed, target.path)
	case []any:
		out := make([]any, len(typed))
		for i, element := range typed {
			out[i] = p.redactValue(element, fieldTarget{name: target.name, path: target.path.index(i)})
		}

		return out
	case string:
		return p.redactText(target, typed)
	}

	return value
}

// redactText redacts one string. The record names the path in the statement, not the property name that the rule
// matched on.
func (p *persister) redactText(target fieldTarget, text string) string {
	cleaned, records := p.rules.RedactValue(target.name, text)
	for _, rec := range records {
		rec.Property = string(target.path)
		p.record(rec)
	}

	return cleaned
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}

	slices.SortFunc(keys, canonjson.CompareUTF16)

	return keys
}

func sortRecords(records []redact.Record) {
	slices.SortStableFunc(records, func(a, b redact.Record) int {
		if c := canonjson.CompareUTF16(a.Property, b.Property); c != 0 {
			return c
		}

		return canonjson.CompareUTF16(a.Class, b.Class)
	})
}
