---
name: concordia-review-brief
description: Generate a compact, materiality-tiered Architect Review Brief combining assessment review currency, rule health telemetry (concordia stats), and semantic behavioral witnesses so architects review only what materially changed and prune noisy rules above the 10% effective-FP threshold.
---

<objective>
Synthesize assessment review currency, rule signal-to-noise health (`concordia stats`), and behavioral diffs into a single high-signal weekly or release-gate Architect Review Brief that minimizes architect alert fatigue.
</objective>

<when_to_use>
Use this skill when:
- Preparing a weekly architecture governance review or release readiness brief.
- Checking which security or quality assessments actually require re-review (`Tier 1`) versus non-blocking internal edits (`Tier 2`) or comment/test-only edits (`Tier 3`).
- Auditing policy packs for noisy rules exceeding the 10% effective false-positive threshold (`(baselined + waived) / totalFindings > 0.10`).
</when_to_use>

<process>
1. **Gather telemetry and currency status.**
   Run:
   - `concordia stats --format json` (inspect per-rule active, baselined, waived, expired waiver, unknown counts, and effective-FP rate)
   - `concordia assessment status --format json` (when `assessments` is configured)
   - `concordia diff --from <last-release-or-main> --to worktree --witnesses --format json`

2. **Separate review queue by materiality tier.**
   - **Tier 1 (Mandatory Review):** Topology changes, trust boundary crossings, exposure/IAM/secret/storage changes, exported signature changes, or `weakened-governance` witnesses. Present each with its witness ID or assessment ID and exact approval/ratification command.
   - **Tier 2 (Review Recommended / Envelope Candidate):** Internal implementation edits with unchanged exported signatures and dependency targets. Note whether an existing `preAuthorizedEnvelope` covers them or suggest defining one under `assessments.preAuthorizedEnvelopes` with `assessments.digestMode: tiered`.
   - **Tier 3 (No Impact / Auto-Current):** Comment, whitespace, docs, and test-only edits. Summarize as a count only; do not clutter the architect's queue.

3. **Surface rule health & noise cleanup actions.**
   - List every rule flagged `noisy` (`effectiveFpRate > 0.10`) or `high-unknown` from `concordia stats`.
   - For each noisy rule, recommend one concrete fix: refine rule scope/exclusions, calibrate bindings, convert to `advisory`, or retire the rule.
   - Flag any expired waivers requiring architect renewal or remediation.

4. **Output the concise Architect Review Brief.**
   Structure the brief into three short sections:
   - **Action Required (Tier 1 & Weakened Governance)**
   - **Rule Health & Noise Alerts (`concordia stats`)**
   - **Low-Materiality Summary (Tier 2 / Tier 3 counts)**
</process>

<constraints>
- Never recommend disabling a `Tier 1` security or boundary rule without an explicit architect decision.
- Always distinguish structural/behavioral changes from comment/test noise.
- Cite exact rule IDs, assessment IDs, and witness IDs from Concordia JSON outputs.
</constraints>

<success_criteria>
- `concordia stats` was executed and every rule exceeding the 10% effective-FP threshold is called out with an actionable recommendation.
- Pending review items are cleanly separated into Tier 1 (mandatory), Tier 2 (recommended), and Tier 3 (no impact).
- The brief is concise enough for an architect to triage in under 5 minutes.
</success_criteria>
