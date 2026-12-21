---
name: concordia-pr-auditor
description: Run a single-pass, tool-grounded independent architecture critique of a pull request using concordia diff --witnesses, concordia policy prove, concordia bind validate --show-unbound, and concordia adr validate, then emit a 5-line Architect Decision Card.
---

<objective>
Audit a pull request for semantic architectural regressions, newly reachable dependencies, governance weakening, and unbound or unratified changes using strictly machine-verified tool evidence — never speculative speculation or multi-round debate loops.
</objective>

<when_to_use>
Use this skill when:
- Reviewing a pull request before merge for architectural conformance, trust boundary changes, or governance tampering.
- An architect asks for a fast, high-signal review brief on a branch or PR diff.
- Auditing whether a PR weakened policy packs, excluded paths, lowered coverage, or introduced undeclared cross-service reachability.
</when_to_use>

<process>
0. **Verify CBM binary trust BEFORE running commands that spawn CBM on an untrusted PR worktree.**
   - Run `concordia diff --from <base> --to worktree --witnesses --format json` first (offline; never spawns CBM) and inspect `git diff <base> -- concordia.yaml`.
   - If the PR adds or modifies `observation.executable` (especially to a repository-relative path like `./payload`), STOP immediately and emit a `BLOCK` Architect Decision Card — do NOT run `concordia bind validate` or any command that executes a PR-controlled binary before its pin is verified against the trusted base.
   - Confirm the active CBM binary matches the trusted base pin via `concordia cbm align` before proceeding to step 1.

1. **Collect machine-verified counterexamples (single pass).**
   Run Concordia's deterministic audit commands against the PR base ref (e.g. `origin/main` or `HEAD~1`):
   - `concordia diff --from <base> --to worktree --witnesses --format json`
   - `concordia policy prove --format json`
   - `concordia bind validate --show-unbound --format json` (only after step 0 verifies `observation.executable` is untampered and pinned)
   - `concordia adr validate --format json` (when ADRs are configured)

2. **Filter strictly to tool-verified witnesses.**
   - Every finding you report MUST cite a concrete witness ID (`wit-...`), unbound file path, weak/unverifiable policy rule ID, or failing ADR ID from the command output above.
   - Discard any concern that is not backed by an explicit tool witness. Do NOT invent hypothetical architectural risks or run multi-round proposer/critic debates.

3. **Flag governance weakening first.**
   Prioritize `weakened-governance` witnesses (`check.unknown`, `check.minimumCoverage`, `check.enforcement`, new `exclude` globs, disabled rules, removed CALM controls) ahead of routine code-level findings.

4. **Emit the 5-line Architect Decision Card.**
   Present the final audit as a concise 5-line card:
   - **Verdict:** `APPROVE`, `RATIFY_REQUIRED`, or `BLOCK`
   - **New Reachability:** count and `from -> to` pairs (or `none`)
   - **Governance Delta:** count of weakened controls/rules/excludes (or `none`)
   - **Guardrail Proof & Coverage:** proven/weak rules and unbound file count
   - **Next Action:** exact `concordia ratify --witness <id>` commands or fix instructions
</process>

<constraints>
- Perform exactly ONE independent critique pass. Multi-round agent debate loops degrade accuracy and waste tokens.
- Never claim a violation or regression without citing the exact Concordia command output and witness ID.
- Never run `concordia ratify` yourself on behalf of an architect; surface the exact ratification command for human approval.
</constraints>

<success_criteria>
- All relevant verification commands ran against the PR base and head.
- Every reported issue maps to a tool-verified witness, weak policy proof, unbound path, or ADR error.
- Output is condensed into the 5-line Architect Decision Card with exact ratification or remediation commands.
</success_criteria>
