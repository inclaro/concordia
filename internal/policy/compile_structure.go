package policy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/yamlparse"
)

// Schema validation and the decoding of a policy file.

type (
	docURI       string
	diagMessage  string
	predicateKey string
)

type ruleCheck struct {
	rule    map[string]any
	uri     string
	pointer string
}

func policyDiag(src diag.Source, detail diagMessage) diag.Diagnostic {
	shown := src.Pointer
	if shown == "" {
		shown = "/"
	}

	return diag.New(diag.POL001, diag.Detail(shown+" "+string(detail)), diag.WithSource(src))
}

// structureProblems checks what the schema cannot say in a way that gives one
// clear message: exactly one predicate, `subject` with all families but
// layerOrder, and `allow` only with forbid.
func structureProblems(raw any, uri docURI) []diag.Diagnostic {
	doc, _ := raw.(map[string]any)
	rules, _ := doc["rules"].([]any)

	var out []diag.Diagnostic

	for i, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			continue
		}

		check := ruleCheck{rule: rule, uri: string(uri), pointer: "/rules/" + strconv.Itoa(i)}
		out = append(out, check.problems()...)
	}

	return out
}

func (r *ruleCheck) problem(detail diagMessage) diag.Diagnostic {
	return policyDiag(diag.Source{URI: r.uri, Pointer: r.pointer}, detail)
}

func (r *ruleCheck) problems() []diag.Diagnostic {
	out := r.predicateCountProblems()
	out = append(out, r.subjectProblems()...)
	out = append(out, r.allowProblems()...)

	return append(out, r.typedEvidenceProblems()...)
}

// predicateCountProblems checks that the rule has exactly one predicate.
func (r *ruleCheck) predicateCountProblems() []diag.Diagnostic {
	var found []string

	for _, key := range predicateKeys {
		if _, ok := r.rule[key]; ok {
			found = append(found, key)
		}
	}

	list := strings.Join(predicateKeys, ", ")

	switch len(found) {
	case 1:
		return nil
	case 0:
		return []diag.Diagnostic{r.problem(diagMessage("rule must have exactly one predicate (" + list + "); found none"))}
	default:
		msg := fmt.Sprintf("rule must have exactly one predicate (%s); found %d: %s", list, len(found), strings.Join(found, ", "))

		return []diag.Diagnostic{r.problem(diagMessage(msg))}
	}
}

// allowProblems checks that `allow` comes with forbid.
func (r *ruleCheck) allowProblems() []diag.Diagnostic {
	_, hasAllow := r.rule["allow"]
	_, hasForbid := r.rule["forbid"]

	if hasAllow && !hasForbid {
		return []diag.Diagnostic{r.problem("'allow' is only permitted with forbid")}
	}

	return nil
}

// typedEvidenceProblems checks that the evidence keys of a typed rule are in a rule with an obligation block.
func (r *ruleCheck) typedEvidenceProblems() []diag.Diagnostic {
	if _, hasObligation := r.rule["obligation"]; hasObligation {
		return nil
	}

	ev, ok := r.rule["evidence"].(map[string]any)
	if !ok {
		return nil
	}

	var out []diag.Diagnostic

	for _, key := range typedEvidenceKeys {
		if _, set := ev[key]; set {
			src := diag.Source{URI: r.uri, Pointer: r.pointer + "/evidence/" + key}
			out = append(out, policyDiag(src, "is only permitted in a rule with an obligation block"))
		}
	}

	return out
}

// subjectProblems checks the `subject` of a rule: required by all predicates except layerOrder, viewCurrency,
// decisions, assessmentCurrency, require.effectiveAccess, require.checkResult and require.claim, which do not permit it
// (the first two of the last three name their own selectors; a claim names its own subjects).
func (r *ruleCheck) subjectProblems() []diag.Diagnostic {
	_, hasSubject := r.rule["subject"]

	for _, key := range []predicateKey{
		"viewCurrency", "decisions", "assessmentCurrency", "layerOrder",
		"require.effectiveAccess", "require.checkResult", "require.claim",
	} {
		if !r.hasPredicateKey(key) {
			continue
		}

		if !hasSubject {
			return nil
		}

		return []diag.Diagnostic{r.problem(diagMessage("'subject' is not permitted with " + string(key)))}
	}

	if !hasSubject {
		return []diag.Diagnostic{r.problem("must have required property 'subject'")}
	}

	return nil
}

// hasPredicateKey says whether the rule has the key; `require.<name>` looks inside the `require` block.
func (r *ruleCheck) hasPredicateKey(key predicateKey) bool {
	if name, nested := strings.CutPrefix(string(key), "require."); nested {
		block, _ := r.rule["require"].(map[string]any)
		_, ok := block[name]

		return ok
	}

	_, ok := r.rule[string(key)]

	return ok
}

func schemaDiagnostics(raw any, uri string) []diag.Diagnostic {
	var out []diag.Diagnostic

	seen := map[string]struct{}{}
	push := func(d diag.Diagnostic) {
		key := d.Source.Pointer + "\x00" + d.Message
		if _, dup := seen[key]; dup {
			return
		}

		seen[key] = struct{}{}

		out = append(out, d)
	}

	for _, e := range packSchema().Validate(raw) {
		push(policyDiag(diag.Source{URI: uri, Pointer: e.InstancePath}, diagMessage(e.Message)))
	}

	for _, d := range structureProblems(raw, docURI(uri)) {
		push(d)
	}

	return out
}

func syntaxDiagnostics(file PolicyFile, problems []yamlparse.Problem) []diag.Diagnostic {
	out := make([]diag.Diagnostic, len(problems))

	for i, p := range problems {
		out[i] = diag.New(diag.POL001, diag.Detail("syntax error: "+p.Message),
			diag.WithSource(diag.Source{URI: file.Path, Line: p.Line}))
	}

	return out
}

func decodePack(raw any) (rawPack, error) {
	data, err := json.Marshal(raw)
	if err != nil {
		return rawPack{}, fmt.Errorf("encode policy: %w", err)
	}

	var pack rawPack
	if err := json.Unmarshal(data, &pack); err != nil {
		return rawPack{}, fmt.Errorf("decode policy: %w", err)
	}

	return pack, nil
}
