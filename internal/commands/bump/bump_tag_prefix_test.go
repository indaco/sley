package bump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
)

// foreignTagManager is a TagManager that is not the built-in plugin.
type foreignTagManager struct{ tagmanager.TagManager }

func (foreignTagManager) GetConfig() *tagmanager.Config {
	return &tagmanager.Config{Prefix: "{module_path}/v"}
}

// writeModuleConfigs creates module directories in a temporary working directory.
func writeModuleConfigs(t *testing.T, configs map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for dir, content := range configs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("failed to create %s: %v", dir, err)
		}
		if content == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, ".sley.yaml"), []byte(content), 0o644); err != nil {
			t.Fatalf("failed to write config of %s: %v", dir, err)
		}
	}
}

// rootTagConfig is the root config that the registered plugin comes from.
func rootTagConfig(tm *config.TagManagerConfig) *config.Config {
	return &config.Config{Plugins: &config.PluginConfig{TagManager: tm}}
}

const ownPrefixConfig = "plugins:\n  tag-manager:\n    enabled: true\n    prefix: \"cobra-\"\n"

func TestModuleTagSettings_ResolvesModule(t *testing.T) {
	const template = "{module_path}/v"
	cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, Prefix: template, CommitMessageTemplate: "[{module_path}]"})

	tests := []struct {
		name       string
		prefix     string
		path       string
		absolute   bool
		cfg        *config.Config
		modConfig  string
		wantPrefix string
		wantModule string
		wantErr    bool
	}{
		{name: "root", prefix: template, path: ".version", cfg: cfg, wantPrefix: "v"},
		{name: "empty path", prefix: template, cfg: cfg, wantPrefix: "v"},
		{name: "nil config", prefix: template, path: "cobra/.version", wantPrefix: "cobra/v", wantModule: "cobra"},
		{name: "module without config", prefix: template, path: "cobra/.version", cfg: cfg, wantPrefix: "cobra/v", wantModule: "cobra"},
		{name: "module config without tag-manager", prefix: template, path: "cobra/.version", cfg: cfg, modConfig: "path: .version\n", wantPrefix: "cobra/v", wantModule: "cobra"},
		{name: "module with own prefix", prefix: template, path: "cobra/.version", cfg: cfg, modConfig: ownPrefixConfig, wantPrefix: "cobra-", wantModule: "cobra"},
		{name: "nested module", prefix: template, path: "services/api/.version", cfg: cfg, wantPrefix: "services/api/v", wantModule: "services/api"},
		{name: "absolute path", prefix: template, path: "cobra/.version", absolute: true, cfg: cfg, wantPrefix: "cobra/v", wantModule: "cobra"},
		{name: "plain prefix", prefix: "v", path: "cobra/.version", cfg: cfg, wantPrefix: "v", wantModule: "cobra"},
		{name: "invalid module config", prefix: template, path: "cobra/.version", cfg: cfg, modConfig: "plugins: [\n", wantPrefix: template, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"cobra": tt.modConfig, "services/api": ""})

			var message string
			plugin := newTestTagManagerPlugin(&tagmanager.Config{
				Enabled:               true,
				Prefix:                tt.prefix,
				CommitMessageTemplate: "[{module_path}]",
			}, &tagmanager.MockGitTagOperations{}, &tagmanager.MockGitCommitOperations{
				GetModifiedFilesFn: func(context.Context) ([]string, error) { return []string{"f"}, nil },
				StageFilesFn:       func(context.Context, ...string) error { return nil },
				CommitFn: func(_ context.Context, msg string) error {
					message = msg
					return nil
				},
			})
			commitMessage := func() string {
				releases := []tagmanager.TemplateData{plugin.TemplateData(semver.SemVersion{Major: 1})}
				if _, err := plugin.CommitChanges(releases, nil); err != nil {
					t.Fatalf("CommitChanges: %v", err)
				}
				return message
			}

			path := tt.path
			if tt.absolute {
				cwd, err := os.Getwd()
				if err != nil {
					t.Fatalf("Getwd: %v", err)
				}
				path = filepath.Join(cwd, path)
			}

			settings, err := readTagSettings(plugin, path, tt.cfg)
			cleanup := func() {}
			if err == nil {
				cleanup = applyTagSettings(plugin, settings)
			}
			if (err != nil) != tt.wantErr {
				t.Fatalf("got error %v, want error %v", err, tt.wantErr)
			}
			if got := plugin.GetConfig().Prefix; got != tt.wantPrefix {
				t.Errorf("prefix: got %q, want %q", got, tt.wantPrefix)
			}
			if got, want := commitMessage(), "["+tt.wantModule+"]"; got != want {
				t.Errorf("message: got %q, want %q", got, want)
			}

			cleanup()
			if got := plugin.GetConfig().Prefix; got != tt.prefix {
				t.Errorf("prefix after cleanup: got %q, want %q", got, tt.prefix)
			}
			if got := commitMessage(); got != "[]" {
				t.Errorf("message after cleanup: got %q, want %q", got, "[]")
			}
		})
	}
}

func TestModuleTagSettings_ForeignTagManager(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"cobra": ownPrefixConfig})

	settings, err := readTagSettings(foreignTagManager{}, "cobra/.version", &config.Config{})
	if err != nil || settings == nil {
		t.Fatalf("got settings %v, error %v; want settings", settings, err)
	}
	applyTagSettings(foreignTagManager{}, settings)()
}

func TestValidateTagAvailable_ModuleTag(t *testing.T) {
	tests := []struct {
		name      string
		existing  string
		modConfig string
		wantErr   string
	}{
		{name: "module tag exists", existing: "cobra/v1.0.0", wantErr: "tag cobra/v1.0.0 already exists"},
		{name: "only root tag exists", existing: "v1.0.0"},
		{name: "tag of module prefix exists", existing: "cobra-1.0.0", modConfig: ownPrefixConfig, wantErr: "tag cobra-1.0.0 already exists"},
		{name: "invalid module config", modConfig: "plugins: [\n", wantErr: "yaml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"cobra": tt.modConfig})

			plugin := newTestTagManagerPlugin(&tagmanager.Config{
				Enabled:    true,
				AutoCreate: true,
				Prefix:     "{module_path}/v",
			}, &tagmanager.MockGitTagOperations{
				TagExistsFn: func(_ context.Context, name string) (bool, error) { return name == tt.existing, nil },
			}, &tagmanager.MockGitCommitOperations{})
			registry := plugins.NewPluginRegistry()
			if err := registry.RegisterTagManager(plugin); err != nil {
				t.Fatalf("failed to register tag manager: %v", err)
			}

			cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, AutoCreate: new(true), Prefix: "{module_path}/v"})
			_, err := validateTagAvailable(registry, semver.SemVersion{Major: 1}, "cobra/.version", cfg)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("got error %v, want nil", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("got error %v, want one with %q", err, tt.wantErr)
			}
			// The changelog step reads the raw prefix after the check
			if got := plugin.GetConfig().Prefix; got != "{module_path}/v" {
				t.Errorf("prefix after check: got %q, want %q", got, "{module_path}/v")
			}
		})
	}
}
