package conformance

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

type targetResolver struct {
	nodeIndex   map[string]*intent.NodeDeclaration
	resolvedIDs map[string]struct{}
	root        string
	bindings    []binding.Binding
	fileNodes   []observation.ObservedNode
	files       []string
}

type targetSpec struct {
	rawTrimmed string
	norm       string
	absTarget  string
	isDir      bool
	isFile     bool
	knownDir   bool
}

type dirWalkStep struct {
	entry   fs.DirEntry
	walkErr error
	absDir  string
	current string
}

func resolveCardTargets(input *ContextCardInput, nodeIndex map[string]*intent.NodeDeclaration) (files, nodeIDs []string) {
	resolver := &targetResolver{
		nodeIndex:   nodeIndex,
		resolvedIDs: map[string]struct{}{},
		bindings:    input.Bindings,
		fileNodes:   make([]observation.ObservedNode, 0, len(input.Targets)*2),
		root:        rootOf(input.Workspace),
	}

	resolver.addTargets(input)
	resolver.resolveFileNodes()

	return resolver.finalize()
}

func (r *targetResolver) addTargets(input *ContextCardInput) {
	for _, raw := range input.Targets {
		r.addTarget(rawPattern{root: r.root, value: raw})
	}
}

func (r *targetResolver) addTarget(raw rawPattern) {
	trimmed := strings.TrimSpace(raw.value)
	if trimmed == "" {
		return
	}

	candidateID := strings.TrimPrefix(trimmed, calmNodePrefix)
	if _, ok := r.nodeIndex[candidateID]; ok {
		r.resolvedIDs[candidateID] = struct{}{}

		return
	}

	norm := rawPattern{root: r.root, value: trimmed}.normalizeTarget()
	r.files = append(r.files, norm)
	r.appendTargetNodes(&targetSpec{rawTrimmed: trimmed, norm: norm})
}

func (r *targetResolver) resolveFileNodes() {
	if len(r.fileNodes) == 0 || len(r.bindings) == 0 {
		return
	}

	resolved := binding.Resolve(r.bindings, r.fileNodes, nil)
	for _, calmIDs := range resolved.ByObserved {
		r.recordCalmIDs(calmIDs)
	}
}

func (r *targetResolver) recordCalmIDs(calmIDs []string) {
	for _, calmID := range calmIDs {
		if _, ok := r.nodeIndex[calmID]; ok {
			r.resolvedIDs[calmID] = struct{}{}
		}
	}
}

func (r *targetResolver) finalize() (files, nodeIDs []string) {
	slices.SortFunc(r.files, canonjson.CompareUTF16)
	files = slices.Compact(r.files)

	nodeIDs = make([]string, 0, len(r.resolvedIDs))
	for id := range r.resolvedIDs {
		nodeIDs = append(nodeIDs, id)
	}

	slices.SortFunc(nodeIDs, canonjson.CompareUTF16)

	return files, nodeIDs
}

func (p rawPattern) normalizeTarget() string {
	if p.isRootMarker() || p.isWorkspaceRoot() {
		return "."
	}

	if norm := p.normalize(); norm != "" {
		return norm
	}

	cleaned := strings.TrimPrefix(path.Clean(fsutil.ToPosix(p.value)), "./")
	if cleaned == "" {
		return "."
	}

	return cleaned
}

func (p rawPattern) isRootMarker() bool {
	return p.value == "." || p.value == "./"
}

func (p rawPattern) isWorkspaceRoot() bool {
	if !filepath.IsAbs(p.value) || p.root == "" {
		return false
	}

	rel, err := filepath.Rel(p.root, p.value)

	return err == nil && rel == "."
}

func (r *targetResolver) appendTargetNodes(spec *targetSpec) {
	r.inspectTarget(spec)
	spec.knownDir = spec.isKnownDir()

	if spec.norm != "." {
		r.fileNodes = append(r.fileNodes, observation.ObservedNode{
			ObservedID: "file:" + spec.norm,
			Label:      labelFile,
			FilePath:   spec.norm,
		})
	}

	if spec.isFile {
		return
	}

	r.appendDirProbe(spec)

	if spec.isDir {
		r.appendExistingDirFiles(spec)
	}

	r.appendDescendantProbes(spec)
}

func (spec *targetSpec) isKnownDir() bool {
	if spec.norm == "." || spec.isDir {
		return true
	}

	return strings.HasSuffix(fsutil.ToPosix(spec.rawTrimmed), "/")
}

func (r *targetResolver) appendDirProbe(spec *targetSpec) {
	dirProbe := probePlaceholder
	if spec.norm != "." {
		dirProbe = strings.TrimSuffix(spec.norm, "/") + "/" + probePlaceholder
	}

	r.fileNodes = append(r.fileNodes, observation.ObservedNode{
		ObservedID: "dir:" + spec.norm,
		Label:      labelFile,
		FilePath:   dirProbe,
	})
}

func (r *targetResolver) inspectTarget(spec *targetSpec) {
	if r.root == "" {
		return
	}

	if spec.norm == "." {
		spec.absTarget = r.root
	} else {
		spec.absTarget = filepath.Join(r.root, filepath.FromSlash(spec.norm))
	}

	info, err := os.Stat(spec.absTarget)
	if err != nil {
		return
	}

	spec.isDir = info.IsDir()
	spec.isFile = !info.IsDir()
}

func (r *targetResolver) appendExistingDirFiles(spec *targetSpec) {
	_ = filepath.WalkDir(spec.absTarget, func(current string, entry fs.DirEntry, walkErr error) error {
		return r.visitDirEntry(&dirWalkStep{
			absDir:  spec.absTarget,
			current: current,
			entry:   entry,
			walkErr: walkErr,
		})
	})
}

func (r *targetResolver) visitDirEntry(step *dirWalkStep) error {
	if step.walkErr != nil {
		return step.walkErr
	}

	if step.entry.IsDir() {
		return step.checkSkippedDir()
	}

	if !step.entry.Type().IsRegular() {
		return nil
	}

	rel, relErr := fsutil.ToPosixRelative(r.root, step.current)
	if relErr != nil {
		return relErr
	}

	rel = strings.TrimPrefix(rel, "./")
	r.fileNodes = append(r.fileNodes, observation.ObservedNode{
		ObservedID: "file:" + rel,
		Label:      labelFile,
		FilePath:   rel,
	})

	return nil
}

func (step *dirWalkStep) checkSkippedDir() error {
	if step.current != step.absDir && step.isSkippedTargetDir() {
		return filepath.SkipDir
	}

	return nil
}

func (step *dirWalkStep) isSkippedTargetDir() bool {
	switch step.entry.Name() {
	case ".git", "node_modules", ".concordia", "dist":
		return true
	default:
		return false
	}
}

func (r *targetResolver) appendDescendantProbes(spec *targetSpec) {
	for bindingIdx := range r.bindings {
		bnd := &r.bindings[bindingIdx]
		if bnd.Status == binding.StatusProposed {
			continue
		}

		r.appendBindingProbes(bindingIdx, bnd, spec)
	}
}

func (r *targetResolver) appendBindingProbes(bindingIdx int, bnd *binding.Binding, spec *targetSpec) {
	for matchIdx := range bnd.Match {
		match := &bnd.Match[matchIdx]
		if match.Kind != binding.MatchSourceRoot {
			continue
		}

		req := &dirProbeRequest{
			rawPattern: match.Value,
			dir:        spec.norm,
			knownDir:   spec.knownDir,
		}
		if probe, ok := descendantProbeForPattern(req); ok {
			r.fileNodes = append(r.fileNodes, observation.ObservedNode{
				ObservedID: fmt.Sprintf("dirprobe:%d:%d:%s", bindingIdx, matchIdx, spec.norm),
				Label:      labelFile,
				FilePath:   probe,
			})
		}
	}
}
