---
name: concordia-setup
description: Set up, diagnose, and validate a Concordia workspace and codebase-memory-mcp (CBM) toolchain without conflicting with running AI coding agent daemons. Use when initializing Concordia, fixing CBM daemon collisions (CO-OBS-001/CO-OBS-005/CO-OBS-008), or verifying workspace bindings and checks.
---

<objective>
Get a repository's Concordia workspace, `codebase-memory-mcp` (CBM) graph index, and bindings into a clean, reproducible state without disrupting any AI coding agent's running CBM daemon.
</objective>

<quick_start>
Run these five commands in order from the repository root:

```bash
concordia cbm align
concordia doctor
concordia index
concordia bind validate
concordia check --auto-index
```

</quick_start>

<process>

1. **Align the CBM daemon without clobbering agent MCP configs.**
   - Run `concordia cbm align`.
   - If a compatible CBM daemon (`>=0.12.1 <0.14.0`) is already running for your user on Linux, Concordia automatically reuses its executable locally (when `CI` is unset and `observation.executable` is not overridden) so it shares the daemon rather than colliding after 30 seconds (`CO-OBS-001`). On other platforms, Concordia does not detect a running daemon, so this reuse does not apply.
   - Do **not** kill or overwrite the user's running CBM binary unless its version is incompatible (`<0.12.1`). If no CBM binary is installed yet, run `concordia cbm install`.

2. **Verify toolchain and workspace health.**
   - Run `concordia doctor`.
   - Confirm `workspace`, `calm-schema`, `cbm`, and `git` are `ok` (or `degraded` only for an expected probed `0.12.x` CBM build locally).
   - If `assurance.rendering` declares Helm or Kustomize sources, verify those renderers are present and run `concordia lock update` if the lock file is stale.

3. **Validate architecture model and bindings.**
   - Run `concordia model validate`.
   - Run `concordia bind validate` (validates code, deployed Kubernetes, and route bindings against the indexed graph).
   - If a Kubernetes `infraResource` binding fails with `CO-BND-002`, check its `<group>/<Kind>/<namespace>/<name>` key: use `_` for cluster-scoped kinds (`core/Namespace/_/payments`, `rbac.authorization.k8s.io/ClusterRoleBinding/_/admin`) and `?` when a namespaced manifest declares no namespace.
   - For `from-image` rules (`built-from`, `base-image`), omit `environment` on the `image` binding because provider `Image` nodes have no environment.

4. **Run conformance checks cleanly.**
   - Locally, run `concordia check --auto-index` (or set `CONCORDIA_AUTO_INDEX=1`) so stale graphs (`CO-OBS-008`) automatically re-index once before checking.
   - In CI (`CI=true`), run explicit `concordia index` followed by `concordia check` so the graph stays frozen and reproducible.
   - When checking a feature branch, use `concordia check --changed main` to focus on findings introduced by your branch.

</process>

<constraints>

- Never modify governance files (`concordia.yaml`, `architecture/**`, `policies/**`, `bindings/**`, `exceptions/**`, `assessments/**`) to silence a legitimate violation unless explicitly asked to act in architect mode.
- Never overwrite a user's `codebase-memory-mcp` binary or rewrite their MCP client configuration without explicit consent.

</constraints>

<success_criteria>

- `concordia cbm align` reports an aligned or compatible probed CBM executable with no daemon conflict.
- `concordia doctor` exits 0 (or flags only optional tools).
- `concordia model validate` and `concordia bind validate` exit 0.
- `concordia check --auto-index` completes without `CO-OBS-001` or `CO-OBS-008` errors.

</success_criteria>
