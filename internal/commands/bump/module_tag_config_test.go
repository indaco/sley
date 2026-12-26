package bump

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
)

// recordingRegistry has a tag manager that writes each git write to the log.
func recordingRegistry(t *testing.T, cfg *tagmanager.Config, log *[]string, staged ...*[]string) *plugins.PluginRegistry {
	t.Helper()
	return faultyRegistry(t, cfg, log, gitFaults{}, staged...)
}

// gitFaults names the file that git add refuses, and the file that the commit
// does not have.
type gitFaults struct{ refused, absent string }

// faultyRegistry is a recordingRegistry with git faults.
func faultyRegistry(t *testing.T, cfg *tagmanager.Config, log *[]string, faults gitFaults, staged ...*[]string) *plugins.PluginRegistry {
	t.Helper()
	add := func(format string, args ...any) { *log = append(*log, fmt.Sprintf(format, args...)) }
	plugin := newTestTagManagerPlugin(cfg, &tagmanager.MockGitTagOperations{
		CreateAnnotatedTagFn:   func(_ context.Context, n, _ string) error { add("annotated %s", n); return nil },
		CreateLightweightTagFn: func(_ context.Context, n string) error { add("lightweight %s", n); return nil },
		CreateSignedTagFn:      func(_ context.Context, n, _, key string) error { add("signed %s %s", n, key); return nil },
		PushTagFn:              func(_ context.Context, n string) error { add("push %s", n); return nil },
	}, &tagmanager.MockGitCommitOperations{
		GetModifiedFilesFn: func(context.Context) ([]string, error) { return []string{"f"}, nil },
		CommitFn:           func(_ context.Context, msg string) error { add("commit %s", msg); return nil },
		CheckCommittedVersionFn: func(_ context.Context, path, _ string) error {
			if path == faults.absent {
				return core.ErrNotInCommit
			}
			return nil
		},
		StageFilesFn: func(_ context.Context, files ...string) error {
			if slices.Contains(files, faults.refused) {
				return errors.New("refused")
			}
			for _, list := range staged {
				*list = append(*list, files...)
			}
			return nil
		},
	})
	registry := plugins.NewPluginRegistry()
	if err := registry.RegisterTagManager(plugin); err != nil {
		t.Fatalf("failed to register tag manager: %v", err)
	}
	return registry
}

// moduleSection is the .sley.yaml of a module with these tag-manager settings.
func moduleSection(settings string) string {
	return "plugins:\n  tag-manager:\n    enabled: true\n" + settings
}

func TestCommitAndTagAfterBump_ModuleSettings(t *testing.T) {
	const commit = "commit chore(release): v1.0.0"
	tests := []struct {
		name     string
		rootAuto bool
		module   string
		cobra    []string
		kong     []string
		wantErr  bool
	}{
		{
			name: "annotate, push and template", rootAuto: true,
			module: moduleSection("    annotate: false\n    push: true\n    commit-message-template: \"mod {version}\"\n"),
			cobra:  []string{"commit mod 1.0.0", "lightweight v1.0.0", "push v1.0.0"},
			kong:   []string{commit, "annotated v1.0.0"},
		},
		{
			name: "signing key", rootAuto: true,
			module: moduleSection("    sign: true\n    signing-key: MODKEY\n"),
			cobra:  []string{commit, "signed v1.0.0 MODKEY"},
			kong:   []string{commit, "annotated v1.0.0"},
		},
		{
			name: "auto-create off in module", rootAuto: true,
			module: moduleSection("    auto-create: false\n"),
			kong:   []string{commit, "annotated v1.0.0"},
		},
		{
			name:   "auto-create on in module",
			module: moduleSection("    auto-create: true\n"),
			cobra:  []string{commit, "annotated v1.0.0"},
		},
		{
			name: "invalid module YAML", rootAuto: true, module: "plugins: [",
			kong: []string{commit, "annotated v1.0.0"}, wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"cobra": tt.module, "kong": ""})
			var log []string
			registry := recordingRegistry(t, &tagmanager.Config{
				Enabled: true, AutoCreate: tt.rootAuto, Annotate: true, Prefix: "v",
			}, &log)
			cfg := &config.Config{Plugins: &config.PluginConfig{TagManager: &config.TagManagerConfig{
				Enabled: true, AutoCreate: &tt.rootAuto,
			}}}

			// Two calls on one registry: the second must see the root settings
			for _, m := range []struct {
				name string
				want []string
				err  bool
			}{{"cobra", tt.cobra, tt.wantErr}, {"kong", tt.kong, false}} {
				log = nil
				path := filepath.Join(m.name, ".version")
				err := commitAndTagAfterBump(registry, semver.SemVersion{Major: 1}, "patch", path, cfg, true)
				if (err != nil) != m.err {
					t.Errorf("%s: got error %v, want error %v", m.name, err, m.err)
				}
				if !slices.Equal(log, m.want) {
					t.Errorf("%s: got %q, want %q", m.name, log, m.want)
				}
			}
		})
	}
}

func TestValidateTagAvailable_ModuleSettings(t *testing.T) {
	tests := []struct {
		name     string
		rootAuto bool
		module   string
		wantErr  string
	}{
		{name: "auto-create off in module", rootAuto: true, module: moduleSection("    auto-create: false\n")},
		{name: "auto-create on in module", module: moduleSection("    auto-create: true\n"), wantErr: "tag v1.0.0 already exists"},
		{name: "not set, root on", rootAuto: true, module: moduleSection(""), wantErr: "tag v1.0.0 already exists"},
		{name: "not set, root off", module: moduleSection("")},
		{name: "other prefix", rootAuto: true, module: moduleSection("    prefix: \"other-\"\n")},
		{name: "invalid module YAML", module: "plugins: [", wantErr: "yaml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"cobra": tt.module})
			root := &tagmanager.Config{Enabled: true, AutoCreate: tt.rootAuto, Prefix: "v"}
			plugin := newTestTagManagerPlugin(root, &tagmanager.MockGitTagOperations{
				TagExistsFn: func(_ context.Context, name string) (bool, error) { return name == "v1.0.0", nil },
			}, &tagmanager.MockGitCommitOperations{})
			registry := plugins.NewPluginRegistry()
			if err := registry.RegisterTagManager(plugin); err != nil {
				t.Fatalf("failed to register tag manager: %v", err)
			}
			cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, AutoCreate: &tt.rootAuto})

			err := validateTagAvailable(registry, semver.SemVersion{Major: 1}, "cobra/.version", cfg)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("got error %v, want nil", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("got error %v, want one with %q", err, tt.wantErr)
			}
			if got := plugin.GetConfig(); got != root {
				t.Errorf("config after the check: got %+v, want the root config", got)
			}
		})
	}
}

func TestApplyModuleTagConfig_NoRootSection(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"cobra": moduleSection("    push: true\n")})
	plugin := tagmanager.NewTagManager(&tagmanager.Config{Prefix: "root-"})

	cleanup, err := applyModuleTagConfig(plugin, "cobra/.version", &config.Config{})
	if err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
	defer cleanup()

	if got := plugin.GetConfig(); !got.Push || got.Prefix != "v" {
		t.Errorf("got push %v and prefix %q, want true and %q", got.Push, got.Prefix, "v")
	}
}

// bump auto can give createTagAfterBump a module that alone has auto-create on.
func TestCreateTagAfterBump_AutoCreateOnlyInModule(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"cobra": moduleSection("    auto-create: true\n")})
	var log, staged []string
	registry := recordingRegistry(t, &tagmanager.Config{Enabled: true, Annotate: true, Prefix: "v"}, &log, &staged)
	cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true})

	if err := createTagAfterBump(registry, semver.SemVersion{Major: 1}, "auto", "cobra/.version", cfg, true); err != nil {
		t.Fatalf("got error %v, want nil", err)
	}

	if want := []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}; !slices.Equal(log, want) {
		t.Errorf("got %q, want %q", log, want)
	}
	// The module file is staged by name, before the commit takes the rest
	if len(staged) == 0 || staged[0] != "cobra/.version" {
		t.Errorf("staged: got %q, want cobra/.version first", staged)
	}
}

// The module config can change between the selection and the commit.
func TestCommitReleases_InvalidModuleConfig(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"cobra": "plugins: ["})
	var log []string
	registry := recordingRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true}, &log)
	tagged := []release{{path: "cobra/.version", cfg: &config.Config{}}}

	committed, err := commitReleases(registry.GetTagManager(), tagged, nil, nil)

	if err == nil || committed || len(log) != 0 {
		t.Errorf("got committed %v, error %v, writes %q; want an error and no write", committed, err, log)
	}
}

// Modules that share a tag name get one tag, with the settings of the root, so
// the order of the modules does not change the result.
func TestCommitAndTagReleases_SharedTagName(t *testing.T) {
	const (
		off     = "    push: false\n    sign: false\n    annotate: false\n"
		on      = "    push: true\n    sign: true\n"
		ownName = "    prefix: \"x-\"\n"
	)
	signed := func(tag string) []string {
		return []string{"commit chore(release): " + tag, "signed " + tag + " ROOT", "push " + tag}
	}
	tests := []struct {
		name   string
		rootOn bool // push and sign of the root
		a, b   string
		want   []string
		// how module b gets no tag: its own error, or a refusal of its file
		failed  bool
		refused bool
		absent  bool // the commit does not have its file
		wantErr bool
	}{
		{name: "first module off", rootOn: true, a: moduleSection(off), want: signed("v1.0.0")},
		{name: "second module off", rootOn: true, b: moduleSection(off), want: signed("v1.0.0")},
		{name: "first module on", a: moduleSection(on), want: []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}},
		{name: "second module on", b: moduleSection(on), want: []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}},
		{name: "name of the modules", rootOn: true, a: moduleSection(ownName + off), b: moduleSection(ownName), want: signed("x-1.0.0")},
		{name: "modules agree off, root on", rootOn: true, a: moduleSection(off), b: moduleSection(off), want: []string{"commit chore(release): v1.0.0", "lightweight v1.0.0"}},
		{name: "modules agree on, root off", a: moduleSection(on), b: moduleSection(on), want: signed("v1.0.0")},
		{name: "one setting agrees", rootOn: true, a: moduleSection(off), b: moduleSection("    push: false\n"), want: []string{"commit chore(release): v1.0.0", "signed v1.0.0 ROOT"}},
		{name: "failed module agrees", rootOn: true, a: moduleSection(off), b: moduleSection(off), want: []string{"commit chore(release): v1.0.0", "lightweight v1.0.0"}, failed: true},
		{name: "refused module agrees", rootOn: true, a: moduleSection(off), b: moduleSection(off), want: []string{"commit chore(release): v1.0.0", "lightweight v1.0.0"}, refused: true, wantErr: true},
		{name: "module not in the commit", rootOn: true, a: moduleSection(off), want: signed("v1.0.0"), absent: true, wantErr: true},
		{name: "failed module on root", rootOn: true, a: moduleSection(off), want: signed("v1.0.0"), failed: true},
		{name: "failed module off root", a: moduleSection(on), want: []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}, failed: true},
		{name: "refused module on root", rootOn: true, a: moduleSection(off), want: signed("v1.0.0"), refused: true, wantErr: true},
		{name: "refused module off root", a: moduleSection(on), want: []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}, refused: true, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"a": tt.a, "b": tt.b})
			var log []string
			root := &tagmanager.Config{
				Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v",
				Push: tt.rootOn, Sign: tt.rootOn, SigningKey: "ROOT",
			}
			registry := recordingRegistry(t, root, &log)
			switch b := filepath.Join("b", ".version"); {
			case tt.refused:
				registry = faultyRegistry(t, root, &log, gitFaults{refused: b})
			case tt.absent:
				registry = faultyRegistry(t, root, &log, gitFaults{absent: b})
			}
			cfg := rootTagConfig(&config.TagManagerConfig{
				Enabled: true, AutoCreate: new(true), Push: &tt.rootOn, Sign: &tt.rootOn, SigningKey: "ROOT",
			})
			var releases []release
			for _, module := range []string{"a", "b"} {
				releases = append(releases, release{
					version: semver.SemVersion{Major: 1}, path: filepath.Join(module, ".version"), cfg: cfg,
				})
			}

			report := releaseReport{silent: true}
			switch {
			case tt.failed:
				releases, report.checkOnly = releases[:1], releases[1:]
			case tt.refused:
				releases[1].file = releases[1].path
			}

			if err := commitAndTagReleases(registry, releases, report); (err != nil) != tt.wantErr {
				t.Fatalf("got error %v, want error %v", err, tt.wantErr)
			}
			if !slices.Equal(log, tt.want) {
				t.Errorf("got %q, want %q", log, tt.want)
			}
			if got := registry.GetTagManager().GetConfig(); got != root {
				t.Errorf("config after the run: got %+v, want the root config", got)
			}
		})
	}
}

// A module config can break after the version files are written, for example by
// a post-bump extension. Its tag name is unknown, so the run must publish nothing.
func TestCommitAndTagReleases_BrokenModuleConfig(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprintf("module failed %v", failed), func(t *testing.T) {
			writeModuleConfigs(t, map[string]string{"a": "", "b": moduleSection("    push: [\n")})
			var log []string
			registry := recordingRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v", Push: true}, &log)
			cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, AutoCreate: new(true), Push: new(true)})
			var releases []release
			for _, module := range []string{"a", "b"} {
				releases = append(releases, release{
					version: semver.SemVersion{Major: 1}, path: filepath.Join(module, ".version"), cfg: cfg,
				})
			}
			report := releaseReport{silent: true}
			if failed {
				releases, report.checkOnly = releases[:1], releases[1:]
			}

			err := commitAndTagReleases(registry, releases, report)

			want := filepath.Join("b", ".sley.yaml")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got error %v, want one with %q", err, want)
			}
			if len(log) > 0 {
				t.Errorf("got git writes %q, want none", log)
			}
		})
	}
}
