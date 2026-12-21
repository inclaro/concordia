package conformance

import (
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// codeFetchOptions computes safe PathPrefixes for mapped code-edge queries of one project.
// Whenever scope cannot be proven complete from static path prefixes, it returns unscoped FetchOptions{}.
func codeFetchOptions(wspace *workspace.Workspace, proj *frozenProject, bindings []binding.Binding, plans []policy.RulePlan) observation.FetchOptions {
	if proj == nil || len(proj.project.Include) == 0 {
		return observation.FetchOptions{}
	}

	if hasTransitivePlan(plans) {
		return observation.FetchOptions{}
	}

	scope := prefixScope{
		projPrefix: proj.prefix,
		prefixes:   make([]string, 0, len(proj.project.Include)),
	}

	if !scope.addInclude(proj.project.Include) {
		return observation.FetchOptions{}
	}

	if !scope.addBindings(bindings) {
		return observation.FetchOptions{}
	}

	if !scope.addADRTriggers(wspace) {
		return observation.FetchOptions{}
	}

	return observation.FetchOptions{PathPrefixes: scope.prefixes}
}

func hasTransitivePlan(plans []policy.RulePlan) bool {
	for i := range plans {
		if plans[i].Predicate.Family == policy.FamilyDenyPath || plans[i].Traversal.MaximumDepth > 1 {
			return true
		}
	}

	return false
}

type prefixScope struct {
	projPrefix string
	prefixes   []string
}

func (s *prefixScope) addInclude(globs []string) bool {
	for _, glob := range globs {
		prefix, ok := staticGlobPrefix(glob)
		if !ok {
			return false
		}

		s.prefixes = append(s.prefixes, prefix)
	}

	return true
}

func (s *prefixScope) addBindings(bindings []binding.Binding) bool {
	for i := range bindings {
		for j := range bindings[i].Match {
			if !s.addMatch(&bindings[i].Match[j]) {
				return false
			}
		}
	}

	return true
}

func (s *prefixScope) addMatch(match *binding.Match) bool {
	switch match.Kind {
	case binding.MatchWorkload, binding.MatchInfraResource, binding.MatchRoute, binding.MatchComposeService, binding.MatchImage:
		// Infrastructure and image matchers do not read scoped code edge types.
		return true
	case binding.MatchSourceRoot:
		return s.addProjectGlob(match.Value)
	case binding.MatchQualifiedName, binding.MatchPackage, binding.MatchBuildTarget, binding.MatchOtelService:
		return false
	default:
		return false
	}
}

func (s *prefixScope) addADRTriggers(wspace *workspace.Workspace) bool {
	if wspace == nil || wspace.ADR == nil {
		return true
	}

	for i := range wspace.ADR.Triggers {
		for _, raw := range wspace.ADR.Triggers[i].Paths {
			if !s.addProjectGlob(raw) {
				return false
			}
		}
	}

	return true
}

// addProjectGlob maps a workspace glob to a static prefix for this project.
// Globs belonging to another project are skipped; ambiguous or dynamic globs return false.
func (s *prefixScope) addProjectGlob(raw string) bool {
	cleaned := cleanGlobPath(raw)

	if s.projPrefix != "" {
		rest, ok := strings.CutPrefix(cleaned, s.projPrefix)
		if !ok {
			if !strings.HasPrefix(cleaned, "@") {
				return false
			}

			project, _, _ := strings.Cut(cleaned[1:], "/")

			return !strings.ContainsAny(project, "*?[{")
		}

		cleaned = rest
	} else if strings.HasPrefix(cleaned, "@") {
		return true
	}

	prefix, ok := staticGlobPrefix(cleaned)
	if !ok {
		return false
	}

	s.prefixes = append(s.prefixes, prefix)

	return true
}

// staticGlobPrefix extracts the leading static directory prefix (ending in "/") or exact file path of glob.
// It returns ("", false) when glob starts with a wildcard or has no static directory boundary.
func staticGlobPrefix(glob string) (string, bool) {
	cleaned := cleanGlobPath(glob)
	if cleaned == "" {
		return "", false
	}

	idx := strings.IndexAny(cleaned, "*?[{")
	if idx < 0 {
		return cleaned, true
	}

	if idx == 0 {
		return "", false
	}

	head := cleaned[:idx]
	if strings.HasSuffix(head, "/") {
		return head, true
	}

	slash := strings.LastIndex(head, "/")
	if slash < 0 {
		return "", false
	}

	return head[:slash+1], true
}

func cleanGlobPath(glob string) string {
	cleaned := strings.ReplaceAll(glob, `\`, "/")

	for {
		trimmed := strings.TrimLeft(cleaned, "/")
		trimmed = strings.TrimPrefix(trimmed, "./")

		if trimmed == cleaned {
			return cleaned
		}

		cleaned = trimmed
	}
}
