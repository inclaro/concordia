package discover

import (
	"slices"
	"strings"
)

// Hierarchical reduces sourceRoot binding candidates top-down following the InMap
// partial-feedback pattern: when a single CALM node uniquely owns a top-level
// directory prefix, deeper subdirectory candidates under that prefix are collapsed;
// when multiple CALM nodes share a directory prefix (split responsibility), the
// deeper candidates are retained for targeted disambiguation.
func Hierarchical(candidates []Candidate) []Candidate {
	if len(candidates) == 0 {
		return candidates
	}

	prefixOwners := collectPrefixOwners(candidates)
	out := make([]Candidate, 0, len(candidates))
	collapsed := map[string]bool{}

	for i := range candidates {
		reduced, keep := reduceCandidate(&candidates[i], prefixOwners, collapsed)
		if keep {
			out = append(out, reduced)
		}
	}

	return out
}

func collectPrefixOwners(candidates []Candidate) map[string]map[string]struct{} {
	prefixOwners := map[string]map[string]struct{}{}

	for i := range candidates {
		prefix := topDirPrefix(candidates[i].Match.SourceRoot)
		if prefix == "" {
			continue
		}

		if prefixOwners[prefix] == nil {
			prefixOwners[prefix] = map[string]struct{}{}
		}

		prefixOwners[prefix][candidates[i].ArchitectureRef] = struct{}{}
	}

	return prefixOwners
}

func reduceCandidate(
	candidate *Candidate,
	prefixOwners map[string]map[string]struct{},
	collapsed map[string]bool,
) (Candidate, bool) {
	reduced := *candidate
	prefix := topDirPrefix(reduced.Match.SourceRoot)

	if prefix == "" {
		return reduced, true
	}

	if len(prefixOwners[prefix]) != 1 {
		reduced.Reasons = appendReason(reduced.Reasons, "hierarchical: split-responsibility drilldown")

		return reduced, true
	}

	key := reduced.ArchitectureRef + "\x00" + prefix
	if collapsed[key] {
		return Candidate{}, false
	}

	collapsed[key] = true
	reduced.Match.SourceRoot = prefix + "/**"
	reduced.Reasons = appendReason(reduced.Reasons, "hierarchical: unique top-level module prefix")

	return reduced, true
}

func topDirPrefix(sourceRoot string) string {
	trimmed := strings.TrimSpace(strings.TrimSuffix(sourceRoot, "/**"))
	trimmed = strings.TrimSuffix(trimmed, "/*")

	if trimmed == "" || strings.ContainsAny(trimmed, "*?[") {
		return ""
	}

	parts := strings.Split(trimmed, "/")
	if len(parts) == 0 {
		return ""
	}

	if len(parts) >= 2 && isContainerDir(parts[0]) {
		return parts[0] + "/" + parts[1]
	}

	return parts[0]
}

func isContainerDir(segment string) bool {
	switch segment {
	case "services", "internal", "pkg", "cmd", "apps", "packages", "crates", "modules", "src":
		return true
	default:
		return false
	}
}

func appendReason(reasons []string, note string) []string {
	if slices.Contains(reasons, note) {
		return reasons
	}

	return append(slices.Clone(reasons), note)
}
