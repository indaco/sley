package tag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/indaco/sley/internal/cliflags"
	"github.com/indaco/sley/internal/clix"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/workspace"
	"github.com/urfave/cli/v3"
)

// TagCommand handles tag operations with injected dependencies.
type TagCommand struct {
	gitOps core.GitTagOperations
}

// NewTagCommand creates a new TagCommand with the given git operations.
func NewTagCommand(gitOps core.GitTagOperations) *TagCommand {
	return &TagCommand{gitOps: gitOps}
}

// NewDefaultTagCommand creates a TagCommand with the default OS git operations.
func NewDefaultTagCommand() *TagCommand {
	return NewTagCommand(tagmanager.NewOSGitTagOperations())
}

// Run returns the "tag" command with subcommands.
func Run(cfg *config.Config) *cli.Command {
	tc := NewDefaultTagCommand()
	return &cli.Command{
		Name:  "tag",
		Usage: "Manage git tags for versions",
		Flags: cliflags.MultiModuleFlags(),
		Before: func(_ context.Context, _ *cli.Command) (context.Context, error) {
			return requireTagManagerEnabled(cfg)
		},
		Commands: []*cli.Command{
			tc.createCmd(cfg),
			tc.listCmd(cfg),
			tc.pushCmd(cfg),
			tc.deleteCmd(cfg),
		},
	}
}

// createCmd returns the "tag create" subcommand.
func (tc *TagCommand) createCmd(cfg *config.Config) *cli.Command {
	flags := []cli.Flag{
		&cli.BoolFlag{
			Name:  "push",
			Usage: "Push the tag to remote after creation",
		},
		&cli.StringFlag{
			Name:  "message",
			Usage: "Override the tag message (for annotated/signed tags)",
		},
	}
	flags = append(flags, cliflags.MultiModuleFlags()...)

	return &cli.Command{
		Name:      "create",
		Aliases:   []string{"c", "new"},
		Usage:     "Create a git tag for the current version",
		UsageText: "sley tag create [--push] [--message <msg>] [--all] [--module name]",
		Flags:     flags,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return tc.runCreateCmd(ctx, cmd, cfg)
		},
	}
}

// listCmd returns the "tag list" subcommand.
func (tc *TagCommand) listCmd(cfg *config.Config) *cli.Command {
	flags := []cli.Flag{
		&cli.IntFlag{
			Name:    "limit",
			Aliases: []string{"n"},
			Usage:   "Limit the number of tags shown",
			Value:   0,
		},
	}
	flags = append(flags, cliflags.MultiModuleFlags()...)

	return &cli.Command{
		Name:      "list",
		Aliases:   []string{"l", "ls"},
		Usage:     "List existing version tags",
		UsageText: "sley tag list [--limit <n>] [--all] [--module name]",
		Flags:     flags,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return tc.runListCmd(ctx, cmd, cfg)
		},
	}
}

// pushCmd returns the "tag push" subcommand.
func (tc *TagCommand) pushCmd(cfg *config.Config) *cli.Command {
	return &cli.Command{
		Name:      "push",
		Aliases:   []string{"p"},
		Usage:     "Push a tag to remote",
		UsageText: "sley tag push [tag-name] [--all] [--module name]",
		Flags:     cliflags.MultiModuleFlags(),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return tc.runPushCmd(ctx, cmd, cfg)
		},
	}
}

// deleteCmd returns the "tag delete" subcommand.
func (tc *TagCommand) deleteCmd(cfg *config.Config) *cli.Command {
	return &cli.Command{
		Name:      "delete",
		Aliases:   []string{"d", "rm"},
		Usage:     "Delete a git tag",
		UsageText: "sley tag delete <tag-name> [--remote]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "remote",
				Usage: "Also delete the tag from remote; if that fails, the local tag stays",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return tc.runDeleteCmd(ctx, cmd, cfg)
		},
	}
}

// resolveModuleConfig loads and merges per-module config for a given version path.
// Returns the effective config and the module's relative directory path.
// A module config that does not load is an error: the root settings can publish
// a tag that the module does not permit.
func resolveModuleConfig(cfg *config.Config, path string) (*config.Config, string, error) {
	moduleDir := filepath.Dir(path)
	// Make the module directory relative to CWD so tag prefixes use
	// relative paths (e.g., "cobra/v0.1.0" not "/abs/path/cobra/v0.1.0").
	if cwd, err := os.Getwd(); err == nil {
		if relDir, err := filepath.Rel(cwd, moduleDir); err == nil {
			moduleDir = relDir
		}
	}
	if moduleDir == "." || moduleDir == "" {
		return cfg, "", nil
	}
	moduleCfg, err := config.LoadConfigFromDir(moduleDir)
	if err != nil {
		return nil, "", fmt.Errorf("failed to load module config %s: %w", filepath.Join(moduleDir, ".sley.yaml"), err)
	}
	if moduleCfg == nil {
		return cfg, moduleDir, nil
	}
	return config.MergeConfig(cfg, moduleCfg), moduleDir, nil
}

// runCreateCmd creates a git tag for the current version.
// When --all is used with multiple modules, it iterates all modules and creates
// a tag for each one instead of only tagging the first module.
func (tc *TagCommand) runCreateCmd(ctx context.Context, cmd *cli.Command, cfg *config.Config) error {
	execCtx, err := clix.GetExecutionContext(ctx, cmd, cfg)
	if err != nil {
		return err
	}

	// Multi-module mode: create tags for all modules.
	if execCtx.IsMultiModule() && len(execCtx.Modules) > 1 {
		return tc.createTagsForAllModules(ctx, cmd, cfg, execCtx)
	}

	// Single-module mode (or multi-module with only one selected module).
	path := execCtx.Path
	if execCtx.IsMultiModule() && len(execCtx.Modules) == 1 {
		mod := execCtx.Modules[0]
		printer.PrintFaint(fmt.Sprintf("Using version from module %s %s", printer.Info(mod.Name), printer.Faint("("+mod.RelPath+")")))
		path = mod.Path
	}

	return tc.createTagForPath(ctx, cmd, cfg, path)
}

// createTagForPath creates a single git tag for the version at the given path.
func (tc *TagCommand) createTagForPath(ctx context.Context, cmd *cli.Command, cfg *config.Config, path string) error {
	version, err := semver.ReadVersion(path)
	if err != nil {
		return fmt.Errorf("failed to read version from %s: %w", path, err)
	}

	effectiveCfg, modulePath, err := resolveModuleConfig(cfg, path)
	if err != nil {
		return err
	}
	tmConfig := buildTagManagerConfig(effectiveCfg)
	prefix := tagmanager.InterpolatePrefix(tmConfig.Prefix, modulePath)
	tagName := prefix + version.String()

	exists, err := tc.gitOps.TagExists(ctx, tagName)
	if err != nil {
		return fmt.Errorf("failed to check tag existence: %w", err)
	}
	if exists {
		return fmt.Errorf("tag %s already exists", tagName)
	}

	message := cmd.String("message")
	if message == "" {
		data := tagmanager.NewTemplateData(version, prefix, modulePath)
		message = tagmanager.FormatMessage(tmConfig.MessageTemplate, data)
	}

	if err := tc.createTag(ctx, tagName, message, tmConfig); err != nil {
		return err
	}

	printer.PrintFaint(fmt.Sprintf("Created tag %s", printer.Info(tagName)))

	shouldPush := cmd.Bool("push") || tmConfig.Push
	if shouldPush {
		if err := tc.gitOps.PushTag(ctx, tagName); err != nil {
			return fmt.Errorf("failed to push tag: %w", err)
		}
		printer.PrintFaint(fmt.Sprintf("Pushed tag %s to remote", printer.Info(tagName)))
	}

	return nil
}

// createTagsForAllModules iterates all modules in the execution context and
// creates a tag for each one. It continues on individual module failure and
// returns a summary error if any modules failed. An invalid module config is the
// exception: it stops the run before the first tag.
func (tc *TagCommand) createTagsForAllModules(ctx context.Context, cmd *cli.Command, cfg *config.Config, execCtx *clix.ExecutionContext) error {
	var failedModules []string
	totalModules := len(execCtx.Modules)

	shouldPush := cmd.Bool("push")

	// All module configs load before the first tag, so an invalid one publishes nothing.
	tags, err := planModuleTags(cfg, execCtx.Modules)
	if err != nil {
		return err
	}

	for i, mod := range execCtx.Modules {
		printer.PrintFaint(fmt.Sprintf("Processing module %s %s", printer.Info(mod.Name), printer.Faint("("+mod.RelPath+")")))

		plan := tags[i]
		if plan.err != nil {
			printer.PrintError(fmt.Sprintf("  Failed to read version for module %q: %v", mod.Name, plan.err))
			failedModules = append(failedModules, mod.Name)
			continue
		}
		tmConfig, tagName := plan.config, plan.name

		exists, err := tc.gitOps.TagExists(ctx, tagName)
		if err != nil {
			printer.PrintError(fmt.Sprintf("  Failed to check tag existence for module %q: %v", mod.Name, err))
			failedModules = append(failedModules, mod.Name)
			continue
		}
		if exists {
			printer.PrintFaint(fmt.Sprintf("  Tag %s already exists, skipping module %s", printer.Info(tagName), printer.Info(mod.Name)))
			continue
		}

		message := cmd.String("message")
		if message == "" {
			message = tagmanager.FormatMessage(tmConfig.MessageTemplate, plan.data)
		}

		if err := tc.createTag(ctx, tagName, message, tmConfig); err != nil {
			printer.PrintError(fmt.Sprintf("  Failed to create tag for module %q: %v", mod.Name, err))
			failedModules = append(failedModules, mod.Name)
			continue
		}

		printer.PrintFaint(fmt.Sprintf("  Created tag %s for module %s", printer.Info(tagName), printer.Info(mod.Name)))

		pushThis := shouldPush || tmConfig.Push
		if pushThis {
			if err := tc.gitOps.PushTag(ctx, tagName); err != nil {
				printer.PrintError(fmt.Sprintf("  Failed to push tag %s for module %q: %v", tagName, mod.Name, err))
				failedModules = append(failedModules, mod.Name)
				continue
			}
			printer.PrintFaint(fmt.Sprintf("  Pushed tag %s to remote", printer.Info(tagName)))
		}
	}

	if len(failedModules) > 0 {
		return fmt.Errorf("%d of %d module(s) failed tag creation: %s",
			len(failedModules), totalModules, strings.Join(failedModules, ", "))
	}

	return nil
}

// moduleTag is the tag of one module in a run of "tag create --all".
type moduleTag struct {
	name   string
	config *tagmanager.Config
	data   tagmanager.TemplateData
	err    error // the version did not read, so there is no tag name
}

// planModuleTags gives one tag for each module. Modules that share a tag name
// get the settings of tagmanager.SharedConfig.
func planModuleTags(cfg *config.Config, modules []*workspace.Module) ([]moduleTag, error) {
	tags := make([]moduleTag, len(modules))
	sharing := map[string][]*tagmanager.Config{}
	for i, mod := range modules {
		effectiveCfg, modulePath, err := resolveModuleConfig(cfg, mod.Path)
		if err != nil {
			return nil, err
		}
		version, err := semver.ReadVersion(mod.Path)
		if err != nil {
			tags[i].err = err
			continue
		}
		tmConfig := buildTagManagerConfig(effectiveCfg)
		prefix := tagmanager.InterpolatePrefix(tmConfig.Prefix, modulePath)
		tags[i] = moduleTag{
			name:   prefix + version.String(),
			config: tmConfig,
			data:   tagmanager.NewTemplateData(version, prefix, modulePath),
		}
		sharing[tags[i].name] = append(sharing[tags[i].name], tmConfig)
	}
	root := buildTagManagerConfig(cfg)
	for i := range tags {
		if tags[i].err == nil {
			tags[i].config = tagmanager.SharedConfig(root, tags[i].config, sharing[tags[i].name])
		}
	}
	return tags, nil
}

// createTag creates a tag based on the configuration.
func (tc *TagCommand) createTag(ctx context.Context, tagName, message string, cfg *tagmanager.Config) error {
	switch {
	case cfg.Sign:
		if err := tc.gitOps.CreateSignedTag(ctx, tagName, message, cfg.SigningKey); err != nil {
			return fmt.Errorf("failed to create signed tag: %w", err)
		}
	case cfg.Annotate:
		if err := tc.gitOps.CreateAnnotatedTag(ctx, tagName, message); err != nil {
			return fmt.Errorf("failed to create annotated tag: %w", err)
		}
	default:
		if err := tc.gitOps.CreateLightweightTag(ctx, tagName); err != nil {
			return fmt.Errorf("failed to create lightweight tag: %w", err)
		}
	}
	return nil
}

// runListCmd lists existing version tags.
func (tc *TagCommand) runListCmd(ctx context.Context, cmd *cli.Command, cfg *config.Config) error {
	effectiveCfg := cfg
	modulePath := ""
	if cfg != nil {
		path, err := resolveVersionPath(ctx, cmd, cfg)
		if err != nil {
			return err
		}
		effectiveCfg, modulePath, err = resolveModuleConfig(cfg, path)
		if err != nil {
			return err
		}
	}
	prefix := tagmanager.InterpolatePrefix(getTagPrefix(effectiveCfg), modulePath)
	pattern := prefix + "*"

	tags, err := tc.gitOps.ListTags(ctx, pattern)
	if err != nil {
		return fmt.Errorf("failed to list tags: %w", err)
	}

	if len(tags) == 0 {
		printer.PrintFaint(fmt.Sprintf("No tags found matching pattern %s", printer.Info(pattern)))
		return nil
	}

	sortTagsBySemver(tags, prefix)

	limit := cmd.Int("limit")
	if limit > 0 && limit < len(tags) {
		tags = tags[:limit]
	}

	for _, tag := range tags {
		fmt.Println(tag)
	}

	return nil
}

// runPushCmd pushes a tag to remote.
func (tc *TagCommand) runPushCmd(ctx context.Context, cmd *cli.Command, cfg *config.Config) error {
	var tagName string

	if cmd.NArg() > 0 {
		tagName = cmd.Args().Get(0)
	} else {
		path, err := resolveVersionPath(ctx, cmd, cfg)
		if err != nil {
			return err
		}

		version, err := semver.ReadVersion(path)
		if err != nil {
			return fmt.Errorf("failed to read version from %s: %w", path, err)
		}

		effectiveCfg, modulePath, err := resolveModuleConfig(cfg, path)
		if err != nil {
			return err
		}
		prefix := tagmanager.InterpolatePrefix(getTagPrefix(effectiveCfg), modulePath)
		tagName = prefix + version.String()
	}

	exists, err := tc.gitOps.TagExists(ctx, tagName)
	if err != nil {
		return fmt.Errorf("failed to check tag existence: %w", err)
	}
	if !exists {
		return fmt.Errorf("tag %s does not exist locally", tagName)
	}

	if err := tc.gitOps.PushTag(ctx, tagName); err != nil {
		return fmt.Errorf("failed to push tag: %w", err)
	}

	printer.PrintFaint(fmt.Sprintf("Pushed tag %s to remote", printer.Info(tagName)))
	return nil
}

// runDeleteCmd deletes a git tag.
func (tc *TagCommand) runDeleteCmd(ctx context.Context, cmd *cli.Command, _ *config.Config) error {
	if cmd.NArg() < 1 {
		return cli.Exit("missing required tag name argument", 1)
	}

	tagName := cmd.Args().Get(0)

	exists, err := tc.gitOps.TagExists(ctx, tagName)
	if err != nil {
		return fmt.Errorf("failed to check tag existence: %w", err)
	}
	if !exists {
		return fmt.Errorf("tag %s does not exist locally", tagName)
	}

	// The remote goes first: a failure that leaves the tag there also leaves the local tag, for a second run.
	if cmd.Bool("remote") {
		if err := tc.gitOps.DeleteRemoteTag(ctx, tagName); err != nil {
			// A second run stops in the same place for this refusal
			if errors.Is(err, core.ErrNoRemoteRef) {
				return fmt.Errorf("failed to delete remote tag, local tag %s kept (if no push URL of origin shows the tag with 'git ls-remote --tags <push-url>', run 'sley tag delete <tag-name>' without --remote): %w", tagName, err)
			}
			return fmt.Errorf("failed to delete remote tag, local tag %s kept: %w", tagName, err)
		}
		printer.PrintFaint(fmt.Sprintf("Deleted remote tag %s", printer.Info(tagName)))
	}

	if err := tc.gitOps.DeleteTag(ctx, tagName); err != nil {
		// A second run with --remote would stop at the missing remote tag
		if cmd.Bool("remote") {
			return fmt.Errorf("failed to delete local tag (the remote tag is deleted, run 'sley tag delete <tag-name>' without --remote): %w", err)
		}
		return fmt.Errorf("failed to delete local tag: %w", err)
	}
	printer.PrintFaint(fmt.Sprintf("Deleted local tag %s", printer.Info(tagName)))

	return nil
}

// isTagManagerEnabled checks if the tag-manager plugin is enabled.
func isTagManagerEnabled(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	if cfg.Plugins == nil {
		return false
	}
	if cfg.Plugins.TagManager == nil {
		return false
	}
	return cfg.Plugins.TagManager.Enabled
}

// requireTagManagerEnabled returns an error if the tag-manager plugin is not enabled.
// Used as a Before hook on the parent "tag" command to gate all subcommands.
func requireTagManagerEnabled(cfg *config.Config) (context.Context, error) {
	if isTagManagerEnabled(cfg) {
		return context.Background(), nil
	}
	return nil, fmt.Errorf("tag-manager plugin is not enabled\n\n  Enable it in your .sley.yaml:\n\n    plugins:\n      tag-manager:\n        enabled: true\n\n  See: https://sley.indaco.dev/plugins/tag-manager")
}

// resolveVersionPath uses clix.GetExecutionContext to properly detect multi-module
// workspaces. In single-module mode it returns the resolved .version file path.
// In multi-module mode it shows a TUI prompt so the user can choose which module's
// version to use for the tag. When --all is passed, the first module is used
// automatically. This ensures tag commands work correctly in monorepo projects
// where getVersionPath would fall back to a missing root .version file.
func resolveVersionPath(ctx context.Context, cmd *cli.Command, cfg *config.Config) (string, error) {
	execCtx, err := clix.GetExecutionContext(ctx, cmd, cfg)
	if err != nil {
		return "", err
	}

	if execCtx.IsSingleModule() {
		return execCtx.Path, nil
	}

	// Multi-module mode: use the selected module's .version file.
	if len(execCtx.Modules) == 0 {
		return "", fmt.Errorf("no modules found in workspace")
	}

	mod := execCtx.Modules[0]
	printer.PrintFaint(fmt.Sprintf("Using version from module %s %s", printer.Info(mod.Name), printer.Faint("("+mod.RelPath+")")))
	return mod.Path, nil
}

// getVersionPath returns the version file path from flags or config.
func getVersionPath(cmd *cli.Command, cfg *config.Config) string {
	if cmd.IsSet("path") {
		return cmd.String("path")
	}
	if cfg != nil && cfg.Path != "" {
		return cfg.Path
	}
	return ".version"
}

// getTagPrefix returns the tag prefix from config or default "v".
func getTagPrefix(cfg *config.Config) string {
	if cfg != nil && cfg.Plugins != nil && cfg.Plugins.TagManager != nil {
		return cfg.Plugins.TagManager.GetPrefix()
	}
	return "v"
}

// buildTagManagerConfig creates a tagmanager.Config from the sley config.
func buildTagManagerConfig(cfg *config.Config) *tagmanager.Config {
	if cfg == nil || cfg.Plugins == nil {
		return tagmanager.DefaultConfig()
	}
	return tagmanager.FromConfigStruct(cfg.Plugins.TagManager)
}

// sortTagsBySemver sorts tags by semantic version in descending order (newest first).
func sortTagsBySemver(tags []string, prefix string) {
	sort.Slice(tags, func(i, j int) bool {
		vi := parseVersionFromTag(tags[i], prefix)
		vj := parseVersionFromTag(tags[j], prefix)

		if vi.Major != vj.Major {
			return vi.Major > vj.Major
		}
		if vi.Minor != vj.Minor {
			return vi.Minor > vj.Minor
		}
		if vi.Patch != vj.Patch {
			return vi.Patch > vj.Patch
		}

		if vi.PreRelease == "" && vj.PreRelease != "" {
			return true
		}
		if vi.PreRelease != "" && vj.PreRelease == "" {
			return false
		}

		return vi.PreRelease > vj.PreRelease
	})
}

// parseVersionFromTag parses a semver from a tag string, stripping the prefix.
func parseVersionFromTag(tag, prefix string) semver.SemVersion {
	versionStr := strings.TrimPrefix(tag, prefix)
	version, err := semver.ParseVersion(versionStr)
	if err != nil {
		return semver.SemVersion{}
	}
	return version
}
