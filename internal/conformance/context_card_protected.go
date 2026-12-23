package conformance

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/workspace"
)

type protectedCollector struct {
	root     string
	patterns []string
}

type rawPattern struct {
	root  string
	value string
}

// ProtectedPaths returns the sorted list of repository-relative governance file paths
// and globs that AI coding agents must not edit unless architect mode is enabled.
func ProtectedPaths(wspace *workspace.Workspace) []string {
	collector := &protectedCollector{
		root: rootOf(wspace),
		patterns: []string{
			"concordia.yaml",
			".concordia.lock",
			"architecture/**",
			"policies/**",
			"bindings/**",
			"exceptions/**",
			"governance/**",
			"assessments/**",
		},
	}

	if wspace != nil {
		collector.addWorkspace(wspace)
	}

	return collector.finalize()
}

// IsProtectedPath reports whether repoPath matches any protected governance path for wspace.
func IsProtectedPath(wspace *workspace.Workspace, repoPath string) bool {
	normalized := rawPattern{root: rootOf(wspace), value: repoPath}.normalize()
	if normalized == "" {
		return false
	}

	matcher := fsutil.GlobMatcher(ProtectedPaths(wspace))

	return matcher(normalized)
}

func rootOf(wspace *workspace.Workspace) string {
	if wspace == nil {
		return ""
	}

	return wspace.Root
}

func (c *protectedCollector) addWorkspace(wspace *workspace.Workspace) {
	c.addAll([]string{
		wspace.Path,
		wspace.Architecture.Source,
		wspace.Exceptions.Baseline,
		wspace.Exceptions.Waivers,
	})
	c.addAll(wspace.Architecture.Patterns)
	c.addAll(wspace.Architecture.Decorators)
	c.addAll(wspace.Bindings.Files)
	c.addAll(wspace.Policies.Files)
	c.addPolicyPacks(wspace)
	c.addOptionalSections(wspace)
}

func (c *protectedCollector) addPolicyPacks(wspace *workspace.Workspace) {
	for _, pack := range wspace.Policies.Packs {
		if !strings.HasPrefix(pack.Use, "builtin:") {
			c.addOne(rawPattern{root: c.root, value: pack.Use})
		}
	}
}

func (c *protectedCollector) addOptionalSections(wspace *workspace.Workspace) {
	if wspace.ADR != nil {
		c.addAll(wspace.ADR.Files)
	}

	if wspace.Assessments != nil {
		c.addAssessmentPaths(wspace)
	}
}

func (c *protectedCollector) addAssessmentPaths(wspace *workspace.Workspace) {
	for _, item := range wspace.Assessments.Paths {
		c.addOne(rawPattern{root: c.root, value: item})
		c.addOne(rawPattern{root: c.root, value: strings.TrimSuffix(item, "/") + "/**"})
	}
}

func (c *protectedCollector) addAll(items []string) {
	for _, item := range items {
		c.addOne(rawPattern{root: c.root, value: item})
	}
}

func (c *protectedCollector) addOne(candidate rawPattern) {
	if normalized := candidate.normalize(); normalized != "" {
		c.patterns = append(c.patterns, normalized)
	}
}

func (c *protectedCollector) finalize() []string {
	slices.SortFunc(c.patterns, canonjson.CompareUTF16)

	return slices.Compact(c.patterns)
}

func (p rawPattern) normalize() string {
	trimmed := rawPattern{root: p.root, value: strings.TrimSpace(p.value)}
	if trimmed.value == "" || trimmed.isRemote() {
		return ""
	}

	cleaned := rawPattern{
		root:  p.root,
		value: strings.TrimPrefix(path.Clean(fsutil.ToPosix(trimmed.relativize())), "./"),
	}
	if cleaned.isInvalidClean() {
		return ""
	}

	return cleaned.value
}

func (p rawPattern) relativize() string {
	if !filepath.IsAbs(p.value) || p.root == "" {
		return p.value
	}

	rel, err := filepath.Rel(p.root, p.value)
	if err != nil || strings.HasPrefix(rel, "..") {
		return p.value
	}

	return rel
}

func (p rawPattern) isRemote() bool {
	if strings.HasPrefix(p.value, "http://") {
		return true
	}

	return strings.HasPrefix(p.value, "https://")
}

func (p rawPattern) isInvalidClean() bool {
	if p.value == "." || p.value == "" {
		return true
	}

	return strings.HasPrefix(p.value, "..")
}
