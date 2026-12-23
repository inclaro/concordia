package conformance

import (
	"slices"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/workspace"
)

func applyScopeFiles(wspace *workspace.Workspace, state *frozen, rawPaths []string) {
	normalized := normalizeScopePaths(wspace, rawPaths)

	if state.changed == nil {
		state.changed = &RunChanged{Ref: "scope-files", Files: normalized}

		return
	}

	// Intersect git changed files with explicit scope files when both are supplied,
	// or preserve scope files if git diff returned nothing yet (e.g., untracked edits).
	if len(state.changed.Files) == 0 {
		state.changed.Files = normalized

		return
	}

	filtered := intersectScopeFiles(state.changed.Files, normalized)
	if len(filtered) == 0 {
		filtered = normalized
	}

	state.changed.Files = filtered
}

func normalizeScopePaths(wspace *workspace.Workspace, rawPaths []string) []string {
	root := rootOf(wspace)

	normalized := make([]string, 0, len(rawPaths))
	for _, raw := range rawPaths {
		if clean := (rawPattern{root: root, value: raw}).normalize(); clean != "" {
			normalized = append(normalized, clean)
		}
	}

	slices.SortFunc(normalized, canonjson.CompareUTF16)

	return slices.Compact(normalized)
}

func intersectScopeFiles(changed, normalized []string) []string {
	allowed := make(map[string]struct{}, len(normalized))
	for _, item := range normalized {
		allowed[item] = struct{}{}
	}

	filtered := make([]string, 0, len(normalized))

	for _, file := range changed {
		if _, ok := allowed[file]; ok {
			filtered = append(filtered, file)
		}
	}

	return filtered
}
