package bump

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/indaco/sley/internal/clix"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/hooks"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/changelogparser"
	"github.com/indaco/sley/internal/plugins/commitparser/gitlog"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
	"github.com/urfave/cli/v3"
)

// bumpDeps holds injectable dependencies for auto bump operations.
type bumpDeps struct {
	inferFromCommits   func(registry *plugins.PluginRegistry, since, until, tagPrefix, modulePath string) string
	inferFromChangelog func(registry *plugins.PluginRegistry) string
	newBumper          func() semver.VersionBumper
	getCommits         gitlog.GetCommitsFn
}

// bumpDepsKey is used to inject bumpDeps via context (for testing).
type bumpDepsKey struct{}

func newBumpDeps() *bumpDeps {
	return &bumpDeps{
		inferFromCommits:   tryInferBumpTypeFromCommitParserPlugin,
		inferFromChangelog: tryInferBumpTypeFromChangelogParserPlugin,
		newBumper:          func() semver.VersionBumper { return semver.NewDefaultBumper() },
		getCommits:         gitlog.DefaultGetCommitsFn(),
	}
}

// bumpDepsFromContext extracts bumpDeps from context, or returns defaults.
func bumpDepsFromContext(ctx context.Context) *bumpDeps {
	if deps, ok := ctx.Value(bumpDepsKey{}).(*bumpDeps); ok {
		return deps
	}
	return newBumpDeps()
}

// autoCmd returns the "auto" subcommand.
func autoCmd(cfg *config.Config, registry *plugins.PluginRegistry) *cli.Command {
	return &cli.Command{
		Name:    "auto",
		Aliases: []string{"next"},
		Usage:   "Smart bump logic (e.g. promote pre-release or bump patch)",
		UsageText: `sley bump auto [--label patch|minor|major] [--meta data] [--preserve-meta] [--since ref] [--until ref] [--no-infer] [--all] [--module name]

By default, sley tries to infer the bump type from recent commit messages using the built-in commit-parser plugin.
You can override this behavior with the --label flag, disable it explicitly with --no-infer, or disable the plugin via the config file (.sley.yaml).`,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "label",
				Usage: "Optional bump label override (patch, minor, major)",
			},
			&cli.StringFlag{
				Name:  "meta",
				Usage: "Set build metadata (e.g. 'ci.123')",
			},
			&cli.BoolFlag{
				Name:  "preserve-meta",
				Usage: "Preserve existing build metadata instead of clearing it",
			},
			&cli.StringFlag{
				Name:  "since",
				Usage: "Start commit/tag for bump inference (default: last tag or HEAD~10)",
			},
			&cli.StringFlag{
				Name:  "until",
				Usage: "End commit/tag for bump inference (default: HEAD)",
			},
			&cli.BoolFlag{
				Name:  "no-infer",
				Usage: "Disable bump inference from commit messages (overrides config)",
			},
			&cli.BoolFlag{
				Name:  "hook-only",
				Usage: "Only run pre-release hooks, do not modify the version",
			},
			&cli.BoolFlag{
				Name:  "skip-hooks",
				Usage: "Skip pre-release hooks",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runBumpAuto(ctx, cfg, registry, cmd)
		},
	}
}

// runBumpAuto performs smart bumping (e.g. promote, patch, infer).
func runBumpAuto(ctx context.Context, cfg *config.Config, registry *plugins.PluginRegistry, cmd *cli.Command) error {
	label := cmd.String("label")
	meta := cmd.String("meta")
	since := cmd.String("since")
	until := cmd.String("until")
	isPreserveMeta := cmd.Bool("preserve-meta")
	isNoInferFlag := cmd.Bool("no-infer")
	isSkipHooks := cmd.Bool("skip-hooks")

	disableInfer := isNoInferFlag || (cfg != nil && cfg.Plugins != nil && !cfg.Plugins.CommitParser)

	// Run pre-release hooks first (before any version operations)
	if err := hooks.RunPreReleaseHooks(ctx, isSkipHooks); err != nil {
		return err
	}

	// Get execution context to determine single vs multi-module mode
	execCtx, err := clix.GetExecutionContext(ctx, cmd, cfg)
	if err != nil {
		return err
	}

	deps := bumpDepsFromContext(ctx)

	// Handle single-module mode
	if execCtx.IsSingleModule() {
		return runSingleModuleAuto(ctx, cmd, cfg, registry, deps, execCtx.Path, label, meta, since, until, isPreserveMeta, disableInfer, isSkipHooks)
	}

	// Handle multi-module mode
	// For auto bump, we need to determine the bump type first.
	// When a single module is targeted (--module), scope commit inference
	// to that module's tag prefix and directory so we find the correct
	// last tag and only consider relevant commits.
	tagPrefix, modulePath := "", ""
	if len(execCtx.Modules) == 1 {
		mod := execCtx.Modules[0]
		modulePath = filepath.Dir(mod.RelPath)
		if modulePath == "." {
			modulePath = ""
		}
		tagPrefix = resolveTagPrefix(registry, modulePath)
	}
	bumpType := determineBumpType(deps, registry, label, disableInfer, since, until, tagPrefix, modulePath)
	return runMultiModuleBump(ctx, cmd, cfg, execCtx, registry, deps, bumpType, "", meta, isPreserveMeta, true)
}

// determineBumpType determines the bump type for multi-module auto bump.
// tagPrefix and modulePath scope commit inference to a specific module's tags
// and directory (empty for global/all-module inference).
func determineBumpType(deps *bumpDeps, registry *plugins.PluginRegistry, label string, disableInfer bool, since, until, tagPrefix, modulePath string) operations.BumpType {
	switch label {
	case "patch":
		return operations.BumpPatch
	case "minor":
		return operations.BumpMinor
	case "major":
		return operations.BumpMajor
	case "":
		if !disableInfer {
			// Try changelog parser first if it should take precedence
			inferred := deps.inferFromChangelog(registry)
			if inferred == "" {
				// Fall back to commit parser
				inferred = deps.inferFromCommits(registry, since, until, tagPrefix, modulePath)
			}

			if inferred != "" {
				printer.PrintFaint(fmt.Sprintf("Inferred bump type: %s", printer.Info(inferred)))
				switch inferred {
				case "minor":
					return operations.BumpMinor
				case "major":
					return operations.BumpMajor
				default:
					return operations.BumpPatch
				}
			}
		}
		// Default to auto which will handle pre-release promotion or patch bump
		return operations.BumpAuto
	default:
		// Invalid label, will be caught during execution
		return operations.BumpAuto
	}
}

// runSingleModuleAuto handles the single-module auto bump operation.
func runSingleModuleAuto(ctx context.Context, cmd *cli.Command, cfg *config.Config, registry *plugins.PluginRegistry, deps *bumpDeps, path, label, meta, since, until string, isPreserveMeta, disableInfer, skipHooks bool) error {
	if _, err := clix.FromCommand(cmd); err != nil {
		return err
	}

	current, err := semver.ReadVersion(path)
	if err != nil {
		return fmt.Errorf("failed to read version: %w", err)
	}

	bumper := deps.newBumper()
	next, err := getNextVersion(deps, bumper, registry, current, label, disableInfer, since, until, isPreserveMeta)
	if err != nil {
		return err
	}

	next = setBuildMetadata(current, next, meta, isPreserveMeta)

	next, settings, restore, err := runAutoPreBumpPhase(ctx, cfg, registry, path, current, next, skipHooks)
	if err != nil {
		return err
	}

	if err := semver.SaveVersion(path, next); err != nil {
		return restore(fmt.Errorf("failed to save version: %w", err))
	}

	// Execute all post-bump actions
	if err := executePostBumpActions(registry, next, current, "auto", path, "", "", false); err != nil {
		return err
	}

	// Run post-bump extension hooks
	if err := runPostBumpExtensionHooks(ctx, cfg, path, current.String(), "auto", skipHooks); err != nil {
		return err
	}

	// Create tag after successful bump
	if err := createTagAfterBump(registry, next, "auto", path, settings, silentOutput(cmd)); err != nil {
		return err
	}

	printer.PrintFaint(fmt.Sprintf("Bumped version from %s to %s", current.String(), printer.Info(next.String())))
	return nil
}

// runAutoPreBumpPhase runs the release gate, the pre-bump hooks and then the
// version validations. It returns the version to write, which is the version of
// a hook that sets one, and a function that restores the version file after a
// failed write.
func runAutoPreBumpPhase(ctx context.Context, cfg *config.Config, registry *plugins.PluginRegistry, path string, current, next semver.SemVersion, skipHooks bool) (version semver.SemVersion, settings *tagSettings, restore func(cause error) error, err error) {
	// The gate is about the state before the bump: it runs before a hook can
	// change the worktree.
	if err := validateReleaseGate(registry, next, current, "auto"); err != nil {
		return semver.SemVersion{}, nil, nil, err
	}

	// A refused bump must not leave the version of a hook: a retry finds no
	// change then, and bumps that version again.
	undo, err := snapshotVersionFiles(path)
	if err != nil {
		return semver.SemVersion{}, nil, nil, err
	}
	defer func() {
		if err != nil {
			err = undo(err)
		}
	}()

	if err := runPreBumpExtensionHooks(ctx, cfg, path, next.String(), current.String(), "auto", skipHooks); err != nil {
		return semver.SemVersion{}, nil, nil, err
	}

	// If a hook changed the version file, use that version without another bump.
	// This is important when commit-parser is false: the hook sets the version.
	if !skipHooks {
		updated, err := semver.ReadVersion(path)
		if err != nil {
			return semver.SemVersion{}, nil, nil, fmt.Errorf("failed to re-read version after pre-bump hooks: %w", err)
		}
		if updated.String() != current.String() {
			next = updated
		}
	}

	settings, err = executeVersionValidations(registry, next, current, "auto", path, cfg)
	if err != nil {
		return semver.SemVersion{}, nil, nil, err
	}
	return next, settings, undo, nil
}

// getNextVersion determines the next semantic version based on the provided label,
// commit inference, or default bump logic. It returns an error if bumping fails
// or if an invalid label is specified.
func getNextVersion(
	deps *bumpDeps,
	bumper semver.VersionBumper,
	registry *plugins.PluginRegistry,
	current semver.SemVersion,
	label string,
	disableInfer bool,
	since, until string,
	preserveMeta bool,
) (semver.SemVersion, error) {
	var next semver.SemVersion
	var err error

	switch label {
	case "patch", "minor", "major":
		next, err = bumper.BumpByLabel(current, label)
		if err != nil {
			return semver.SemVersion{}, fmt.Errorf("failed to bump version with label: %w", err)
		}
	case "":
		if !disableInfer {
			// Try changelog parser first if it should take precedence
			inferred := deps.inferFromChangelog(registry)
			if inferred == "" {
				// Fall back to commit parser (no module scoping in single-module mode)
				inferred = deps.inferFromCommits(registry, since, until, "", "")
			}

			if inferred != "" {
				printer.PrintFaint(fmt.Sprintf("Inferred bump type: %s", printer.Info(inferred)))

				if current.PreRelease != "" {
					return promotePreRelease(current, preserveMeta), nil
				}
				next, err = bumper.BumpByLabel(current, inferred)
				if err != nil {
					return semver.SemVersion{}, fmt.Errorf("failed to bump inferred version: %w", err)
				}
				return next, nil
			}
		}

		next, err = bumper.BumpNext(current)
		if err != nil {
			return semver.SemVersion{}, fmt.Errorf("failed to determine next version: %w", err)
		}
	default:
		return semver.SemVersion{}, cli.Exit("invalid --label: must be 'patch', 'minor', or 'major'", 1)
	}

	return next, nil
}

// setBuildMetadata updates the build metadata of the next version based on
// the provided meta string and the preserve flag.
func setBuildMetadata(current, next semver.SemVersion, meta string, preserve bool) semver.SemVersion {
	switch {
	case meta != "":
		next.Build = meta
	case preserve:
		next.Build = current.Build
	default:
		next.Build = ""
	}
	return next
}

// promotePreRelease strips pre-release and optionally preserves metadata.
func promotePreRelease(current semver.SemVersion, preserveMeta bool) semver.SemVersion {
	next := current
	next.PreRelease = ""
	if preserveMeta {
		next.Build = current.Build
	} else {
		next.Build = ""
	}
	return next
}

// tryInferBumpTypeFromCommitParserPlugin tries to infer bump type from commit messages.
// tagPrefix scopes tag resolution to tags matching the prefix (e.g. "<module-name>/v").
// modulePath scopes git log to commits touching that directory (e.g. "<module-name>").
// Both are empty for single-module or global inference.
func tryInferBumpTypeFromCommitParserPlugin(registry *plugins.PluginRegistry, since, until, tagPrefix, modulePath string) string {
	parser := registry.GetCommitParser()
	if parser == nil {
		return ""
	}

	var gl *gitlog.GitLog
	if tagPrefix != "" || modulePath != "" {
		gl = gitlog.NewGitLogWithScope(tagPrefix, modulePath)
	} else {
		gl = gitlog.NewGitLog()
	}
	commits, err := gl.GetCommits(since, until)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to read commits: %v\n", err)
		return ""
	}

	label, err := parser.Parse(commits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "commit parser failed: %v\n", err)
		return ""
	}

	return label
}

// tryInferBumpTypeFromChangelogParserPlugin tries to infer bump type from CHANGELOG.md.
func tryInferBumpTypeFromChangelogParserPlugin(registry *plugins.PluginRegistry) string {
	parser := registry.GetChangelogParser()
	if parser == nil {
		return ""
	}

	// Check if changelog parser is enabled
	plugin, ok := parser.(*changelogparser.ChangelogParserPlugin)
	if !ok || !plugin.IsEnabled() {
		return ""
	}

	// Only use changelog parser if it should take precedence
	if !plugin.ShouldTakePrecedence() {
		return ""
	}

	label, err := parser.InferBumpType()
	if err != nil {
		// Don't print error if changelog is not found or empty - fall back to commits
		return ""
	}

	fmt.Fprintf(os.Stderr, "Inferred from changelog: %s\n", label)
	return label
}
