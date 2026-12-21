package changeloggenerator

import (
	"fmt"
	"os"

	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/tui"
)

// ChangelogGenerator defines the interface for changelog generation.
type ChangelogGenerator interface {
	Name() string
	Description() string
	Version() string

	// GenerateForVersion generates changelog for a specific version bump.
	GenerateForVersion(version, previousVersion, bumpType string) error

	// IsEnabled returns whether the plugin is enabled.
	IsEnabled() bool

	// GetConfig returns the plugin configuration.
	GetConfig() *Config
}

// ChangelogGeneratorPlugin implements the ChangelogGenerator interface.
type ChangelogGeneratorPlugin struct {
	config          *Config
	generator       *Generator
	gitOps          *GitOps
	isInteractiveFn func() bool
	confirmMergeFn  func(message string) (bool, error)
	// moduleName is set per-module in multi-module workspaces.
	// When non-empty, unified mode prepends a "## Module: <name>" section header.
	moduleName string
}

// Ensure ChangelogGeneratorPlugin implements ChangelogGenerator.
var _ ChangelogGenerator = (*ChangelogGeneratorPlugin)(nil)

// NewChangelogGenerator creates a new changelog generator plugin.
func NewChangelogGenerator(cfg *Config) (*ChangelogGeneratorPlugin, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}

	gitOps := NewGitOps()
	if cfg.Contributors != nil {
		gitOps.Usernames = cfg.Contributors.Usernames
	}

	generator, err := NewGenerator(cfg, gitOps)
	if err != nil {
		return nil, fmt.Errorf("failed to create generator: %w", err)
	}

	return &ChangelogGeneratorPlugin{
		config:          cfg,
		generator:       generator,
		gitOps:          gitOps,
		isInteractiveFn: tui.IsInteractive,
		confirmMergeFn: func(message string) (bool, error) {
			prompter := tui.NewModulePrompt(nil)
			return prompter.ConfirmOperation(message)
		},
	}, nil
}

// Name returns the plugin name.
func (p *ChangelogGeneratorPlugin) Name() string { return "changelog-generator" }

// Description returns the plugin description.
func (p *ChangelogGeneratorPlugin) Description() string {
	return "Generates changelog from conventional commits"
}

// Version returns the plugin version.
func (p *ChangelogGeneratorPlugin) Version() string { return "v0.1.0" }

// IsEnabled returns whether the plugin is enabled.
func (p *ChangelogGeneratorPlugin) IsEnabled() bool {
	return p.config.Enabled
}

// GetConfig returns the plugin configuration.
func (p *ChangelogGeneratorPlugin) GetConfig() *Config {
	return p.config
}

// SetChangesDir overrides the changes directory for the next generation cycle.
// Used to scope output paths per module in multi-module workspaces.
func (p *ChangelogGeneratorPlugin) SetChangesDir(dir string) {
	p.config.ChangesDir = dir
	p.generator.config.ChangesDir = dir
}

// SetModuleName sets the module name for multi-module context.
// When set, unified mode prepends a "## <name>" section header
// to the changelog content, keeping a single root CHANGELOG.md.
func (p *ChangelogGeneratorPlugin) SetModuleName(name string) {
	p.moduleName = name
}

// SetChangelogPath overrides the unified changelog file path for the next generation cycle.
// Used to scope output per module in independent versioning workspaces.
func (p *ChangelogGeneratorPlugin) SetChangelogPath(path string) {
	p.config.ChangelogPath = path
	p.generator.config.ChangelogPath = path
}

// SetModulePath scopes git log to commits touching the given directory.
// Pass "" to clear the filter and include all commits.
func (p *ChangelogGeneratorPlugin) SetModulePath(path string) {
	p.gitOps.ModulePath = path
}

// SetTagPrefix scopes tag resolution to tags matching the given prefix.
// Pass "" to clear the filter and use the latest tag globally.
func (p *ChangelogGeneratorPlugin) SetTagPrefix(prefix string) {
	p.gitOps.TagPrefix = prefix
}

// GenerateForVersion generates changelog for a version bump.
func (p *ChangelogGeneratorPlugin) GenerateForVersion(version, previousVersion, bumpType string) error {
	if !p.config.Enabled {
		return nil
	}

	// Get commits between versions
	commits, err := p.gitOps.GetCommitsWithMetaFn(previousVersion, "HEAD")
	if err != nil {
		return fmt.Errorf("failed to get commits: %w", err)
	}

	if len(commits) == 0 {
		return nil // No commits to process
	}

	// Generate changelog content with result
	result := p.generator.GenerateVersionChangelogWithResult(version, previousVersion, commits)

	// Print warning about skipped non-conventional commits
	if len(result.SkippedNonConventional) > 0 {
		fmt.Fprintln(os.Stderr)
		printer.PrintWarning(fmt.Sprintf("Warning: %d non-conventional commit(s) skipped:", len(result.SkippedNonConventional)))
		for _, c := range result.SkippedNonConventional {
			fmt.Fprintf(os.Stderr, "  - %s: %s\n", printer.Faint(c.ShortHash), c.Subject)
		}
		fmt.Fprintf(os.Stderr, "%s Use conventional commit format (type: description) or set 'include-non-conventional: true' in config.\n\n", printer.Info("Tip:"))
	}

	// Skip writing if no substantive content was generated
	if !result.HasEntries {
		return nil
	}

	// Write based on mode
	return p.writeChangelog(version, result.Content)
}

// writeChangelog writes the changelog based on configured mode.
func (p *ChangelogGeneratorPlugin) writeChangelog(version, content string) error {
	mode := p.config.Mode

	// For unified mode with module context, inject the module name into the
	// version heading: "## v0.1.0 - date" becomes "## <module> - v0.1.0 - date"
	unifiedContent := content
	if p.moduleName != "" {
		unifiedContent = prefixVersionHeading(content, p.moduleName)
	}

	switch mode {
	case "versioned":
		if err := p.generator.WriteVersionedFile(version, content); err != nil {
			return err
		}
		// Handle merge-after for versioned mode
		return p.handleMergeAfter()
	case "unified":
		return p.generator.WriteUnifiedChangelog(unifiedContent)
	case "both":
		if err := p.generator.WriteVersionedFile(version, content); err != nil {
			return err
		}
		return p.generator.WriteUnifiedChangelog(unifiedContent)
	default:
		return fmt.Errorf("unknown mode: %s", mode)
	}
}

// handleMergeAfter handles the merge-after behavior for versioned changelog files.
func (p *ChangelogGeneratorPlugin) handleMergeAfter() error {
	switch p.config.MergeAfter {
	case "immediate":
		if err := p.generator.MergeVersionedFiles(); err != nil {
			return fmt.Errorf("failed to merge changelog files: %w", err)
		}
		fmt.Fprintf(os.Stdout, "Merged versioned changelog files into %s\n", p.config.ChangelogPath)
		return nil

	case "prompt":
		// Skip prompt if not in interactive environment
		if !p.isInteractiveFn() {
			fmt.Fprintf(os.Stdout, "Non-interactive environment detected, skipping changelog merge prompt.\n")
			return nil
		}
		confirmed, err := p.confirmMergeFn(fmt.Sprintf("Merge versioned changelog files into %s?", p.config.ChangelogPath))
		if err != nil {
			// Treat prompt errors as declined
			return nil
		}
		if confirmed {
			if err := p.generator.MergeVersionedFiles(); err != nil {
				return fmt.Errorf("failed to merge changelog files: %w", err)
			}
			fmt.Fprintf(os.Stdout, "Merged versioned changelog files into %s\n", p.config.ChangelogPath)
		}
		return nil

	case "manual":
		// No automatic merge
		return nil

	default:
		// Unknown value, treat as manual (no merge)
		return nil
	}
}
