---
name: concordia-dev
description: Daily engineering workflow for writing architecturally conformant code in a Concordia-governed repository. Use before planning edits to fetch the Architecture Card, respect protected governance paths, self-heal scoped check violations, and verify low-confidence findings against source code.
---

<objective>
Write code changes that conform to the repository's CALM architecture and Concordia policy rules on the first pass, without modifying protected governance files or introducing architectural drift.
</objective>

<quick_start>
1. Before planning edits, fetch the Architecture Card for the files you plan to touch:
   - MCP tool: `get_architecture_card(paths=[...])`
   - CLI fallback: `concordia context <path-or-node>...`
2. After editing code, run a scoped check:
   - MCP tool: `check_changed(paths=[...], scopeOnly=true)`
   - CLI fallback: `concordia check --auto-index --changed --scope-files <edited-file>`
</quick_start>

<process>
1. **Fetch the Architecture Card before planning.**
   - Call `get_architecture_card` (or `concordia context <paths>`) for every file or directory you intend to modify.
   - Read the bound CALM nodes, allowed outbound relationships, forbidden targets, public API boundaries, governing ADRs, and watched assessments.
   - Plan imports, service calls, and module boundaries to stay strictly within allowed outbound relationships and public API boundaries.

2. **Respect protected governance boundaries.**
   - Never edit protected paths (`concordia.yaml`, `.concordia.lock`, `architecture/**`, `policies/**`, `bindings/**`, `exceptions/**`, `governance/**`, `assessments/**`, or any path returned by `list_protected_paths`) to silence a finding.
   - If the `pre-edit` hook blocks a write with `PERM-PATH-001`, stop and ask the user whether an architectural exception or model change is genuinely intended (architect mode requires explicit user approval and `CONCORDIA_ARCHITECT_MODE=1`).

3. **Self-heal post-edit violations immediately.**
   - After making edits, review any `post-edit` hook output or run `check_changed(paths=[...], scopeOnly=true)`.
   - For each active violation, call `explain_finding(ruleId, fingerprint)` (or `concordia explain <rule-id> --finding <fp>`) to inspect the exact evidence path and remediation guidance.
   - Refactor the code to eliminate the disallowed dependency, layer crossing, or non-public API import, then re-run `check_changed` until active violations reach 0.

4. **Verify low-confidence (`heuristic`) findings against source before escalating.**
   - If a finding reports `confidence: heuristic`, read the exact file and line referenced in the finding before refactoring or escalating.
   - Confirm whether the symbol reference actually crosses the reported architectural boundary or is a false-positive homonym/external symbol; fix genuine violations and report confirmed tool false positives transparently to the user.
</process>

<constraints>
- Do not bypass `concordia hook pre-edit` by setting `CONCORDIA_ARCHITECT_MODE=1` unless the user explicitly asked for an architecture/policy change.
- Do not add baseline entries or waivers during ordinary feature/bugfix work.
- Do not treat `unknown` verdicts as silent passes; note them clearly if they affect your edited scope.
</constraints>

<success_criteria>
- Architecture Card was consulted before implementing changes.
- Zero edits were made to protected governance paths during normal engineering tasks.
- `check_changed` / `concordia check --changed --scope-files <edited>` reports zero active violations introduced by the change.
</success_criteria>
