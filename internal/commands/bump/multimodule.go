package bump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/indaco/sley/internal/clix"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/workspace"
	"github.com/urfave/cli/v3"
)

// runMultiModuleBump executes a bump operation on multiple modules.
func runMultiModuleBump(
	ctx context.Context,
	cmd *cli.Command,
	cfg *config.Config,
	execCtx *clix.ExecutionContext,
	registry *plugins.PluginRegistry,
	deps *bumpDeps,
	bumpType operations.BumpType,
	preRelease, metadata string,
	preserveMetadata, keepHookVersion bool,
) error {
	fs := core.NewOSFileSystem()
	bumperFn := func() semver.VersionBumper { return semver.NewDefaultBumper() }
	if deps != nil && deps.newBumper != nil {
		bumperFn = deps.newBumper
	}
	bumper := bumperFn()
	operation := operations.NewBumpOperation(fs, bumper, bumpType, preRelease, metadata, preserveMetadata)

	skipHooks := cmd.Bool("skip-hooks")

	// Pre-bump phase: run extension hooks and validations per module before any writes.
	restoreKept, reads, err := runPreBumpPhase(ctx, cfg, registry, operation, execCtx.Modules, string(bumpType), skipHooks, keepHookVersion)
	if err != nil {
		return err
	}

	for _, mod := range execCtx.Modules {
		if metadata != "" && operation.Keeps(mod.Path) {
			printer.PrintWarning(fmt.Sprintf("--meta was not applied to %s: a pre-bump hook set its version", mod.Name))
		}
	}

	// Create executor with options from flags
	parallel := cmd.Bool("parallel")
	failFast := cmd.Bool("fail-fast") && !cmd.Bool("continue-on-error")

	executor := workspace.NewExecutor(
		workspace.WithParallel(parallel),
		workspace.WithFailFast(failFast),
	)

	// Execute the operation on all modules (write versions)
	results, err := executor.Run(ctx, execCtx.Modules, operation)
	if err != nil && failFast {
		// In fail-fast mode, we may have partial results
		// Fall through to display what we have
		_ = err
	}

	// Restore before the output: it must agree with the files.
	var failure error
	if workspace.HasErrors(results) {
		// A retry must get the version of a hook again, not bump it.
		failure = restoreKept(results)
	}

	// Format and display results
	format := cmd.String("format")
	quiet := cmd.Bool("quiet")

	formatter := workspace.GetFormatter(format, fmt.Sprintf("Bump %s", bumpType))

	if quiet {
		// In quiet mode, just show summary
		printQuietSummary(results)
	} else {
		fmt.Println(formatter.FormatResults(results))
	}

	// Return error if any failures occurred during version bumps
	if failure != nil {
		return failure
	}

	// Run post-bump actions sequentially per module.
	// This loop is ALWAYS sequential regardless of --parallel, because
	// post-bump actions mutate shared plugin state (e.g. tag prefix).
	return runPerModulePostBump(ctx, results, reads, registry, cfg, operation, string(bumpType), skipHooks, silentOutput(cmd))
}

// markRestored reports the module at path as not written.
func markRestored(results []workspace.ExecutionResult, path string) {
	for i, result := range results {
		if result.Success && result.Module != nil && result.Module.Path == path {
			results[i].Success = false
			results[i].NewVersion = ""
			results[i].Error = errors.New("not written: a different module failed")
		}
	}
}

// moduleRead has what a run reads of a module before it writes the version.
type moduleRead struct {
	tags *tagSettings
	cfg  *config.Config // for the post-bump extensions
}

// runPerModulePostBump executes post-bump actions and extension hooks
// sequentially for each successfully bumped module, then makes one release commit
// and tags the modules that had no error.
func runPerModulePostBump(ctx context.Context, results []workspace.ExecutionResult, reads map[string]moduleRead, registry *plugins.PluginRegistry, cfg *config.Config, op *operations.BumpOperation, bumpTypeStr string, skipHooks, silent bool) error {
	var postBumpErrors []error
	var releases []release
	var failed []string
	var checkOnly []release
	for _, result := range results {
		if !result.Success || result.Module == nil {
			continue
		}
		rel, err := postBumpForModule(ctx, result, reads, registry, cfg, moduleBumpType(op, result.Module.Path, bumpTypeStr), skipHooks)
		if err != nil {
			postBumpErrors = append(postBumpErrors, err)
			failed = append(failed, result.Module.Name)
			if rel.path != "" {
				checkOnly = append(checkOnly, rel)
			}
			continue
		}
		releases = append(releases, rel)
	}

	var moduleErr error
	if len(postBumpErrors) > 0 {
		moduleErr = fmt.Errorf("%d module(s) had post-bump errors: %w", len(postBumpErrors), postBumpErrors[0])
	}
	return errors.Join(moduleErr, commitAndTagReleases(registry, releases, releaseReport{failed: failed, checkOnly: checkOnly, silent: silent}))
}

// postBumpForModule runs post-bump actions and extension hooks for a single module.
// It returns the release to commit and tag. After an error of a post-bump step,
// the release is still set: its file can be in the commit.
func postBumpForModule(ctx context.Context, result workspace.ExecutionResult, reads map[string]moduleRead, registry *plugins.PluginRegistry, cfg *config.Config, bumpTypeStr string, skipHooks bool) (release, error) {
	newVer, err := semver.ParseVersion(result.NewVersion)
	if err != nil {
		return release{}, fmt.Errorf("module %s: failed to parse new version %q: %w", result.Module.Name, result.NewVersion, err)
	}
	modulePath := deriveModulePath(result.Module.RelPath)
	read := reads[result.Module.Path]
	rel := release{
		version:  newVer,
		bumpType: bumpTypeStr,
		path:     result.Module.Path,
		file:     result.Module.Path,
		settings: read.tags,
		module:   result.Module.Name,
	}

	oldVer, err := semver.ParseVersion(result.OldVersion)
	if err != nil {
		return rel, fmt.Errorf("module %s: failed to parse old version %q: %w", result.Module.Name, result.OldVersion, err)
	}

	moduleName := resolveModuleName(result.Module.Name)

	// Post-bump actions (dep-sync, changelog, audit-log)
	independentVersioning := cfg != nil && cfg.Workspace != nil && cfg.Workspace.IsIndependentVersioning()
	if err := executePostBumpActions(registry, newVer, oldVer, bumpTypeStr, result.Module.Path, moduleName, modulePath, independentVersioning); err != nil {
		return rel, fmt.Errorf("module %s: post-bump actions: %w", result.Module.Name, err)
	}

	// Post-bump extension hooks
	if err := runPostBumpExtensionHooks(ctx, read.cfg, result.Module.Path, oldVer.String(), bumpTypeStr, skipHooks); err != nil {
		return rel, fmt.Errorf("module %s: post-bump hooks: %w", result.Module.Name, err)
	}

	return rel, nil
}

// runPreBumpPhase runs extension hooks and validations for all modules before any
// version writes. This ensures all modules pass validation before committing to bumps.
// With keepHookVersion, a version that a hook sets is written without a bump.
// The returned function restores the files of these modules after a failed write.
// A failed post-bump step restores nothing: the new versions are in use then.
func runPreBumpPhase(ctx context.Context, cfg *config.Config, registry *plugins.PluginRegistry, op *operations.BumpOperation, modules []*workspace.Module, bumpTypeStr string, skipHooks, keepHookVersion bool) (restoreKept func(results []workspace.ExecutionResult) error, reads map[string]moduleRead, err error) {
	// A refused bump must not leave the version of a hook: a retry finds no
	// change then, and bumps that version again.
	restores := make([]func(error) error, len(modules))
	if keepHookVersion {
		for i, mod := range modules {
			restore, snapshotErr := snapshotVersionFiles(mod.Path)
			if snapshotErr != nil {
				return nil, nil, snapshotErr
			}
			restores[i] = restore
		}
		defer func() {
			if err == nil {
				return
			}
			for _, restore := range restores {
				err = restore(err)
			}
		}()
	}

	// All hooks run before the first validation: the hook of one module can
	// change the version of a different selected module.
	for _, mod := range modules {
		effectiveCfg := resolveModuleConfig(cfg, deriveModulePath(mod.RelPath), mod.Dir)

		// Preview to get new/old versions for validation
		result, err := op.Preview(ctx, mod.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("module %s: preview failed: %w", mod.Name, err)
		}

		// The hook of an earlier module can set this version. Then this hook must
		// get the version that sley writes.
		next, previous, hookBumpType := result.NewVersion, result.PreviousVersion.String(), bumpTypeStr
		if keepHookVersion && previous != mod.CurrentVersion {
			next, previous, hookBumpType = result.PreviousVersion, mod.CurrentVersion, string(operations.BumpAuto)
		}

		// Pre-bump extension hooks (may modify .version file)
		if err := runPreBumpExtensionHooks(ctx, effectiveCfg, mod.Path, next.String(), previous, hookBumpType, skipHooks); err != nil {
			return nil, nil, fmt.Errorf("module %s: pre-bump hooks: %w", mod.Name, err)
		}
	}

	reads = make(map[string]moduleRead, len(modules))
	for _, mod := range modules {
		// Preview again: validate the version that Execute calculates.
		result, err := op.Preview(ctx, mod.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("module %s: preview failed: %w", mod.Name, err)
		}

		// Discovery reads CurrentVersion before the hooks run.
		next, previous := result.NewVersion, result.PreviousVersion
		if keepHookVersion && previous.String() != mod.CurrentVersion {
			next = previous
			op.KeepVersion(mod.Path)
		}

		// Pre-bump validations (release gate, version policy, dep consistency, tag availability)
		tags, err := executePreBumpValidations(registry, next, previous, policyBumpType(op, mod, bumpTypeStr, next), mod.Path, cfg)
		if err != nil {
			return nil, nil, fmt.Errorf("module %s: validation failed: %w", mod.Name, err)
		}
		// The post-bump extensions use the config from before the write: a
		// config that is invalid later would skip them without a message.
		reads[mod.Path] = moduleRead{tags: tags, cfg: resolveModuleConfig(cfg, deriveModulePath(mod.RelPath), mod.Dir)}
	}
	return func(results []workspace.ExecutionResult) error {
		var restoreErrs error
		for i, mod := range modules {
			if !op.Keeps(mod.Path) {
				continue
			}
			if err := restores[i](nil); err != nil {
				restoreErrs = errors.Join(restoreErrs, err)
				continue
			}
			markRestored(results, mod.Path)
		}
		// Count after the loop: a restored module counts as failed.
		return errors.Join(fmt.Errorf("%d module(s) failed", workspace.ErrorCount(results)), restoreErrs)
	}, reads, nil
}

// moduleBumpType returns the bump type of one module. A kept version did not
// get the bump of the run.
func moduleBumpType(op *operations.BumpOperation, path, runType string) string {
	if op.Keeps(path) {
		return string(operations.BumpAuto)
	}
	return runType
}

// policyBumpType returns the bump type that the version rules check. For a kept
// version, it is the step that the hook made. A file that had no readable version
// before the hooks has no step, because the hook of an earlier module repaired
// it. Its bump type is auto: it did not get the bump of the run.
func policyBumpType(op *operations.BumpOperation, mod *workspace.Module, runType string, next semver.SemVersion) string {
	before, err := semver.ParseVersion(mod.CurrentVersion)
	switch {
	case !op.Keeps(mod.Path):
		return runType
	case err != nil:
		return string(operations.BumpAuto)
	case next.Major != before.Major:
		return string(operations.BumpMajor)
	case next.Minor != before.Minor:
		return string(operations.BumpMinor)
	default:
		return string(operations.BumpPatch)
	}
}

// resolveModuleName returns a display name for the module.
// For root modules (name "."), it uses the current working directory basename.
func resolveModuleName(name string) string {
	if name != "." {
		return name
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Base(cwd)
	}
	return name
}

// deriveModulePath extracts the module directory path from a .version file's relative path.
// Returns "" for root module (where RelPath is ".version" or the dir is ".").
func deriveModulePath(relPath string) string {
	dir := filepath.Dir(relPath)
	if dir == "." {
		return ""
	}
	return dir
}

// resolveModuleConfig loads per-module config and merges with root.
// For root modules (empty modulePath), returns root config as-is.
func resolveModuleConfig(rootCfg *config.Config, modulePath, moduleDir string) *config.Config {
	if modulePath == "" {
		return rootCfg
	}
	moduleCfg, err := config.LoadConfigFromDir(moduleDir)
	if err != nil || moduleCfg == nil {
		return rootCfg
	}
	return config.MergeConfig(rootCfg, moduleCfg)
}

// getFirstSuccessfulVersion returns the new version from the first successful result.
// Returns empty string if no successful results exist.
func getFirstSuccessfulVersion(results []workspace.ExecutionResult) string {
	for _, r := range results {
		if r.Success && r.NewVersion != "" {
			return r.NewVersion
		}
	}
	return ""
}

// printQuietSummary prints a minimal summary of results.
func printQuietSummary(results []workspace.ExecutionResult) {
	success := workspace.SuccessCount(results)
	errors := workspace.ErrorCount(results)
	if errors > 0 {
		printer.PrintWarning(fmt.Sprintf("Completed: %d succeeded, %d failed", success, errors))
	} else {
		printer.PrintSuccess(fmt.Sprintf("Success: %d module(s) bumped", success))
	}
}
