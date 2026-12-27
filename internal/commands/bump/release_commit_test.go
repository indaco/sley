package bump

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/changeloggenerator"
	"github.com/indaco/sley/internal/plugins/dependencycheck"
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
	pre := moduleRelease("api", 1)
	pre.version.PreRelease = "rc.1"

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
		ignored     string
		silent      bool
		prereleases bool
		wantOutput  string
		stageFails  string // file that git add refuses
		unmergedErr string
		stale       string // file without the release version in the commit
		absent      string // file that the commit does not have
		noneReady   bool   // no release passes the check after the commit
		checkOnly   []release
	}{
		{
			name: "two modules", releases: two,
			wantCommits: []string{"chore(release): 2 tags\n\napi/v1.0.0\nweb/v2.0.0"},
			wantTags:    []string{"api/v1.0.0", "web/v2.0.0"},
		},
		{
			name: "equal tag names that are not adjacent", prefix: "v",
			releases:    []release{moduleRelease("api", 1), moduleRelease("web", 2), moduleRelease("cli", 1)},
			wantCommits: []string{"chore(release): 2 tags\n\nv1.0.0\nv2.0.0"},
			wantTags:    []string{"v1.0.0", "v2.0.0"},
		},
		{name: "commit error", releases: two, commitErr: commitErr, failed: []string{"docs"}, wantErr: "failed to commit release changes"},
		{
			name: "error of the middle tag", releases: three, failTag: "web/v2.0.0",
			wantCommits: []string{"chore(release): 3 tags\n\napi/v1.0.0\nweb/v2.0.0\ncli/v3.0.0"},
			wantTags:    []string{"api/v1.0.0", "cli/v3.0.0"},
			wantErr:     "failed to create tag web/v2.0.0",
		},
		{name: "empty list"},
		{name: "auto-create off", releases: two, disabled: true},
		{name: "nothing staged", releases: two, nothing: true, wantTags: []string{"api/v1.0.0", "web/v2.0.0"}},
		{
			name: "module with an error", releases: two, failed: []string{"docs", "cli"},
			wantCommits: []string{"chore(release): 2 tags\n\napi/v1.0.0\nweb/v2.0.0"},
			wantTags:    []string{"api/v1.0.0", "web/v2.0.0"},
			wantOutput:  `no tag of their own: "docs", "cli"`,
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
			wantErr:     `no tag for "web/.version": git ignores changes`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{name: "git ignores changes to all files", releases: two[1:], hidden: "web/.version", wantErr: `no tag for "web/.version"`},
		{
			// The commit has the old version of web, so the shared tag is wrong.
			name: "hidden file with a shared tag", prefix: "v", hidden: "web/.version", stale: "web/.version",
			releases:    []release{moduleRelease("api", 1), moduleRelease("web", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantErr:     `no tag "v1.0.0": the check of module "web/.version" failed`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "ignored file", releases: two, ignored: "web/.version",
			wantCommits: []string{"chore(release): api/v1.0.0"},
			wantTags:    []string{"api/v1.0.0"},
			wantErr:     `no tag for "web/.version": git ignores this file`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "ignored file with a shared tag", prefix: "v", ignored: "web/.version", absent: "web/.version",
			releases:    []release{moduleRelease("web", 1), moduleRelease("api", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantTags:    []string{"v1.0.0"},
			wantErr:     `no tag for "web/.version"`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{name: "pre-release", releases: []release{pre}, hidden: "api/.version", wantOutput: noPrereleaseLine},
		{name: "silent pre-release", releases: []release{pre}, silent: true},
		{name: "pre-release and a module with an error", releases: []release{pre, two[1]}, hidden: "web/.version", wantErr: `no tag for "web/.version"`},
		{
			name: "git add refuses one file", releases: two, stageFails: "web/.version",
			wantCommits: []string{"chore(release): api/v1.0.0"},
			wantTags:    []string{"api/v1.0.0"},
			wantErr:     `no tag for "web/.version": is in submodule`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{name: "git add refuses all files", releases: two[1:], stageFails: "web/.version", wantErr: `no tag for "web/.version"`},
		{name: "unmerged path before the first add", releases: two, unmergedErr: "unmerged path x", wantErr: "unmerged path x"},
		{name: "unmerged path with a module that had an error", releases: two[:1], checkOnly: two[1:], failed: []string{"web"}, unmergedErr: "unmerged path x", wantErr: "unmerged path x"},
		{
			name: "commit without the version of one module", releases: two, stale: "web/.version",
			wantCommits: []string{"chore(release): 2 tags\n\napi/v1.0.0\nweb/v2.0.0"},
			wantTags:    []string{"api/v1.0.0"},
			wantErr:     `no tag for "web/.version": old version`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "stale first module of a shared tag", prefix: "v", stale: "web/.version",
			releases:    []release{moduleRelease("web", 1), moduleRelease("api", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantErr:     `no tag "v1.0.0": the check of module "web/.version" failed`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "stale second module of a shared tag", prefix: "v", stale: "web/.version",
			releases:    []release{moduleRelease("api", 1), moduleRelease("web", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantErr:     `no tag "v1.0.0": the check of module "web/.version" failed`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "git add refuses one module of a shared tag", prefix: "v", stageFails: "web/.version", stale: "web/.version",
			releases:    []release{moduleRelease("api", 1), moduleRelease("web", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantErr:     `no tag "v1.0.0": the check of module "web/.version" failed`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "refused file that is not in the commit keeps a shared tag", prefix: "v", stageFails: "web/.version", absent: "web/.version",
			releases:    []release{moduleRelease("web", 1), moduleRelease("api", 1)},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantTags:    []string{"v1.0.0"},
			wantErr:     `no tag for "web/.version": is in submodule`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "pre-release whose refused file is not in the commit", releases: []release{pre, two[1]},
			stageFails: "api/.version", absent: "api/.version",
			wantCommits: []string{"chore(release): web/v2.0.0"}, wantTags: []string{"web/v2.0.0"},
			wantOutput: `A file is not in the release commit: "api/.version": the commit does not have the file. git add: is in submodule`,
		},
		{
			name: "pre-release whose refused file has an old version", releases: []release{pre, two[1]},
			stageFails: "api/.version", stale: "api/.version", wantOutput: `no tag of their own: "api/.version"`,
			wantCommits: []string{"chore(release): web/v2.0.0"}, wantTags: []string{"web/v2.0.0"},
			wantErr: `cannot commit "api/.version": is in submodule`,
		},
		{
			name: "commit fails with a refused pre-release file", releases: []release{pre, two[1]},
			stageFails: "api/.version", commitErr: errors.New("hook rejected"),
			wantErr: `cannot commit "api/.version": is in submodule`,
		},
		{
			name: "module with an error and an old version blocks a shared tag", prefix: "v", stale: "web/.version",
			releases: []release{moduleRelease("api", 1)}, checkOnly: []release{moduleRelease("web", 1)}, failed: []string{"web"},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantErr:     `no tag "v1.0.0": the check of module "web/.version" failed`,
			wantOutput:  `no tag of their own: "web"`,
		},
		{
			name: "module with an error and the new version keeps a shared tag", prefix: "v",
			releases: []release{moduleRelease("api", 1)}, checkOnly: []release{moduleRelease("web", 1)}, failed: []string{"web"},
			wantCommits: []string{"chore(release): v1.0.0"},
			wantTags:    []string{"v1.0.0"},
			wantOutput:  `no tag of their own: "web"`,
		},
		{
			name: "nothing committed and no module passes the check", releases: two[1:], stale: "web/.version", nothing: true, noneReady: true,
			wantErr: `no tag for "web/.version": old version`,
		},
		{
			name: "no module passes the check", releases: two[1:], stale: "web/.version", noneReady: true,
			wantCommits: []string{"chore(release): web/v2.0.0"},
			wantErr:     `no tag for "web/.version": old version`,
			wantOutput:  `no tag of their own: "web/.version"`,
		},
		{
			name: "unmerged path keeps the earlier errors", releases: two, hidden: "api/.version", unmergedErr: "unmerged path x",
			wantErr: `no tag for "api/.version"`,
		},
		{
			name: "no file to stage and an ignored version file", releases: []release{{version: semver.SemVersion{Major: 1}, path: "api/.version"}},
			ignored: "api/.version", stale: "api/.version",
			wantCommits: []string{"chore(release): api/v1.0.0"},
			wantTags:    []string{"api/v1.0.0"},
		},
		{
			name: "pre-release with tags", releases: []release{pre}, prereleases: true,
			wantCommits: []string{"chore(release): api/v1.0.0-rc.1"},
			wantTags:    []string{"api/v1.0.0-rc.1"},
		},
		{
			name: "silent", releases: two, silent: true,
			wantCommits: []string{"chore(release): 2 tags\n\napi/v1.0.0\nweb/v2.0.0"},
			wantTags:    []string{"api/v1.0.0", "web/v2.0.0"},
		},
		{name: "silent with nothing to commit", releases: two, silent: true, nothing: true, wantTags: []string{"api/v1.0.0", "web/v2.0.0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prefix := cmp.Or(tt.prefix, "{module_path}/v")
			rec := &releaseRecorder{}
			registry, plugin, commitOps := newReleaseRegistry(t, &tagmanager.Config{
				Enabled: true, AutoCreate: !tt.disabled, Annotate: true, Prefix: prefix, TagPrereleases: tt.prereleases,
			}, rec, tt.commitErr, tt.failTag, !tt.nothing)
			commitOps.HidesChangesFn = func(_ context.Context, path string) bool { return path == tt.hidden }
			commitOps.IgnoresFileFn = func(_ context.Context, path string) bool { return path == tt.ignored }
			var added []string
			commitOps.StageFilesFn = func(_ context.Context, files ...string) error {
				added = append(added, files...)
				if slices.Contains(files, tt.stageFails) {
					return errors.New("is in submodule")
				}
				return nil
			}
			commitOps.GetModifiedFilesFn = func(context.Context) ([]string, error) {
				if tt.unmergedErr != "" {
					return nil, errors.New(tt.unmergedErr)
				}
				return nil, nil
			}
			commitOps.CheckCommittedVersionFn = fakeCommitCheck(tt.stale, tt.absent)

			var err error
			output, captureErr := testutils.CaptureStdout(func() {
				err = commitAndTagReleases(registry, read(t, registry, nil, tt.releases...), releaseReport{failed: tt.failed, checkOnly: read(t, registry, nil, tt.checkOnly...), silent: tt.silent})
			})
			if captureErr != nil {
				t.Fatalf("CaptureStdout: %v", captureErr)
			}

			assertReleaseError(t, err, tt.wantErr)
			if !slices.Equal(rec.commits, tt.wantCommits) {
				t.Errorf("commits: got %v, want %v", rec.commits, tt.wantCommits)
			}
			assertNoAddBeforeUnmerged(t, tt.unmergedErr, added)
			assertExcluded(t, commitOps.Excluded, tt.stageFails, tt.wantCommits != nil || tt.commitErr != nil)
			if !slices.Equal(rec.tags, tt.wantTags) {
				t.Errorf("tags: got %v, want %v", rec.tags, tt.wantTags)
			}
			assertReleaseText(t, output, tt.wantOutput)
			assertNoTagLine(t, tt.noneReady, output)
			wantWarning := tt.failed != nil && tt.wantCommits != nil || strings.Contains(tt.wantOutput, "no tag of their own")
			assertReleaseOutput(t, output, wantWarning, tt.wantCommits != nil && !tt.silent && !tt.noneReady, tt.silent)
			if got := plugin.GetConfig().Prefix; got != prefix {
				t.Errorf("prefix: got %q, want %q", got, prefix)
			}
		})
	}
}

// assertReleaseError checks the error of the run. An empty want is no error.
func assertReleaseError(t *testing.T, err error, want string) {
	t.Helper()
	if (err != nil) != (want != "") || (err != nil && !strings.Contains(err.Error(), want)) {
		t.Errorf("error: got %v, want %q", err, want)
	}
}

const noPrereleaseLine = "No commit and no tag for a pre-release"

// git add marks a conflict as resolved, so none can run before the check.
func assertNoAddBeforeUnmerged(t *testing.T, unmergedErr string, added []string) {
	t.Helper()
	if unmergedErr != "" && added != nil {
		t.Errorf("got git add of %v before the unmerged check", added)
	}
}

// assertExcluded checks that only the refused file stays out of the bulk add.
func assertExcluded(t *testing.T, got []string, stageFails string, committed bool) {
	t.Helper()
	var want []string
	if stageFails != "" && committed {
		want = []string{stageFails}
	}
	if !slices.Equal(got, want) {
		t.Errorf("excluded from the commit: got %v, want %v", got, want)
	}
}

// fakeCommitCheck gives a commit that has an old version of the file stale, and
// does not have the file absent.
func fakeCommitCheck(stale, absent string) func(context.Context, string, string) error {
	return func(_ context.Context, path, _ string) error {
		if path == absent {
			return fmt.Errorf("%q: %w", path, core.ErrNotInCommit)
		}
		if path == stale {
			return errors.New("old version")
		}
		return nil
	}
}

// A run without a release that can get a tag says nothing about tags.
func assertNoTagLine(t *testing.T, noneReady bool, output string) {
	t.Helper()
	if noneReady && strings.Contains(output, "tags go on the current commit") {
		t.Errorf("output: got %q, want no line about tags", output)
	}
}

// assertReleaseText checks the wanted text. Only a row that wants the
// pre-release line can have it.
func assertReleaseText(t *testing.T, output, want string) {
	t.Helper()
	if got := strings.Contains(output, noPrereleaseLine); got != (want == noPrereleaseLine) {
		t.Errorf("pre-release line shown: got %v, output %q", got, output)
	}
	if !strings.Contains(output, want) {
		t.Errorf("output: got %q, want %q", output, want)
	}
}

func assertReleaseOutput(t *testing.T, output string, wantWarning, wantCommitLine, silent bool) {
	t.Helper()
	if got := strings.Contains(output, "no tag of their own"); got != wantWarning {
		t.Errorf("module warning: got %v, want %v, output %q", got, wantWarning, output)
	}
	if got := strings.Contains(output, "Committed release changes"); got != wantCommitLine {
		t.Errorf("commit message shown: got %v, output %q", got, output)
	}
	if silent && output != "" {
		t.Errorf("output: got %q, want none", output)
	}
}

// A release without settings must not get a tag with the root settings. The other
// modules are released.
func TestCommitAndTagReleases_NoSettings(t *testing.T) {
	for _, checkOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("module failed %v", checkOnly), func(t *testing.T) {
			t.Chdir(t.TempDir())
			rec := &releaseRecorder{}
			registry, _, _ := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "{module_path}/v"}, rec, nil, "", true)
			releases := read(t, registry, nil, release{version: semver.SemVersion{Major: 1}, path: "api/.version"})
			web := release{version: semver.SemVersion{Major: 2}, path: "web/.version"}
			report := releaseReport{silent: true}
			if checkOnly {
				report.checkOnly = []release{web}
			} else {
				releases = append(releases, web)
			}

			err := commitAndTagReleases(registry, releases, report)

			if err == nil || !strings.Contains(err.Error(), `no tag for "web/.version": its tag settings were not read`) {
				t.Errorf("got error %v, want the missing settings of web", err)
			}
			if len(rec.commits) != 1 || !slices.Equal(rec.tags, []string{"api/v1.0.0"}) {
				t.Errorf("got commits %v and tags %v, want one commit and api/v1.0.0", rec.commits, rec.tags)
			}
		})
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

	reads := map[string]moduleRead{}
	for _, module := range []string{"api", "web", "cli"} {
		reads[module+"/.version"] = moduleRead{tags: settingsOf(t, registry, module+"/.version", nil)}
	}

	err := runPerModulePostBump(t.Context(), []workspace.ExecutionResult{
		result("api", "1.0.1"), result("web", "bad"), failed, result("cli", "1.0.1"),
	}, reads, registry, nil, op, "patch", true, false)

	// The module error must not hide the tag error.
	for _, want := range []string{"1 module(s) had post-bump errors: module web", "failed to create tag cli/v1.0.1"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error: got %v, want %q", err, want)
		}
	}
	if want := []string{"chore(release): 2 tags\n\napi/v1.0.1\ncli/v1.0.1"}; !slices.Equal(rec.commits, want) {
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

	releases := read(t, registry, &config.Config{}, release{version: semver.SemVersion{Major: 1}, path: "api/.version"})

	err := commitAndTagReleases(registry, releases, releaseReport{})

	if err != nil || !slices.Equal(tags, []string{"v1.0.0"}) {
		t.Errorf("got tags %v, error %v; want v1.0.0", tags, err)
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
			}, nil, registry, nil, "patch", tt.skipHooks)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error: got %v, want %q", err, tt.want)
			}
			// The file of the module can be in the commit, so the run needs it.
			if got.path != path || got.version.String() != "1.0.1" {
				t.Errorf("release: got %+v, want version 1.0.1 at %s", got, path)
			}
		})
	}
}

type failingChangelogGenerator struct {
	mockChangelogGenerator
	err error
}

func (f *failingChangelogGenerator) GenerateForVersion(_, _, _ string) error { return f.err }

// A module with a post-bump error has its new version in the commit or not. The
// content decides if a shared tag is correct.
func TestRunPerModulePostBump_SharedTagOfModuleWithError(t *testing.T) {
	result := func(module, oldVersion string) workspace.ExecutionResult {
		return workspace.ExecutionResult{
			Module:     &workspace.Module{Name: module, Path: module + "/.version", RelPath: module + "/.version", Dir: module},
			OldVersion: oldVersion,
			NewVersion: "1.0.1",
			Success:    true,
		}
	}
	rec := &releaseRecorder{}
	registry, _, commitOps := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Annotate: true, Prefix: "v"}, rec, nil, "", true)
	commitOps.CheckCommittedVersionFn = func(_ context.Context, path, _ string) error {
		if path == "web/.version" {
			return errors.New("old version")
		}
		return nil
	}
	op := operations.NewBumpOperation(nil, semver.NewDefaultBumper(), operations.BumpPatch, "", "", false)

	reads := map[string]moduleRead{}
	for _, module := range []string{"api", "web"} {
		reads[module+"/.version"] = moduleRead{tags: settingsOf(t, registry, module+"/.version", nil)}
	}

	err := runPerModulePostBump(t.Context(), []workspace.ExecutionResult{result("api", "1.0.0"), result("web", "bad")}, reads, registry, nil, op, "patch", true, true)

	if err == nil || !strings.Contains(err.Error(), `no tag "v1.0.1"`) {
		t.Errorf("error: got %v, want the shared tag refused", err)
	}
	if len(rec.tags) != 0 {
		t.Errorf("tags: got %v, want none", rec.tags)
	}
}

func TestSyncedFiles(t *testing.T) {
	files := []dependencycheck.FileConfig{{Path: "package.json"}}
	tests := []struct {
		name   string
		config *dependencycheck.Config
		want   []string
	}{
		{name: "no plugin"},
		{name: "disabled", config: &dependencycheck.Config{AutoSync: true, Files: files}},
		{name: "auto-sync off", config: &dependencycheck.Config{Enabled: true, Files: files}},
		{name: "auto-sync on", config: &dependencycheck.Config{Enabled: true, AutoSync: true, Files: files}, want: []string{"package.json"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := plugins.NewPluginRegistry()
			if tt.config != nil {
				if err := registry.RegisterDependencyChecker(dependencycheck.NewDependencyChecker(tt.config)); err != nil {
					t.Fatalf("failed to register dependency checker: %v", err)
				}
			}
			if got := syncedFiles(registry); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// captureStderr returns what fn writes to stderr.
func captureStderr(t *testing.T, fn func()) (string, error) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		return "", err
	}
	stderr := os.Stderr
	os.Stderr = write
	fn()
	os.Stderr = stderr
	if err := write.Close(); err != nil {
		return "", err
	}
	got, err := io.ReadAll(read)
	return string(got), err
}

// A warning must show when the normal output is off.
func TestPrintCommitResult_SilentWarning(t *testing.T) {
	got, err := captureStderr(t, func() { printCommitResult(true, nil, []string{"web"}, true) })
	if err != nil {
		t.Fatalf("captureStderr: %v", err)
	}
	if want := `no tag of their own: "web"`; !strings.Contains(got, want) {
		t.Errorf("stderr: got %q, want %q", got, want)
	}
}

func TestValidateTagAvailable_PreWriteChecks(t *testing.T) {
	stable := semver.SemVersion{Major: 1}
	pre := semver.SemVersion{Major: 1, PreRelease: "rc.1"}
	unmerged := errors.New("unmerged path shared")

	tests := []struct {
		name    string
		version semver.SemVersion
		hidden  bool
		status  error
		want    string
	}{
		{name: "clean", version: stable},
		{name: "hidden file", version: stable, hidden: true, want: "git ignores changes to this file"},
		{name: "unmerged path", version: stable, status: unmerged, want: "unmerged path shared"},
		{name: "pre-release has no check", version: pre, hidden: true, status: unmerged},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry, _, commitOps := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &releaseRecorder{}, nil, "", true)
			commitOps.HidesChangesFn = func(context.Context, string) bool { return tt.hidden }
			commitOps.GetModifiedFilesFn = func(context.Context) ([]string, error) { return nil, tt.status }

			_, err := validateTagAvailable(registry, tt.version, ".version", nil)

			if (err != nil) != (tt.want != "") || (err != nil && !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestTagsToCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	registry, plugin, _ := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &releaseRecorder{}, nil, "", true)
	stable := semver.SemVersion{Major: 1}
	releases := read(t, registry, nil,
		release{version: semver.SemVersion{Major: 1, PreRelease: "rc.1"}, path: "pre/.version"},
		release{version: stable, path: "api/.version"},
	)

	got, err := tagsToCheck(plugin, append(releases, release{version: stable, path: "bad/.version"}), map[string][]*tagmanager.Config{})

	if err == nil || !strings.Contains(err.Error(), "bad/.version") {
		t.Errorf("got error %v, want one for the release without settings", err)
	}
	if len(got) != 1 || got[0].tag != "v1.0.0" || got[0].release.path != "api/.version" {
		t.Errorf("got %+v, want the api release with v1.0.0", got)
	}
}

func TestStageUntagged(t *testing.T) {
	releases := func(names ...string) []release {
		var list []release
		for _, name := range names {
			list = append(list, release{file: name, module: name})
		}
		return list
	}
	_, plugin, commitOps := newReleaseRegistry(t, &tagmanager.Config{}, &releaseRecorder{}, nil, "", true)
	commitOps.HidesChangesFn = func(_ context.Context, path string) bool { return path == "hidden" }
	commitOps.IgnoresFileFn = func(_ context.Context, path string) bool { return path == "ignored" }
	var added []string
	commitOps.StageFilesFn = func(_ context.Context, files ...string) error {
		added = append(added, files...)
		if strings.HasPrefix(files[0], "refused") {
			return errors.New("is in submodule")
		}
		return nil
	}
	sel := releaseSelection{untagged: releases("hidden", "ignored", "pre", "refused-pre")}

	stageUntagged(plugin, &sel, append(releases("failed", "refused-failed"), release{}))

	skipped := []string{
		`The release commit can lack the new version of "hidden": git ignores changes to this file or its link target`,
		`The release commit can lack the new version of "ignored": git ignores this file or its link target`,
	}
	if !slices.Equal(sel.skipped, skipped) {
		t.Errorf("skipped: got %q, want %q", sel.skipped, skipped)
	}

	if want := []string{"failed", "refused-failed", "pre", "refused-pre"}; !slices.Equal(added, want) {
		t.Errorf("git add: got %v, want %v", added, want)
	}
	if want := []string{"refused-failed", "refused-pre"}; !slices.Equal(sel.exclude, want) {
		t.Errorf("excluded: got %v, want %v", sel.exclude, want)
	}
	// A module with an error is in the list of the caller.
	if len(sel.unstaged) != 1 || sel.unstaged[0].cannotCommit().Error() != `cannot commit "refused-pre": is in submodule` {
		t.Errorf("unstaged: got %v", sel.unstaged)
	}
}

func TestCheckUnstaged(t *testing.T) {
	_, plugin, commitOps := newReleaseRegistry(t, &tagmanager.Config{}, &releaseRecorder{}, nil, "", true)
	commitOps.CheckCommittedVersionFn = fakeCommitCheck("old", "absent")
	sel := releaseSelection{}
	for _, name := range []string{"absent", "old", "new"} {
		sel.unstaged = append(sel.unstaged, unstagedRelease{release: release{path: name, file: name, module: name}, err: errors.New("refused")})
	}
	sel.skipped = []string{"skipped"}

	var errs []error
	got, err := captureStderr(t, func() { errs = checkUnstaged(plugin, &sel, true) })
	if err != nil {
		t.Fatalf("captureStderr: %v", err)
	}

	if want := "skipped\nA file is not in the release commit: \"absent\": the commit does not have the file. git add: refused\n"; got != want {
		t.Errorf("stderr: got %q, want %q", got, want)
	}
	if err := errors.Join(errs...); err == nil || err.Error() != `cannot commit "old": refused; old version` {
		t.Errorf("error: got %v", err)
	}
	if want := []string{"old"}; !slices.Equal(sel.dropped, want) {
		t.Errorf("modules: got %v, want %v", sel.dropped, want)
	}
}

// A tag error names the module and the cause of the first failed check.
func TestCommitAndTagReleases_BlockedTagCause(t *testing.T) {
	registry, _, commitOps := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &releaseRecorder{}, nil, "", true)
	commitOps.CheckCommittedVersionFn = func(_ context.Context, path, _ string) error {
		if path == "api/.version" {
			return nil
		}
		return errors.New("git failed for " + path)
	}

	releases := read(t, registry, nil,
		release{version: semver.SemVersion{Major: 1}, path: "api/.version", file: "api/.version"},
		release{version: semver.SemVersion{Major: 1}, path: "web/.version", file: "web/.version"},
		release{version: semver.SemVersion{Major: 1}, path: "cli/.version", file: "cli/.version"},
	)

	err := commitAndTagReleases(registry, releases, releaseReport{silent: true})

	want := `no tag "v1.0.0": the check of module "web/.version" failed: git failed for web/.version`
	if err == nil || strings.Count(err.Error(), want) != 1 {
		t.Errorf("got %v, want one %q", err, want)
	}
}

// "bump auto" stages its version file unless an ignore rule matches it.
func TestCreateTagAfterBump_Stage(t *testing.T) {
	for name, tt := range map[string]struct {
		ignored bool
		want    []string
	}{
		"listed":  {want: []string{"api/.version"}},
		"ignored": {ignored: true},
	} {
		t.Run(name, func(t *testing.T) {
			registry, _, commitOps := newReleaseRegistry(t, &tagmanager.Config{Enabled: true, AutoCreate: true, Prefix: "v"}, &releaseRecorder{}, nil, "", true)
			commitOps.IgnoresFileFn = func(context.Context, string) bool { return tt.ignored }
			var added []string
			commitOps.StageFilesFn = func(_ context.Context, files ...string) error {
				added = append(added, files...)
				return nil
			}
			commitOps.GetModifiedFilesFn = func(context.Context) ([]string, error) { return nil, nil }

			if err := createTagAfterBump(registry, semver.SemVersion{Major: 1}, "auto", "api/.version", settingsOf(t, registry, "api/.version", &config.Config{}), true); err != nil {
				t.Fatalf("createTagAfterBump: %v", err)
			}
			if !slices.Equal(added, tt.want) {
				t.Errorf("git add: got %v, want %v", added, tt.want)
			}
		})
	}
}
