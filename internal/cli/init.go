package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/policy/packs"
	"github.com/inclaro/concordia/internal/trust"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	defaultArchitecture = "architecture/architecture.json"
	policyFile          = "policies/default.policy.yaml"
	bindingsFile        = "bindings/concordia.bindings.yaml"
	waiversFile         = "exceptions/waivers.yaml"
	apiVersion          = "concordia.io/v1alpha1"
	yamlIndent          = 2
	scriptMode          = 0o755
	presetServices      = "services"
	presetMonolith      = "modular-monolith"
	presetCustom        = "custom"
	presetCore          = "core"
	coreName            = "core"
	ciGithub            = "github"
	ciGitlab            = "gitlab"
	ciGeneric           = "generic"
	cbmInstallComment   = "Install the pinned codebase-memory-mcp build (the default directory ~/.local/bin is not on the PATH of a runner)."
	goInstallCommand    = "go install github.com/inclaro/concordia/cmd/concordia@latest"
)

var (
	gitignoreLines = []string{"build/concordia/", ".concordia/"}

	architectureStart = "{\n  \"$schema\": \"" + intent.CalmSchemaID(workspace.LatestCalmSchemaVersion) +
		"\",\n  \"nodes\": [],\n  \"relationships\": []\n}\n"

	unsafeNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	nameEdges       = regexp.MustCompile(`^[-.]+|-+$`)
	lineBreak       = regexp.MustCompile(`\r?\n`)
)

type initOptions struct {
	calm   string
	preset string
	ci     string
	force  bool
}

func newInitCmd(host *Host) *cobra.Command {
	var opts initOptions

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter Concordia workspace",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, initHandler(ctx, app, opts)
		}),
	}

	cmd.Flags().StringVar(&opts.calm, "calm", "", "existing CALM architecture file")
	addChoiceFlag(cmd, choiceFlag{target: &opts.preset, name: "preset", usage: "starter policy", choices: []string{presetMonolith, presetServices, presetCustom, presetCore}})
	addChoiceFlag(cmd, choiceFlag{target: &opts.ci, name: "ci", usage: "CI template", choices: []string{ciGithub, ciGitlab, ciGeneric}})
	cmd.Flags().BoolVar(&opts.force, "force", false, "overwrite existing files")

	return cmd
}

func encodeYAML(value any) (string, error) {
	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(yamlIndent)

	if err := enc.Encode(value); err != nil {
		return "", fmt.Errorf("encode YAML: %w", err)
	}

	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("encode YAML: %w", err)
	}

	return buf.String(), nil
}

type metadata struct {
	ID      string `yaml:"id"`
	Version string `yaml:"version"`
}

type subject struct {
	NodeTypes []string `yaml:"nodeTypes"`
}

type edgeSet struct {
	Edges []string `yaml:"edges"`
}

type requirement struct {
	GraphProperty string   `yaml:"graphProperty"`
	CollapseBy    string   `yaml:"collapseBy"`
	Edges         []string `yaml:"edges"`
}

type policyRule struct {
	DeclaredOnly *edgeSet     `yaml:"declaredOnly,omitempty"`
	Require      *requirement `yaml:"require,omitempty"`
	ID           string       `yaml:"id"`
	Name         string       `yaml:"name"`
	Severity     string       `yaml:"severity"`
	Subject      subject      `yaml:"subject"`
}

type policyPack struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   metadata     `yaml:"metadata"`
	Rules      []policyRule `yaml:"rules"`
}

func policyContent(plan *initPlan) (string, error) {
	rules := []policyRule{}

	switch plan.preset {
	case presetServices:
		rules = append(rules, policyRule{
			ID:           "CO-DECL-001",
			Name:         "Services only depend on declared architecture relationships",
			Severity:     "error",
			Subject:      subject{NodeTypes: []string{"service", "database", "webclient"}},
			DeclaredOnly: &edgeSet{Edges: []string{edgeKindImports, edgeKindCalls}},
		})
	case presetMonolith:
		rules = append(rules, policyRule{
			ID:       "CO-CYC-001",
			Name:     "No dependency cycles between modules",
			Severity: "error",
			Subject:  subject{NodeTypes: []string{"service", "system"}},
			Require:  &requirement{GraphProperty: "acyclic", Edges: []string{edgeKindImports, "CALLS"}, CollapseBy: "architectureBinding"},
		})
	}

	return encodeYAML(policyPack{
		APIVersion: apiVersion,
		Kind:       "PolicyPack",
		Metadata:   metadata{ID: "default", Version: "1.0.0"},
		Rules:      rules,
	})
}

type initProject struct {
	Name    string   `yaml:"name"`
	Root    string   `yaml:"root"`
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

type initPackUse struct {
	Use string `yaml:"use"`
}

type initWorkspace struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name   string `yaml:"name"`
		Preset string `yaml:"preset"`
	} `yaml:"metadata"`
	Architecture struct {
		Source string `yaml:"source"`
	} `yaml:"architecture"`
	Observation struct {
		Provider  string        `yaml:"provider"`
		IndexMode string        `yaml:"indexMode"`
		Projects  []initProject `yaml:"projects"`
	} `yaml:"observation"`
	Bindings struct {
		Files []string `yaml:"files"`
	} `yaml:"bindings"`
	Policies struct {
		Files []string      `yaml:"files"`
		Packs []initPackUse `yaml:"packs,omitempty"`
	} `yaml:"policies"`
	Exceptions struct {
		Baseline string `yaml:"baseline"`
		Waivers  string `yaml:"waivers"`
	} `yaml:"exceptions"`
	Check struct {
		Unknown         string  `yaml:"unknown"`
		FailOn          string  `yaml:"failOn"`
		MinimumCoverage float64 `yaml:"minimumCoverage"`
	} `yaml:"check"`
}

func workspaceContent(plan *initPlan) (string, error) {
	source, projectName, preset := plan.source, plan.projectName, plan.preset

	var wsp initWorkspace

	wsp.APIVersion = apiVersion
	wsp.Kind = "Workspace"
	wsp.Metadata.Name = projectName
	wsp.Metadata.Preset = preset
	wsp.Architecture.Source = source
	wsp.Observation.Provider = "codebase-memory-mcp"
	wsp.Observation.IndexMode = string(workspace.IndexModeModerate)
	wsp.Observation.Projects = []initProject{{
		Name:    projectName,
		Root:    ".",
		Include: []string{"**"},
		Exclude: []string{"node_modules/**", "dist/**", "build/**"},
	}}
	wsp.Bindings.Files = []string{bindingsFile}
	wsp.Policies.Files = []string{"policies/**/*.policy.yaml"}

	if preset == presetCore {
		wsp.Policies.Packs = []initPackUse{{Use: packs.Prefix + coreName}}
	}

	wsp.Exceptions.Baseline = workspace.DefaultBaseline
	wsp.Exceptions.Waivers = waiversFile
	wsp.Check.MinimumCoverage = workspace.DefaultMinimumCoverage
	wsp.Check.Unknown = string(workspace.UnknownFail)
	wsp.Check.FailOn = string(diag.SeverityError)

	return encodeYAML(wsp)
}

type starterFile struct {
	rel     string
	content string
}

type fileWriteTarget struct {
	write func() error
	abs   string
}

// ciTemplate gives the path (with "/") and the content of the CI template.
func ciTemplate(plan *initPlan) starterFile {
	switch cmp.Or(plan.opts.ci, ciGithub) {
	case ciGitlab:
		return starterFile{
			rel: ".gitlab/concordia.gitlab-ci.yml",
			content: `concordia:
  image: golang:1
  script:
    - ` + goInstallCommand + `
    # ` + cbmInstallComment + `
    - concordia cbm install --dir "$HOME/.local/bin"
    - export PATH="$HOME/.local/bin:$PATH"
    - concordia index
    - concordia check --format junit --output build/concordia/results.xml
  artifacts:
    when: always
    paths:
      - build/concordia/results.json
    reports:
      junit: build/concordia/results.xml
`,
		}
	case ciGeneric:
		return starterFile{
			rel: "ci/concordia.sh",
			content: `#!/usr/bin/env sh
set -eu
# ` + cbmInstallComment + `
concordia cbm install
export PATH="$HOME/.local/bin:$PATH"
concordia index
concordia check --format json --output build/concordia/results.json
`,
		}
	default:
		return starterFile{
			rel: ".github/workflows/concordia.yml",
			content: `name: concordia
on:
  pull_request:
  push:
    branches: [main]
jobs:
  concordia:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      security-events: write
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
        with:
          go-version: "1.27"
      - run: ` + goInstallCommand + `
      # ` + cbmInstallComment + `
      - run: concordia cbm install --dir "$HOME/.local/bin" && echo "$HOME/.local/bin" >> "$GITHUB_PATH"
      - run: concordia index
      - run: concordia check --format sarif --output build/concordia/results.sarif
      - uses: github/codeql-action/upload-sarif@v3
        if: always()
        with:
          sarif_file: build/concordia/results.sarif
      - uses: actions/upload-artifact@v4
        if: always()
        with:
          name: concordia-results
          path: build/concordia/results.json
`,
		}
	}
}

// initWriter writes the files of `init`: it keeps existing files unless force is set.
type initWriter struct {
	app   *Context
	root  string
	force bool
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)

	return err == nil
}

func (w *initWriter) rel(target *fileWriteTarget) string {
	rel, err := fsutil.ToPosixRelative(w.root, target.abs)
	if err != nil {
		return fsutil.ToPosix(target.abs)
	}

	return rel
}

// writeWith writes a file with the given writer and reports it. An existing file
// is kept (with a CO-WRK-005 warning) unless force is set.
func (w *initWriter) writeWith(target *fileWriteTarget) error {
	if !w.force && fileExists(target.abs) {
		w.app.Logger.Diagnostics([]diag.Diagnostic{diag.New(diag.WRK005, diag.Params{keyPath: w.rel(target)})})

		return nil
	}

	if err := target.write(); err != nil {
		return err
	}

	w.app.Out("wrote " + w.rel(target) + "\n")

	return nil
}

func (w *initWriter) write(file starterFile) error {
	abs := filepath.Join(w.root, filepath.FromSlash(file.rel))

	return w.writeWith(&fileWriteTarget{
		abs: abs,
		write: func() error {
			if strings.HasPrefix(file.content, "#!") {
				return fsutil.WriteFileAtomicMode(abs, []byte(file.content), scriptMode)
			}

			return fsutil.WriteFileAtomic(abs, []byte(file.content))
		},
	})
}

// updateGitignore adds the Concordia lines that .gitignore does not have.
func (w *initWriter) updateGitignore() error {
	giPath := filepath.Join(w.root, ".gitignore")

	current, err := os.ReadFile(giPath) //nolint:gosec // the path is the .gitignore of the workspace root.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read .gitignore: %w", err)
	}

	missing := missingGitignoreLines(current)
	if len(missing) == 0 {
		return nil
	}

	prefix := string(current)
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		prefix += "\n"
	}

	if err := fsutil.WriteFileAtomic(giPath, []byte(prefix+strings.Join(missing, "\n")+"\n")); err != nil {
		return fmt.Errorf("write .gitignore: %w", err)
	}

	w.app.Out("updated .gitignore\n")

	return nil
}

func missingGitignoreLines(current []byte) []string {
	present := map[string]bool{}
	for _, line := range lineBreak.Split(string(current), -1) {
		present[strings.TrimSpace(line)] = true
	}

	missing := make([]string, 0, len(gitignoreLines))
	for _, line := range gitignoreLines {
		if !present[line] {
			missing = append(missing, line)
		}
	}

	return missing
}

// defaultCbmBuild gives the version and the file digest of the CBM executable. Deps.Cbm.Find replaces the detection.
func defaultCbmBuild(ctx context.Context, app *Context, executable string) CbmBuild {
	if app.Deps.Cbm != nil && app.Deps.Cbm.Find != nil {
		return app.Deps.Cbm.Find(ctx)
	}

	return detectCbmBuild(ctx, executable)
}

// initPlan is what `init` writes: the workspace root, options, architecture source, project name and preset.
type initPlan struct {
	root        string
	source      string
	projectName string
	preset      string
	opts        initOptions
}

func newInitPlan(app *Context, opts initOptions) *initPlan {
	root := filepath.Dir(app.WorkspacePath)
	projectName := nameEdges.ReplaceAllString(unsafeNameChars.ReplaceAllString(filepath.Base(root), "-"), "")

	return &initPlan{
		root:        root,
		opts:        opts,
		source:      cmp.Or(opts.calm, defaultArchitecture),
		projectName: cmp.Or(projectName, "project"),
		preset:      cmp.Or(opts.preset, presetCustom),
	}
}

func initHandler(ctx context.Context, app *Context, opts initOptions) error {
	plan := newInitPlan(app, opts)
	out := &initWriter{app: app, root: plan.root, force: opts.force}

	if err := out.writeStarterFiles(ctx, plan); err != nil {
		return err
	}

	if err := out.updateGitignore(); err != nil {
		return err
	}

	return validateInit(app, plan)
}

func (w *initWriter) writeStarterFiles(ctx context.Context, plan *initPlan) error {
	wsText, err := workspaceContent(plan)
	if err != nil {
		return err
	}

	wsTarget := &fileWriteTarget{
		abs:   w.app.WorkspacePath,
		write: func() error { return fsutil.WriteFileAtomic(w.app.WorkspacePath, []byte(wsText)) },
	}
	if err := w.writeWith(wsTarget); err != nil {
		return err
	}

	if err := w.writeFixedFiles(plan); err != nil {
		return err
	}

	lock := newInitLock(ctx, w.app, plan)
	lockPath := workspace.LockPathFor(w.root)

	lockTarget := &fileWriteTarget{
		abs:   lockPath,
		write: func() error { return workspace.WriteLock(lockPath, lock) },
	}
	if err := w.writeWith(lockTarget); err != nil {
		return err
	}

	return w.write(ciTemplate(plan))
}

// writeFixedFiles writes the starter architecture (unless the user brings one), the bindings, the policy and the waivers.
func (w *initWriter) writeFixedFiles(plan *initPlan) error {
	policyText, err := policyContent(plan)
	if err != nil {
		return err
	}

	files := []starterFile{
		{rel: bindingsFile, content: "apiVersion: " + apiVersion + "\nkind: BindingSet\nbindings: []\n"},
		{rel: policyFile, content: policyText},
		{rel: waiversFile, content: "waivers: []\n"},
	}

	if plan.opts.calm == "" {
		files = slices.Insert(files, 0, starterFile{rel: defaultArchitecture, content: architectureStart})
	}

	for _, file := range files {
		if err := w.write(file); err != nil {
			return err
		}
	}

	return nil
}

// newInitLock is the lock that records the codebase-memory version, its profile, the CALM schema and the built-in pack.
func newInitLock(ctx context.Context, app *Context, plan *initPlan) *workspace.Lockfile {
	build := defaultCbmBuild(ctx, app, defaultCbmExecutable)
	lock := workspace.NewLock(build.Version, "")
	lock.Resolved.CBM.SHA256 = build.SHA256
	lock.Resolved.CBM.NormalizationVersion = observation.NormalizationVersion

	if profile, ok := observation.ProfileFor(build.Version, observation.AdapterSchema); ok {
		lock.Resolved.CBM.Profile = &workspace.LockProfile{ID: profile.ID, Digest: profile.Digest}
	}

	lock.Resolved.Calm.SchemaVersion = initCalmSchemaVersion(plan)

	if plan.preset == presetCore {
		lock.Packs = append(lock.Packs, builtinCoreLockPack())
	}

	return lock
}

// initCalmSchemaVersion is the CALM schema release of the lock: the latest for the starter architecture, else the
// release of the given document, or the default one when it cannot be read.
func initCalmSchemaVersion(plan *initPlan) string {
	calm := plan.opts.calm
	if calm == "" {
		return workspace.LatestCalmSchemaVersion
	}

	calmPath := filepath.FromSlash(calm)
	if !filepath.IsAbs(calmPath) {
		calmPath = filepath.Join(plan.root, calmPath)
	}

	// On error validateInit reports the same CO-INT-001 or CO-INT-003 later.
	if version, err := intent.ReadSchemaVersion(plan.root, calmPath, calm); err == nil {
		return version
	}

	return workspace.DefaultCalmSchemaVersion
}

// validateInit checks what is on disk: the workspace, the architecture and the starter policy.
func validateInit(app *Context, plan *initPlan) error {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return err
	}

	arch, err := loadInitArchitecture(wsp, plan)
	if err != nil {
		return err
	}

	if err := policy.ThrowOnErrors(arch.Diagnostics); err != nil {
		return err
	}

	if arch.Model == nil {
		return nil
	}

	if err := compileInitPolicies(wsp, arch.Model); err != nil {
		return err
	}

	app.Out("initialized: workspace, architecture, and policies are valid\n")

	return nil
}

// loadInitArchitecture loads the architecture of the workspace, or the one that init wrote when the workspace names none.
func loadInitArchitecture(wsp *workspace.Workspace, plan *initPlan) (intent.LoadResult, error) {
	urlMapping, err := intent.LoadURLMapping(wsp)
	if err != nil {
		return intent.LoadResult{}, fmt.Errorf("read the URL mapping: %w", err)
	}

	resolveAll := func(paths []string) []string {
		resolved := make([]string, len(paths))
		for i, p := range paths {
			resolved[i] = wsp.ResolveInRoot(p)
		}

		return resolved
	}

	return intent.LoadArchitecture(wsp.ResolveInRoot(cmp.Or(wsp.Architecture.Source, plan.source)), intent.LoadContext{
		Root:       wsp.Root,
		URLMapping: urlMapping,
		Patterns:   resolveAll(wsp.Architecture.Patterns),
		Decorators: resolveAll(wsp.Architecture.Decorators),
		Trust:      trust.FromWorkspace(wsp),
	}), nil
}

// compileInitPolicies compiles the starter policy and the policy packs of the workspace against the architecture.
func compileInitPolicies(wsp *workspace.Workspace, model *intent.ArchitectureModel) error {
	files, err := policy.ReadPolicyFiles(wsp.Root, []string{policyFile})
	if err != nil {
		return err
	}

	packFiles, problems := policy.ResolvePacks(wsp.Root, wsp.Policies.Packs)
	if err := policy.ThrowOnErrors(problems); err != nil {
		return err
	}

	files = append(files, packFiles...)

	caps := policy.ProviderCaps{SupportedCanonicalKinds: observation.SupportedCanonicalKinds()}

	compiled, err := policy.CompilePolicies(files, model, caps, nil)
	if err != nil {
		return err
	}

	return policy.ThrowOnErrors(compiled.Diagnostics)
}

// builtinCoreLockPack gives the lock entry of the built-in core pack.
func builtinCoreLockPack() workspace.LockPack {
	text, _ := packs.Source(coreName)
	info, _ := policy.DescribePack(policy.PolicyFile{Path: packs.Prefix + coreName, Text: string(text)})

	return workspace.LockPack{ID: info.ID, Version: info.Version, Source: packs.Prefix + coreName, SHA256: digest.OfBytes(text)}
}
