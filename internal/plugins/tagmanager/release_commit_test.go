package tagmanager

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/semver"
)

func TestJoinTemplateData(t *testing.T) {
	api := TemplateData{Version: "1.0.6", Tag: "api/v1.0.6", Prefix: "api/v", ModulePath: "api", Date: "2026-01-02", Major: "1", Minor: "0", Patch: "6", PreRelease: "rc.1", Build: "b1"}
	web := TemplateData{Version: "2.0.6", Tag: "web/v2.0.6", Prefix: "web/v", ModulePath: "web", Date: "2026-01-02", Major: "2", Minor: "0", Patch: "6", PreRelease: "rc.1", Build: "b2"}
	root := TemplateData{Version: "1.0.6", Tag: "v1.0.6"}
	both := TemplateData{Version: "1.0.6, 2.0.6", Tag: "api/v1.0.6, web/v2.0.6", Prefix: "api/v, web/v", ModulePath: "api, web", Date: "2026-01-02", Major: "1, 2", Minor: "0", Patch: "6", PreRelease: "rc.1", Build: "b1, b2"}

	tests := []struct {
		name     string
		releases []TemplateData
		want     TemplateData
	}{
		{"no release", nil, TemplateData{}},
		{"one release", []TemplateData{api}, api},
		{"two releases", []TemplateData{api, web}, both},
		{"equal values that are not adjacent", []TemplateData{api, web, api}, both},
		{"empty prefix and module path", []TemplateData{root, {Version: "1.0.6", Tag: "1.0.6"}}, TemplateData{Version: "1.0.6", Tag: "v1.0.6, 1.0.6"}},
		{"empty value is not joined", []TemplateData{root, api}, TemplateData{Version: "1.0.6", Tag: "v1.0.6, api/v1.0.6", Prefix: "api/v", ModulePath: "api", Date: "2026-01-02", Major: "1", Minor: "0", Patch: "6", PreRelease: "rc.1", Build: "b1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := JoinTemplateData(tt.releases); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTagManagerPlugin_CommitChanges_Releases(t *testing.T) {
	releases := []TemplateData{
		NewTemplateData(semver.SemVersion{Major: 1, Patch: 6}, "api/v", "api"),
		NewTemplateData(semver.SemVersion{Major: 2, Patch: 6}, "web/v", "web"),
	}
	checkErr := errors.New("index is broken")

	tests := []struct {
		name          string
		template      string
		modified      []string
		nothingStaged bool
		checkErr      error
		wantStaged    []string
		wantMessage   string // empty: no commit
	}{
		{
			name: "default template", modified: []string{"web/.version", "api/.version"},
			wantStaged: []string{"api/.version", "web/.version"}, wantMessage: "chore(release): 2 tags\n\napi/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "custom template", template: "release {module_path} {version}", modified: []string{"api/.version"},
			wantStaged: []string{"api/.version"}, wantMessage: "release api, web 1.0.6, 2.0.6",
		},
		{name: "files are fully staged", wantMessage: "chore(release): 2 tags\n\napi/v1.0.6\nweb/v2.0.6"},
		{
			name: "default template set by the loader", template: "chore(release): {tag}",
			wantMessage: "chore(release): 2 tags\n\napi/v1.0.6\nweb/v2.0.6",
		},
		{name: "nothing staged", modified: []string{"api/.version"}, nothingStaged: true, wantStaged: []string{"api/.version"}},
		{name: "staged check fails", checkErr: checkErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var staged []string
			var message string
			plugin := NewTagManagerWithOps(&Config{CommitMessageTemplate: tt.template}, &MockGitTagOperations{}, &MockGitCommitOperations{
				GetModifiedFilesFn: func(context.Context) ([]string, error) { return tt.modified, nil },
				StageFilesFn: func(_ context.Context, files ...string) error {
					staged = append(staged, files...)
					return nil
				},
				HasStagedChangesFn: func(context.Context) (bool, error) { return !tt.nothingStaged, tt.checkErr },
				CommitFn: func(_ context.Context, msg string) error {
					message = msg
					return nil
				},
			})

			committed, err := plugin.CommitChanges(releases, nil)

			if !errors.Is(err, tt.checkErr) {
				t.Errorf("error: got %v, want %v", err, tt.checkErr)
			}
			if committed != (tt.wantMessage != "") {
				t.Errorf("committed: got %v, want %v", committed, tt.wantMessage != "")
			}
			if message != tt.wantMessage {
				t.Errorf("message: got %q, want %q", message, tt.wantMessage)
			}
			slices.Sort(staged)
			if !slices.Equal(staged, tt.wantStaged) {
				t.Errorf("staged: got %v, want %v", staged, tt.wantStaged)
			}
		})
	}
}

func TestTagManagerPlugin_CommitChanges_SharedTag(t *testing.T) {
	var message string
	plugin := NewTagManagerWithOps(&Config{}, &MockGitTagOperations{}, &MockGitCommitOperations{
		CommitFn: func(_ context.Context, msg string) error {
			message = msg
			return nil
		},
	})
	shared := NewTemplateData(semver.SemVersion{Major: 1}, "v", "api")

	if _, err := plugin.CommitChanges([]TemplateData{shared, shared}, nil); err != nil {
		t.Fatalf("CommitChanges: %v", err)
	}
	if want := "chore(release): v1.0.0"; message != want {
		t.Errorf("message: got %q, want %q", message, want)
	}
}

func TestTagManagerPlugin_CheckUnmerged(t *testing.T) {
	statusErr := errors.New("unmerged path a")
	plugin := NewTagManagerWithOps(&Config{}, &MockGitTagOperations{}, &MockGitCommitOperations{
		GetModifiedFilesFn: func(context.Context) ([]string, error) { return nil, statusErr },
	})

	if err := plugin.CheckUnmerged(); !errors.Is(err, statusErr) {
		t.Errorf("got %v, want %v", err, statusErr)
	}
}

// fakeRepo answers for a repository in a temporary directory that has one file.
func fakeRepo(t *testing.T, scripts map[string]string, calls *[][]string) (*OSGitCommitOperations, string) {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll("a[1]", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile("a[1]/.version", []byte("1.0.0\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return createTestGitCommitOps(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		*calls = append(*calls, args)
		key := args[0]
		if key == "check-ignore" && !slices.Contains(args, "--no-index") {
			key = "check-ignore with the index"
		}
		if script, ok := scripts[key]; ok {
			return exec.CommandContext(ctx, "sh", "-c", script)
		}
		if args[0] == "rev-parse" {
			return exec.CommandContext(ctx, "printf", `%s\n`, root)
		}
		return exec.CommandContext(ctx, "true")
	}), filepath.Join(root, "a[1]", ".version")
}

func TestOSGitCommitOperations_IgnoresFile(t *testing.T) {
	for name, tt := range map[string]struct {
		scripts map[string]string
		want    bool
	}{
		"ignored":        {scripts: map[string]string{"check-ignore": "exit 0"}, want: true},
		"not ignored":    {scripts: map[string]string{"check-ignore": "exit 1"}},
		"git error":      {scripts: map[string]string{"check-ignore": "exit 128"}},
		"in a submodule": {scripts: map[string]string{"check-ignore": "exit 0", "check-ignore with the index": "exit 128"}},
		// With the index, a tracked file can match the path as a pattern.
		"pattern of a tracked file": {scripts: map[string]string{"check-ignore": "exit 0", "check-ignore with the index": "exit 1"}, want: true},
		"tracked":                   {scripts: map[string]string{"ls-files": "printf 'H a[1]/.version\\0'", "check-ignore": "exit 0"}},
		"no repository":             {scripts: map[string]string{"rev-parse": "exit 128", "check-ignore": "exit 0"}},
	} {
		t.Run(name, func(t *testing.T) {
			var calls [][]string
			ops, path := fakeRepo(t, tt.scripts, &calls)

			if got := ops.IgnoresFile(t.Context(), "a[1]/.version"); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if i := slices.IndexFunc(calls, func(c []string) bool { return c[0] == "check-ignore" }); i >= 0 {
				if want := []string{"check-ignore", "-q", "--no-index", "--", path}; !slices.Equal(calls[i], want) {
					t.Errorf("args: got %v, want %v", calls[i], want)
				}
			}
		})
	}
}

func TestOSGitCommitOperations_HasStagedChanges(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		want    bool
		wantErr string
	}{
		{name: "nothing staged", script: "exit 0"},
		{name: "staged changes", script: "exit 1", want: true},
		{name: "git fails", script: "echo 'fatal: bad index' >&2; exit 128", wantErr: "fatal: bad index"},
		{name: "git fails without output", script: "exit 2", wantErr: "git diff failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			ops := createTestGitCommitOps(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				gotArgs = args
				return exec.CommandContext(ctx, "sh", "-c", tt.script)
			})

			got, err := ops.HasStagedChanges(t.Context())

			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error: got %v, want %q", err, tt.wantErr)
			}
			if want := []string{"diff", "--cached", "--quiet"}; !slices.Equal(gotArgs, want) {
				t.Errorf("args: got %v, want %v", gotArgs, want)
			}
		})
	}
}

func TestOSGitCommitOperations_Commit_ErrorOutput(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"stderr", "echo out; echo err >&2; exit 1", "err: exit status 1"},
		{"stdout only", "echo 'nothing to commit'; exit 1", "nothing to commit: exit status 1"},
		{"no output", "exit 1", "git commit failed: exit status 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops := createTestGitCommitOps(func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
				return exec.CommandContext(ctx, "sh", "-c", tt.script)
			})

			err := ops.Commit(t.Context(), "msg")
			if err == nil || err.Error() != tt.want {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestOSGitCommitOperations_HidesChanges(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   bool
	}{
		{name: "normal entry", script: "printf 'H a[1]/.version\\0'"},
		{name: "assume unchanged", script: "printf 'h a[1]/.version\\0'", want: true},
		{name: "skip worktree", script: "printf 'S a[1]/.version\\0'", want: true},
		{name: "untracked", script: "true"},
		{name: "git error", script: "printf 'h a[1]/.version\\0'; exit 128"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls [][]string
			ops, _ := fakeRepo(t, map[string]string{"ls-files": tt.script}, &calls)

			if got := ops.HidesChanges(t.Context(), "a[1]/.version"); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			want := []string{"ls-files", "-v", "-z", "--full-name", "--", ":(top,literal)a[1]/.version"}
			if len(calls) < 2 || !slices.Equal(calls[1], want) {
				t.Errorf("args: got %v, want %v", calls, want)
			}
		})
	}
}

func TestTagManagerPlugin_FileChecks(t *testing.T) {
	is := func(want string) func(context.Context, string) bool {
		return func(_ context.Context, path string) bool { return path == want }
	}
	plugin := NewTagManagerWithOps(&Config{}, &MockGitTagOperations{}, &MockGitCommitOperations{
		HidesChangesFn: is("hidden"),
		IgnoresFileFn:  is("ignored"),
	})

	for _, path := range []string{"hidden", "ignored"} {
		if got := plugin.HidesChanges(path); got != (path == "hidden") {
			t.Errorf("HidesChanges(%s): got %v", path, got)
		}
		if got := plugin.IgnoresFile(path); got != (path == "ignored") {
			t.Errorf("IgnoresFile(%s): got %v", path, got)
		}
	}
}

// A run asks about the same files for each module.
func TestTagManagerPlugin_HidesChanges_AsksGitOneTime(t *testing.T) {
	calls := map[string]int{}
	plugin := NewTagManagerWithOps(&Config{}, &MockGitTagOperations{}, &MockGitCommitOperations{
		HidesChangesFn: func(_ context.Context, path string) bool {
			calls[path]++
			return path == "hidden"
		},
	})

	for range 3 {
		if !plugin.HidesChanges("hidden") || plugin.HidesChanges("shown") {
			t.Fatal("got a wrong answer for a path")
		}
	}

	if want := map[string]int{"hidden": 1, "shown": 1}; !maps.Equal(calls, want) {
		t.Errorf("git calls: got %v, want %v", calls, want)
	}
}

func TestOSGitCommitOperations_CheckCommittedVersion(t *testing.T) {
	dir := t.TempDir()
	initReleaseRepo(t, dir)
	t.Chdir(dir)

	rows := []struct {
		name    string
		path    string
		version string
		wantErr string
	}{
		{name: "version in the commit", path: ".version", version: "1.0.0"},
		{name: "old version in the commit", path: ".version", version: "1.0.1", wantErr: `the commit has version "1.0.0" in ".version"`},
		{name: "link to a tracked file", path: "tracked-link", version: "1.0.0"},
		{name: "link to an untracked file", path: "untracked-link", version: "1.0.0", wantErr: `"new": the commit does not have the file`},
		{name: "no file", path: "missing", version: "1.0.0", wantErr: `failed to resolve "missing"`},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			err := NewOSGitCommitOperations().CheckCommittedVersion(t.Context(), tt.path, tt.version)
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error: got %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestTagManagerPlugin_ReleaseFileCalls(t *testing.T) {
	var staged []string
	var checked string
	plugin := NewTagManagerWithOps(&Config{}, &MockGitTagOperations{}, &MockGitCommitOperations{
		StageFilesFn: func(_ context.Context, files ...string) error {
			staged = files
			return nil
		},
		CheckCommittedVersionFn: func(_ context.Context, path, version string) error {
			checked = path + " " + version
			return nil
		},
	})

	if err := plugin.StageFile("a/.version"); err != nil || !slices.Equal(staged, []string{"a/.version"}) {
		t.Errorf("StageFile: got %v, %v", staged, err)
	}
	if err := plugin.CheckCommittedVersion("a/.version", semver.SemVersion{Major: 1}); err != nil || checked != "a/.version 1.0.0" {
		t.Errorf("CheckCommittedVersion: got %q, %v", checked, err)
	}
	if err := (&MockGitCommitOperations{}).CheckCommittedVersion(t.Context(), "a", "1"); err != nil {
		t.Errorf("mock default: got %v", err)
	}
}

// initReleaseRepo makes a repository with .version and two symbolic links.
func initReleaseRepo(t *testing.T, dir string) {
	t.Helper()
	for name, target := range map[string]string{"tracked-link": ".version", "untracked-link": "new"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("1.0.0\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	write(".version")
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", ".version"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "init", "--no-verify"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write("new")
}
