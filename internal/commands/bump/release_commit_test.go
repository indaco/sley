package bump

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/changeloggenerator"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/testutils"
	"github.com/indaco/sley/internal/workspace"
)

// releaseRecorder records the git calls of a run.
type releaseRecorder struct {
	commits  []string
	tags     []string
	messages []string
}

func newReleaseRegistry(t *testing.T, cfg *tagmanager.Config, rec *releaseRecorder, commitErr error, failTag string, staged bool) (*plugins.PluginRegistry, *tagmanager.TagManagerPlugin, *tagmanager.MockGitCommitOperations) {
	t.Helper()
	commitOps := &tagmanager.MockGitCommitOperations{}
	plugin := newTestTagManagerPlugin(cfg, &tagmanager.MockGitTagOperations{
		TagExistsFn: func(context.Context, string) (bool, error) { return false, nil },
		CreateAnnotatedTagFn: func(_ context.Context, name, message string) error {
			if name == failTag {
				return errors.New("ref is locked")
			}
			rec.tags = append(rec.tags, name)
			rec.messages = append(rec.messages, message)
			return nil
		},
	}, commitOps)
	commitOps.HasStagedChangesFn = func(context.Context) (bool, error) { return staged, nil }
	commitOps.CommitFn = func(_ context.Context, msg string) error {
		if commitErr != nil {
			return commitErr
		}
		rec.commits = append(rec.commits, msg)
		return nil
	}
	registry := plugins.NewPluginRegistry()
	if err := registry.RegisterTagManager(plugin); err != nil {
		t.Fatalf("failed to register tag manager: %v", err)
	}
	return registry, plugin, commitOps
}

func TestCommitAndTagReleases(t *testing.T) {
	moduleRelease := func(module string, major int) release {
		return release{version: semver.SemVersion{Major: major}, bumpType: "patch", path: module + "/.version", file: module + "/.version"}
	}
	two := []release{moduleRelease("api", 1), moduleRelease("web", 2)}
	three := []release{moduleRelease("api", 1), moduleRelease("web", 2), moduleRelease("cli", 3)}
	commitErr := errors.New("hook refused")

	tests := []struct {
		name        string
		prefix      string
		disabled    bool
		releases    []release
		commitErr   error
		failTag     string
		nothing     bool
		wantCommits []string
		wantTags    []string
		wantErr     string
		failed      []string
		hidden      string
		wantOutput  string
	}{
		{
			name: "two modules", releases: two,
			wantCommits: []string{"chore(release): api/v1.0.0, web/v2.0.0"},
			wantTags:    []string{"api/v1.0.0", "web/v2.0.0"},
		},
		{
			name: "equal tag names that are not adjacent", prefix: "v",
			releases:    []release{moduleRelease("api", 1), moduleRelease("web", 2), moduleRelease("cli", 1)},
			wantCommits: []string{"chore(release): v1.0.0, v2.0.0"},
			wantTags:    []string{"v1.0.0", "v2.0.0"},
		},
		{name: "commit error", releases: two, commitErr: commitErr, wantErr: "failed to commit release changes"},
		{
			name: "error of the middle tag", releases: three, failTag: "web/v2.0.0",
			wantCommits: []string{"chore(release): api/v1.0.0, web/v2.0.0, cli/v3.0.0"},
			wantTags:    []string{"api/v1.0.0", "cli/v3.0.0"},
			wantErr:     "failed to create tag web/v2.0.0",
		},
		{name: "empty list"},
		{name: "auto-create off", releases: two, disabled: true},
		{name: "nothing staged", releases: two, nothing: true, wantTags: []string{"api/v1.0.0", "web/v2.0.0"}},
		{
			name: "module with an error", releases: two, failed: []string{"docs", "cli"},
			wantCommits: []string{"chore(release): api/v1.0.0, web/v2.0.0"},
			wantTags:    []string{"api/v1.0.0", "web/v2.0.0"},
			wantOutput:  "no tag of their own: docs, cli",
		},
		{
			name: "module with an error and no commit", releases: two, failed: []string{"docs"}, nothing: true,
			wantTags:   []string{"api/v1.0.0", "web/v2.0.0"},
			wantOutput: "Nothing to commit: tags go on the current commit",
		},
		{
			name: "git ignores changes to one file", releases: two, hidden: "web/.version",
			wantCommits: []string{"chore(release): api/v1.0.0"},
			wantTags:    []string{"api/v1.0.0"},
			wantErr:     "no tag for web/.version: git ignores changes",
		},
		{name: "git ignores changes to all files", releases: two[1:], hidden: "web/.version", wantErr: "no tag for web/.version"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prefix := tt.prefix
			if prefix == "" {
				prefix = "{module_path}/v"
			}
			rec := &releaseRecorder{}
			registry, plugin, commitOps := newReleaseRegistry(t, &tagmanager.Config{
				Enabled: true, AutoCreate: !tt.disabled, Annotate: true, Prefix: prefix,
			}, rec, tt.commitErr, tt.failTag, !tt.nothing)
			commitOps.HidesChangesFn = func(_ context.Context, path string) bool { return path == tt.hidden }

			var err error
			output, captureErr := testutils.CaptureStdout(func() {
				err = commitAndTagReleases(registry, tt.releases, tt.failed...)
			})
			if captureErr != nil {
				t.Fatalf("CaptureStdout: %v", captureErr)
			}

			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error: got %v, want %q", err, tt.wantErr)
			}
			if !slices.Equal(rec.commits, tt.wantCommits) {
				t.Errorf("commits: got %v, want %v", rec.commits, tt.wantCommits)
			}
			if !slices.Equal(rec.tags, tt.wantTags) {
				t.Errorf("tags: got %v, want %v", rec.tags, tt.wantTags)
			}
			if !strings.Contains(output, tt.wantOutput) {
				t.Errorf("output: got %q, want %q", output, tt.wantOutput)
			}
			if tt.wantOutput == "" && strings.Contains(output, "no tag of their own") {
				t.Errorf("got a module warning in %q", output)
			}
			if got := strings.Contains(output, "Committed release changes"); got != (tt.wantCommits != nil) {
				t.Errorf("commit message shown: got %v, want %v, output %q", got, tt.wantCommits != nil, output)
			}
			if got := plugin.GetConfig().Prefix; got != prefix {
				t.Errorf("prefix: got %q, want %q", got, prefix)
			}
		})
	}
}

func TestCommitAndTagReleases_BadModuleConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, content := range map[string]string{"api": "path: .version\n", "web": "plugins: [\n"} {
		if err := os.MkdirAll(name, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(filepath.Join(name, ".sley.yaml"), []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	rec := &releaseRecorder{}
	registry, _, _ := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "{module_path}/v"}, rec, nil, "", true)

	err := commitAndTagReleases(registry, []release{
		{version: semver.SemVersion{Major: 2}, path: "web/.version", cfg: &config.Config{}},
		{version: semver.SemVersion{Major: 1}, path: "api/.version", cfg: &config.Config{}},
	})

	if err == nil || !strings.Contains(err.Error(), "web/.version") {
		t.Errorf("error: got %v, want it to name web/.version", err)
	}
	if want := []string{"chore(release): api/v1.0.0"}; !slices.Equal(rec.commits, want) {
		t.Errorf("commits: got %v, want %v", rec.commits, want)
	}
	if want := []string{"api/v1.0.0"}; !slices.Equal(rec.tags, want) {
		t.Errorf("tags: got %v, want %v", rec.tags, want)
	}
}

func TestRunPerModulePostBump_Release(t *testing.T) {
	result := func(module, newVersion string) workspace.ExecutionResult {
		return workspace.ExecutionResult{
			Module:     &workspace.Module{Name: module, Path: module + "/.version", RelPath: module + "/.version", Dir: module},
			OldVersion: "1.0.0",
			NewVersion: newVersion,
			Success:    true,
		}
	}
	failed := result("docs", "1.0.1")
	failed.Success = false

	rec := &releaseRecorder{}
	registry, _, _ := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "{module_path}/v"}, rec, nil, "cli/v1.0.1", true)
	op := operations.NewBumpOperation(nil, semver.NewDefaultBumper(), operations.BumpPatch, "", "", false)

	err := runPerModulePostBump(t.Context(), []workspace.ExecutionResult{
		result("api", "1.0.1"), result("web", "bad"), failed, result("cli", "1.0.1"),
	}, registry, nil, op, "patch", true)

	// The module error must not hide the tag error.
	for _, want := range []string{"1 module(s) had post-bump errors: module web", "failed to create tag cli/v1.0.1"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error: got %v, want %q", err, want)
		}
	}
	if want := []string{"chore(release): api/v1.0.1, cli/v1.0.1"}; !slices.Equal(rec.commits, want) {
		t.Errorf("commits: got %v, want %v", rec.commits, want)
	}
	if want := []string{"api/v1.0.1"}; !slices.Equal(rec.tags, want) {
		t.Errorf("tags: got %v, want %v", rec.tags, want)
	}
	if want := []string{"Release 1.0.1 (patch bump)"}; !slices.Equal(rec.messages, want) {
		t.Errorf("tag messages: got %v, want %v", rec.messages, want)
	}
}

func TestCommitAndTagReleases_ModuleConfigBreaksAfterCommit(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("api", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	var tags []string
	plugin := newTestTagManagerPlugin(&tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &tagmanager.MockGitTagOperations{
		CreateLightweightTagFn: func(_ context.Context, name string) error {
			tags = append(tags, name)
			return nil
		},
	}, &tagmanager.MockGitCommitOperations{
		// A commit hook can change the module configuration.
		CommitFn: func(context.Context, string) error {
			return os.WriteFile("api/.sley.yaml", []byte("plugins: [\n"), 0o600)
		},
	})
	registry := plugins.NewPluginRegistry()
	if err := registry.RegisterTagManager(plugin); err != nil {
		t.Fatalf("failed to register tag manager: %v", err)
	}

	err := commitAndTagReleases(registry, []release{{version: semver.SemVersion{Major: 1}, path: "api/.version", cfg: &config.Config{}}})

	if err == nil || !strings.Contains(err.Error(), "api/.version") {
		t.Errorf("error: got %v, want it to name api/.version", err)
	}
	if len(tags) != 0 {
		t.Errorf("tags: got %v, want none", tags)
	}
}

func TestPostBumpForModule_Errors(t *testing.T) {
	changelogErr := errors.New("changelog is read-only")

	tests := []struct {
		name      string
		old       string
		changelog error
		skipHooks bool
		want      string
	}{
		{name: "old version", old: "bad", skipHooks: true, want: "failed to parse old version"},
		{name: "action", old: "1.0.0", changelog: changelogErr, skipHooks: true, want: "post-bump actions"},
		{name: "hook", old: "1.0.0", want: "post-bump hooks"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := plugins.NewPluginRegistry()
			if err := registry.RegisterChangelogGenerator(&failingChangelogGenerator{mockChangelogGenerator{config: &changeloggenerator.Config{Enabled: true}}, tt.changelog}); err != nil {
				t.Fatalf("failed to register changelog generator: %v", err)
			}
			path := filepath.Join(t.TempDir(), ".version") // does not exist

			got, err := postBumpForModule(t.Context(), workspace.ExecutionResult{
				Module:     &workspace.Module{Name: "api", Path: path, RelPath: "api/.version"},
				OldVersion: tt.old,
				NewVersion: "1.0.1",
			}, registry, nil, "patch", tt.skipHooks)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error: got %v, want %q", err, tt.want)
			}
			if got != (release{}) {
				t.Errorf("release: got %+v, want none", got)
			}
		})
	}
}

type failingChangelogGenerator struct {
	mockChangelogGenerator
	err error
}

func (f *failingChangelogGenerator) GenerateForVersion(_, _, _ string) error { return f.err }
