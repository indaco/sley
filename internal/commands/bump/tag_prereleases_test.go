package bump

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
)

// chdirModule makes a workspace with one module, "api", and moves into it.
// The module has a tag-manager section; option is its tag-prereleases line.
func chdirModule(t *testing.T, option string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "api"), 0o755); err != nil {
		t.Fatalf("failed to create module: %v", err)
	}
	content := "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n" + option
	if err := os.WriteFile(filepath.Join(dir, "api", ".sley.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write module config: %v", err)
	}
	t.Chdir(dir)
}

func TestCommitAndTagAfterBump_TagPrereleases(t *testing.T) {
	pre := semver.SemVersion{Major: 1, PreRelease: "rc.1"}
	stable := semver.SemVersion{Major: 1}
	metadata := semver.SemVersion{Major: 1, Build: "ci.7"}
	const on, off, unset = "    tag-prereleases: true\n", "    tag-prereleases: false\n", ""

	tests := []struct {
		name    string
		root    bool
		module  *string // tag-prereleases line of the module, nil for a root bump
		version semver.SemVersion
		tagged  bool
	}{
		{name: "off, pre-release", version: pre},
		{name: "on, pre-release", root: true, version: pre, tagged: true},
		{name: "off, stable", version: stable, tagged: true},
		{name: "off, build metadata only", version: metadata, tagged: true},
		{name: "module on, root off", module: new(on), version: pre, tagged: true},
		{name: "module off, root on", root: true, module: new(off), version: pre},
		{name: "module not set, root on", root: true, module: new(unset), version: pre, tagged: true},
		{name: "module not set, root off", module: new(unset), version: pre},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := ".version"
			if tt.module != nil {
				chdirModule(t, *tt.module)
				path = filepath.Join("api", ".version")
			}
			rec := &releaseRecorder{}
			registry, plugin, _ := newReleaseRegistry(t, &tagmanager.Config{
				Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v", TagPrereleases: tt.root,
			}, rec, nil, "", true)

			if err := commitAndTagAfterBump(registry, tt.version, "patch", path, &config.Config{}, true); err != nil {
				t.Fatalf("got error %v, want nil", err)
			}

			want := 0
			if tt.tagged {
				want = 1
			}
			if len(rec.commits) != want || len(rec.tags) != want {
				t.Errorf("got commits %v and tags %v, want %d of each", rec.commits, rec.tags, want)
			}
			if got := plugin.GetConfig().TagPrereleases; got != tt.root {
				t.Errorf("root option after the bump: got %v, want %v", got, tt.root)
			}
		})
	}
}

func TestValidateTagAvailable_TagPrereleases(t *testing.T) {
	pre := semver.SemVersion{Major: 1, PreRelease: "rc.1"}
	const on, off = "    tag-prereleases: true\n", "    tag-prereleases: false\n"

	tests := []struct {
		name    string
		root    bool
		module  *string
		version semver.SemVersion
		wantErr bool
	}{
		{name: "off, pre-release", version: pre},
		{name: "on, pre-release", root: true, version: pre, wantErr: true},
		{name: "off, stable", version: semver.SemVersion{Major: 1}, wantErr: true},
		{name: "module off, root on", root: true, module: new(off), version: pre},
		{name: "module on, root off", module: new(on), version: pre, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := ".version"
			if tt.module != nil {
				chdirModule(t, *tt.module)
				path = filepath.Join("api", ".version")
			}
			plugin := newTestTagManagerPlugin(&tagmanager.Config{
				Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v", TagPrereleases: tt.root,
			}, &tagmanager.MockGitTagOperations{
				TagExistsFn: func(context.Context, string) (bool, error) { return true, nil },
			}, &tagmanager.MockGitCommitOperations{})
			registry := plugins.NewPluginRegistry()
			if err := registry.RegisterTagManager(plugin); err != nil {
				t.Fatalf("failed to register tag manager: %v", err)
			}

			err := validateTagAvailable(registry, tt.version, path, &config.Config{})
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error %v", err, tt.wantErr)
			}
			if got := plugin.GetConfig().TagPrereleases; got != tt.root {
				t.Errorf("root option after the check: got %v, want %v", got, tt.root)
			}
		})
	}
}
