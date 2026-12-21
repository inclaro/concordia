---
name: concordia-calibrate
description: Synthesize and ratify a repository's Concordia architecture specification, hierarchical bindings, and verified policy rules in 5 minutes via Summarize -> Hierarchical Bind -> Predict-Then-Reveal MCQ Calibration -> Guardrail Proof Card. Use when adopting Concordia on a new or brownfield repo or calibrating architectural rules with an architect.
---

<objective>
Replace manual 500-line YAML/CALM authoring with a fast, auditable Active Oracle Calibration workflow where the agent handles observation, summarization, binding proposals, and mutation proof while the human architect answers 8–12 high-signal Predict-Then-Reveal multiple-choice questions.
</objective>

<quick_start>
Run the 4-stage synthesis pipeline:

```bash
concordia summarize --format json --output .concordia/summary.json
concordia bind discover --hierarchical
concordia calibrate --plan --from-summary .concordia/summary.json --format json --output .concordia/plan.json
concordia policy prove
```
</quick_start>

<process>
1. **Summarize observed structure and Git outliers.**
   - Run `concordia summarize --format json --output .concordia/summary.json`.
   - Review the top risk-ranked strata: dependency cycles, API-boundary bypasses, secret/storage accessors, and ArchLint Git co-change outliers.

2. **Propose hierarchical bindings with provenance.**
   - Run `concordia bind discover --hierarchical` so uniquely owned top-level modules collapse cleanly and only split-responsibility directories require disambiguation.
   - Mark AI-generated bindings with `provenance: {origin: agent-inferred}` until the architect ratifies them (`origin: human-ratified`).

3. **Run Predict-Then-Reveal MCQ calibration with the architect.**
   - Generate the calibration plan with `concordia calibrate --plan --from-summary .concordia/summary.json --format json --output .concordia/plan.json`.
   - Present each question's `prompt` and `options` to the architect **without** revealing `observedReveal` first so the architect states intended behavior rather than rubber-stamping current code.
   - After the architect answers, reveal `observedReveal` for any discrepancies and confirm any flagged consistency pairs.
   - Save answers to `.concordia/answers.json` and compile deterministically:
     `CONCORDIA_ARCHITECT_MODE=1 concordia calibrate --plan-file .concordia/plan.json --apply .concordia/answers.json --ratified-by <architect-email>`

4. **Prove every guardrail before sign-off.**
   - Run `concordia policy prove` to inject synthetic in-memory breach mutants against every compiled rule.
   - Present the **Guardrail Proof Card** (`proven`, `weak`, `unverifiable`) to the architect. Fix any `weak` rule or supply missing evidence for `unverifiable` rules before enabling `mandatory` enforcement.
</process>

<constraints>
- Never answer calibration questions on the architect's behalf or set `provenance.origin: human-ratified` without explicit human confirmation.
- Never show `observedReveal` before the architect makes their initial choice on a Predict-Then-Reveal question.
- Always require explicit user approval before setting `CONCORDIA_ARCHITECT_MODE=1` to write `policies/` or `governance/attestations/`.
</constraints>

<success_criteria>
- `.concordia/summary.json` and hierarchical binding candidates were generated.
- Architect answered the Predict-Then-Reveal questionnaire with zero unresolved consistency warnings.
- `ScenarioAttestation` and compiled `PolicyPack` were written deterministically.
- `concordia policy prove` reports `0 weak` rules on the Guardrail Proof Card.
</success_criteria>
