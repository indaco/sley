package bump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/testutils"
	"github.com/urfave/cli/v3"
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

// settingsOf reads the tag settings of path, as bump does before the write.
func settingsOf(t *testing.T, registry *plugins.PluginRegistry, path string, cfg *config.Config) *tagSettings {
	t.Helper()
	settings, err := readTagSettings(registry.GetTagManager(), path, cfg)
	if err != nil {
		t.Fatalf("readTagSettings(%q): %v", path, err)
	}
	return settings
}

// read gives each release the tag settings of its module.
func read(t *testing.T, registry *plugins.PluginRegistry, cfg *config.Config, releases ...release) []release {
	t.Helper()
	out := slices.Clone(releases)
	for i := range out {
		out[i].settings = settingsOf(t, registry, out[i].path, cfg)
	}
	return out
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
				settings, err := readTagSettings(registry.GetTagManager(), path, cfg)
				if err == nil {
					err = commitAndTagAfterBump(registry, semver.SemVersion{Major: 1}, "patch", path, settings, true)
				}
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

			_, err := validateTagAvailable(registry, semver.SemVersion{Major: 1}, "cobra/.version", cfg)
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

func TestModuleTagSettings_NoRootSection(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"cobra": moduleSection("    push: true\n")})
	plugin := tagmanager.NewTagManager(&tagmanager.Config{Prefix: "root-"})

	settings, err := readTagSettings(plugin, "cobra/.version", &config.Config{})
	if err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
	defer applyTagSettings(plugin, settings)()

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

	if err := createTagAfterBump(registry, semver.SemVersion{Major: 1}, "auto", "cobra/.version", settingsOf(t, registry, "cobra/.version", cfg), true); err != nil {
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

func TestCommitReleases_NoSettings(t *testing.T) {
	var log []string
	registry := recordingRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true}, &log)
	tagged := []release{{path: "cobra/.version"}}

	committed, err := commitReleases(registry.GetTagManager(), tagged, nil, nil)

	if err == nil || committed || len(log) != 0 {
		t.Errorf("got committed %v, error %v, writes %q; want an error and no write", committed, err, log)
	}
}

// Modules that share a tag name get one tag. A setting keeps their value when
// they all agree, and else takes the root value.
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
		{name: "push agrees, sign differs", a: moduleSection(on), b: moduleSection("    push: true\n"), want: []string{"commit chore(release): v1.0.0", "annotated v1.0.0"}},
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
					version: semver.SemVersion{Major: 1}, path: filepath.Join(module, ".version"),
				})
			}
			releases = read(t, registry, cfg, releases...)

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

// Two prefixes and two versions can give one tag name. The tag keeps the name
// that the run checked.
func TestCommitAndTagReleases_SharedNameOfTwoPrefixes(t *testing.T) {
	writeModuleConfigs(t, map[string]string{"a": moduleSection("    prefix: \"v1\"\n"), "b": ""})
	var log []string
	root := &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v"}
	refused := filepath.Join("a", ".version")
	registry := faultyRegistry(t, root, &log, gitFaults{refused: refused})
	cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, AutoCreate: new(true)})
	releases := read(t, registry, cfg,
		release{version: semver.SemVersion{Major: 1, Patch: 1}, path: refused, file: refused},
		release{version: semver.SemVersion{Major: 11, Patch: 1}, path: filepath.Join("b", ".version")},
	)

	err := commitAndTagReleases(registry, releases, releaseReport{silent: true})

	if err == nil {
		t.Error("got nil, want the error of the refused file")
	}
	if want := []string{"commit chore(release): v11.0.1", "annotated v11.0.1"}; !slices.Equal(log, want) {
		t.Errorf("got %q, want %q", log, want)
	}
}

// A module config can change after the version files are written, for example by
// a post-bump extension. The run keeps the settings that it read before.
func TestCommitAndTagReleases_ConfigChangedAfterRead(t *testing.T) {
	const (
		commit = "commit chore(release): "
		on     = "    push: true\n    sign: true\n    signing-key: B\n"
		own    = "    prefix: \"x-\"\n"
	)
	template := func(word string) string { return "    commit-message-template: \"" + word + " {tag}\"\n" }
	changes := map[string]func(path string) error{
		"invalid": func(path string) error { return os.WriteFile(path, []byte("plugins: [\n"), 0o600) },
		"empty":   func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"deleted": os.Remove,
	}
	runs := []struct {
		name    string
		modules []string
		failed  string // a module that had an error and has no release
		b       string
		other   string // b after the "different" change
		want    []string
	}{
		{name: "all modules", modules: []string{"a", "b"}, b: own + on, other: "    prefix: \"y-\"\n",
			want: []string{"commit chore(release): 2 tags\n\nv1.0.0\nx-1.0.0", "annotated v1.0.0", "signed x-1.0.0 B", "push x-1.0.0"}},
		{name: "one module", modules: []string{"b"}, b: own + on, other: "    prefix: \"y-\"\n",
			want: []string{commit + "x-1.0.0", "signed x-1.0.0 B", "push x-1.0.0"}},
		{name: "one module with a commit template", modules: []string{"b"}, b: own + on + template("rel"), other: own + on + template("new"),
			want: []string{"commit rel x-1.0.0", "signed x-1.0.0 B", "push x-1.0.0"}},
		{name: "failed module of a shared tag", modules: []string{"a"}, failed: "b", b: on, other: "    push: false\n    sign: false\n",
			want: []string{commit + "v1.0.0", "signed v1.0.0 B", "push v1.0.0"}},
	}

	for _, run := range runs {
		changes["different"] = func(path string) error {
			return os.WriteFile(path, []byte(moduleSection(run.other)), 0o600)
		}
		for change, apply := range changes {
			t.Run(run.name+", config "+change, func(t *testing.T) {
				a := ""
				if run.failed != "" {
					a = moduleSection(on)
				}
				writeModuleConfigs(t, map[string]string{"a": a, "b": moduleSection(run.b)})
				var log []string
				root := &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v"}
				registry := recordingRegistry(t, root, &log)
				cfg := rootTagConfig(&config.TagManagerConfig{Enabled: true, AutoCreate: new(true)})
				releaseOf := func(module string) release {
					return release{version: semver.SemVersion{Major: 1}, path: filepath.Join(module, ".version")}
				}
				var releases []release
				for _, module := range run.modules {
					releases = append(releases, releaseOf(module))
				}
				releases = read(t, registry, cfg, releases...)
				report := releaseReport{silent: true}
				if run.failed != "" {
					report.checkOnly = read(t, registry, cfg, releaseOf(run.failed))
				}
				if err := apply(filepath.Join("b", ".sley.yaml")); err != nil {
					t.Fatalf("failed to change the config: %v", err)
				}

				if err := commitAndTagReleases(registry, releases, report); err != nil {
					t.Fatalf("got error %v, want nil", err)
				}

				if !slices.Equal(log, run.want) {
					t.Errorf("got %q, want %q", log, run.want)
				}
			})
		}
	}
}

func TestCreateReleaseTag_NoSettings(t *testing.T) {
	var log []string
	registry := recordingRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true}, &log)

	err := createReleaseTag(registry.GetTagManager(), release{path: "a/.version"}, nil, true)

	if err == nil || len(log) != 0 {
		t.Errorf("got error %v, writes %q; want an error and no write", err, log)
	}
}

func TestCLI_BumpAuto_TagError(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".version", []byte("1.0.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plugin := newTestTagManagerPlugin(&tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &tagmanager.MockGitTagOperations{
		CreateLightweightTagFn: func(context.Context, string) error { return errors.New("no tag for you") },
	}, &tagmanager.MockGitCommitOperations{})
	registry := plugins.NewPluginRegistry()
	if err := registry.RegisterTagManager(plugin); err != nil {
		t.Fatalf("failed to register tag manager: %v", err)
	}
	cfg := &config.Config{Path: ".version"}
	app := testutils.BuildCLIForTests(cfg.Path, []*cli.Command{Run(cfg, registry)})

	err := app.Run(t.Context(), []string{"sley", "bump", "auto", "--path", ".version"})

	if err == nil || !strings.Contains(err.Error(), "no tag for you") {
		t.Errorf("got error %v, want the tag error", err)
	}
}
