package render

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/yamlparse"
)

// Gap kinds of the pre-scan (design D4 layer 5).
const (
	GapRemoteBase           = "remote-base"
	GapRemoteChartRepo      = "remote-chart-repository"
	GapUnvendoredDependency = "unvendored-dependency"
	GapExecGenerator        = "exec-generator"
	GapKRMFunction          = "krm-function"
	GapHelmInflation        = "helm-chart-inflation"
	GapPostRenderer         = "post-renderer"
)

// finding is a gap of the pre-scan. A blocking finding means that the source must not be rendered: rendering would
// fetch something or start a program, or cannot succeed. A non-blocking finding is a request that Concordia ignores
// (the render proceeds without it) and the coverage is partial.
type finding struct {
	assurance.Gap
	Blocking bool
}

var remoteScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

type refCandidate struct {
	ref           string
	existsLocally bool
}

// isRemoteRef says that a kustomize resource, base, or component reference names something to download: a URL, a
// git address, or a `host.tld/org/repo` form that is not a local path.
func isRemoteRef(ref string, existsLocally bool) bool {
	return refCandidate{ref: ref, existsLocally: existsLocally}.isRemote()
}

func (r refCandidate) isRemote() bool {
	if r.hasRemoteMarker() {
		return true
	}

	if r.existsLocally || r.isLocalPathForm() {
		return false
	}

	host, _, hasPath := strings.Cut(r.ref, "/")

	return hasPath && strings.Contains(host, ".")
}

// isLocalPathForm says that a reference is written as a relative or absolute path.
func (r refCandidate) isLocalPathForm() bool {
	return strings.HasPrefix(r.ref, ".") || strings.HasPrefix(r.ref, "/")
}

// hasRemoteMarker says that a reference carries a URL scheme, a git address, or a `?ref=` query.
func (r refCandidate) hasRemoteMarker() bool {
	if remoteScheme.MatchString(r.ref) || strings.Contains(r.ref, "?ref=") {
		return true
	}

	return strings.HasPrefix(r.ref, "git@") || strings.HasPrefix(r.ref, "git::")
}

type yamlPath struct {
	file string
}

func readYAMLFile(target yamlPath) (any, bool) {
	data, err := os.ReadFile(target.file)
	if err != nil {
		return nil, false
	}

	v, problems := yamlparse.Parse(data)

	return v, len(problems) == 0
}

type helmScan struct {
	confined string
	chart    string
	values   []string
}

type helmScanner struct {
	confined string
	chart    string
	chartDir string
	values   []string
}

// scanHelm checks a chart in the confined copy for dependencies that are not vendored (Concordia never downloads
// them) and for post-renderer requests in the values files.
func scanHelm(req helmScan) []finding {
	scanner := &helmScanner{
		confined: req.confined,
		chart:    req.chart,
		chartDir: filepath.Join(req.confined, filepath.FromSlash(req.chart)),
		values:   req.values,
	}

	return scanner.scan()
}

func (h *helmScanner) scan() []finding {
	meta := asMap(firstYAML(yamlPath{file: filepath.Join(h.chartDir, "Chart.yaml")}))
	if meta == nil {
		return []finding{{Gap: assurance.Gap{Kind: GapMissingSource, Detail: "the chart has no readable Chart.yaml", Path: h.chart}, Blocking: true}}
	}

	out := h.dependencyFindings(h.chartDependencies(meta))

	return append(out, h.postRendererFindings()...)
}

// chartDependencies lists the dependencies of Chart.yaml and of the legacy requirements.yaml.
func (h *helmScanner) chartDependencies(meta map[string]any) []any {
	deps := asList(meta["dependencies"])
	if req := asMap(firstYAML(yamlPath{file: filepath.Join(h.chartDir, "requirements.yaml")})); req != nil {
		deps = append(deps, asList(req["dependencies"])...)
	}

	return deps
}

type chartDep struct {
	name string
	repo string
}

// isRemoteRepository says that a chart dependency repository is not a local `file://` path.
func (d chartDep) isRemoteRepository() bool {
	return d.repo != "" && !strings.HasPrefix(d.repo, "file://")
}

func (d chartDep) gapKind() string {
	if d.isRemoteRepository() {
		return GapRemoteChartRepo
	}

	return GapUnvendoredDependency
}

func (d chartDep) missingDetail() string {
	detail := "the chart dependency " + d.name + " is not in charts/ and is not downloaded"
	if d.repo != "" {
		detail += " (repository " + d.repo + ")"
	}

	return detail
}

// dependencyFindings gives a blocking finding for each dependency that is not vendored.
func (h *helmScanner) dependencyFindings(deps []any) []finding {
	var out []finding

	for _, d := range deps {
		dm := asMap(d)
		dep := chartDep{name: str(dm, "name"), repo: str(dm, "repository")}

		if dep.name == "" || vendored(h.chartDir, dep.name) {
			continue
		}

		out = append(out, finding{
			Gap:      assurance.Gap{Kind: dep.gapKind(), Detail: dep.missingDetail(), Path: h.chart + "/Chart.yaml"},
			Blocking: true,
		})
	}

	return out
}

// postRendererFindings gives a non-blocking finding for each values file of the chart that asks for a post-renderer.
func (h *helmScanner) postRendererFindings() []finding {
	var out []finding

	candidates := append([]string{path.Join(h.chart, "values.yaml")}, h.values...)
	for _, v := range candidates {
		if key, ok := findPostRenderer(firstYAML(yamlPath{file: filepath.Join(h.confined, filepath.FromSlash(v))})); ok {
			out = append(out, finding{Gap: assurance.Gap{
				Kind: GapPostRenderer, Path: v,
				Detail: "the values ask for a post-renderer (" + key + "); Concordia never starts one, so the output is without it",
			}})
		}
	}

	return out
}

func firstYAML(target yamlPath) any {
	v, _ := readYAMLFile(target)

	return v
}

// vendored says that the dependency is present in the charts directory, as a directory or as an archive.
func vendored(chartDir, name string) bool {
	switch name {
	case ".", "..":
		return false
	}

	if strings.ContainsAny(name, `/\*?[`) {
		return false
	}

	if info, err := os.Stat(filepath.Join(chartDir, "charts", name)); err == nil && info.IsDir() {
		return true
	}

	matches, _ := filepath.Glob(filepath.Join(chartDir, "charts", name+"-*.tgz"))

	return len(matches) > 0
}

// postRendererKey strips dashes and underscores so that `post-renderer` and `post_renderers` match.
var postRendererKey = strings.NewReplacer("-", "", "_", "")

// findPostRenderer looks for a post-renderer key at any depth of a values document.
func findPostRenderer(v any) (string, bool) {
	switch val := v.(type) {
	case map[string]any:
		return findPostRendererInMap(val)
	case []any:
		return findPostRendererInList(val)
	}

	return "", false
}

func findPostRendererInMap(m map[string]any) (string, bool) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		lower := strings.ToLower(postRendererKey.Replace(k))
		if lower == "postrenderer" || lower == "postrenderers" {
			return k, true
		}

		if key, ok := findPostRenderer(m[k]); ok {
			return key, true
		}
	}

	return "", false
}

func findPostRendererInList(list []any) (string, bool) {
	for _, item := range list {
		if key, ok := findPostRenderer(item); ok {
			return key, true
		}
	}

	return "", false
}

// kustomizeScanner walks the kustomization of an overlay and the local directories it refers to. It copies each
// local directory into the confined copy (the base of an overlay lives beside it, not inside it) and records the
// remote bases and the constructs that run programs.
type kustomizeScanner struct {
	copier   *copier
	seen     map[string]bool
	findings []finding
}

type kustomizeDir struct {
	dir string
}

type kustomizeFile struct {
	dir  string
	file string
}

type refCheck struct {
	label string
	dir   string
	ref   string
	file  string
}

var kustomizationNames = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// scanKustomize copies the overlay and every local base or component that it reaches, and scans their
// kustomization files. The directories stay inside the workspace root: a reference that leaves it is a gap.
func scanKustomize(c *copier, overlay string) []finding {
	s := &kustomizeScanner{copier: c, seen: map[string]bool{}}

	if gap := c.copy(overlay); gap != nil {
		return []finding{{Gap: *gap, Blocking: true}}
	}

	s.scanDir(kustomizeDir{dir: overlay})

	return s.findings
}

func (s *kustomizeScanner) add(gap assurance.Gap) {
	s.findings = append(s.findings, finding{Gap: gap, Blocking: true})
}

func (s *kustomizeScanner) scanDir(target kustomizeDir) {
	if s.seen[target.dir] {
		return
	}

	s.seen[target.dir] = true

	kfile, doc := s.readKustomization(target)
	if doc == nil {
		s.add(assurance.Gap{
			Kind:   GapMissingSource,
			Detail: "the directory " + target.dir + " has no readable kustomization file",
			Path:   target.dir,
		})

		return
	}

	if len(asList(doc["helmCharts"])) > 0 {
		s.add(assurance.Gap{
			Kind:   GapHelmInflation,
			Detail: "helmCharts needs a helm run during the build, which Concordia never starts",
			Path:   kfile.file,
		})
	}

	s.followAll(kfile, doc)
	s.scanPlugins(kfile, doc)
}

func (s *kustomizeScanner) followAll(kf kustomizeFile, doc map[string]any) {
	for _, field := range []string{"resources", "bases", "components"} {
		for _, item := range asList(doc[field]) {
			if ref, ok := item.(string); ok {
				s.follow(refCheck{label: "the reference", dir: kf.dir, ref: ref, file: kf.file})
			}
		}
	}
}

func (s *kustomizeScanner) scanPlugins(kf kustomizeFile, doc map[string]any) {
	for _, field := range []string{"generators", "transformers", "validators"} {
		for _, item := range asList(doc[field]) {
			if ref, ok := item.(string); ok {
				s.scanPlugin(pluginEntry{dir: kf.dir, file: kf.file, field: field, ref: ref})
			}
		}
	}
}

// readKustomization gives the repository path and the document of the first readable kustomization file of target.
func (s *kustomizeScanner) readKustomization(target kustomizeDir) (kf kustomizeFile, doc map[string]any) {
	for _, name := range kustomizationNames {
		candidate := filepath.Join(s.copier.in, filepath.FromSlash(target.dir), name)
		if v, ok := readYAMLFile(yamlPath{file: candidate}); ok && asMap(v) != nil {
			return kustomizeFile{dir: target.dir, file: path.Join(target.dir, name)}, asMap(v)
		}
	}

	return kustomizeFile{}, nil
}

// checkRef resolves a reference against the directory of the file that holds it. A remote reference and one that
// leaves the workspace root are findings, and ok is then false. label starts the finding detail.
func (s *kustomizeScanner) checkRef(req refCheck) (kustomizeDir, bool) {
	local := kustomizeDir{dir: path.Clean(path.Join(req.dir, req.ref))}
	// A reference that leaves the workspace root is never looked at, so no host file is read.
	escapes := path.IsAbs(req.ref) || leavesRoot(local.dir)
	exists := !escapes && s.existsInRoot(local)

	switch {
	case isRemoteRef(req.ref, exists):
		s.add(assurance.Gap{Kind: GapRemoteBase, Detail: req.label + " " + req.ref + " is remote; it is not fetched", Path: req.file})

		return local, false
	case escapes:
		s.add(assurance.Gap{Kind: GapPathEscape, Detail: req.label + " " + req.ref + " leaves the workspace root", Path: req.file})

		return local, false
	}

	return local, true
}

func (s *kustomizeScanner) existsInRoot(local kustomizeDir) bool {
	_, err := os.Lstat(filepath.Join(s.copier.root, filepath.FromSlash(local.dir)))

	return err == nil
}

// copyLocal copies a local path into the confined copy. A copy that fails is a blocking finding.
func (s *kustomizeScanner) copyLocal(local kustomizeDir) bool {
	gap := s.copier.copy(local.dir)
	if gap == nil {
		return true
	}

	s.findings = append(s.findings, finding{Gap: *gap, Blocking: true})

	return false
}

// follow copies a local resource, base, or component reference and scans it if it is a directory.
func (s *kustomizeScanner) follow(req refCheck) {
	local, ok := s.checkRef(req)
	if !ok {
		return
	}

	if !s.copyLocal(local) {
		return
	}

	info, err := os.Lstat(filepath.Join(s.copier.root, filepath.FromSlash(local.dir)))
	if err != nil {
		s.add(assurance.Gap{Kind: GapMissingSource, Detail: "the reference " + req.ref + " does not exist", Path: req.file})

		return
	}

	if info.IsDir() {
		s.scanDir(local)
	}
}

// pluginEntry is one generators, transformers, or validators entry of a kustomization file.
type pluginEntry struct {
	dir, file, field, ref string
}

// scanPlugin checks one entry of generators, transformers, or validators. Builtin plugin configurations are
// kustomize's own code; a KRM function runs a container or program, and any other plugin is an exec plugin.
func (s *kustomizeScanner) scanPlugin(pe pluginEntry) {
	text, ok := s.pluginText(pe)
	if !ok {
		return
	}

	for _, chunk := range splitDocuments(text) {
		v, _ := yamlparse.Parse([]byte(chunk.text))
		if doc := asMap(v); doc != nil {
			s.checkPluginDocument(pe, doc)
		}
	}
}

// pluginText gives the text of the plugin configuration: an inline entry is the text itself, any other entry is a
// file that is read from the confined copy only, after the copier's symlink and root checks.
func (s *kustomizeScanner) pluginText(entry pluginEntry) (string, bool) {
	if strings.Contains(entry.ref, "\n") {
		return entry.ref, true
	}

	local, ok := s.checkRef(refCheck{label: "the " + entry.field + " reference", dir: entry.dir, ref: entry.ref, file: entry.file})
	if !ok || !s.copyLocal(local) {
		return "", false
	}

	data, err := os.ReadFile(filepath.Join(s.copier.in, filepath.FromSlash(local.dir)))
	if err != nil {
		s.add(assurance.Gap{
			Kind:   GapMissingSource,
			Detail: "the " + entry.field + " file " + entry.ref + " cannot be read",
			Path:   entry.file,
		})

		return "", false
	}

	return string(data), true
}

func (s *kustomizeScanner) checkPluginDocument(e pluginEntry, doc map[string]any) {
	annotations := strMap(asMap(doc["metadata"])["annotations"])
	_, krm := annotations["config.kubernetes.io/function"]

	switch {
	case krm:
		s.add(assurance.Gap{Kind: GapKRMFunction, Detail: "the " + e.field + " entry " + e.ref + " is a KRM function, which would start a program or container", Path: e.file})
	case str(doc, "kind") == "HelmChartInflationGenerator":
		s.add(assurance.Gap{Kind: GapHelmInflation, Detail: "the " + e.field + " entry " + e.ref + " is a HelmChartInflationGenerator, which runs helm during the build and Concordia never starts", Path: e.file})
	case str(doc, "apiVersion") != "builtin":
		s.add(assurance.Gap{Kind: GapExecGenerator, Detail: "the " + e.field + " entry " + e.ref + " is an exec plugin (" + str(doc, "kind") + "), which Concordia never starts", Path: e.file})
	}
}
