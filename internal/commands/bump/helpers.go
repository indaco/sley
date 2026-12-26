package bump

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/indaco/sley/internal/apperrors"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/extensionmgr"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/auditlog"
	"github.com/indaco/sley/internal/plugins/changeloggenerator"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
	"github.com/urfave/cli/v3"
)

// moduleInfoFromPath derives module info from a .version file path.
// For single-module projects, this provides the directory context for extensions.
func moduleInfoFromPath(versionPath string) *extensionmgr.ModuleInfo {
	dir := filepath.Dir(versionPath)
	name := filepath.Base(dir)
	// If the .version is in the current directory, use "." as name
	if dir == "." || name == "." {
		return nil
	}
	return &extensionmgr.ModuleInfo{
		Dir:  dir,
		Name: name,
	}
}

// runPreBumpExtensionHooks runs pre-bump extension hooks if not skipped.
func runPreBumpExtensionHooks(ctx context.Context, cfg *config.Config, path, newVersion, prevVersion, bumpType string, skipHooks bool) error {
	if skipHooks {
		return nil
	}
	moduleInfo := moduleInfoFromPath(path)
	return extensionmgr.RunPreBumpHooks(ctx, cfg, newVersion, prevVersion, bumpType, moduleInfo)
}

// runPostBumpExtensionHooks runs post-bump extension hooks if not skipped.
func runPostBumpExtensionHooks(ctx context.Context, cfg *config.Config, path, prevVersion, bumpType string, skipHooks bool) error {
	if skipHooks {
		return nil
	}

	currentVersion, err := semver.ReadVersion(path)
	if err != nil {
		return err
	}

	prereleasePtr, metadataPtr := extractVersionPointers(currentVersion)
	moduleInfo := moduleInfoFromPath(path)
	return extensionmgr.RunPostBumpHooks(ctx, cfg, currentVersion.String(), prevVersion, bumpType, prereleasePtr, metadataPtr, moduleInfo)
}

// extractVersionPointers extracts prerelease and metadata as pointers (nil if empty).
func extractVersionPointers(v semver.SemVersion) (*string, *string) {
	var prereleasePtr, metadataPtr *string
	if v.PreRelease != "" {
		prereleasePtr = &v.PreRelease
	}
	if v.Build != "" {
		metadataPtr = &v.Build
	}
	return prereleasePtr, metadataPtr
}

// calculateNewBuild determines the build metadata for a new version.
func calculateNewBuild(meta string, preserveMeta bool, currentBuild string) string {
	if meta != "" {
		return meta
	}
	if preserveMeta {
		return currentBuild
	}
	return ""
}

// validateTagAvailable checks if a tag can be created for the version.
// It returns the tag settings that it read, or nil if there is no tag manager.
// The release must use them: a module config can change after this read.
func validateTagAvailable(registry *plugins.PluginRegistry, version semver.SemVersion, path string, cfg *config.Config) (*tagSettings, error) {
	tm := registry.GetTagManager()
	if tm == nil {
		return nil, nil
	}

	settings, err := readTagSettings(tm, path, cfg)
	if err != nil {
		return nil, err
	}
	return settings, checkTag(registry, tm, version, path, settings)
}

// checkTag checks that the tag of the version can be created.
func checkTag(registry *plugins.PluginRegistry, tm tagmanager.TagManager, version semver.SemVersion, path string, settings *tagSettings) error {
	restore := applyTagSettings(tm, settings)
	defer restore()

	// A release without a tag has no commit, so no check applies to it.
	if !tm.ShouldCreateTag(version) {
		return nil
	}
	// A refusal after the write can leave some modules released.
	for _, file := range append(syncedFiles(registry), path) {
		if file != "" && tm.HidesChanges(file) {
			return hiddenFileError(file)
		}
	}
	if err := tm.CheckUnmerged(); err != nil {
		return err
	}

	return tm.ValidateTagAvailable(version)
}

// syncedFiles returns the files that the dependency sync writes.
func syncedFiles(registry *plugins.PluginRegistry) []string {
	dc := registry.GetDependencyChecker()
	if dc == nil || !dc.IsEnabled() || !dc.GetConfig().AutoSync {
		return nil
	}
	var files []string
	for _, file := range dc.GetConfig().Files {
		files = append(files, file.Path)
	}
	return files
}

func hiddenFileError(path string) error {
	return fmt.Errorf("no tag for %q: git ignores changes to this file (assume-unchanged or skip-worktree)", path)
}

// tagSettings are the tag settings of the module of one release.
type tagSettings struct {
	config     tagmanager.Config // the prefix is interpolated
	modulePath string
}

// readTagSettings reads the tag settings and the module path of the module that
// owns bumpedPath.
func readTagSettings(tm tagmanager.TagManager, bumpedPath string, cfg *config.Config) (*tagSettings, error) {
	plugin, ok := tm.(*tagmanager.TagManagerPlugin)
	if !ok {
		return &tagSettings{}, nil
	}
	moduleDir := "."
	if bumpedPath != "" {
		moduleDir = filepath.Dir(bumpedPath)
		// Make relative to CWD so tag prefixes use relative paths
		if cwd, cwdErr := os.Getwd(); cwdErr == nil {
			if relDir, relErr := filepath.Rel(cwd, moduleDir); relErr == nil {
				moduleDir = relDir
			}
		}
	}
	// The root module has an empty module path
	if moduleDir == "." {
		moduleDir = ""
	}
	settings := &tagSettings{config: *plugin.GetConfig(), modulePath: moduleDir}
	if moduleDir != "" && cfg != nil {
		moduleCfg, err := config.LoadConfigFromDir(moduleDir)
		if err != nil {
			return nil, err
		}
		// Without a module section, the settings of the plugin stay
		if moduleCfg != nil && moduleCfg.Plugins != nil && moduleCfg.Plugins.TagManager != nil {
			merged := config.MergeConfig(cfg, moduleCfg)
			settings.config = *tagmanager.FromConfigStruct(merged.Plugins.TagManager)
		}
	}
	settings.config.Prefix = tagmanager.InterpolatePrefix(settings.config.Prefix, moduleDir)
	return settings, nil
}

// applyTagSettings gives the settings to the tag manager. Returns a cleanup
// function that restores the root values (caller should defer it).
func applyTagSettings(tm tagmanager.TagManager, settings *tagSettings) (cleanup func()) {
	plugin, ok := tm.(*tagmanager.TagManagerPlugin)
	if !ok {
		return func() {}
	}
	original := plugin.GetConfig()
	own := settings.config
	plugin.SetConfig(&own)
	plugin.SetModulePath(settings.modulePath)
	return func() {
		plugin.SetConfig(original)
		plugin.SetModulePath("")
	}
}

// useTagSettings applies the settings of a release. A release without them is an
// error: the root settings can give it a wrong tag.
func useTagSettings(tm tagmanager.TagManager, r *release) (cleanup func(), err error) {
	if r.settings == nil {
		return nil, fmt.Errorf("no tag for %q: its tag settings were not read", r.path)
	}
	return applyTagSettings(tm, r.settings), nil
}

// release is one module version that a run of bump commits and tags.
type release struct {
	version  semver.SemVersion
	bumpType string
	path     string       // selects the module of the tag prefix
	file     string       // staged with the commit; empty when an ignore rule matches it
	settings *tagSettings // read before the version write
	module   string       // name in messages; empty for a single module
}

// silentOutput reports whether the commit and tag lines must not print.
func silentOutput(cmd *cli.Command) bool {
	return cmd.Bool("quiet") || cmd.String("format") == "json"
}

// releaseReport controls the output of a release run.
type releaseReport struct {
	failed []string // modules that had an error and have no release
	// checkOnly has the releases of those modules. They get no tag, but their
	// settings count for a shared tag, and an old version of one of them in the
	// commit blocks it.
	checkOnly []release
	silent    bool // the output is for a program, or the user asked for quiet
}

// createTagAfterBump creates a git tag for the version if tag manager is enabled.
// bumpedPath selects the module. It is not staged when an ignore rule matches it.
func createTagAfterBump(registry *plugins.PluginRegistry, version semver.SemVersion, bumpType, bumpedPath string, settings *tagSettings, silent bool) error {
	r := release{version: version, bumpType: bumpType, path: bumpedPath, settings: settings}
	if tm := registry.GetTagManager(); tm != nil && bumpedPath != "" && !tm.IgnoresFile(bumpedPath) {
		r.file = bumpedPath
	}
	return commitAndTagReleases(registry, []release{r}, releaseReport{silent: silent})
}

// commitAndTagAfterBump commits bump-modified files and creates a git tag.
// When auto-create is enabled, it stages and commits the bumpedPath and any other
// modified files before creating the tag so the tag points to the correct release commit.
func commitAndTagAfterBump(registry *plugins.PluginRegistry, version semver.SemVersion, bumpType string, bumpedPath string, settings *tagSettings, silent bool) error {
	return commitAndTagReleases(registry, []release{{version: version, bumpType: bumpType, path: bumpedPath, file: bumpedPath, settings: settings}}, releaseReport{silent: silent})
}

// commitAndTagReleases makes one commit for all releases, then creates their tags.
// The commit takes all modified files, so it cannot run once for each module.
// A tag error does not stop the other tags. Each release has the settings that
// were read before the version write; no module config is read here.
func commitAndTagReleases(registry *plugins.PluginRegistry, releases []release, report releaseReport) error {
	tm := registry.GetTagManager()
	if tm == nil {
		return nil
	}

	sel := planReleases(tm, releases, report.checkOnly)
	if sel.stop {
		return errors.Join(sel.errs...)
	}
	errs, tagged, data := sel.errs, sel.tagged, sel.data
	if len(tagged) == 0 {
		if len(errs) == 0 && sel.prerelease && !report.silent {
			printer.PrintInfo("No commit and no tag for a pre-release: tag-prereleases is off")
		}
		return errors.Join(errs...)
	}

	stageUntagged(tm, &sel, report.checkOnly)
	errs = sel.errs
	committed, err := commitReleases(tm, tagged, data, sel.exclude)
	if err != nil {
		for i := range sel.unstaged {
			errs = append(errs, sel.unstaged[i].cannotCommit())
		}
		return errors.Join(append(errs, fmt.Errorf("failed to commit release changes: %w", err))...)
	}

	// The content of the commit decides the tags. All releases are checked before
	// the first tag, because modules of this run can share one.
	errs = append(errs, checkUnstaged(tm, &sel, report.silent)...)
	failed := slices.Concat(report.failed, sel.dropped)
	blocked := map[string]error{}
	check := func(r *release, tag string) error {
		err := checkReleaseCommit(tm, r)
		// A commit without the file has no old version of the module.
		if err != nil && !errors.Is(err, core.ErrNotInCommit) && blocked[tag] == nil {
			blocked[tag] = fmt.Errorf("no tag %q: the check of module %q failed: %w", tag, r.name(), err)
		}
		return err
	}
	for i := range sel.refused {
		_ = check(&sel.refused[i].release, sel.refused[i].tag) // the release has its error
	}
	var ready []release
	var readyData []tagmanager.TemplateData
	for i := range tagged {
		if err := check(&tagged[i], data[i].Tag); err != nil {
			errs = append(errs, fmt.Errorf("no tag for %q: %w", tagged[i].path, err))
			failed = append(failed, tagged[i].name())
			continue
		}
		ready = append(ready, tagged[i])
		readyData = append(readyData, data[i])
	}
	printCommitResult(committed, readyData, failed, report.silent)

	return errors.Join(append(errs, createReleaseTags(tm, ready, readyData, sel.sharing, blocked, report.silent))...)
}

// commitReleases makes the release commit. A commit of one release uses the
// template of its module; a shared commit uses the template of the root.
func commitReleases(tm tagmanager.TagManager, tagged []release, data []tagmanager.TemplateData, exclude []string) (bool, error) {
	if len(tagged) == 1 {
		restore, err := useTagSettings(tm, &tagged[0])
		if err != nil {
			return false, err
		}
		defer restore()
	}
	return tm.CommitChanges(data, exclude)
}

// createReleaseTags creates one tag for each distinct tag name that is not
// blocked. data has one entry for each release. sharing has the settings of all
// releases of a tag name, also of those with an error.
func createReleaseTags(tm tagmanager.TagManager, releases []release, data []tagmanager.TemplateData, sharing map[string][]*tagmanager.Config, blocked map[string]error, silent bool) error {
	var errs []error
	seen := map[string]bool{}
	for i := range releases {
		tagName := data[i].Tag
		if seen[tagName] {
			continue
		}
		seen[tagName] = true
		if err := blocked[tagName]; err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, createReleaseTag(tm, releases[i], sharing[tagName], silent))
	}
	return errors.Join(errs...)
}

// checkReleaseCommit reports a commit without the version of the release.
func checkReleaseCommit(tm tagmanager.TagManager, r *release) error {
	// bump auto gives no file for an ignored version file, and can tag it.
	if r.path == "" || (r.file == "" && tm.IgnoresFile(r.path)) {
		return nil
	}
	return tm.CheckCommittedVersion(r.path, r.version)
}

// name is the name of the release in messages.
func (r *release) name() string {
	return cmp.Or(r.module, r.path)
}

type refusedRelease struct {
	release release
	tag     string
}

// releaseSelection is the part of a run that gets a commit and tags.
type releaseSelection struct {
	tagged   []release
	data     []tagmanager.TemplateData // one for each tagged release
	dropped  []string                  // names of the releases with an error
	refused  []refusedRelease          // releases with no tag that can block a shared one
	exclude  []string                  // files that git add refused
	untagged []release                 // releases that get no tag, by configuration
	unstaged []unstagedRelease         // untagged releases whose file git add refused
	skipped  []string                  // warnings for untagged files that git does not list
	errs     []error

	// sharing has, for each tag name, the settings of the releases that get it
	sharing map[string][]*tagmanager.Config

	prerelease bool // a pre-release got no tag, by configuration
	stop       bool // the run makes no commit and no tag
}

// unstagedRelease is a release without a tag, whose file git add refused.
type unstagedRelease struct {
	release release
	err     error
}

func (u *unstagedRelease) cannotCommit() error {
	return fmt.Errorf("cannot commit %q: %w", u.release.file, u.err)
}

// planReleases selects the releases, and adds the tag names of checkOnly.
func planReleases(tm tagmanager.TagManager, releases, checkOnly []release) releaseSelection {
	sel := selectReleases(tm, releases)
	if sel.stop {
		return sel
	}
	checks, err := tagsToCheck(tm, checkOnly, sel.sharing)
	if err != nil {
		sel.errs = append(sel.errs, err)
	}
	sel.refused = append(sel.refused, checks...)
	return sel
}

func selectReleases(tm tagmanager.TagManager, releases []release) releaseSelection {
	// git add marks a conflict as resolved, so this check comes first.
	unmerged := sync.OnceValue(tm.CheckUnmerged)
	sel := releaseSelection{sharing: map[string][]*tagmanager.Config{}}
	drop := func(r *release, err error) {
		sel.errs = append(sel.errs, err)
		sel.dropped = append(sel.dropped, r.name())
	}
	refuse := func(r *release, tag string, err error) {
		drop(r, err)
		sel.refused = append(sel.refused, refusedRelease{release: *r, tag: tag})
	}
	for i := range releases {
		r := &releases[i]
		restore, err := useTagSettings(tm, r)
		if err != nil {
			drop(r, err)
			continue
		}
		autoCreate := tm.IsAutoCreateEnabled()
		wanted := tm.ShouldCreateTag(r.version)
		data := tm.TemplateData(r.version)
		settings := tm.GetConfig()
		restore()
		if wanted {
			sel.sharing[data.Tag] = append(sel.sharing[data.Tag], settings)
		}

		switch {
		case !wanted:
			sel.prerelease = sel.prerelease || autoCreate
			sel.untagged = append(sel.untagged, *r)
		case r.path != "" && tm.HidesChanges(r.path):
			refuse(r, data.Tag, hiddenFileError(r.path))
		case r.file != "" && tm.IgnoresFile(r.file):
			refuse(r, data.Tag, fmt.Errorf("no tag for %q: git ignores this file", r.file))
		default:
			// One git add for each file: a path that git refuses, such as one in
			// a submodule, then stops only its own release.
			if r.file != "" {
				if err := unmerged(); err != nil {
					return releaseSelection{errs: append(sel.errs, err), stop: true}
				}
				if err := tm.StageFile(r.file); err != nil {
					sel.exclude = append(sel.exclude, r.file)
					refuse(r, data.Tag, fmt.Errorf("no tag for %q: %w", r.file, err))
					continue
				}
			}
			sel.tagged = append(sel.tagged, *r)
			sel.data = append(sel.data, data)
		}
	}
	return sel
}

// stageUntagged adds the files of the releases that get no tag. The commit takes
// all modified files, so a path that git add refuses must stay out of it. failed
// has the releases of modules that have their error already.
func stageUntagged(tm tagmanager.TagManager, sel *releaseSelection, failed []release) {
	add := func(r *release) error {
		// git status does not list a hidden or an ignored file.
		if r.file == "" || leftOut(tm, r.file) != "" {
			return nil
		}
		err := tm.StageFile(r.file)
		if err != nil {
			sel.exclude = append(sel.exclude, r.file)
		}
		return err
	}
	for i := range failed {
		_ = add(&failed[i])
	}
	for i := range sel.untagged {
		r := &sel.untagged[i]
		if r.file != "" {
			if reason := leftOut(tm, r.file); reason != "" {
				sel.skipped = append(sel.skipped, fmt.Sprintf("The release commit can lack the new version of %q: %s", r.file, reason))
			}
		}
		if err := add(r); err != nil {
			sel.unstaged = append(sel.unstaged, unstagedRelease{release: *r, err: err})
		}
	}
}

// leftOut tells why git status does not list the file, or gives "".
func leftOut(tm tagmanager.TagManager, file string) string {
	switch {
	case tm.HidesChanges(file):
		return "git ignores changes to this file or its link target"
	case tm.IgnoresFile(file):
		return "git ignores this file or its link target"
	}
	return ""
}

// checkUnstaged looks at the commit for each file that git add refused. A release
// without a tag does not need its file there, but the commit must not have an
// old version of it. Such a release gets an error, the others get a warning.
func checkUnstaged(tm tagmanager.TagManager, sel *releaseSelection, silent bool) []error {
	var errs []error
	for _, warning := range sel.skipped {
		printWarning(warning, silent)
	}
	for i := range sel.unstaged {
		u := &sel.unstaged[i]
		switch err := tm.CheckCommittedVersion(u.release.path, u.release.version); {
		case errors.Is(err, core.ErrNotInCommit):
			// err names the file that is absent, which can be a link target.
			printWarning(fmt.Sprintf("A file is not in the release commit: %v. git add: %v", err, u.err), silent)
		case err != nil:
			errs = append(errs, fmt.Errorf("%w; %w", u.cannotCommit(), err))
			sel.dropped = append(sel.dropped, u.release.name())
		}
	}
	return errs
}

// printWarning writes to stderr when the normal output is off.
func printWarning(warning string, silent bool) {
	if silent {
		fmt.Fprintln(os.Stderr, warning)
		return
	}
	printer.PrintWarning(warning)
}

// tagsToCheck gives the tag names of releases that get no tag, and adds their
// settings to sharing.
func tagsToCheck(tm tagmanager.TagManager, releases []release, sharing map[string][]*tagmanager.Config) ([]refusedRelease, error) {
	var checks []refusedRelease
	var errs []error
	for i := range releases {
		r := &releases[i]
		cleanup, err := useTagSettings(tm, r)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if tm.ShouldCreateTag(r.version) {
			tag := tm.TemplateData(r.version).Tag
			sharing[tag] = append(sharing[tag], tm.GetConfig())
			checks = append(checks, refusedRelease{release: *r, tag: tag})
		}
		cleanup()
	}
	return checks, errors.Join(errs...)
}

// printCommitResult reports the commit. A warning goes to stderr when the
// normal output is off.
func printCommitResult(committed bool, data []tagmanager.TemplateData, failed []string, silent bool) {
	if !committed {
		if !silent && len(data) > 0 {
			printer.PrintFaint("Nothing to commit: tags go on the current commit")
		}
		return
	}
	if !silent && len(data) > 0 {
		versions := tagmanager.JoinTemplateData(data).Version
		printer.PrintFaint(fmt.Sprintf("Committed release changes for %s", printer.Info(versions)))
	}
	if len(failed) == 0 {
		return
	}
	names := make([]string, len(failed))
	for i, name := range failed {
		names[i] = strconv.Quote(name)
	}
	printWarning(fmt.Sprintf("Modules with errors have no tag of their own: %s. The release commit can include their files", strings.Join(names, ", ")), silent)
}

// createReleaseTag creates the tag of one release, with the settings of its
// module. A shared tag gets its other settings from tagmanager.SharedConfig.
func createReleaseTag(tm tagmanager.TagManager, r release, sharing []*tagmanager.Config, silent bool) error {
	root := tm.GetConfig()
	restore, err := useTagSettings(tm, &r)
	if err != nil {
		return err
	}
	defer restore()
	if plugin, ok := tm.(*tagmanager.TagManagerPlugin); ok {
		plugin.SetConfig(tagmanager.SharedConfig(root, plugin.GetConfig(), sharing))
	}

	tagName := tm.FormatTagName(r.version)
	message := fmt.Sprintf("Release %s (%s bump)", r.version.String(), r.bumpType)
	if err := tm.CreateTag(r.version, message); err != nil {
		return fmt.Errorf("failed to create tag %s: %w", tagName, err)
	}

	if silent {
		return nil
	}
	printer.PrintFaint(fmt.Sprintf("Created tag: %s", printer.Info(tagName)))
	if tm.GetConfig().Push {
		printer.PrintFaint(fmt.Sprintf("Pushed tag: %s", printer.Info(tagName)))
	}
	return nil
}

// validateVersionPolicy checks if the version bump is allowed by configured policies.
// Returns nil if version validator is not enabled or validation passes.
func validateVersionPolicy(registry *plugins.PluginRegistry, newVersion, previousVersion semver.SemVersion, bumpType string) error {
	vv := registry.GetVersionValidator()
	if vv == nil {
		return nil
	}

	if !vv.IsEnabled() {
		return nil
	}

	return vv.Validate(newVersion, previousVersion, bumpType)
}

// validateReleaseGate checks if quality gates pass before allowing the bump.
// Returns nil if release gate is not enabled or all gates pass.
func validateReleaseGate(registry *plugins.PluginRegistry, newVersion, previousVersion semver.SemVersion, bumpType string) error {
	rg := registry.GetReleaseGate()
	if rg == nil {
		return nil
	}

	if !rg.IsEnabled() {
		return nil
	}

	return rg.ValidateRelease(newVersion, previousVersion, bumpType)
}

// validateDependencyConsistency checks if all dependency files match the current version.
// Returns nil if dependency checker is not enabled or all files are consistent.
func validateDependencyConsistency(registry *plugins.PluginRegistry, version semver.SemVersion) error {
	dc := registry.GetDependencyChecker()
	if dc == nil {
		return nil
	}

	if !dc.IsEnabled() {
		return nil
	}

	inconsistencies, err := dc.CheckConsistency(version.String())
	if err != nil {
		return fmt.Errorf("dependency check failed: %w", err)
	}

	if len(inconsistencies) > 0 {
		// If auto-sync is enabled, skip the error - inconsistencies will be fixed after the bump
		if dc.GetConfig().AutoSync {
			return nil
		}

		var details strings.Builder
		details.WriteString("version inconsistencies detected:\n")
		for _, inc := range inconsistencies {
			fmt.Fprintf(&details, "  - %s\n", inc.String())
		}
		details.WriteString("\nRun with auto-sync enabled to fix automatically, or update files manually.")
		return fmt.Errorf("%s", details.String())
	}

	return nil
}

// applyModuleChangelog temporarily overrides the changelog generator's output
// directories and git scoping per module. Returns a cleanup function that restores
// the originals.
//
// moduleName is used for unified mode section headers (always set in multi-module mode).
// modulePath scopes versioned output dirs and git log (empty for root module).
// tagPrefix scopes tag resolution (empty for root module).
// independentVersioning indicates workspace.versioning == "independent"; when true
// and modulePath is set, the unified changelog is written to {modulePath}/CHANGELOG.md
// instead of the shared root file, and module-name heading prefixes are skipped.
func applyModuleChangelog(cg changeloggenerator.ChangelogGenerator, moduleName, modulePath, tagPrefix string, independentVersioning bool) func() {
	noop := func() {}

	plugin, ok := cg.(*changeloggenerator.ChangelogGeneratorPlugin)
	if !ok {
		return noop
	}

	cfg := cg.GetConfig()
	originalChangesDir := cfg.ChangesDir
	originalChangelogPath := cfg.ChangelogPath

	// For independent versioning with a module path, scope the unified changelog
	// to the module directory and skip the module-name heading prefix (each module
	// has its own file so the prefix is redundant).
	perModuleChangelog := independentVersioning && modulePath != ""

	// Set module name for unified mode heading (skip when per-module changelog is used)
	if moduleName != "" && !perModuleChangelog {
		plugin.SetModuleName(moduleName)
	}

	// Scope versioned output dir and git operations for non-root modules
	if modulePath != "" {
		plugin.SetChangesDir(filepath.Join(originalChangesDir, modulePath))
		plugin.SetModulePath(modulePath)
		plugin.SetTagPrefix(tagPrefix)
	}

	// Scope unified changelog path for independent versioning
	if perModuleChangelog {
		plugin.SetChangelogPath(filepath.Join(modulePath, originalChangelogPath))
	}

	return func() {
		plugin.SetChangesDir(originalChangesDir)
		plugin.SetChangelogPath(originalChangelogPath)
		plugin.SetModuleName("")
		plugin.SetModulePath("")
		plugin.SetTagPrefix("")
	}
}

// resolveTagPrefix returns the effective tag prefix for a module.
// If tag-manager is enabled, it interpolates the prefix template with the module path.
// Otherwise returns an empty string (no prefix filtering).
func resolveTagPrefix(registry *plugins.PluginRegistry, modulePath string) string {
	if modulePath == "" {
		return ""
	}
	tm := registry.GetTagManager()
	if tm == nil || !tm.GetConfig().Enabled {
		return ""
	}
	return tagmanager.InterpolatePrefix(tm.GetConfig().Prefix, modulePath)
}

// generateChangelogAfterBump generates changelog entries if changelog generator is enabled.
// Returns nil if changelog generator is not enabled.
// moduleName identifies the module in unified changelog headings (empty for single-module).
// modulePath scopes versioned output dirs and git log (empty for root or single-module).
// independentVersioning scopes the unified changelog to the module directory.
func generateChangelogAfterBump(registry *plugins.PluginRegistry, version, _ semver.SemVersion, bumpType, moduleName, modulePath string, independentVersioning bool) error {
	cg := registry.GetChangelogGenerator()
	if cg == nil {
		return nil
	}

	if !cg.IsEnabled() {
		return nil
	}

	// Resolve the effective tag prefix for this module
	tagPrefix := resolveTagPrefix(registry, modulePath)

	// Apply per-module changelog and git scoping
	restore := applyModuleChangelog(cg, moduleName, modulePath, tagPrefix, independentVersioning)
	defer restore()

	versionStr := "v" + version.String()

	// Pass empty previousVersion so GenerateForVersion resolves the commit
	// range internally via the plugin's scoped GitOps (which respects TagPrefix
	// and ModulePath set by applyModuleChangelog above).
	if err := cg.GenerateForVersion(versionStr, "", bumpType); err != nil {
		return fmt.Errorf("failed to generate changelog: %w", err)
	}

	printChangelogStatus(cg.GetConfig(), versionStr)
	return nil
}

// printChangelogStatus prints a message about which changelog files were actually
// created on disk. Only prints for files that exist, preventing false positives
// when GenerateForVersion returns nil without writing (e.g. zero commits).
func printChangelogStatus(cfg *changeloggenerator.Config, versionStr string) {
	versionedPath := filepath.Join(cfg.ChangesDir, versionStr+".md")
	versionedExists := fileExists(versionedPath)
	unifiedExists := fileExists(cfg.ChangelogPath)

	switch cfg.Mode {
	case "versioned":
		if versionedExists {
			printer.PrintFaint(fmt.Sprintf("Generated changelog: %s", printer.Info(versionedPath)))
		}
	case "unified":
		if unifiedExists {
			printer.PrintFaint(fmt.Sprintf("Updated changelog: %s", printer.Info(cfg.ChangelogPath)))
		}
	case "both":
		switch {
		case versionedExists && unifiedExists:
			printer.PrintFaint(fmt.Sprintf("Generated changelog: %s and %s",
				printer.Info(versionedPath), printer.Info(cfg.ChangelogPath)))
		case versionedExists:
			printer.PrintFaint(fmt.Sprintf("Generated changelog: %s", printer.Info(versionedPath)))
		case unifiedExists:
			printer.PrintFaint(fmt.Sprintf("Updated changelog: %s", printer.Info(cfg.ChangelogPath)))
		}
	}
}

// fileExists returns true if the path exists on disk.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// recordAuditLogEntry records the version bump to the audit log if enabled.
// Returns nil if audit log is not enabled or if logging fails (doesn't block the bump).
func recordAuditLogEntry(registry *plugins.PluginRegistry, version, previousVersion semver.SemVersion, bumpType string) error {
	al := registry.GetAuditLog()
	if al == nil {
		return nil
	}

	if !al.IsEnabled() {
		return nil
	}

	entry := &auditlog.Entry{
		PreviousVersion: previousVersion.String(),
		NewVersion:      version.String(),
		BumpType:        bumpType,
	}

	// RecordEntry handles errors gracefully and logs warnings
	return al.RecordEntry(entry)
}

// snapshotVersionFiles reads the version files. The returned function writes back
// each file that changed since then, and returns cause with the write errors.
// It keeps bytes, because a parsed version loses the newline state.
func snapshotVersionFiles(paths ...string) (func(cause error) error, error) {
	saved := make([][]byte, len(paths))
	modes := make([]os.FileMode, len(paths))
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, apperrors.WrapFile("read", path, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, apperrors.WrapFile("read", path, err)
		}
		saved[i], modes[i] = data, info.Mode().Perm()
	}
	return func(cause error) error {
		for i, path := range paths {
			if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, saved[i]) {
				continue
			}
			if err := restoreFile(path, saved[i], modes[i]); err != nil {
				cause = errors.Join(cause, apperrors.WrapFile("restore", path, err))
				continue
			}
			printer.PrintWarning(fmt.Sprintf("Restored %s to its content from before the pre-bump hooks", path))
		}
		return cause
	}, nil
}

// restoreFile writes data to path and gives the file its mode again. It changes
// the mode only if necessary: only the owner of a file can do that. It does not
// change the mode of a directory that took the place of the file.
func restoreFile(path string, data []byte, mode os.FileMode) error {
	hasOtherMode := func(want os.FileMode) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular() && info.Mode().Perm() != want
	}
	// The file can be read-only. A failure shows at the write.
	if hasOtherMode(mode | 0o200) {
		_ = os.Chmod(path, mode|0o200)
	}
	err := os.WriteFile(path, data, mode)
	// The umask applies to a file that WriteFile creates.
	if hasOtherMode(mode) {
		err = errors.Join(err, os.Chmod(path, mode))
	}
	return err
}
