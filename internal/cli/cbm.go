package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/cbmpin"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/procexec"
)

const (
	envLocalAppData = "LOCALAPPDATA"
	goosWindows     = "windows"
	executableBits  = 0o111
)

type cbmInstallOptions struct {
	dir string
}

type cbmLookup struct {
	dir    string
	binary string
}

type cbmCandidateFile struct {
	path   string
	onPath bool
}

type cbmAlignContext struct {
	app        *Context
	asset      cbmpin.Asset
	running    string
	hasRunning bool
	hasAsset   bool
}

type cbmCandidateInfo struct {
	path    string
	version string
	sha256  string
}

type dirList []string

func (d dirList) contains(target string) bool {
	clean := filepath.Clean(target)

	return slices.ContainsFunc(d, func(candidate string) bool {
		if runtime.GOOS == goosWindows {
			return strings.EqualFold(candidate, clean)
		}

		return candidate == clean
	})
}

func newCbmCmd(host *Host) *cobra.Command {
	cbm := &cobra.Command{Use: "cbm", Short: "Manage the codebase-memory-mcp build that Concordia is tested with"}

	var opts cbmInstallOptions

	install := &cobra.Command{
		Use:   "install",
		Short: "Install the pinned codebase-memory-mcp build; it never replaces another build and does not configure your agents",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, cbmInstall(ctx, app, &opts)
		}),
	}
	install.Flags().StringVar(&opts.dir, "dir", "", "install directory (default: ~/.local/bin; on Windows %LOCALAPPDATA%\\Programs\\codebase-memory-mcp)")

	align := &cobra.Command{
		Use:   "align",
		Short: "Inspect active and installed codebase-memory-mcp binaries so Concordia shares one daemon with your AI agents",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			cbmAlign(ctx, app)

			return diag.OK, nil
		}),
	}
	cbm.AddCommand(install, align)

	return cbm
}

// CbmDeps are the CBM seams of Deps. A test replaces them; the zero value gives the real behavior.
type CbmDeps struct {
	// Find gives the CBM version and the `sha256:<hex>` of its executable file for `init` and `lock update`. An
	// empty field is not known: a test that leaves SHA256 empty never hashes the real executable. nil finds the
	// executable that the workspace names (`codebase-memory-mcp` for `init`).
	Find func(ctx context.Context) CbmBuild
	// Pin is the CBM release that `cbm install` installs and `doctor` compares the executable with. nil gives the
	// pin that is embedded in the binary (cbmpin.Default).
	Pin *cbmpin.Pin
}

// cbmPin gives the pinned CBM release: Deps.Cbm.Pin, or the pin that is embedded in the binary.
func (c *Context) cbmPin() *cbmpin.Pin {
	if c.Deps.Cbm != nil && c.Deps.Cbm.Pin != nil {
		return c.Deps.Cbm.Pin
	}

	return cbmpin.Default()
}

// markTestedBuild says in the cbm capability whether the executable is the pinned build. An executable with no
// digest, a platform that has no pinned build, and an incompatible CBM are left as they are.
func markTestedBuild(item *capability, pin *cbmpin.Pin) {
	asset, ok := pin.Asset(runtime.GOOS, runtime.GOARCH)
	if !ok || !hasComparableBuild(item) {
		return
	}

	if item.SHA256 == asset.BinarySHA256 {
		appendCapabilityDetail(item, "pinned build "+pin.Version()+", the build Concordia is tested with")

		return
	}

	detail := fmt.Sprintf("not the CBM build Concordia is tested with (pinned %s sha256:%s)", pin.Version(), firstHex(asset.BinarySHA256))
	if item.Status == statusAvailable {
		item.Status, item.Detail = statusDegraded, detail

		return
	}

	appendCapabilityDetail(item, detail)
}

// hasComparableBuild says whether the capability names an executable that can be compared with the pin.
func hasComparableBuild(item *capability) bool {
	return item.SHA256 != "" && slices.Contains([]capabilityStatus{statusAvailable, statusDegraded}, item.Status)
}

func appendCapabilityDetail(item *capability, detail string) {
	if item.Detail == "" {
		item.Detail = detail

		return
	}

	item.Detail = item.Detail + "; " + detail
}

// cbmFile is a CBM executable that `cbm install` found.
type cbmFile struct {
	// Path is the path of the file, with symbolic links resolved.
	Path string
	// SHA256 is `sha256:<hex>` of the file.
	SHA256 string
	// OnPath is true when the file was found through the PATH.
	OnPath bool
}

// cbmInstall installs the pinned CBM build. It does nothing when the pinned build is already installed, and it
// refuses when another build is: one CBM build for each user is allowed.
func cbmInstall(ctx context.Context, app *Context, opts *cbmInstallOptions) error {
	pin := app.cbmPin()

	asset, ok := pin.Asset(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return diag.Fail(diag.OBS006, diag.Detail(fmt.Sprintf("Concordia has no pinned CBM build for %s-%s", runtime.GOOS, runtime.GOARCH)))
	}

	dir, err := cbmInstallDir(app, opts)
	if err != nil {
		return err
	}

	found, err := findCbmFile(app, cbmLookup{dir: dir, binary: asset.Binary})
	if err != nil {
		return err
	}

	if found.Path != "" {
		return cbmAlreadyInstalled(app, pin, &asset, &found)
	}

	if app.Opts.Offline {
		return diag.Fail(diag.OBS006, diag.Detail("the download needs network access; --offline is set"))
	}

	path, err := cbmpin.Install(ctx, &cbmpin.Request{
		Client: app.Deps.HTTPClient,
		URL:    pin.ArchiveURL(app.IO.Getenv(cbmpin.DownloadURLEnv), &asset),
		Dir:    dir,
		Asset:  asset,
	})
	if err != nil {
		return err
	}

	app.Out(fmt.Sprintf("Installed codebase-memory-mcp %s to %s\nThe digest %s is the pinned digest.\n", pin.Version(), path, asset.BinarySHA256))
	warnWhenNotOnPath(app, dir)
	app.Out(cbmAgentsNote)

	return nil
}

// cbmAgentsNote says what `cbm install` does not do.
const cbmAgentsNote = "This command only installs the binary. It does not run `codebase-memory-mcp install`, so it does not configure your AI agents (MCP clients).\n"

// cbmAlreadyInstalled reports the CBM build that is already there: the pinned build is fine, any other is refused.
func cbmAlreadyInstalled(app *Context, pin *cbmpin.Pin, asset *cbmpin.Asset, found *cbmFile) error {
	if found.SHA256 != asset.BinarySHA256 {
		return diag.Fail(diag.OBS005, diag.Params{
			keyPath:    found.Path,
			"found":    found.SHA256,
			keyVersion: pin.Version(),
			"pinned":   asset.BinarySHA256,
		})
	}

	app.Out(fmt.Sprintf("The pinned codebase-memory-mcp build %s is already installed: %s\nNothing to do.\n", pin.Version(), found.Path))

	if !found.OnPath {
		warnWhenNotOnPath(app, filepath.Dir(found.Path))
	}

	app.Out(cbmAgentsNote)

	return nil
}

// warnWhenNotOnPath writes a warning when the directory is not in the PATH.
func warnWhenNotOnPath(app *Context, dir string) {
	if pathDirs(app).contains(dir) {
		return
	}

	app.Err(fmt.Sprintf("Warning: %s is not on the PATH. Add it, so that Concordia and your agents find codebase-memory-mcp.\n", dir))
}

// cbmInstallDir gives the install directory: the --dir value, or the default directory of the upstream installer.
func cbmInstallDir(app *Context, opts *cbmInstallOptions) (string, error) {
	switch {
	case opts != nil && opts.dir != "":
		return app.Abs(opts.dir), nil
	case runtime.GOOS == goosWindows:
		return windowsInstallDir(app)
	default:
		return unixInstallDir(app)
	}
}

// windowsInstallDir is `%LOCALAPPDATA%\Programs\codebase-memory-mcp`.
func windowsInstallDir(app *Context) (string, error) {
	local := app.IO.Getenv(envLocalAppData)
	if local == "" {
		return "", diag.Fail(diag.WRK010, diag.Detail("%LOCALAPPDATA% is not set; give the install directory with --dir"))
	}

	return filepath.Join(local, "Programs", "codebase-memory-mcp"), nil
}

// unixInstallDir is `~/.local/bin`.
func unixInstallDir(app *Context) (string, error) {
	home := app.IO.Getenv("HOME")
	if home != "" {
		return filepath.Join(home, ".local", "bin"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", diag.Fail(diag.WRK010, diag.Detail("the home directory is not known; give the install directory with --dir"))
	}

	return filepath.Join(home, ".local", "bin"), nil
}

// pathDirs gives the directories of the PATH of the run (not of the process), cleaned.
func pathDirs(app *Context) dirList {
	value := app.IO.Getenv("PATH")
	if value == "" {
		value = app.IO.Getenv("Path")
	}

	var dirs dirList

	for _, dir := range filepath.SplitList(value) {
		if dir != "" {
			dirs = append(dirs, filepath.Clean(dir))
		}
	}

	return dirs
}

// findCbmFile looks for the CBM executable in the PATH of the run, then in the install directory. It gives the
// zero value when there is none. The file is resolved through symbolic links and hashed, as
// observation.ResolveExecutable does.
func findCbmFile(app *Context, lookup cbmLookup) (cbmFile, error) {
	for _, pathDir := range pathDirs(app) {
		if candidate := filepath.Join(pathDir, lookup.binary); isExecutableFile(candidate) {
			return hashCbmFile(cbmCandidateFile{path: candidate, onPath: true})
		}
	}

	if candidate := filepath.Join(lookup.dir, lookup.binary); isExecutableFile(candidate) {
		return hashCbmFile(cbmCandidateFile{path: candidate, onPath: false})
	}

	return cbmFile{}, nil
}

// isExecutableFile says whether the path is a file that can run. Windows has no execute bit.
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	return runtime.GOOS == goosWindows || info.Mode().Perm()&executableBits != 0
}

func hashCbmFile(candidate cbmCandidateFile) (cbmFile, error) {
	resolved, err := filepath.EvalSymlinks(candidate.path)
	if err != nil {
		return cbmFile{}, diag.Fail(diag.OBS006, diag.Detail(fmt.Sprintf("cannot resolve the CBM executable %s: %s", candidate.path, err)))
	}

	sum, err := digest.OfFile(resolved)
	if err != nil {
		return cbmFile{}, diag.Fail(diag.OBS006, diag.Detail(fmt.Sprintf("cannot read the CBM executable %s: %s", candidate.path, err)))
	}

	return cbmFile{Path: resolved, SHA256: sum, OnPath: candidate.onPath}, nil
}

// cbmAlign inspects any active per-user CBM daemon and all discovered binaries on PATH and standard
// agent install directories so developers can see which binary Concordia will share with their agents.
func cbmAlign(ctx context.Context, app *Context) {
	align := newCbmAlignContext(app)
	align.reportActiveDaemon()

	candidates := align.collectCandidates()
	if len(candidates) == 0 {
		app.Out("installed builds: none found; run `concordia cbm install`\n")

		return
	}

	for _, candidate := range candidates {
		info := align.inspectCandidate(ctx, &cbmCandidateInfo{path: candidate})
		tags := align.tagsFor(info)
		app.Out(fmt.Sprintf("  %s  version=%s  %s  [%s]\n", info.path, info.version, info.sha256, strings.Join(tags, ", ")))
	}
}

func newCbmAlignContext(app *Context) *cbmAlignContext {
	running, hasRunning := observation.DiscoverRunningExecutable()
	pin := app.cbmPin()
	asset, hasAsset := pin.Asset(runtime.GOOS, runtime.GOARCH)

	return &cbmAlignContext{
		app:        app,
		asset:      asset,
		running:    running,
		hasRunning: hasRunning,
		hasAsset:   hasAsset,
	}
}

func (a *cbmAlignContext) reportActiveDaemon() {
	if a.hasRunning {
		a.app.Out(fmt.Sprintf("active daemon: %s\n", a.running))

		return
	}

	a.app.Out("active daemon: none\n")
}

func (a *cbmAlignContext) collectCandidates() []string {
	dirs := pathDirs(a.app)
	if installDir, err := cbmInstallDir(a.app, nil); err == nil {
		dirs = append(dirs, installDir)
	}

	candidates := observation.CandidateExecutables(strings.Join(dirs, string(os.PathListSeparator)), a.homeDir())

	if a.hasRunning && !slices.Contains(candidates, a.running) {
		return append([]string{a.running}, candidates...)
	}

	return candidates
}

func (a *cbmAlignContext) homeDir() string {
	if home := a.app.IO.Getenv("HOME"); home != "" {
		return home
	}

	home, _ := os.UserHomeDir()

	return home
}

func (a *cbmAlignContext) inspectCandidate(ctx context.Context, info *cbmCandidateInfo) *cbmCandidateInfo {
	info.version = probeCbmVersion(ctx, info)

	sum, err := digest.OfFile(info.path)
	if err != nil {
		sum = "unreadable"
	}

	info.sha256 = sum

	return info
}

func probeCbmVersion(ctx context.Context, info *cbmCandidateInfo) string {
	res, err := procexec.Run(ctx, info.path, []string{"--version"}, procexec.Options{Timeout: probeTimeout})
	if !probeSucceeded(&res, err) {
		return statusUnknown
	}

	if version, ok := observation.ParseVersion(res.Stdout); ok {
		return version
	}

	return statusUnknown
}

func probeSucceeded(res *procexec.Result, err error) bool {
	if err != nil {
		return false
	}

	if res.TimedOut {
		return false
	}

	return res.Code == 0
}

func (a *cbmAlignContext) tagsFor(info *cbmCandidateInfo) []string {
	var tags []string

	if info.path == a.running {
		tags = append(tags, "active-daemon")
	}

	if a.hasAsset && info.sha256 == a.asset.BinarySHA256 {
		tags = append(tags, "pinned")
	}

	return append(tags, info.supportTag())
}

func (info *cbmCandidateInfo) supportTag() string {
	assessment, _, err := observation.AssessBuild(info.version)

	switch {
	case info.version == statusUnknown:
		return statusUnknown
	case err != nil:
		return "incompatible"
	case assessment.Support == observation.VersionDegraded:
		return "degraded"
	case assessment.Probed:
		return "compatible-probed"
	default:
		return "compatible"
	}
}
