package operations

import (
	"fmt"
	"path/filepath"

	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/dependencycheck"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
)

// SyncDependencies updates all configured dependency files to match the new version.
// Returns nil if dependency checker is not enabled or auto-sync is disabled.
// The bumpedPaths parameter contains paths that were already bumped as modules
// and should be excluded from the output (they're still synced but not displayed twice).
func SyncDependencies(registry *plugins.PluginRegistry, version semver.SemVersion, bumpedPaths ...string) error {
	dc := registry.GetDependencyChecker()
	if dc == nil {
		return nil
	}

	if !dc.IsEnabled() || !dc.GetConfig().AutoSync {
		return nil
	}

	files := dc.GetConfig().Files
	if len(files) == 0 {
		return nil
	}

	if err := dc.SyncVersions(version.String()); err != nil {
		return fmt.Errorf("failed to sync dependency versions: %w", err)
	}

	// Build set of bumped paths for quick lookup
	bumpedSet := make(map[string]bool, len(bumpedPaths))
	for _, p := range bumpedPaths {
		bumpedSet[p] = true
	}

	// Filter files to only show ones not already bumped as modules
	var additionalFiles []dependencycheck.FileConfig
	for _, file := range files {
		if !bumpedSet[file.Path] {
			additionalFiles = append(additionalFiles, file)
		}
	}

	// Only print section if there are additional files to show
	if len(additionalFiles) > 0 {
		ty := printer.Typography()
		items := make([]string, len(additionalFiles))
		for i, file := range additionalFiles {
			name := DeriveDependencyName(file.Path)
			items[i] = fmt.Sprintf("%s %s %s%s", printer.SuccessBadge("✓"), name, printer.Faint("("+file.Path+")"), printer.Faint(": "+version.String()))
		}
		fmt.Println(ty.Section(ty.H4("Sync dependencies"), ty.UL(items...)))
	}

	return nil
}

// CheckDependencies reports why SyncDependencies would refuse a JSON or YAML file.
// Call it before a version file changes.
func CheckDependencies(registry *plugins.PluginRegistry) error {
	dc := registry.GetDependencyChecker()
	if dc == nil || !dc.IsEnabled() || !dc.GetConfig().AutoSync {
		return nil
	}

	if err := dc.CheckSync(); err != nil {
		return fmt.Errorf("failed to sync dependency versions: %w", err)
	}

	return nil
}

// DeriveDependencyName extracts a display name from a file path.
// For .version files, uses the parent directory name.
// For other files (package.json, etc.), uses the filename.
func DeriveDependencyName(path string) string {
	base := filepath.Base(path)
	if base == ".version" {
		dir := filepath.Dir(path)
		return filepath.Base(dir)
	}
	return base
}
