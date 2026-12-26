package bump

import (
	"context"
	"fmt"

	"github.com/indaco/sley/internal/clix"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/semver"
	"github.com/urfave/cli/v3"
)

// bumpParams holds all parameters needed for a bump operation.
type bumpParams struct {
	pre          string
	meta         string
	preserveMeta bool
	skipHooks    bool
	bumpType     string
	opBumpType   operations.BumpType
	newBumper    func() semver.VersionBumper // nil uses default
}

// executeSingleModuleBump is the unified execution pipeline for single-module bump operations.
// It delegates version calculation and writing to operations.BumpOperation,
// the same implementation used by multi-module bumps, ensuring consistent behavior.
func executeSingleModuleBump(
	ctx context.Context,
	cmd *cli.Command,
	cfg *config.Config,
	registry *plugins.PluginRegistry,
	execCtx *clix.ExecutionContext,
	params bumpParams,
) error {
	// Validate command context
	if _, err := clix.FromCommand(cmd); err != nil {
		return err
	}

	// Create BumpOperation - the same path used by multi-module bumps
	fs := core.NewOSFileSystem()
	bumperFn := params.newBumper
	if bumperFn == nil {
		bumperFn = func() semver.VersionBumper { return semver.NewDefaultBumper() }
	}
	bumper := bumperFn()
	op := operations.NewBumpOperation(
		fs, bumper, params.opBumpType,
		params.pre, params.meta, params.preserveMeta,
	)

	// Preview: calculate new version without writing
	result, err := op.Preview(ctx, execCtx.Path)
	if err != nil {
		return err
	}

	// Run pre-bump extension hooks first - extensions may set up state that plugins need to validate
	if err := runPreBumpExtensionHooks(ctx, cfg, execCtx.Path, result.NewVersion.String(), result.PreviousVersion.String(), params.bumpType, params.skipHooks); err != nil {
		return err
	}

	// Re-preview in case an extension modified the .version file
	if !params.skipHooks {
		result, err = op.Preview(ctx, execCtx.Path)
		if err != nil {
			return err
		}
	}

	// Execute all pre-bump validations after extensions have run
	settings, err := executePreBumpValidations(registry, result.NewVersion, result.PreviousVersion, params.bumpType, execCtx.Path, cfg)
	if err != nil {
		return err
	}

	// Write the new version using BumpOperation
	if err := op.Write(ctx, execCtx.Path, result.NewVersion); err != nil {
		return fmt.Errorf("failed to write version: %w", err)
	}

	// Execute all post-bump actions
	if err := executePostBumpActions(registry, result.NewVersion, result.PreviousVersion, params.bumpType, execCtx.Path, "", "", false); err != nil {
		return err
	}

	// Run post-bump extension hooks
	if err := runPostBumpExtensionHooks(ctx, cfg, execCtx.Path, result.PreviousVersion.String(), params.bumpType, params.skipHooks); err != nil {
		return err
	}

	// Commit (if auto-commit enabled) and create tag after successful bump
	return commitAndTagAfterBump(registry, result.NewVersion, params.bumpType, execCtx.Path, settings, silentOutput(cmd))
}

// executePreBumpValidations runs all validation checks before performing a bump.
// Returns error if any validation fails. See validateTagAvailable for the settings.
func executePreBumpValidations(registry *plugins.PluginRegistry, newVersion, previousVersion semver.SemVersion, bumpType, path string, cfg *config.Config) (*tagSettings, error) {
	// Validate release gates before bumping
	if err := validateReleaseGate(registry, newVersion, previousVersion, bumpType); err != nil {
		return nil, err
	}

	return executeVersionValidations(registry, newVersion, previousVersion, bumpType, path, cfg)
}

// executeVersionValidations runs the validations of the version that sley writes.
func executeVersionValidations(registry *plugins.PluginRegistry, newVersion, previousVersion semver.SemVersion, bumpType, path string, cfg *config.Config) (*tagSettings, error) {
	// Validate version policy before bumping
	if err := validateVersionPolicy(registry, newVersion, previousVersion, bumpType); err != nil {
		return nil, err
	}

	// Validate dependency consistency before bumping
	if err := validateDependencyConsistency(registry, newVersion); err != nil {
		return nil, err
	}

	// Refuse a file that the sync cannot write, before a version file changes
	if err := operations.CheckDependencies(registry); err != nil {
		return nil, err
	}

	// Validate tag availability before bumping
	return validateTagAvailable(registry, newVersion, path, cfg)
}

// executePostBumpActions runs all post-bump operations like syncing dependencies,
// generating changelog, and recording audit logs.
// bumpedPath is the .version file path (used to exclude from dep-sync output).
// moduleName identifies the module in changelog headings (empty for single-module).
// modulePath scopes versioned output dirs and git log (empty for root or single-module).
// independentVersioning scopes the unified changelog to the module directory.
func executePostBumpActions(registry *plugins.PluginRegistry, newVersion, previousVersion semver.SemVersion, bumpType, bumpedPath, moduleName, modulePath string, independentVersioning bool) error {
	// Sync dependency files after updating .version
	if err := operations.SyncDependencies(registry, newVersion, bumpedPath); err != nil {
		return err
	}

	// Generate changelog entry
	if err := generateChangelogAfterBump(registry, newVersion, previousVersion, bumpType, moduleName, modulePath, independentVersioning); err != nil {
		return err
	}

	// Record audit log entry
	return recordAuditLogEntry(registry, newVersion, previousVersion, bumpType)
}

// extractBumpParams extracts common bump parameters from CLI command.
func extractBumpParams(cmd *cli.Command, bumpType string, opBumpType operations.BumpType) bumpParams {
	return bumpParams{
		pre:          cmd.String("pre"),
		meta:         cmd.String("meta"),
		preserveMeta: cmd.Bool("preserve-meta"),
		skipHooks:    cmd.Bool("skip-hooks"),
		bumpType:     bumpType,
		opBumpType:   opBumpType,
	}
}

// executeStandardBump handles the standard bump workflow for patch/minor/major commands.
// It manages the multi-module vs single-module branching and delegates to the appropriate handler.
func executeStandardBump(
	ctx context.Context,
	cmd *cli.Command,
	cfg *config.Config,
	registry *plugins.PluginRegistry,
	params bumpParams,
) error {
	execCtx, err := clix.GetExecutionContext(ctx, cmd, cfg)
	if err != nil {
		return err
	}

	if !execCtx.IsSingleModule() {
		// Multi-module mode delegates to runMultiModuleBump
		return runMultiModuleBump(ctx, cmd, cfg, execCtx, registry, nil, params.opBumpType, params.pre, params.meta, params.preserveMeta, false)
	}

	// Single-module mode uses the unified executor
	return executeSingleModuleBump(ctx, cmd, cfg, registry, execCtx, params)
}
