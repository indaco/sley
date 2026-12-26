package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/indaco/sley/internal/core"
)

// ExtensionConfig holds configuration for external extensions.
type ExtensionConfig struct {
	Name    string         `yaml:"name"`
	Path    string         `yaml:"path"`
	Enabled bool           `yaml:"enabled"`
	Config  map[string]any `yaml:"config,omitempty"`
}

// PreReleaseHookConfig holds configuration for pre-release hooks.
type PreReleaseHookConfig struct {
	Command string `yaml:"command,omitempty"`
}

// Config is the main configuration structure for sley.
type Config struct {
	Path            string                            `yaml:"path"`
	Theme           string                            `yaml:"theme,omitempty"`
	Plugins         *PluginConfig                     `yaml:"plugins,omitempty"`
	Extensions      []ExtensionConfig                 `yaml:"extensions,omitempty"`
	PreReleaseHooks []map[string]PreReleaseHookConfig `yaml:"pre-release-hooks,omitempty"`
	Workspace       *WorkspaceConfig                  `yaml:"workspace,omitempty"`
}

// GetTheme returns the configured theme name, defaulting to "sley" if not set.
func (c *Config) GetTheme() string {
	if c.Theme == "" {
		return "sley"
	}
	return c.Theme
}

// FileOpener abstracts file opening operations for testability.
type FileOpener interface {
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
}

// FileWriter abstracts file writing operations for testability.
type FileWriter interface {
	WriteFile(file *os.File, data []byte) (int, error)
}

// ConfigSaver handles configuration saving with injected dependencies.
type ConfigSaver struct {
	marshaler  core.Marshaler
	fileOpener FileOpener
	fileWriter FileWriter
}

// osFileOpener is the production implementation of FileOpener.
type osFileOpener struct{}

func (o *osFileOpener) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}

// osFileWriter is the production implementation of FileWriter.
type osFileWriter struct{}

func (w *osFileWriter) WriteFile(file *os.File, data []byte) (int, error) {
	return file.Write(data)
}

// yamlMarshaler is the production implementation of core.Marshaler using YAML.
type yamlMarshaler struct{}

func (m *yamlMarshaler) Marshal(v any) ([]byte, error) {
	return yaml.MarshalWithOptions(v, yaml.Indent(2), yaml.IndentSequence(true))
}

// NewConfigSaver creates a ConfigSaver with the given dependencies.
// If any dependency is nil, the production default is used.
func NewConfigSaver(marshaler core.Marshaler, opener FileOpener, writer FileWriter) *ConfigSaver {
	if marshaler == nil {
		marshaler = &yamlMarshaler{}
	}
	if opener == nil {
		opener = &osFileOpener{}
	}
	if writer == nil {
		writer = &osFileWriter{}
	}
	return &ConfigSaver{
		marshaler:  marshaler,
		fileOpener: opener,
		fileWriter: writer,
	}
}

// Save saves the configuration to the default config file.
func (s *ConfigSaver) Save(cfg *Config) error {
	return s.SaveTo(cfg, ".sley.yaml")
}

// SaveTo saves the configuration to the specified file path.
func (s *ConfigSaver) SaveTo(cfg *Config, configFile string) error {
	file, err := s.fileOpener.OpenFile(configFile, os.O_RDWR|os.O_CREATE|os.O_TRUNC, ConfigFilePerm)
	if err != nil {
		return fmt.Errorf("failed to open config file %q: %w", configFile, err)
	}
	defer file.Close()

	data, err := s.marshaler.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("failed to marshal config to %q: %w", configFile, err)
	}

	if _, err := s.fileWriter.WriteFile(file, data); err != nil {
		return fmt.Errorf("failed to write config to %q: %w", configFile, err)
	}

	return nil
}

// defaultConfigSaver is the default ConfigSaver instance for backward compatibility.
var defaultConfigSaver = NewConfigSaver(nil, nil, nil)

// LoadConfig loads the configuration from environment, YAML file, or defaults.
func LoadConfig() (*Config, error) {
	return loadConfig()
}

// SaveConfig saves the configuration to the default config file.
func SaveConfig(cfg *Config) error {
	return defaultConfigSaver.Save(cfg)
}

func loadConfig() (*Config, error) {
	// Highest priority: ENV variable
	if envPath := os.Getenv("SLEY_PATH"); envPath != "" {
		cleanPath := filepath.Clean(envPath)
		// Reject relative paths with traversal (use absolute paths instead)
		if strings.Contains(cleanPath, "..") {
			return nil, fmt.Errorf("invalid SLEY_PATH: path traversal not allowed, use absolute path instead")
		}
		return &Config{Path: cleanPath}, nil
	}

	// Second priority: YAML file
	return loadConfigFromPath(".sley.yaml")
}

var errNoSettings = errors.New("no settings")

// hasNoSettings tells if each line is blank, a comment or a document marker. The
// decoder gives EOF for such a file, and also for some files with settings.
func hasNoSettings(data []byte) bool {
	// The decoder breaks a line at "\n" and also at a lone "\r".
	isBreak := func(r rune) bool { return r == '\n' || r == '\r' }
	for line := range bytes.FieldsFuncSeq(data, isBreak) {
		text, _, _ := bytes.Cut(line, []byte("#"))
		switch string(bytes.TrimSpace(text)) {
		case "", "---", "...":
		default:
			return false
		}
	}
	return true
}

// loadConfigFromPath reads and parses a .sley.yaml file at the given path.
// If the file does not exist, it returns (nil, nil).
func loadConfigFromPath(filePath string) (*Config, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // fallback to default
		}
		return nil, fmt.Errorf("failed to read config file %q: %w", filePath, err)
	}

	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(data), yaml.Strict())
	if err := decoder.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) && hasNoSettings(data) {
			err = fmt.Errorf("%w: %w", errNoSettings, err)
		}
		return nil, fmt.Errorf("failed to parse config file %q: %w", filePath, err)
	}

	if cfg.Path == "" {
		cfg.Path = ".version"
	}

	// Reject paths with directory traversal from config file
	cleanCfgPath := filepath.Clean(cfg.Path)
	if strings.Contains(cleanCfgPath, "..") {
		return nil, fmt.Errorf("invalid path in config: path traversal not allowed, use absolute path instead")
	}

	// Validate workspace versioning mode if set
	if cfg.Workspace != nil && cfg.Workspace.Versioning != "" {
		switch cfg.Workspace.Versioning {
		case "independent", "coordinated":
			// valid
		default:
			return nil, fmt.Errorf("invalid workspace versioning %q in config: must be \"independent\" or \"coordinated\"", cfg.Workspace.Versioning)
		}
	}

	if cfg.Plugins == nil {
		cfg.Plugins = &PluginConfig{CommitParser: true}
	}

	return &cfg, nil
}

// LoadConfigFromDir loads a .sley.yaml configuration from the specified directory.
// If no config file exists in that directory, or the file has only blank lines,
// comments and document markers, it returns (nil, nil).
func LoadConfigFromDir(dir string) (*Config, error) {
	cfg, err := loadConfigFromPath(filepath.Join(dir, ".sley.yaml"))
	if errors.Is(err, errNoSettings) {
		return nil, nil
	}
	return cfg, err
}

// MergePluginConfig is a deprecated alias for [MergeConfig].
var MergePluginConfig = MergeConfig

// MergeConfig merges a module-level config into a root config.
// Plugin sections from the module override the root when non-nil.
// TagManager is merged setting by setting: a module setting wins, a missing one
// comes from the root, and Enabled always comes from the root.
// CommitParser always comes from root (workspace-level setting).
//
// Non-plugin field semantics:
//   - Path: always root
//   - Workspace: always root
//   - Theme: module wins if non-empty, else root
//   - Extensions: additive merge (root + module, dedup by Name, module wins)
//   - PreReleaseHooks: additive merge (root hooks then module hooks appended)
//
// Returns a new *Config without mutating the inputs.
func MergeConfig(root, module *Config) *Config {
	if root == nil && module == nil {
		return nil
	}
	if module == nil {
		return root
	}
	if root == nil {
		return module
	}

	// Theme: module wins if non-empty.
	theme := root.Theme
	if module.Theme != "" {
		theme = module.Theme
	}

	merged := &Config{
		Path:            root.Path,
		Theme:           theme,
		Extensions:      mergeExtensions(root.Extensions, module.Extensions),
		PreReleaseHooks: mergePreReleaseHooks(root.PreReleaseHooks, module.PreReleaseHooks),
		Workspace:       root.Workspace,
	}

	rootPlugins := root.Plugins
	modulePlugins := module.Plugins

	if rootPlugins == nil && modulePlugins == nil {
		return merged
	}

	mp := &PluginConfig{}

	// CommitParser: root wins (workspace-level).
	if rootPlugins != nil {
		mp.CommitParser = rootPlugins.CommitParser
	}

	// For each pointer field: module non-nil wins, otherwise root.
	mp.TagManager = mergeTagManager(rootPlugins, modulePlugins)
	mp.VersionValidator = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *VersionValidatorConfig { return p.VersionValidator })
	mp.DependencyCheck = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *DependencyCheckConfig { return p.DependencyCheck })
	mp.ChangelogParser = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *ChangelogParserConfig { return p.ChangelogParser })
	mp.ChangelogGenerator = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *ChangelogGeneratorConfig { return p.ChangelogGenerator })
	mp.ReleaseGate = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *ReleaseGateConfig { return p.ReleaseGate })
	mp.AuditLog = pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *AuditLogConfig { return p.AuditLog })

	merged.Plugins = mp
	return merged
}

// pickNonNil returns the module's field value if non-nil, otherwise the root's.
// Handles nil PluginConfig pointers safely.
func pickNonNil[T any](root, module *PluginConfig, get func(*PluginConfig) *T) *T {
	if module != nil {
		if v := get(module); v != nil {
			return v
		}
	}
	if root != nil {
		return get(root)
	}
	return nil
}

// mergeTagManager merges the two tag-manager sections setting by setting.
// An empty or nil module value means "not set".
func mergeTagManager(rootPlugins, modulePlugins *PluginConfig) *TagManagerConfig {
	if rootPlugins == nil || rootPlugins.TagManager == nil || modulePlugins == nil || modulePlugins.TagManager == nil {
		return pickNonNil(rootPlugins, modulePlugins, func(p *PluginConfig) *TagManagerConfig { return p.TagManager })
	}
	root, module := rootPlugins.TagManager, modulePlugins.TagManager
	// A blank template is not set
	commitTemplate := module.CommitMessageTemplate
	if strings.TrimSpace(commitTemplate) == "" {
		commitTemplate = root.CommitMessageTemplate
	}
	return &TagManagerConfig{
		Enabled:               root.Enabled,
		AutoCreate:            cmp.Or(module.AutoCreate, root.AutoCreate),
		Prefix:                cmp.Or(module.Prefix, root.Prefix),
		Annotate:              cmp.Or(module.Annotate, root.Annotate),
		Push:                  cmp.Or(module.Push, root.Push),
		TagPrereleases:        cmp.Or(module.TagPrereleases, root.TagPrereleases),
		Sign:                  cmp.Or(module.Sign, root.Sign),
		SigningKey:            cmp.Or(module.SigningKey, root.SigningKey),
		MessageTemplate:       cmp.Or(module.MessageTemplate, root.MessageTemplate),
		CommitMessageTemplate: commitTemplate,
	}
}

// NormalizeVersionPath ensures the path is a file, not just a directory.
func NormalizeVersionPath(path string) string {
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		return filepath.Join(path, ".version")
	}

	// If it doesn't exist or is already a file, return as-is
	return path
}

// ConfigFilePerm defines secure file permissions for config files (owner read/write only).
// References core.PermOwnerRW for consistency across the codebase.
const ConfigFilePerm = core.PermOwnerRW

// mergeExtensions performs an additive merge of root and module extension slices.
// Deduplication is by Name: if the same Name appears in both, the module version wins.
// Order: root extensions first (with duplicates replaced), then module-only extensions appended.
// Returns a new slice; inputs are not modified.
func mergeExtensions(root, module []ExtensionConfig) []ExtensionConfig {
	if len(module) == 0 {
		return copyExtensions(root)
	}
	if len(root) == 0 {
		return copyExtensions(module)
	}

	// Build lookup of module extensions by Name.
	moduleByName := make(map[string]ExtensionConfig, len(module))
	for _, ext := range module {
		moduleByName[ext.Name] = ext
	}

	seen := make(map[string]bool, len(root)+len(module))
	result := make([]ExtensionConfig, 0, len(root)+len(module))

	// Start with root order; replace duplicates with module version.
	for _, ext := range root {
		if mExt, ok := moduleByName[ext.Name]; ok {
			result = append(result, copyExtension(mExt))
		} else {
			result = append(result, copyExtension(ext))
		}
		seen[ext.Name] = true
	}

	// Append module-only extensions.
	for _, ext := range module {
		if !seen[ext.Name] {
			result = append(result, copyExtension(ext))
		}
	}

	return result
}

// mergePreReleaseHooks performs an additive merge: deep-copied root hooks followed
// by deep-copied module hooks. Returns a new slice; inputs are not modified.
func mergePreReleaseHooks(root, module []map[string]PreReleaseHookConfig) []map[string]PreReleaseHookConfig {
	total := len(root) + len(module)
	if total == 0 {
		return nil
	}

	result := make([]map[string]PreReleaseHookConfig, 0, total)
	for _, m := range root {
		result = append(result, copyHookMap(m))
	}
	for _, m := range module {
		result = append(result, copyHookMap(m))
	}
	return result
}

// copyExtensions returns a deep copy of the given extension slice.
// Returns nil for nil or empty input.
func copyExtensions(exts []ExtensionConfig) []ExtensionConfig {
	if len(exts) == 0 {
		return nil
	}
	out := make([]ExtensionConfig, len(exts))
	for i, ext := range exts {
		out[i] = copyExtension(ext)
	}
	return out
}

// copyExtension returns a deep copy of a single ExtensionConfig,
// including its Config map.
func copyExtension(ext ExtensionConfig) ExtensionConfig {
	cp := ext
	if ext.Config != nil {
		cp.Config = make(map[string]any, len(ext.Config))
		maps.Copy(cp.Config, ext.Config)
	}
	return cp
}

// copyHookMap returns a deep copy of a single pre-release hook map.
func copyHookMap(m map[string]PreReleaseHookConfig) map[string]PreReleaseHookConfig {
	if m == nil {
		return nil
	}
	cp := make(map[string]PreReleaseHookConfig, len(m))
	maps.Copy(cp, m)
	return cp
}
