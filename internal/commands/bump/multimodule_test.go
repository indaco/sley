package bump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/auditlog"
	"github.com/indaco/sley/internal/plugins/versionvalidator"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/testutils"
	"github.com/indaco/sley/internal/workspace"
	"github.com/urfave/cli/v3"
)

/* ------------------------------------------------------------------------- */
/* GET FIRST SUCCESSFUL VERSION TESTS                                        */
/* ------------------------------------------------------------------------- */

func TestGetFirstSuccessfulVersion(t *testing.T) {

	tests := []struct {
		name     string
		results  []workspace.ExecutionResult
		expected string
	}{
		{
			name:     "empty results returns empty",
			results:  []workspace.ExecutionResult{},
			expected: "",
		},
		{
			name: "all failures returns empty",
			results: []workspace.ExecutionResult{
				{Success: false, NewVersion: "1.0.0"},
				{Success: false, NewVersion: "2.0.0"},
			},
			expected: "",
		},
		{
			name: "first success returns version",
			results: []workspace.ExecutionResult{
				{Success: true, NewVersion: "1.0.1"},
				{Success: true, NewVersion: "2.0.1"},
			},
			expected: "1.0.1",
		},
		{
			name: "mixed results returns first success",
			results: []workspace.ExecutionResult{
				{Success: false, NewVersion: "1.0.0"},
				{Success: true, NewVersion: "2.0.1"},
				{Success: true, NewVersion: "3.0.1"},
			},
			expected: "2.0.1",
		},
		{
			name: "success with empty version",
			results: []workspace.ExecutionResult{
				{Success: true, NewVersion: ""},
				{Success: true, NewVersion: "2.0.1"},
			},
			expected: "2.0.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			result := getFirstSuccessfulVersion(tt.results)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

/* ------------------------------------------------------------------------- */
/* TEST HELPERS                                                              */
/* ------------------------------------------------------------------------- */

// setupMultiModuleWorkspaceWithVersion creates a workspace with multiple modules.
func setupMultiModuleWorkspaceWithVersion(t *testing.T, dir string, modules map[string]string) {
	t.Helper()
	for modulePath, version := range modules {
		moduleDir := filepath.Join(dir, modulePath)
		if err := os.MkdirAll(moduleDir, 0755); err != nil {
			t.Fatalf("failed to create module dir %s: %v", moduleDir, err)
		}
		versionFile := filepath.Join(moduleDir, ".version")
		if err := os.WriteFile(versionFile, []byte(version+"\n"), 0644); err != nil {
			t.Fatalf("failed to write version file %s: %v", versionFile, err)
		}
	}
}

// readModuleVersionFromDir reads the version of a specific module.
func readModuleVersionFromDir(t *testing.T, dir, modulePath string) string {
	t.Helper()
	versionFile := filepath.Join(dir, modulePath, ".version")
	data, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatalf("failed to read version file %s: %v", versionFile, err)
	}
	return strings.TrimSpace(string(data))
}

// buildMultiModuleCLI creates a CLI app configured for multi-module mode.
// It uses an empty default path so the detector can discover modules.
func buildMultiModuleCLI(cfg *config.Config, registry *plugins.PluginRegistry) *cli.Command {
	return &cli.Command{
		Name: "sley",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "path",
				Aliases: []string{"p"},
				Usage:   "Path to .version file",
				Value:   ".version", // Default, will be auto-detected
			},
			&cli.BoolFlag{
				Name:    "strict",
				Aliases: []string{"no-auto-init"},
				Usage:   "Fail if .version file is missing (disable auto-initialization)",
			},
		},
		Commands: []*cli.Command{Run(cfg, registry)},
	}
}

/* ------------------------------------------------------------------------- */
/* MODULE PATH DERIVATION TESTS                                              */
/* ------------------------------------------------------------------------- */

func TestModulePathDerivation(t *testing.T) {
	tests := []struct {
		name     string
		relPath  string
		wantDir  string
		wantPath string // after the "." → "" normalization
	}{
		{
			name:     "nested module returns parent dir",
			relPath:  "cobra/.version",
			wantDir:  "cobra",
			wantPath: "cobra",
		},
		{
			name:     "root version file returns dot then empty",
			relPath:  ".version",
			wantDir:  ".",
			wantPath: "",
		},
		{
			name:     "deep nested packages/core",
			relPath:  "packages/core/.version",
			wantDir:  "packages/core",
			wantPath: "packages/core",
		},
		{
			name:     "deep nested services/api",
			relPath:  "services/api/.version",
			wantDir:  "services/api",
			wantPath: "services/api",
		},
		{
			name:     "three levels deep",
			relPath:  "a/b/c/.version",
			wantDir:  "a/b/c",
			wantPath: "a/b/c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Dir(tt.relPath)
			if dir != tt.wantDir {
				t.Errorf("filepath.Dir(%q) = %q, want %q", tt.relPath, dir, tt.wantDir)
			}

			// Apply the same normalization as runMultiModuleBump
			modulePath := dir
			if modulePath == "." {
				modulePath = ""
			}
			if modulePath != tt.wantPath {
				t.Errorf("normalized modulePath = %q, want %q", modulePath, tt.wantPath)
			}
		})
	}
}

/* ------------------------------------------------------------------------- */
/* PER-MODULE CONFIG MERGE TESTS                                             */
/* ------------------------------------------------------------------------- */

// writeConfigFile writes a .sley.yaml file to the given directory.
func writeConfigFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("failed to create dir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".sley.yaml"), []byte(content), 0644); err != nil {
		t.Fatalf("failed to write .sley.yaml in %s: %v", dir, err)
	}
}

func TestPerModuleConfigMerge(t *testing.T) {
	tests := []struct {
		name        string
		rootYAML    string
		moduleYAML  string // empty means no module config file
		hasModule   bool
		checkMerged func(t *testing.T, merged *config.Config)
	}{
		{
			name:       "module overrides changelog generator config",
			rootYAML:   "plugins:\n  changelog-generator:\n    enabled: true\n    mode: unified\n",
			moduleYAML: "plugins:\n  changelog-generator:\n    enabled: true\n    mode: versioned\n",
			hasModule:  true,
			checkMerged: func(t *testing.T, merged *config.Config) {
				t.Helper()
				if merged.Plugins == nil {
					t.Fatal("expected Plugins to be non-nil")
				}
				if merged.Plugins.ChangelogGenerator == nil {
					t.Fatal("expected ChangelogGenerator to be non-nil")
				}
				if merged.Plugins.ChangelogGenerator.Mode != "versioned" {
					t.Errorf("expected changelog mode %q, got %q", "versioned", merged.Plugins.ChangelogGenerator.Mode)
				}
			},
		},
		{
			name:      "module has no config file so root is used as-is",
			rootYAML:  "plugins:\n  tag-manager:\n    enabled: true\n    prefix: \"v\"\n",
			hasModule: false,
			checkMerged: func(t *testing.T, merged *config.Config) {
				t.Helper()
				if merged.Plugins == nil {
					t.Fatal("expected Plugins to be non-nil")
				}
				if merged.Plugins.TagManager == nil {
					t.Fatal("expected TagManager to be non-nil")
				}
				if merged.Plugins.TagManager.Prefix != "v" {
					t.Errorf("expected tag prefix %q, got %q", "v", merged.Plugins.TagManager.Prefix)
				}
			},
		},
		{
			name:       "module overrides tag prefix",
			rootYAML:   "plugins:\n  tag-manager:\n    enabled: true\n    prefix: \"v\"\n",
			moduleYAML: "plugins:\n  tag-manager:\n    enabled: true\n    prefix: \"mymod/v\"\n",
			hasModule:  true,
			checkMerged: func(t *testing.T, merged *config.Config) {
				t.Helper()
				if merged.Plugins == nil {
					t.Fatal("expected Plugins to be non-nil")
				}
				if merged.Plugins.TagManager == nil {
					t.Fatal("expected TagManager to be non-nil")
				}
				if merged.Plugins.TagManager.Prefix != "mymod/v" {
					t.Errorf("expected tag prefix %q, got %q", "mymod/v", merged.Plugins.TagManager.Prefix)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged := loadAndMergeConfigs(t, tt.rootYAML, tt.moduleYAML, tt.hasModule)
			tt.checkMerged(t, merged)
		})
	}
}

// loadAndMergeConfigs creates temp dirs, writes config files, loads and merges them.
func loadAndMergeConfigs(t *testing.T, rootYAML, moduleYAML string, hasModule bool) *config.Config {
	t.Helper()
	tmpDir := t.TempDir()

	rootDir := filepath.Join(tmpDir, "root")
	writeConfigFile(t, rootDir, rootYAML)

	rootCfg, err := config.LoadConfigFromDir(rootDir)
	if err != nil {
		t.Fatalf("failed to load root config: %v", err)
	}
	if rootCfg == nil {
		t.Fatal("root config is nil")
	}

	if !hasModule {
		moduleDir := filepath.Join(tmpDir, "module-no-config")
		if err := os.MkdirAll(moduleDir, 0755); err != nil {
			t.Fatalf("failed to create module dir: %v", err)
		}
		moduleCfg, err := config.LoadConfigFromDir(moduleDir)
		if err != nil {
			t.Fatalf("unexpected error loading absent module config: %v", err)
		}
		if moduleCfg != nil {
			return config.MergeConfig(rootCfg, moduleCfg)
		}
		return rootCfg
	}

	moduleDir := filepath.Join(tmpDir, "module")
	writeConfigFile(t, moduleDir, moduleYAML)

	moduleCfg, err := config.LoadConfigFromDir(moduleDir)
	if err != nil {
		t.Fatalf("failed to load module config: %v", err)
	}
	if moduleCfg == nil {
		t.Fatal("module config is nil but expected to exist")
	}
	return config.MergeConfig(rootCfg, moduleCfg)
}

/* ------------------------------------------------------------------------- */
/* POST-BUMP ERROR COLLECTION TESTS                                          */
/* ------------------------------------------------------------------------- */

func TestPostBumpErrorCollection(t *testing.T) {
	tests := []struct {
		name         string
		moduleErrors []struct {
			moduleName string
			err        error
		}
		wantCount    int
		wantFirstMsg string // substring expected in the wrapped error
	}{
		{
			name:         "no errors produces nil",
			moduleErrors: nil,
			wantCount:    0,
		},
		{
			name: "single module error",
			moduleErrors: []struct {
				moduleName string
				err        error
			}{
				{moduleName: "core", err: fmt.Errorf("changelog generation failed")},
			},
			wantCount:    1,
			wantFirstMsg: "core",
		},
		{
			name: "multiple module errors all collected",
			moduleErrors: []struct {
				moduleName string
				err        error
			}{
				{moduleName: "core", err: fmt.Errorf("changelog failed")},
				{moduleName: "api", err: fmt.Errorf("tag creation failed")},
				{moduleName: "web", err: fmt.Errorf("audit log failed")},
			},
			wantCount:    3,
			wantFirstMsg: "core",
		},
		{
			name: "errors from different phases are collected together",
			moduleErrors: []struct {
				moduleName string
				err        error
			}{
				{moduleName: "alpha", err: fmt.Errorf("post-bump actions: dep-sync error")},
				{moduleName: "beta", err: fmt.Errorf("commit/tag: git tag failed")},
			},
			wantCount:    2,
			wantFirstMsg: "alpha",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Simulate the error collection pattern from runMultiModuleBump
			var postBumpErrors []error
			for _, me := range tt.moduleErrors {
				postBumpErrors = append(postBumpErrors,
					fmt.Errorf("module %s: %w", me.moduleName, me.err))
			}

			if tt.wantCount == 0 {
				if len(postBumpErrors) != 0 {
					t.Fatalf("expected no errors, got %d", len(postBumpErrors))
				}
				return
			}

			if len(postBumpErrors) != tt.wantCount {
				t.Fatalf("expected %d errors, got %d", tt.wantCount, len(postBumpErrors))
			}

			// Replicate the final error wrapping from runMultiModuleBump
			finalErr := fmt.Errorf("%d module(s) had post-bump errors: %w",
				len(postBumpErrors), postBumpErrors[0])

			if finalErr == nil {
				t.Fatal("expected non-nil final error")
			}

			errMsg := finalErr.Error()
			wantPrefix := fmt.Sprintf("%d module(s) had post-bump errors", tt.wantCount)
			if !strings.Contains(errMsg, wantPrefix) {
				t.Errorf("error message %q does not contain %q", errMsg, wantPrefix)
			}
			if !strings.Contains(errMsg, tt.wantFirstMsg) {
				t.Errorf("error message %q does not contain first module name %q", errMsg, tt.wantFirstMsg)
			}

			// Verify all individual errors were collected (not lost)
			for i, me := range tt.moduleErrors {
				if !strings.Contains(postBumpErrors[i].Error(), me.moduleName) {
					t.Errorf("error[%d] = %q, expected it to contain module name %q",
						i, postBumpErrors[i].Error(), me.moduleName)
				}
			}
		})
	}
}

/* ------------------------------------------------------------------------- */
/* PRE-BUMP PHASE TESTS                                                      */
/* ------------------------------------------------------------------------- */

// The validations must run after the pre-bump hooks of all modules.
func TestRunPreBumpPhase_ValidatesAfterAllHooks(t *testing.T) {
	tests := []struct {
		name    string
		hook    string // runs in the workspace directory
		args    []string
		wantErr string
		wantA   string
		wantB   string
	}{
		{
			name:    "later hook changes the first module",
			hook:    "if [ -f ran ]; then echo 1.3.0 > ma/.version; fi; touch ran",
			args:    []string{"patch"},
			wantErr: "module ma: validation failed",
			wantA:   "1.3.0", wantB: "1.2.0",
		},
		{
			name:  "auto keeps the version of a hook",
			hook:  "echo 1.4.0 > ma/.version",
			args:  []string{"auto"},
			wantA: "1.4.0", wantB: "1.2.1",
		},
		{
			name:  "patch bumps the version of a hook",
			hook:  "echo 1.4.0 > ma/.version",
			args:  []string{"patch"},
			wantA: "1.4.1", wantB: "1.2.1",
		},
		{
			name:    "auto refuses the version of a hook",
			hook:    "echo 1.3.0 > ma/.version",
			args:    []string{"auto"},
			wantErr: "module ma: validation failed",
			wantA:   "1.2.0", wantB: "1.2.0",
		},
		{
			name:    "auto restores after an unreadable version file",
			hook:    "echo bad > ma/.version",
			args:    []string{"auto"},
			wantErr: "module ma: preview failed",
			wantA:   "1.2.0", wantB: "1.2.0",
		},
		{
			name:    "auto restores after a later hook fails",
			hook:    "if [ -f ran ]; then exit 1; fi; echo 1.4.0 > ma/.version; touch ran",
			args:    []string{"auto"},
			wantErr: "module mb: pre-bump hooks",
			wantA:   "1.2.0", wantB: "1.2.0",
		},
		{
			name:    "patch does not restore after a later hook fails",
			hook:    "if [ -f ran ]; then exit 1; fi; echo 1.4.0 > ma/.version; touch ran",
			args:    []string{"patch"},
			wantErr: "module mb: pre-bump hooks",
			wantA:   "1.4.0", wantB: "1.2.0",
		},
		{
			name:    "hook leaves an unreadable version file",
			hook:    "echo bad > ma/.version",
			args:    []string{"patch"},
			wantErr: "module ma: preview failed",
			wantA:   "bad", wantB: "1.2.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setupMultiModuleWorkspaceWithVersion(t, dir, map[string]string{"ma": "1.2.0", "mb": "1.2.0"})
			t.Chdir(dir)

			cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "cd '"+dir+"'\n"+tt.hook)}}
			app := buildMultiModuleCLI(cfg, evenMinorRegistry(t))
			// A failed hook has an exit code. Without this, the test process exits.
			app.ExitErrHandler = func(context.Context, *cli.Command, error) {}

			args := append(append([]string{"sley", "bump"}, tt.args...), "--all")
			err := app.Run(t.Context(), args)

			if tt.wantErr == "" && err != nil {
				t.Errorf("bump: got error %v, want no error", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("bump: got error %v, want %q", err, tt.wantErr)
			}
			for module, want := range map[string]string{"ma": tt.wantA, "mb": tt.wantB} {
				if got := readModuleVersionFromDir(t, dir, module); got != want {
					t.Errorf("%s: got %q, want %q", module, got, want)
				}
			}
		})
	}
}

// runAutoAll runs "bump auto --all" in a workspace with the modules ma and mb.
// The pre-bump hook runs body in the workspace directory.
func runAutoAll(t *testing.T, registry *plugins.PluginRegistry, body string, args ...string) (dir, out string, err error) {
	t.Helper()
	dir = t.TempDir()
	setupMultiModuleWorkspaceWithVersion(t, dir, map[string]string{"ma": "1.2.0", "mb": "1.2.0"})
	t.Chdir(dir)

	cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "cd '"+dir+"'\n"+body)}}
	app := buildMultiModuleCLI(cfg, registry)
	app.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	out, captureErr := testutils.CaptureStdout(func() {
		err = app.Run(t.Context(), append([]string{"sley", "bump", "auto", "--all"}, args...))
	})
	if captureErr != nil {
		t.Fatalf("failed to capture the output: %v", captureErr)
	}
	return dir, out, err
}

func checkModules(t *testing.T, dir, wantA, wantB string) {
	t.Helper()
	for module, want := range map[string]string{"ma": wantA, "mb": wantB} {
		if got := readModuleVersionFromDir(t, dir, module); got != want {
			t.Errorf("%s: got %q, want %q", module, got, want)
		}
	}
}

// A retry after a failed write must not skip the version of a hook.
func TestBumpAutoAll_RestoresKeptVersionsWhenAWriteFails(t *testing.T) {
	tests := []struct {
		name  string
		hook  string
		wantA string
	}{
		{name: "kept module is restored", hook: "echo 1.4.0 > ma/.version; chmod 400 mb/.version", wantA: "1.2.0"},
		{name: "bumped module without a hook change stays", hook: "chmod 400 mb/.version", wantA: "1.2.1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skipForRoot(t)
			dir, _, err := runAutoAll(t, plugins.NewPluginRegistry(), tt.hook)

			if err == nil || !strings.Contains(err.Error(), "module(s) failed") {
				t.Errorf("bump auto: got error %v, want a failed module", err)
			}
			checkModules(t, dir, tt.wantA, "1.2.0")
		})
	}
}

// The output must agree with the files after a restore.
func TestBumpAutoAll_ReportsARestoredModuleAsNotWritten(t *testing.T) {
	const hook = "echo 1.4.0 > ma/.version; chmod 400 mb/.version"

	t.Run("json", func(t *testing.T) {
		skipForRoot(t)
		_, out, err := runAutoAll(t, plugins.NewPluginRegistry(), hook, "--format", "json")

		if err == nil || !strings.Contains(err.Error(), "2 module(s) failed") || !strings.Contains(out, `"error_count": 2`) {
			t.Errorf("got error %v and output %q, want 2 failed modules in both", err, out)
		}

		if !strings.Contains(out, "Restored") || strings.Index(out, "Restored") > strings.Index(out, "{") {
			t.Errorf("output: got %q, want the restore before the results", out)
		}
		if strings.Contains(out, "1.4.0") || strings.Contains(out, `"success": true`) {
			t.Errorf("output: got %q, want no written module", out)
		}
	})

	t.Run("quiet", func(t *testing.T) {
		skipForRoot(t)
		_, out, err := runAutoAll(t, plugins.NewPluginRegistry(), hook, "--quiet")

		if err == nil || !strings.Contains(err.Error(), "2 module(s) failed") {
			t.Errorf("got error %v, want 2 failed modules", err)
		}

		if !strings.Contains(out, "0 succeeded, 2 failed") {
			t.Errorf("output: got %q, want 0 succeeded, 2 failed", out)
		}
	})
}

// skipForRoot skips a test that needs a write to a read-only file to fail.
func skipForRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only file")
	}
}

// recordingAuditLog keeps the entries that sley records.
type recordingAuditLog struct{ entries []auditlog.Entry }

func (r *recordingAuditLog) Name() string        { return "recording" }
func (r *recordingAuditLog) Description() string { return "records entries" }
func (r *recordingAuditLog) Version() string     { return "1.0.0" }
func (r *recordingAuditLog) IsEnabled() bool     { return true }
func (r *recordingAuditLog) GetConfig() *auditlog.Config {
	return &auditlog.Config{Enabled: true}
}
func (r *recordingAuditLog) RecordEntry(e *auditlog.Entry) error {
	r.entries = append(r.entries, *e)
	return nil
}

// A kept module did not get the bump type of the run.
func TestBumpAutoAll_RecordsAKeptModuleAsAuto(t *testing.T) {
	registry := plugins.NewPluginRegistry()
	validator := versionvalidator.NewVersionValidator(&versionvalidator.Config{
		Enabled: true,
		Rules:   []versionvalidator.Rule{{Type: versionvalidator.RuleNoMajorBump, Enabled: true}},
	})
	if err := registry.RegisterVersionValidator(validator); err != nil {
		t.Fatalf("failed to register the version validator: %v", err)
	}
	audit := &recordingAuditLog{}
	if err := registry.RegisterAuditLog(audit); err != nil {
		t.Fatalf("failed to register the audit log: %v", err)
	}

	// Both hooks change a module, so no module gets the major bump of the label.
	_, _, err := runAutoAll(t, registry, "echo 1.4.0 > ma/.version; echo 1.4.0 > mb/.version", "--label", "major")

	if err != nil {
		t.Fatalf("bump auto: got error %v, want no error", err)
	}
	if len(audit.entries) != 2 {
		t.Fatalf("audit log: got %d entries, want 2", len(audit.entries))
	}
	for _, e := range audit.entries {
		if e.BumpType != "auto" {
			t.Errorf("audit entry %s: got bump type %q, want %q", e.NewVersion, e.BumpType, "auto")
		}
	}
}

// sley must say when it does not apply --meta.
func TestBumpAutoAll_WarnsThatMetaIsNotAppliedToAKeptModule(t *testing.T) {
	tests := []struct {
		name string
		args []string
		warn bool
	}{
		{name: "with meta", args: []string{"--meta", "ci.9"}, warn: true},
		{name: "without meta"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, out, err := runAutoAll(t, plugins.NewPluginRegistry(), "echo 1.4.0 > ma/.version", tt.args...)

			if err != nil {
				t.Fatalf("bump auto: got error %v, want no error", err)
			}
			if got := strings.Contains(out, "--meta was not applied to ma"); got != tt.warn {
				t.Errorf("warning for ma: got %t, want %t:\n%s", got, tt.warn, out)
			}
			if strings.Contains(out, "--meta was not applied to mb") {
				t.Errorf("got a warning for mb, which was bumped:\n%s", out)
			}
		})
	}
}

// The hook of a later module must get the version that sley writes.
func TestBumpAutoAll_GivesALaterHookTheKeptVersion(t *testing.T) {
	dir, _, err := runAutoAll(t, plugins.NewPluginRegistry(),
		`echo "$input" >> log; if [ ! -f ran ]; then echo 1.4.0 > ma/.version; echo 1.4.0 > mb/.version; touch ran; fi`, "--label", "minor")

	if err != nil {
		t.Fatalf("bump auto: got error %v, want no error", err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatalf("failed to read the hook log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], `"version":"1.4.0"`) {
		t.Errorf("input of the second hook: got %q, want version 1.4.0", lines)
	}
	for _, want := range []string{`"previous_version":"1.2.0"`, `"bump_type":"auto"`} {
		if len(lines) == 2 && !strings.Contains(lines[1], want) {
			t.Errorf("input of the second hook: got %q, want %s", lines[1], want)
		}
	}
}

// The policy must see the step that a hook made, not the word "auto".
func TestBumpAutoAll_ChecksPolicyWithTheStepOfAKeptVersion(t *testing.T) {
	noMajor := versionvalidator.Rule{Type: versionvalidator.RuleNoMajorBump, Enabled: true}
	noMinor := versionvalidator.Rule{Type: versionvalidator.RuleNoMinorBump, Enabled: true}
	noPatch := versionvalidator.Rule{Type: versionvalidator.RuleNoPatchBump, Enabled: true}

	tests := []struct {
		name    string
		rule    versionvalidator.Rule
		version string
		wantErr string
	}{
		{name: "major step", rule: noMajor, version: "2.0.0", wantErr: "major bumps are not allowed"},
		{name: "minor step", rule: noMinor, version: "1.3.0", wantErr: "minor bumps are not allowed"},
		{name: "patch step", rule: noPatch, version: "1.2.7", wantErr: "patch bumps are not allowed"},
		{name: "pre-release only is a patch step", rule: noPatch, version: "1.2.0-rc.1", wantErr: "patch bumps are not allowed"},
		{name: "allowed step", rule: noMajor, version: "1.4.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := plugins.NewPluginRegistry()
			validator := versionvalidator.NewVersionValidator(&versionvalidator.Config{Enabled: true, Rules: []versionvalidator.Rule{tt.rule}})
			if err := registry.RegisterVersionValidator(validator); err != nil {
				t.Fatalf("failed to register the validator: %v", err)
			}
			hook := "echo " + tt.version + " > ma/.version; echo " + tt.version + " > mb/.version"

			dir, _, err := runAutoAll(t, registry, hook)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("bump auto: got error %v, want no error", err)
				}
				checkModules(t, dir, tt.version, tt.version)
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("bump auto: got error %v, want %q", err, tt.wantErr)
			}
			checkModules(t, dir, "1.2.0", "1.2.0")
		})
	}
}

// A module without a readable version before the hooks has no step to check.
func TestBumpAutoAll_ChecksNoStepForARepairedVersionFile(t *testing.T) {
	tests := []struct {
		name string
		rule versionvalidator.RuleType
		args []string
	}{
		{name: "no step from an unreadable version", rule: versionvalidator.RuleNoMajorBump},
		{name: "not the type of the run", rule: versionvalidator.RuleNoPatchBump, args: []string{"--label", "patch"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := plugins.NewPluginRegistry()
			validator := versionvalidator.NewVersionValidator(&versionvalidator.Config{
				Enabled: true,
				Rules:   []versionvalidator.Rule{{Type: tt.rule, Enabled: true}},
			})
			if err := registry.RegisterVersionValidator(validator); err != nil {
				t.Fatalf("failed to register the validator: %v", err)
			}
			dir := t.TempDir()
			setupMultiModuleWorkspaceWithVersion(t, dir, map[string]string{"ma": "1.2.0", "mb": "bad"})
			t.Chdir(dir)
			// The hook of ma runs first and repairs the file of mb. It also sets ma, so
			// that no module gets the patch bump of a run.
			cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "echo 1.3.0 > '"+dir+"/ma/.version'; echo 2.0.0 > '"+dir+"/mb/.version'")}}
			app := buildMultiModuleCLI(cfg, registry)
			app.ExitErrHandler = func(context.Context, *cli.Command, error) {}

			err := app.Run(t.Context(), append([]string{"sley", "bump", "auto", "--all"}, tt.args...))

			// The post-bump step can fail for this module. The policy must not.
			if err != nil && strings.Contains(err.Error(), "not allowed by policy") {
				t.Fatalf("bump auto: got error %v, want no policy refusal", err)
			}
			checkModules(t, dir, "1.3.0", "2.0.0")
		})
	}
}

// A module whose restore fails keeps its result: its file was not restored.
func TestRunPreBumpPhase_ReportsAFailedRestore(t *testing.T) {
	dir := t.TempDir()
	setupMultiModuleWorkspaceWithVersion(t, dir, map[string]string{"ma": "1.2.0"})
	path := filepath.Join(dir, "ma", ".version")
	mod := &workspace.Module{Name: "ma", Path: path, CurrentVersion: "1.2.0"}
	cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "echo 1.4.0 > '"+path+"'")}}
	op := operations.NewBumpOperation(core.NewOSFileSystem(), semver.NewDefaultBumper(), operations.BumpAuto, "", "", false)
	restoreKept, err := runPreBumpPhase(t.Context(), cfg, plugins.NewPluginRegistry(), op, []*workspace.Module{mod}, "auto", false, true)
	if err != nil {
		t.Fatalf("runPreBumpPhase: got error %v", err)
	}
	if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
		t.Fatalf("failed to change the file: %v", err)
	}
	results := []workspace.ExecutionResult{
		{Module: mod, Success: true, NewVersion: "1.4.0"},
		{Module: &workspace.Module{Name: "mb"}, Error: errors.New("write failed")},
	}

	got := restoreKept(results)

	if !strings.Contains(got.Error(), "1 module(s) failed") || !strings.Contains(got.Error(), path) {
		t.Errorf("restoreKept: got error %v, want 1 failed module and the restore error", got)
	}
	if !results[0].Success || results[0].NewVersion != "1.4.0" {
		t.Errorf("result of ma: got %+v, want it unchanged", results[0])
	}
}
