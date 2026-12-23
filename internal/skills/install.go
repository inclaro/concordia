// Package skills installs embedded Concordia AI agent skills, MCP server registrations,
// and executable PreToolUse/PostToolUse hooks for supported coding agent harnesses.
package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/fsutil"
	rootSkills "github.com/inclaro/concordia/skills"
)

// Supported agent harness targets.
const (
	AgentClaude      = "claude"
	AgentCursor      = "cursor"
	AgentCodex       = "codex"
	AgentAntigravity = "antigravity"
	AgentGeneric     = "generic"

	ScopeProject = "project"
	ScopeUser    = "user"

	skillDirMode = 0o750
	keyCommand   = "command"
	hookMatcher  = "Edit|Write|MultiEdit"
	dirClaude    = ".claude"
	dirCursor    = ".cursor"
	dirGemini    = ".gemini"
	dirSkills    = "skills"
	fileMCPJSON  = "mcp.json"
)

// SupportedAgents lists the valid values for Options.Agent.
var SupportedAgents = []string{AgentClaude, AgentCursor, AgentCodex, AgentAntigravity, AgentGeneric}

// ErrUnknownAgent indicates an unsupported --agent value.
var ErrUnknownAgent = errors.New("unsupported agent")

// ErrUnknownSkill indicates a requested skill name does not exist in the embedded bundle.
var ErrUnknownSkill = errors.New("unknown skill")

// ErrInvalidScope indicates an unsupported --scope value.
var ErrInvalidScope = errors.New("unsupported scope")

// Options configures Install.
type Options struct {
	Agent        string
	Scope        string
	ProjectRoot  string
	HomeDir      string
	DirOverride  string
	Skills       []string
	InstallMCP   bool
	InstallHooks bool
	DryRun       bool
}

// Result summarizes files written (or planned in DryRun) by Install.
type Result struct {
	Agent       string   `json:"agent"`
	Scope       string   `json:"scope"`
	SkillsDir   string   `json:"skillsDir"`
	Installed   []string `json:"installed"`
	ConfigFiles []string `json:"configFiles,omitempty"`
	DryRun      bool     `json:"dryRun"`
}

type agentScopeKey struct {
	agent string
	scope string
}

type configRegistrar struct {
	register func(*Options) (string, error)
	enabled  bool
}

type skillCatalog struct {
	available []string
}

type skillTarget struct {
	name    string
	destDir string
	dryRun  bool
}

type embeddedFileCopy struct {
	srcPath  string
	destPath string
}

type hookSpec struct {
	matcher string
	command string
}

type jsonConfigFile struct {
	path string
}

// Install writes embedded Concordia skills (and optional MCP/hook registrations) for opts.Agent.
func Install(opts *Options) (*Result, error) {
	res, selected, err := prepareInstall(opts)
	if err != nil {
		return nil, err
	}

	if err := installSelectedSkills(opts, res, selected); err != nil {
		return nil, err
	}

	if err := applyConfigRegistrations(opts, res); err != nil {
		return nil, err
	}

	return res, nil
}

func prepareInstall(opts *Options) (*Result, []string, error) {
	if err := validateOptions(opts); err != nil {
		return nil, nil, err
	}

	selected, err := selectSkills(opts)
	if err != nil {
		return nil, nil, err
	}

	targetDir, err := resolveSkillsDir(opts)
	if err != nil {
		return nil, nil, err
	}

	res := &Result{
		Agent:     opts.Agent,
		Scope:     effectiveScope(opts),
		SkillsDir: targetDir,
		Installed: make([]string, 0, len(selected)),
		DryRun:    opts.DryRun,
	}

	return res, selected, nil
}

func installSelectedSkills(opts *Options, res *Result, selected []string) error {
	for _, name := range selected {
		target := skillTarget{
			name:    name,
			destDir: filepath.Join(res.SkillsDir, name),
			dryRun:  opts.DryRun,
		}
		if err := target.install(); err != nil {
			return err
		}

		res.Installed = append(res.Installed, name)
	}

	return nil
}

func applyConfigRegistrations(opts *Options, res *Result) error {
	steps := []configRegistrar{
		{enabled: opts.InstallMCP, register: registerMCP},
		{enabled: opts.InstallHooks, register: registerHooks},
	}

	for _, step := range steps {
		if err := applyConfigStep(step, opts, res); err != nil {
			return err
		}
	}

	return nil
}

func applyConfigStep(step configRegistrar, opts *Options, res *Result) error {
	if !step.enabled {
		return nil
	}

	cfgPath, err := step.register(opts)
	if err != nil {
		return err
	}

	if cfgPath != "" {
		res.ConfigFiles = append(res.ConfigFiles, cfgPath)
	}

	return nil
}

func validateOptions(opts *Options) error {
	if !slices.Contains(SupportedAgents, opts.Agent) {
		return fmt.Errorf("%w %q (supported: %s)", ErrUnknownAgent, opts.Agent, strings.Join(SupportedAgents, ", "))
	}

	scope := effectiveScope(opts)
	if scope != ScopeProject && scope != ScopeUser {
		return fmt.Errorf("%w %q (supported: project, user)", ErrInvalidScope, opts.Scope)
	}

	return nil
}

func effectiveScope(opts *Options) string {
	if opts.Scope == "" {
		return ScopeProject
	}

	return opts.Scope
}

func selectSkills(opts *Options) ([]string, error) {
	available, err := rootSkills.Names()
	if err != nil {
		return nil, fmt.Errorf("list embedded skills: %w", err)
	}

	if len(opts.Skills) == 0 {
		return available, nil
	}

	return skillCatalog{available: available}.selectRequested(opts)
}

func (c skillCatalog) selectRequested(opts *Options) ([]string, error) {
	selected := make([]string, 0, len(opts.Skills))
	for _, name := range opts.Skills {
		if !slices.Contains(c.available, name) {
			return nil, fmt.Errorf("%w %q (available: %s)", ErrUnknownSkill, name, strings.Join(c.available, ", "))
		}

		if !slices.Contains(selected, name) {
			selected = append(selected, name)
		}
	}

	slices.Sort(selected)

	return selected, nil
}

func resolveSkillsDir(opts *Options) (string, error) {
	if opts.DirOverride != "" {
		return opts.DirOverride, nil
	}

	base, err := resolveBaseDir(opts)
	if err != nil {
		return "", err
	}

	return joinSegments(base, agentSkillsSegments(opts)), nil
}

func resolveBaseDir(opts *Options) (string, error) {
	if effectiveScope(opts) != ScopeUser {
		return opts.ProjectRoot, nil
	}

	if opts.HomeDir == "" {
		return "", errors.New("user home directory is not set")
	}

	return opts.HomeDir, nil
}

func configBaseDir(opts *Options) string {
	if effectiveScope(opts) == ScopeUser {
		return opts.HomeDir
	}

	return opts.ProjectRoot
}

func joinSegments(base string, parts []string) string {
	segments := make([]string, 0, len(parts)+1)
	segments = append(segments, base)
	segments = append(segments, parts...)

	return filepath.Join(segments...)
}

func agentSkillsSegments(opts *Options) []string {
	dirs := map[agentScopeKey][]string{
		{agent: AgentClaude, scope: ScopeProject}:   {dirClaude, dirSkills},
		{agent: AgentClaude, scope: ScopeUser}:      {dirClaude, dirSkills},
		{agent: AgentCursor, scope: ScopeProject}:   {dirCursor, dirSkills},
		{agent: AgentCursor, scope: ScopeUser}:      {dirCursor, dirSkills},
		{agent: AgentCodex, scope: ScopeUser}:       {".codex", dirSkills},
		{agent: AgentAntigravity, scope: ScopeUser}: {dirGemini, dirSkills},
	}

	key := agentScopeKey{agent: opts.Agent, scope: effectiveScope(opts)}
	if parts, ok := dirs[key]; ok {
		return parts
	}

	return []string{".agents", dirSkills}
}

func (t skillTarget) install() error {
	return fs.WalkDir(rootSkills.FS, t.name, t.walkEntry)
}

func (t skillTarget) walkEntry(entryPath string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}

	rel, err := filepath.Rel(t.name, filepath.FromSlash(entryPath))
	if err != nil {
		return err
	}

	if entry.IsDir() {
		return nil
	}

	if rel == "." {
		return nil
	}

	if t.dryRun {
		return nil
	}

	return embeddedFileCopy{
		srcPath:  entryPath,
		destPath: filepath.Join(t.destDir, rel),
	}.write()
}

func (c embeddedFileCopy) write() error {
	data, err := fs.ReadFile(rootSkills.FS, c.srcPath)
	if err != nil {
		return fmt.Errorf("read embedded %s: %w", c.srcPath, err)
	}

	if err := os.MkdirAll(filepath.Dir(c.destPath), skillDirMode); err != nil {
		return fmt.Errorf("create skill dir: %w", err)
	}

	return fsutil.WriteFileAtomic(c.destPath, data)
}

func registerMCP(opts *Options) (string, error) {
	return updateJSONConfig(opts, jsonConfigFile{path: mcpConfigPath(opts)}, applyMCPServerConfig)
}

func applyMCPServerConfig(doc map[string]any) {
	servers := ensureObjectEntry(doc, "mcpServers")
	servers["concordia"] = map[string]any{
		keyCommand: "concordia",
		"args":     []string{"mcp"},
	}
}

func mcpConfigPath(opts *Options) string {
	paths := map[agentScopeKey][]string{
		{agent: AgentClaude, scope: ScopeUser}:         {".claude.json"},
		{agent: AgentCursor, scope: ScopeProject}:      {dirCursor, fileMCPJSON},
		{agent: AgentCursor, scope: ScopeUser}:         {dirCursor, fileMCPJSON},
		{agent: AgentAntigravity, scope: ScopeProject}: {dirGemini, fileMCPJSON},
		{agent: AgentAntigravity, scope: ScopeUser}:    {dirGemini, fileMCPJSON},
	}

	key := agentScopeKey{agent: opts.Agent, scope: effectiveScope(opts)}
	if parts, ok := paths[key]; ok {
		return joinSegments(configBaseDir(opts), parts)
	}

	return joinSegments(configBaseDir(opts), []string{".mcp.json"})
}

func registerHooks(opts *Options) (string, error) {
	return updateJSONConfig(opts, jsonConfigFile{path: hooksConfigPath(opts)}, applyHookConfig)
}

func applyHookConfig(doc map[string]any) {
	hooksMap := ensureObjectEntry(doc, "hooks")
	preHook := hookSpec{matcher: hookMatcher, command: "concordia hook pre-edit"}
	postHook := hookSpec{matcher: hookMatcher, command: "concordia hook post-edit"}

	hooksMap["PreToolUse"] = preHook.ensure(hooksMap["PreToolUse"])
	hooksMap["PostToolUse"] = postHook.ensure(hooksMap["PostToolUse"])
}

func hooksConfigPath(opts *Options) string {
	parts := []string{dirClaude, "settings.json"}
	if opts.Agent == AgentCursor {
		parts = []string{dirCursor, "hooks.json"}
	}

	return joinSegments(configBaseDir(opts), parts)
}

func updateJSONConfig(opts *Options, cfgFile jsonConfigFile, mutate func(map[string]any)) (string, error) {
	if cfgFile.path == "" || opts.DryRun {
		return cfgFile.path, nil
	}

	doc, err := cfgFile.read()
	if err != nil {
		return "", err
	}

	mutate(doc)

	if err := cfgFile.write(doc); err != nil {
		return "", err
	}

	return cfgFile.path, nil
}

func ensureObjectEntry(doc map[string]any, key string) map[string]any {
	entry, _ := doc[key].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		doc[key] = entry
	}

	return entry
}

func (h hookSpec) ensure(existing any) []any {
	list, _ := existing.([]any)
	if slices.ContainsFunc(list, h.matchesEntry) {
		return list
	}

	return append(list, h.newEntry())
}

func (h hookSpec) newEntry() map[string]any {
	return map[string]any{
		"matcher": h.matcher,
		"hooks": []any{
			map[string]any{
				"type":     keyCommand,
				keyCommand: h.command,
			},
		},
	}
}

func (h hookSpec) matchesEntry(raw any) bool {
	obj, ok := raw.(map[string]any)
	if !ok {
		return false
	}

	inner, ok := obj["hooks"].([]any)
	if !ok {
		return false
	}

	return slices.ContainsFunc(inner, h.matchesItem)
}

func (h hookSpec) matchesItem(item any) bool {
	hookObj, ok := item.(map[string]any)
	if !ok {
		return false
	}

	cmd, _ := hookObj[keyCommand].(string)

	return cmd == h.command
}

func (f jsonConfigFile) read() (map[string]any, error) {
	data, err := os.ReadFile(filepath.Clean(f.path))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.path, err)
	}

	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", f.path, err)
	}

	if doc == nil {
		doc = map[string]any{}
	}

	return doc, nil
}

func (f jsonConfigFile) write(doc map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(f.path), skillDirMode); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", f.path, err)
	}

	return fsutil.WriteFileAtomic(f.path, append(raw, '\n'))
}
