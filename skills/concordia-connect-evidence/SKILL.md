---
name: concordia-connect-evidence
description: Detect existing CI security/IaC scanners (Semgrep, Trivy, Checkov, Kyverno, Kubescape, Cosign) and runtime telemetry exports (OpenTelemetry Service Graph, Cilium Hubble, Grafana Tempo), then wire them into concordia.yaml under assurance.scanners and assurance.telemetry.
---

<objective>
Connect a repository's existing security, IaC, provenance, and runtime telemetry artifacts to Concordia's assurance layer without requiring custom in-toto envelope authoring.
</objective>

<when_to_use>
Use this skill when:
- A team wants Concordia to attribute existing Semgrep, Trivy, Checkov, Kyverno, or Kubescape SARIF findings to CALM components.
- A team has OpenTelemetry Service Graph, Cilium Hubble, or Grafana Tempo exports and wants runtime drift or unencrypted-edge detection.
- `concordia doctor` or `concordia check` reports `unknown` assurance obligations due to missing scanner, rendering, or runtime evidence.
</when_to_use>

<process>
1. **Inventory existing CI and observability pipelines.**
   Inspect `.github/workflows/`, `.gitlab-ci.yml`, `Makefile`, Helm charts, Kustomize overlays, and observability configs for:
   - SARIF producers: `semgrep`, `trivy`, `checkov`, `kyverno`, `kubescape`, `gitleaks`, `codeql`
   - Manifest renderers: `helm`, `kustomize`, plain Kubernetes manifests
   - Runtime service-graph exports: OpenTelemetry collector service graph metrics/JSON, Cilium Hubble flow/service exports, Grafana Tempo service-graph JSON
   - Cosign / SLSA provenance attestations

2. **Wire SARIF scanners under `assurance.scanners` in `concordia.yaml`.**
   Add one entry per producer with required `id`, `tool`, `format: sarif`, `file`, and `mapsToClaim`, plus optional `environment`, `sha256`, and `ruleIds` filter:
   ```yaml
   assurance:
     scanners:
       - id: semgrep-sast
         tool: semgrep
         format: sarif
         file: reports/semgrep.sarif
         mapsToClaim: check-outcome
         environment: production
       - id: trivy-iac
         tool: trivy
         format: sarif
         file: reports/trivy.sarif
         mapsToClaim: check-outcome
         environment: production
   ```

3. **Wire runtime telemetry under `assurance.telemetry` in `concordia.yaml`.**
   Add one entry per runtime graph export with required `id`, `format` (`otel-service-graph`, `hubble`, or `tempo`), and `file`, plus optional `environment`:
   ```yaml
   assurance:
     telemetry:
       - id: prod-service-graph
         format: otel-service-graph
         file: reports/service-graph.json
         environment: production
   ```

4. **Enable graduated assurance contracts where manifests exist.**
   If Helm charts, Kustomize overlays, or plain Kubernetes manifests exist, wire `assurance.rendering` and built-in evaluators (`network-policy`, `rbac`, `cloud-firewall`). These four contracts are graduated and enforce `error` severity once configured.

5. **Validate and verify.**
   Run `concordia doctor` to confirm contract status and renderer pins, then run `concordia check` to confirm SARIF and telemetry artifacts parse cleanly and attribute findings to CALM nodes.
</process>

<constraints>
- Never fabricate SARIF reports, telemetry exports, or SHA-256 digests.
- Keep all configured paths relative to the workspace root.
- Do not modify production CI workflows without asking the user if a scanner is not already producing SARIF output.
</constraints>

<success_criteria>
- `concordia.yaml` validates cleanly against the workspace schema.
- Every declared scanner and telemetry path points to a real or CI-generated artifact with the right `format`.
- `concordia doctor` shows graduated contracts (`rendering`, `network-policy`, `rbac`, `cloud-firewall`) and zero configuration errors.
</success_criteria>
