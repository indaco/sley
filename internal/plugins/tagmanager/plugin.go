package tagmanager

import (
	"context"
	"fmt"
	"strings"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/semver"
)

// TagManager defines the interface for git tag operations.
type TagManager interface {
	Name() string
	Description() string
	Version() string

	// CreateTag creates a git tag for the given version.
	CreateTag(version semver.SemVersion, message string) error

	// TagExists checks if a tag for the given version already exists.
	TagExists(version semver.SemVersion) (bool, error)

	// GetLatestTag returns the latest semver tag from git.
	GetLatestTag() (semver.SemVersion, error)

	// ValidateTagAvailable ensures a tag can be created for the version.
	ValidateTagAvailable(version semver.SemVersion) error

	// FormatTagName formats a version as a tag name.
	FormatTagName(version semver.SemVersion) string

	// IsAutoCreateEnabled returns whether the plugin is enabled with auto-create on.
	IsAutoCreateEnabled() bool

	// GetConfig returns the plugin configuration.
	GetConfig() *Config

	// TemplateData returns the placeholder values of a release, with the
	// current prefix and module path.
	TemplateData(version semver.SemVersion) TemplateData

	// HidesChanges reports whether git ignores changes to path or its link target.
	HidesChanges(path string) bool

	// IgnoresFile reports whether an ignore rule keeps path or its link target
	// out of a commit.
	IgnoresFile(path string) bool

	// StageFile adds one release file, and the files that it links to, to the
	// next commit.
	StageFile(path string) error

	// CheckCommittedVersion reports an error when HEAD does not have version in
	// the file at path. The error is core.ErrNotInCommit when HEAD has no version
	// of the file.
	CheckCommittedVersion(path string, version semver.SemVersion) error

	// CheckUnmerged returns an error when the index has an unmerged path.
	CheckUnmerged() error

	// ShouldCreateTag reports whether a release of this version gets a tag.
	ShouldCreateTag(version semver.SemVersion) bool

	// CommitChanges stages modified files and makes one commit for all releases.
	// The files in exclude stay out of it. It reports false when there is nothing to commit.
	CommitChanges(releases []TemplateData, exclude []string) (bool, error)
}

// Config holds configuration for the tag manager plugin.
type Config struct {
	// Enabled controls whether the plugin is active.
	Enabled bool

	// AutoCreate automatically creates tags after version bumps.
	AutoCreate bool

	// Prefix is the tag prefix (default: "v").
	Prefix string

	// Annotate creates annotated tags instead of lightweight tags.
	Annotate bool

	// Push automatically pushes tags to remote after creation.
	Push bool

	// TagPrereleases controls whether tags are created for pre-release versions.
	// When false, tags are only created for stable releases (major/minor/patch).
	// Default: false (opt-in for pre-release tagging).
	TagPrereleases bool

	// Sign creates GPG-signed tags using git tag -s.
	// Requires git to be configured with a GPG signing key.
	// Default: false.
	Sign bool

	// SigningKey specifies the GPG key ID to use for signing.
	// If empty, git uses the default signing key from user.signingkey config.
	// Only used when Sign is true.
	SigningKey string

	// MessageTemplate is a template for the tag message.
	// Supports placeholders: {version}, {tag}, {prefix}, {module_path}, {date}, {major}, {minor}, {patch}, {prerelease}, {build}
	// Default: "Release {version}" for annotated/signed tags.
	MessageTemplate string

	// CommitMessageTemplate is a template for the commit message created before tagging.
	// Only used when AutoCreate is true. Supports the same placeholders as MessageTemplate.
	// Default: "chore(release): {tag}"
	CommitMessageTemplate string
}

const defaultCommitTemplate = "chore(release): {tag}"

// DefaultConfig returns the default tag manager configuration.
func DefaultConfig() *Config {
	return &Config{
		Enabled:               false,
		AutoCreate:            false,
		Prefix:                "v",
		Annotate:              true,
		Push:                  false,
		TagPrereleases:        false,
		Sign:                  false,
		SigningKey:            "",
		MessageTemplate:       "Release {version}",
		CommitMessageTemplate: defaultCommitTemplate,
	}
}

// FromConfigStruct converts the config package struct to the plugin config.
func FromConfigStruct(cfg *config.TagManagerConfig) *Config {
	if cfg == nil {
		return DefaultConfig()
	}
	return &Config{
		Enabled:               cfg.Enabled,
		AutoCreate:            cfg.GetAutoCreate(),
		Prefix:                cfg.GetPrefix(),
		Annotate:              cfg.GetAnnotate(),
		Push:                  cfg.GetPush(),
		TagPrereleases:        cfg.GetTagPrereleases(),
		Sign:                  cfg.GetSign(),
		SigningKey:            cfg.GetSigningKey(),
		MessageTemplate:       cfg.GetMessageTemplate(),
		CommitMessageTemplate: cfg.GetCommitMessageTemplate(),
	}
}

// TagManagerPlugin implements the TagManager interface.
type TagManagerPlugin struct {
	config    *Config
	gitOps    core.GitTagOperations
	commitOps core.GitCommitOperations
	// modulePath is the value of {module_path} in message templates.
	modulePath string
	// hidden keeps the answers of HidesChanges. sley does not change them.
	hidden map[string]bool
}

// Ensure TagManagerPlugin implements TagManager.
var _ TagManager = (*TagManagerPlugin)(nil)

func (p *TagManagerPlugin) Name() string { return "tag-manager" }
func (p *TagManagerPlugin) Description() string {
	return "Manages git tags synchronized with version bumps"
}
func (p *TagManagerPlugin) Version() string { return "v0.1.0" }

// NewTagManager creates a new tag manager plugin with the given configuration.
// Uses the default OSGitTagOperations and OSGitCommitOperations for git operations.
func NewTagManager(cfg *Config) *TagManagerPlugin {
	return NewTagManagerWithOps(cfg, NewOSGitTagOperations(), NewOSGitCommitOperations())
}

// NewTagManagerWithOps creates a new tag manager plugin with custom git operations.
// This constructor enables dependency injection for testing.
func NewTagManagerWithOps(cfg *Config, gitOps core.GitTagOperations, commitOps core.GitCommitOperations) *TagManagerPlugin {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	if gitOps == nil {
		gitOps = NewOSGitTagOperations()
	}
	if commitOps == nil {
		commitOps = NewOSGitCommitOperations()
	}
	return &TagManagerPlugin{
		config:    cfg,
		gitOps:    gitOps,
		commitOps: commitOps,
	}
}

// FormatTagName formats a version as a tag name using the configured prefix.
func (p *TagManagerPlugin) FormatTagName(version semver.SemVersion) string {
	return p.config.Prefix + version.String()
}

// CreateTag creates a git tag for the given version.
func (p *TagManagerPlugin) CreateTag(version semver.SemVersion, message string) error {
	tagName := p.FormatTagName(version)

	// Check if tag already exists
	exists, err := p.TagExists(version)
	if err != nil {
		return fmt.Errorf("failed to check tag existence: %w", err)
	}
	if exists {
		return fmt.Errorf("tag %s already exists", tagName)
	}

	// Format the message using template if no explicit message provided
	if message == "" {
		template := p.config.MessageTemplate
		if template == "" {
			template = "Release {version}"
		}
		data := NewTemplateData(version, p.config.Prefix, p.modulePath)
		message = FormatMessage(template, data)
	}

	// Create the tag based on configuration
	ctx := context.TODO()
	switch {
	case p.config.Sign:
		// GPG-signed tag (implies annotated)
		if err := p.gitOps.CreateSignedTag(ctx, tagName, message, p.config.SigningKey); err != nil {
			return fmt.Errorf("failed to create signed tag: %w", err)
		}
	case p.config.Annotate:
		// Annotated tag (not signed)
		if err := p.gitOps.CreateAnnotatedTag(ctx, tagName, message); err != nil {
			return fmt.Errorf("failed to create annotated tag: %w", err)
		}
	default:
		// Lightweight tag (no message)
		if err := p.gitOps.CreateLightweightTag(ctx, tagName); err != nil {
			return fmt.Errorf("failed to create lightweight tag: %w", err)
		}
	}

	// Optionally push the tag
	if p.config.Push {
		if err := p.gitOps.PushTag(ctx, tagName); err != nil {
			return fmt.Errorf("failed to push tag: %w", err)
		}
	}

	return nil
}

// FormatTagMessage formats a tag message using the configured template.
func (p *TagManagerPlugin) FormatTagMessage(version semver.SemVersion) string {
	template := p.config.MessageTemplate
	if template == "" {
		template = "Release {version}"
	}
	data := NewTemplateData(version, p.config.Prefix, p.modulePath)
	return FormatMessage(template, data)
}

// TagExists checks if a tag for the given version already exists.
func (p *TagManagerPlugin) TagExists(version semver.SemVersion) (bool, error) {
	tagName := p.FormatTagName(version)
	return p.gitOps.TagExists(context.TODO(), tagName)
}

// GetLatestTag returns the latest semver tag from git.
func (p *TagManagerPlugin) GetLatestTag() (semver.SemVersion, error) {
	tag, err := p.gitOps.GetLatestTag(context.TODO())
	if err != nil {
		return semver.SemVersion{}, err
	}

	// Strip prefix if present
	versionStr := tag
	if len(tag) > len(p.config.Prefix) && tag[:len(p.config.Prefix)] == p.config.Prefix {
		versionStr = tag[len(p.config.Prefix):]
	}

	version, err := semver.ParseVersion(versionStr)
	if err != nil {
		return semver.SemVersion{}, fmt.Errorf("failed to parse tag %s as version: %w", tag, err)
	}

	return version, nil
}

// ValidateTagAvailable ensures a tag can be created for the version.
func (p *TagManagerPlugin) ValidateTagAvailable(version semver.SemVersion) error {
	exists, err := p.TagExists(version)
	if err != nil {
		return fmt.Errorf("failed to check tag availability: %w", err)
	}
	if exists {
		tagName := p.FormatTagName(version)
		return fmt.Errorf("tag %s already exists", tagName)
	}
	return p.checkPathConflict(p.FormatTagName(version))
}

// checkPathConflict refuses a name when a tag uses a part of its path, or when
// tags exist below it. git cannot create such a tag.
func (p *TagManagerPlugin) checkPathConflict(name string) error {
	patterns := []string{name + "/*"}
	for i, r := range name {
		if r == '/' {
			patterns = append(patterns, name[:i])
		}
	}

	for _, pattern := range patterns {
		tags, err := p.gitOps.ListTags(context.TODO(), pattern)
		if err != nil {
			return fmt.Errorf("failed to check tag availability: %w", err)
		}
		if len(tags) > 0 {
			return fmt.Errorf("tag %s cannot be created: tag %q exists", name, tags[0])
		}
	}
	return nil
}

// IsAutoCreateEnabled returns whether the plugin is enabled with auto-create on.
// This gates automatic tag validation and creation during bumps.
func (p *TagManagerPlugin) IsAutoCreateEnabled() bool {
	return p.config.Enabled && p.config.AutoCreate
}

// TemplateData returns the placeholder values of a release.
func (p *TagManagerPlugin) TemplateData(version semver.SemVersion) TemplateData {
	return NewTemplateData(version, p.config.Prefix, p.modulePath)
}

// HidesChanges reports whether git ignores changes to path or its link target.
func (p *TagManagerPlugin) HidesChanges(path string) bool {
	if answer, ok := p.hidden[path]; ok {
		return answer
	}
	if p.hidden == nil {
		p.hidden = make(map[string]bool)
	}
	p.hidden[path] = p.commitOps.HidesChanges(context.TODO(), path)
	return p.hidden[path]
}

// StageFile adds one release file, and the files that it links to, to the next
// commit.
func (p *TagManagerPlugin) StageFile(path string) error {
	return p.commitOps.StageFile(context.TODO(), path)
}

// CheckCommittedVersion reports an error when HEAD does not have version in the
// file at path.
func (p *TagManagerPlugin) CheckCommittedVersion(path string, version semver.SemVersion) error {
	return p.commitOps.CheckCommittedVersion(context.TODO(), path, version.String())
}

// IgnoresFile reports whether an ignore rule keeps path or its link target
// out of a commit.
func (p *TagManagerPlugin) IgnoresFile(path string) bool {
	return p.commitOps.IgnoresFile(context.TODO(), path)
}

// CheckUnmerged returns an error when the index has an unmerged path.
func (p *TagManagerPlugin) CheckUnmerged() error {
	_, err := p.commitOps.GetModifiedFiles(context.TODO())
	return err
}

// CommitChanges stages modified files and makes one commit for all releases.
// It takes the modified files from git status, without the files in exclude,
// then commits with a message formatted from the CommitMessageTemplate.
func (p *TagManagerPlugin) CommitChanges(releases []TemplateData, exclude []string) (bool, error) {
	ctx := context.TODO()
	// git status gives all modified files. A file that git add refused stays out.
	filesToStage, err := p.commitOps.GetModifiedFiles(ctx, exclude...)
	if err != nil {
		return false, fmt.Errorf("failed to detect modified files: %w", err)
	}

	// Deduplicate files
	filesToStage = deduplicateStrings(filesToStage)

	if len(filesToStage) > 0 {
		if err := p.commitOps.StageFiles(ctx, filesToStage...); err != nil {
			return false, fmt.Errorf("failed to stage files: %w", err)
		}
	}

	// The file list cannot tell this: it can have files with no change to HEAD.
	staged, err := p.commitOps.HasStagedChanges(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to check staged changes: %w", err)
	}
	if !staged {
		return false, nil
	}

	// Format commit message using template
	template := p.config.CommitMessageTemplate
	if template == "" {
		template = defaultCommitTemplate
	}
	data := JoinTemplateData(releases)
	message := FormatMessage(template, data)
	// Many tags make a long subject, and a commit-msg hook can refuse it. The
	// loader sets the default, so an equal template is not a custom one.
	if tags := distinctTags(releases); template == defaultCommitTemplate && len(tags) > 1 {
		message = fmt.Sprintf("chore(release): %d tags\n\n%s", len(tags), strings.Join(tags, "\n"))
	}

	// Create commit
	if err := p.commitOps.Commit(ctx, message); err != nil {
		return false, fmt.Errorf("failed to commit: %w", err)
	}

	return true, nil
}

// distinctTags returns the tag names of the releases, each one time.
func distinctTags(releases []TemplateData) []string {
	tags := make([]string, 0, len(releases))
	for i := range releases {
		tags = append(tags, releases[i].Tag)
	}
	return deduplicateStrings(tags)
}

// deduplicateStrings removes duplicate strings while preserving order.
func deduplicateStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}
	return result
}

// GetConfig returns the plugin configuration.
func (p *TagManagerPlugin) GetConfig() *Config {
	return p.config
}

// SetConfig replaces the configuration, for the settings of one module.
func (p *TagManagerPlugin) SetConfig(cfg *Config) {
	p.config = cfg
}

// SetModulePath sets the value of {module_path} in message templates.
// The root module has an empty path.
func (p *TagManagerPlugin) SetModulePath(path string) {
	p.modulePath = path
}

// ShouldCreateTag determines if a tag should be created for the given version.
// Returns true if tagging is enabled and either:
// - The version is a stable release (no pre-release), or
// - The version is a pre-release and TagPrereleases is true.
func (p *TagManagerPlugin) ShouldCreateTag(version semver.SemVersion) bool {
	if !p.IsAutoCreateEnabled() {
		return false
	}

	// If it's a pre-release version, check if pre-release tagging is enabled
	if version.PreRelease != "" {
		return p.config.TagPrereleases
	}

	// Stable releases are always tagged when the plugin is enabled
	return true
}
