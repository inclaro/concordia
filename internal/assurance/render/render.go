package render

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/procexec"
	"github.com/inclaro/concordia/internal/workspace"
)

// Options are the inputs of one render: one source of one environment.
type Options struct {
	// Pins are the renderer pins of the lockfile.
	Pins Pins
	// Run starts programs; the default is procexec.Run.
	Run renderer.Runner
	// Locate finds programs; the default is exec.LookPath.
	Locate renderer.Locator
	// Root is the workspace root (an OS path). Every declared path is read below it.
	Root string
	// Cluster is the cluster or context declared for the environment, empty when none is declared.
	Cluster string
	Source  workspace.RenderSource
	Limits  Limits
	// RequireOsSandbox is `assurance.rendering.requireOsSandbox`.
	RequireOsSandbox bool
}

// stderrTail is the number of trailing characters of renderer error output that a diagnostic keeps.
const stderrTail = 1000

const gapInterrupted = "interrupted"

var dnsName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// Render renders one source for its environment.
//
// The error is only for what stops the run: a missing, unpinned, or different renderer (CO-PRV-003, exit 5), an OS
// sandbox that is required and not available (CO-PRV-004, exit 5), or an interrupted context (the context error,
// which the caller turns into exit 130). Every problem with the content of the source is in the Result: a coverage
// gap, a failed coverage, and a diagnostic. The Result is returned with the error when there is one, with failed
// coverage, so no caller can take an interrupted render as complete.
func Render(ctx context.Context, given *Options) (*Result, error) {
	// The defaults are set on a copy: the caller's options stay as they were.
	local := *given
	opts := &local

	res := newResult(opts)

	if opts.Run == nil {
		opts.Run = procexec.Run
	}

	if opts.Locate == nil {
		opts.Locate = defaultLocator
	}

	if opts.Limits == (Limits{}) {
		opts.Limits = LimitsFrom(workspace.RenderingLimits{})
	}

	bld := &builder{ctx: docContext{environment: res.Environment, cluster: res.Cluster, namespace: defaultNamespace, location: res.Path}}

	if err := ctx.Err(); err != nil {
		bld.fail(res, assurance.Gap{Kind: gapInterrupted, Detail: "the run was interrupted before the source was rendered"})

		return res, err
	}

	switch opts.Source.Tool {
	case workspace.RenderToolPlain:
		return res, renderPlain(ctx, opts, res, bld)
	case workspace.RenderToolHelm, workspace.RenderToolKustomize:
		return res, renderTool(ctx, opts, res, bld)
	default:
		bld.fail(res, assurance.Gap{Kind: "unsupported-tool", Detail: fmt.Sprintf("the rendering tool %q is not supported", opts.Source.Tool)})

		return res, nil
	}
}

// isManifest says that a file name is a literal manifest of a plain source.
func isManifest(rel string) bool {
	base := strings.ToLower(path.Base(rel))

	switch base {
	case "kustomization.yaml", "kustomization.yml", "chart.yaml":
		return false
	}

	ext := path.Ext(base)

	return ext == ".yaml" || ext == ".yml" || ext == ".json"
}

// renderPlain reads the literal manifests. No program starts.
func renderPlain(ctx context.Context, opts *Options, res *Result, bld *builder) error {
	work, err := newWorkdir()
	if err != nil {
		bld.fail(res, assurance.Gap{Kind: "workdir", Detail: err.Error()})

		return nil
	}

	defer work.close()

	tree := newCopier(opts.Root, work)
	if gap := tree.copy(opts.Source.Path); gap != nil {
		bld.sourceFailed(res, []finding{{Gap: *gap, Blocking: true}})

		return nil
	}

	res.InputDigest = tree.inputDigest(isManifest, "tool="+workspace.RenderToolPlain)

	files := tree.manifestFiles()

	var total int64

	for _, rel := range files {
		if err := ctx.Err(); err != nil {
			bld.fail(res, assurance.Gap{Kind: gapInterrupted, Detail: "the run was interrupted while the source was read"})

			return err
		}

		data, err := os.ReadFile(filepath.Join(work.in, filepath.FromSlash(rel)))
		if err != nil {
			bld.addGap(assurance.Gap{Kind: GapUnparseableDocument, Detail: "the file cannot be read: " + err.Error(), Path: rel})

			continue
		}

		total += int64(len(data))
		if total > opts.Limits.MaxOutputBytes {
			bld.fail(res, assurance.Gap{
				Kind:   "output-limit",
				Detail: fmt.Sprintf("the manifests are larger than the limit of %d bytes", opts.Limits.MaxOutputBytes),
			})

			return nil
		}

		bld.add(input{file: rel, text: string(data), fallback: rel})
	}

	bld.finish(res, opts.Limits)

	return nil
}

// manifestFiles gives the copied manifest files, sorted.
func (c *copier) manifestFiles() []string {
	out := make([]string, 0, len(c.files))

	for p := range c.files {
		if isManifest(p) {
			out = append(out, p)
		}
	}

	sortStrings(out)

	return out
}

type toolRender struct {
	opts *Options
	work *workdir
	res  *Result
	bld  *builder
}

// renderTool runs helm or kustomize under the confinement layers of design D4.
func renderTool(ctx context.Context, opts *Options, res *Result, bld *builder) error {
	if problem := validateSource(&opts.Source); problem != "" {
		bld.sourceFailed(res, []finding{{Gap: assurance.Gap{Kind: GapInvalidSource, Detail: problem, Path: opts.Source.Path}, Blocking: true}})

		return nil
	}

	work, err := newWorkdir()
	if err != nil {
		bld.fail(res, assurance.Gap{Kind: "workdir", Detail: err.Error()})

		return nil
	}

	defer work.close()

	runner := &toolRender{opts: opts, work: work, res: res, bld: bld}

	// Layers 4 and 5: the confined copy, then the pre-scan of the copy. Nothing runs before the pre-scan is done.
	if bld.recordFindings(res, runner.prepareInputs()) {
		return nil
	}

	// The toolchain checks come after the pre-scan: a source that is refused starts no program at all.
	runName, runArgs, err := runner.buildCommand(ctx)
	if err != nil {
		bld.fail(res, assurance.Gap{})

		return err
	}

	return runner.execute(ctx, runName, runArgs)
}

func (r *toolRender) prepareInputs() []finding {
	tree := newCopier(r.opts.Root, r.work)
	if r.opts.Source.Tool == workspace.RenderToolHelm {
		return r.prepareHelm(tree)
	}

	findings := scanKustomize(tree, cleanPath(r.opts.Source.Path))
	r.res.InputDigest = tree.inputDigest(nil, "tool=kustomize")

	return findings
}

func (r *toolRender) prepareHelm(tree *copier) []finding {
	src := &r.opts.Source

	findings := copyHelm(tree, src)
	if len(findings) == 0 {
		findings = scanHelm(helmScan{confined: r.work.in, chart: cleanPath(src.Path), values: cleanPaths(src.ValuesFiles)})
	}

	r.bld.ctx.namespace = defaultNamespace
	if src.Namespace != "" {
		r.bld.ctx.namespace = src.Namespace
	}

	r.res.InputDigest = tree.inputDigest(nil, "tool=helm", "release="+helmRelease(src), "namespace="+src.Namespace, "values="+strings.Join(cleanPaths(src.ValuesFiles), ","))

	return findings
}

func (r *toolRender) buildCommand(ctx context.Context) (runName string, runArgs []string, err error) {
	bwrap, haveSandbox, err := resolveSandbox(ctx, r.opts)
	if err != nil {
		return "", nil, err
	}

	exe, id, err := ResolveRenderer(ctx, &ResolveRequest{
		Run:    r.opts.Run,
		Locate: r.opts.Locate,
		Pins:   r.opts.Pins,
		Tool:   r.opts.Source.Tool,
	})
	if err != nil {
		return "", nil, err
	}

	r.res.Renderer = &id
	r.res.Confinement = ConfinementProcess

	args := toolArguments(&r.opts.Source)
	if !haveSandbox {
		return exe, args, nil
	}

	r.res.Confinement = ConfinementProcessOS
	wrapped := bwrapArgs(sandboxSpec{Bwrap: bwrap, Executable: exe, In: r.work.in, Home: r.work.home}, append([]string{exe}, args...))

	return bwrap, wrapped, nil
}

func (r *toolRender) execute(ctx context.Context, runName string, runArgs []string) error {
	maxBuffer := int(min(r.opts.Limits.MaxOutputBytes, int64(^uint(0)>>1)))

	out, runErr := r.opts.Run(ctx, runName, runArgs, procexec.Options{
		Dir: r.work.in, Env: renderer.ChildEnv(r.work.home), Timeout: r.opts.Limits.Timeout, MaxBuffer: maxBuffer,
	})

	ok, err := r.handleOutcome(ctx, &out, runErr)
	if !ok || err != nil {
		return err
	}

	r.recordOutput(out.Stdout)

	return nil
}

func (r *toolRender) handleOutcome(ctx context.Context, out *procexec.Result, runErr error) (bool, error) {
	switch {
	case ctx.Err() != nil:
		r.bld.fail(r.res, assurance.Gap{Kind: gapInterrupted, Detail: "the run was interrupted while the source was rendering"})

		return false, ctx.Err()
	case errors.Is(runErr, procexec.ErrOutputTooLarge):
		r.bld.fail(r.res, assurance.Gap{
			Kind:   "output-limit",
			Detail: fmt.Sprintf("the rendered output is larger than the limit of %d bytes", r.opts.Limits.MaxOutputBytes),
		})

		return false, nil
	case runErr != nil:
		return false, r.handleRunError(runErr)
	case out.TimedOut:
		r.bld.fail(r.res, assurance.Gap{Kind: "time-limit", Detail: fmt.Sprintf("the render did not finish within %s", r.opts.Limits.Timeout)})

		return false, nil
	case out.Code != 0:
		r.bld.fail(r.res, assurance.Gap{
			Kind:   "render-error",
			Detail: fmt.Sprintf("%s exited with code %d: %s", r.opts.Source.Tool, out.Code, lastChars(r.work.scrub(out.Stderr), stderrTail)),
		})

		return false, nil
	}

	return true, nil
}

func (r *toolRender) handleRunError(runErr error) error {
	var spawn *procexec.SpawnError
	if errors.As(runErr, &spawn) {
		r.bld.fail(r.res, assurance.Gap{})

		return diag.Fail(diag.PRV003, diag.Detail(r.opts.Source.Tool+" cannot be started: "+r.work.scrub(spawn.Error())))
	}

	r.bld.fail(r.res, assurance.Gap{Kind: "render-error", Detail: r.work.scrub(runErr.Error())})

	return nil
}

func (r *toolRender) recordOutput(stdout string) {
	src := &r.opts.Source

	in := input{file: path.Join(cleanPath(src.Path), "rendered.yaml"), text: stdout, fallback: cleanPath(src.Path)}
	if src.Tool == workspace.RenderToolHelm {
		in.location = helmLocation(cleanPath(src.Path))
	}

	r.bld.add(in)
	r.bld.finish(r.res, r.opts.Limits)
}

func lastChars(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}

	return "..." + trimPartialRune(s[len(s)-n:])
}

// trimPartialRune discards the partial UTF-8 rune at a byte-truncated boundary.
func trimPartialRune(tail string) string {
	for tail != "" && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}

	return tail
}

// helmRelease is the release name: the declared one, else the name of the chart directory.
func helmRelease(src *workspace.RenderSource) string {
	if src.Release != "" {
		return src.Release
	}

	return path.Base(cleanPath(src.Path))
}

// validateSource checks the values that become arguments of the renderer. They are not flags, but a name that
// starts with `-` must never be taken for one, so only plain names pass.
func validateSource(src *workspace.RenderSource) string {
	if src.Tool != workspace.RenderToolHelm {
		return ""
	}

	if rel := helmRelease(src); !dnsName.MatchString(rel) {
		return fmt.Sprintf("the Helm release name %q is not a valid name", rel)
	}

	if src.Namespace != "" && !dnsName.MatchString(src.Namespace) {
		return fmt.Sprintf("the namespace %q is not a valid name", src.Namespace)
	}

	return ""
}

func cleanPath(p string) string {
	if cleaned, gap := clean(p); gap == nil {
		return cleaned
	}

	return p
}

func cleanPaths(list []string) []string {
	out := make([]string, 0, len(list))
	for _, p := range list {
		out = append(out, cleanPath(p))
	}

	return out
}

// copyHelm copies the chart and the values files.
func copyHelm(tree *copier, src *workspace.RenderSource) []finding {
	for _, p := range append([]string{src.Path}, src.ValuesFiles...) {
		if gap := tree.copy(p); gap != nil {
			return []finding{{Gap: *gap, Blocking: true}}
		}
	}

	return nil
}
