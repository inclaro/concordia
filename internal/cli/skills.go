package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/skills"
	rootSkills "github.com/inclaro/concordia/skills"
)

func newSkillsCmd(host *Host) *cobra.Command {
	group := &cobra.Command{
		Use:   "skills",
		Short: "List and install Concordia AI agent skills, MCP server config, and runtime hooks",
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List user-facing AI agent skills embedded in the Concordia binary",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, skillsList(app)
		}),
	}

	var (
		agent        string
		scope        string
		dirOverride  string
		selected     []string
		installMCP   bool
		installHooks bool
		dryRun       bool
	)

	installCmd := &cobra.Command{
		Use:   "install",
		Short: "Install embedded Concordia skills (and optional MCP/hooks) for an AI coding agent",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, skillsInstall(app, &skills.Options{
				Agent:        agent,
				Scope:        scope,
				ProjectRoot:  app.IO.Cwd,
				HomeDir:      app.IO.Getenv("HOME"),
				DirOverride:  dirOverride,
				Skills:       selected,
				InstallMCP:   installMCP,
				InstallHooks: installHooks,
				DryRun:       dryRun,
			})
		}),
	}

	addChoiceFlag(installCmd, choiceFlag{
		target:  &agent,
		name:    "agent",
		usage:   "target AI coding agent harness",
		choices: []string{skills.AgentClaude, skills.AgentCursor, skills.AgentCodex, skills.AgentAntigravity, skills.AgentGeneric},
	})
	agent = skills.AgentGeneric

	addChoiceFlag(installCmd, choiceFlag{target: &scope, name: "scope", usage: "install scope", choices: []string{skills.ScopeProject, skills.ScopeUser}})
	scope = skills.ScopeProject

	installCmd.Flags().StringVar(&dirOverride, "dir", "", "override target skills directory")
	installCmd.Flags().StringSliceVar(&selected, "skill", nil, "install only specific skill(s) (default: all)")
	installCmd.Flags().BoolVar(&installMCP, "mcp", false, "register `concordia mcp` in the agent's MCP configuration (merges cleanly)")
	installCmd.Flags().BoolVar(&installHooks, "hooks", false, "register `concordia hook pre-edit` and `post-edit` hooks (merges cleanly)")
	installCmd.Flags().BoolVar(&dryRun, "dry-run", false, "print planned destinations without writing files")

	group.AddCommand(listCmd, installCmd)

	return group
}

func skillsList(app *Context) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	names, err := rootSkills.Names()
	if err != nil {
		return err
	}

	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(map[string]any{"skills": names})
		if err != nil {
			return fmt.Errorf("encode skills list: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	var buf strings.Builder
	for _, name := range names {
		buf.WriteString(name + "\n")
	}

	return app.WriteOutput(buf.String(), "")
}

func skillsInstall(app *Context, opts *skills.Options) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	res, err := skills.Install(opts)
	if err != nil {
		return diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(res)
		if err != nil {
			return fmt.Errorf("encode skills install result: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	action := "installed"
	if res.DryRun {
		action = "would install"
	}

	var buf strings.Builder

	fmt.Fprintf(&buf, "%s %d skill(s) for %s (%s) -> %s\n", action, len(res.Installed), res.Agent, res.Scope, res.SkillsDir)

	for _, name := range res.Installed {
		fmt.Fprintf(&buf, "  - %s\n", name)
	}

	for _, cfg := range res.ConfigFiles {
		fmt.Fprintf(&buf, "  config: %s\n", cfg)
	}

	return app.WriteOutput(buf.String(), "")
}
