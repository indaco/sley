package tagmanager

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/indaco/sley/internal/semver"
)

// TemplatePlaceholders defines the available placeholders for message templates.
var TemplatePlaceholders = []string{
	"{version}",     // Full version string (e.g., "1.2.3-alpha.1+build.123")
	"{tag}",         // Full tag name with prefix (e.g., "v1.2.3")
	"{prefix}",      // Tag prefix (e.g., "v")
	"{module_path}", // Module relative path (empty for root module)
	"{date}",        // Current date in YYYY-MM-DD format
	"{major}",       // Major version number
	"{minor}",       // Minor version number
	"{patch}",       // Patch version number
	"{prerelease}",  // Pre-release identifier (empty if none)
	"{build}",       // Build metadata (empty if none)
}

// TemplateData holds values for template placeholder substitution.
type TemplateData struct {
	Version    string
	Tag        string
	Prefix     string
	ModulePath string
	Date       string
	Major      string
	Minor      string
	Patch      string
	PreRelease string
	Build      string
}

// NowFunc returns the current time. Used to allow deterministic testing.
type NowFunc func() time.Time

// NewTemplateData creates TemplateData from a version and prefix.
// An optional NowFunc can be provided to override time.Now (for testing).
func NewTemplateData(version semver.SemVersion, prefix, modulePath string, opts ...NowFunc) TemplateData {
	now := time.Now
	if len(opts) > 0 && opts[0] != nil {
		now = opts[0]
	}
	return TemplateData{
		Version:    version.String(),
		Tag:        prefix + version.String(),
		Prefix:     prefix,
		ModulePath: modulePath,
		Date:       now().Format("2006-01-02"),
		Major:      fmt.Sprintf("%d", version.Major),
		Minor:      fmt.Sprintf("%d", version.Minor),
		Patch:      fmt.Sprintf("%d", version.Patch),
		PreRelease: version.PreRelease,
		Build:      version.Build,
	}
}

// JoinTemplateData merges the values of all releases of one commit. Each field
// has the distinct non-empty values in release order.
func JoinTemplateData(releases []TemplateData) TemplateData {
	join := func(field func(*TemplateData) string) string {
		var values []string
		for i := range releases {
			if v := field(&releases[i]); v != "" && !slices.Contains(values, v) {
				values = append(values, v)
			}
		}
		return strings.Join(values, ", ")
	}
	return TemplateData{
		Version:    join(func(d *TemplateData) string { return d.Version }),
		Tag:        join(func(d *TemplateData) string { return d.Tag }),
		Prefix:     join(func(d *TemplateData) string { return d.Prefix }),
		ModulePath: join(func(d *TemplateData) string { return d.ModulePath }),
		Date:       join(func(d *TemplateData) string { return d.Date }),
		Major:      join(func(d *TemplateData) string { return d.Major }),
		Minor:      join(func(d *TemplateData) string { return d.Minor }),
		Patch:      join(func(d *TemplateData) string { return d.Patch }),
		PreRelease: join(func(d *TemplateData) string { return d.PreRelease }),
		Build:      join(func(d *TemplateData) string { return d.Build }),
	}
}

// FormatMessage applies template substitution to a message template.
func FormatMessage(template string, data TemplateData) string {
	result := template
	result = strings.ReplaceAll(result, "{version}", data.Version)
	result = strings.ReplaceAll(result, "{tag}", data.Tag)
	result = strings.ReplaceAll(result, "{prefix}", data.Prefix)
	normalizedPath := filepath.ToSlash(data.ModulePath)
	result = strings.ReplaceAll(result, "{module_path}", normalizedPath)
	result = strings.ReplaceAll(result, "{date}", data.Date)
	result = strings.ReplaceAll(result, "{major}", data.Major)
	result = strings.ReplaceAll(result, "{minor}", data.Minor)
	result = strings.ReplaceAll(result, "{patch}", data.Patch)
	result = strings.ReplaceAll(result, "{prerelease}", data.PreRelease)
	result = strings.ReplaceAll(result, "{build}", data.Build)
	return result
}

// InterpolatePrefix resolves {module_path} in a prefix string.
// For root modules (empty modulePath), a pattern like "{module_path}/v"
// becomes "/v" after replacement, then the leading "/" is trimmed to "v".
// The modulePath "." is treated as empty (root module).
func InterpolatePrefix(prefix, modulePath string) string {
	if modulePath == "." {
		modulePath = ""
	}
	modulePath = filepath.ToSlash(modulePath)
	result := strings.ReplaceAll(prefix, "{module_path}", modulePath)
	result = strings.TrimPrefix(result, "/")
	return result
}
