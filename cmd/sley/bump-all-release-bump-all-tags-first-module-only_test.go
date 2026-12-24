//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One run of "bump --all" must make one release commit that has all modules,
// and each module must get its tag on that commit.
func TestRegression_BumpAllRelease(t *testing.T) {
	const tagManager = "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n"
	const workspaceCfg = "workspace:\n  discovery:\n    enabled: true\n  versioning: "
	const independent = tagManager + "    prefix: \"{module_path}/v\"\n" + workspaceCfg + "independent\n"

	rows := []struct {
		name      string
		config    string
		web       string
		bumped    [2]string // versions of api and web before the bump
		untracked bool
		args      []string
		files     string
		subject   string
		body      string
		tags      string
	}{
		{
			name: "two modules", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			files:   "api/.version\nweb/.version",
			subject: "chore(release): 2 tags",
			body:    "api/v1.0.6\nweb/v2.0.6",
			tags:    "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "parallel", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			args:    []string{"--parallel"},
			files:   "api/.version\nweb/.version",
			subject: "chore(release): 2 tags",
			body:    "api/v1.0.6\nweb/v2.0.6",
			tags:    "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "untracked modules", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			untracked: true,
			files:     "api/.sley.yaml\napi/.version\nweb/.sley.yaml\nweb/.version",
			subject:   "chore(release): 2 tags",
			body:      "api/v1.0.6\nweb/v2.0.6",
			tags:      "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "versioned changelog",
			config: tagManager + "    prefix: \"{module_path}/v\"\n" +
				"  changelog-generator:\n    enabled: true\n    mode: versioned\n" + workspaceCfg + "independent\n",
			web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			files:   ".changes/api/v1.0.6.md\n.changes/web/v2.0.6.md\napi/.version\nweb/.version",
			subject: "chore(release): 2 tags",
			body:    "api/v1.0.6\nweb/v2.0.6",
			tags:    "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "coordinated", config: tagManager + "    prefix: v\n" + workspaceCfg + "coordinated\n",
			web: "1.0.5", bumped: [2]string{"1.0.5", "1.0.5"},
			files:   "api/.version\nweb/.version",
			subject: "chore(release): v1.0.6",
			tags:    "v1.0.6",
		},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write := func(name, content string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("failed to create directory for %s: %v", name, err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("failed to write %s: %v", name, err)
				}
			}

			gitOutput(t, dir, "init", "-q")
			for _, kv := range [][2]string{
				{"user.name", "test"}, {"user.email", "test@example.com"},
				{"commit.gpgsign", "false"}, {"tag.gpgsign", "false"}, {"core.hooksPath", ".git/hooks"},
			} {
				gitOutput(t, dir, "config", kv[0], kv[1])
			}
			write(".sley.yaml", tt.config)
			gitOutput(t, dir, "add", "-A")
			gitOutput(t, dir, "commit", "-qm", "init")

			write("api/.version", "1.0.0\n")
			write("api/.sley.yaml", "path: .version\n")
			write("web/.version", tt.web+"\n")
			write("web/.sley.yaml", "path: .version\n")
			if !tt.untracked {
				gitOutput(t, dir, "add", "-A")
				gitOutput(t, dir, "commit", "-qm", "feat: add modules")
			}
			write("api/.version", tt.bumped[0]+"\n")
			write("web/.version", tt.bumped[1]+"\n")
			if !tt.untracked {
				gitOutput(t, dir, "add", "-A")
			}
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, append([]string{"bump", "patch", "--all"}, tt.args...)...)
			if err != nil {
				t.Errorf("bump failed: %v, output: %s", err, out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"new commits", gitOutput(t, dir, "rev-list", "--count", base+"..HEAD"), "1"},
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), tt.files},
				{"subject", gitOutput(t, dir, "log", "-1", "--format=%s"), tt.subject},
				{"body", gitOutput(t, dir, "log", "-1", "--format=%b"), tt.body},
				{"tags on HEAD", gitOutput(t, dir, "tag", "--points-at", "HEAD"), tt.tags},
				{"status", gitOutput(t, dir, "status", "--porcelain"), ""},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// A bump that leaves every file equal to HEAD has nothing to commit. The tags
// must go on the current commit.
func TestRegression_BumpAllRelease_NothingToCommit(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"{module_path}/v\"\n" +
			"workspace:\n  discovery:\n    enabled: true\n  versioning: independent\n",
		"api/.version":   "1.1.0-rc.1\n",
		"api/.sley.yaml": "path: .version\n",
		"web/.version":   "1.1.0-rc.1\n",
		"web/.sley.yaml": "path: .version\n",
	})
	writeBoth := func(version string) {
		t.Helper()
		for _, module := range []string{"api", "web"} {
			if err := os.WriteFile(filepath.Join(dir, module, ".version"), []byte(version+"\n"), 0o644); err != nil {
				t.Fatalf("failed to write the version of %s: %v", module, err)
			}
		}
	}
	writeBoth("1.1.0")
	gitOutput(t, dir, "commit", "-qam", "release")
	writeBoth("1.1.0-rc.1")
	head := gitOutput(t, dir, "rev-parse", "HEAD")

	out, err := runSley(t, dir, "bump", "release", "--all")
	if err != nil {
		t.Fatalf("bump failed: %v, output: %s", err, out)
	}
	if strings.Contains(out, "Committed release changes") {
		t.Errorf("got output %q, want no commit message", out)
	}
	if got := gitOutput(t, dir, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD: got %s, want %s", got, head)
	}
	if got, want := gitOutput(t, dir, "tag", "--points-at", "HEAD"), "api/v1.1.0\nweb/v1.1.0"; got != want {
		t.Errorf("tags on HEAD: got %q, want %q", got, want)
	}
}

// git refuses a partial commit during a merge. The release commit must end the
// merge and get all tags.
func TestRegression_BumpAllRelease_MergeInProgress(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"{module_path}/v\"\n" +
			"workspace:\n  discovery:\n    enabled: true\n  versioning: independent\n",
		"api/.version":   "1.0.0\n",
		"api/.sley.yaml": "path: .version\n",
		"web/.version":   "2.0.0\n",
		"web/.sley.yaml": "path: .version\n",
	})
	commitFile := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
		gitOutput(t, dir, "add", "--", name)
		gitOutput(t, dir, "commit", "-qm", "add "+name)
	}
	gitOutput(t, dir, "checkout", "-qb", "other")
	commitFile("theirs")
	gitOutput(t, dir, "checkout", "-q", "-")
	commitFile("ours")
	gitOutput(t, dir, "merge", "--no-commit", "--no-ff", "other")
	parents := gitOutput(t, dir, "rev-parse", "HEAD", "other")

	out, err := runSley(t, dir, "bump", "patch", "--all")
	if err != nil {
		t.Fatalf("bump failed: %v, output: %s", err, out)
	}
	for _, check := range []struct{ what, got, want string }{
		{"parents of HEAD", gitOutput(t, dir, "rev-parse", "HEAD^1", "HEAD^2"), parents},
		{"tags on HEAD", gitOutput(t, dir, "tag", "--points-at", "HEAD"), "api/v1.0.1\nweb/v2.0.1"},
		{"status", gitOutput(t, dir, "status", "--porcelain"), ""},
	} {
		if check.got != check.want {
			t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
		}
	}
}

const releaseWorkspaceCfg = "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"{module_path}/v\"\n" +
	"workspace:\n  discovery:\n    enabled: true\n  versioning: independent\n"

func releaseWorkspaceFiles() map[string]string {
	return map[string]string{
		".sley.yaml":     releaseWorkspaceCfg,
		"api/.version":   "1.0.0\n",
		"api/.sley.yaml": "path: .version\n",
		"web/.version":   "2.0.0\n",
		"web/.sley.yaml": "path: .version\n",
	}
}

// writeRepoFile writes one file of a test repository.
func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("failed to create directory for %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("failed to write %s: %v", name, err)
	}
}

// repoState is all that a refused bump must not change.
func repoState(t *testing.T, dir string, files ...string) string {
	t.Helper()
	state := []string{gitOutput(t, dir, "rev-parse", "HEAD"), gitOutput(t, dir, "tag", "--list")}
	for _, name := range files {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("failed to read %s: %v", name, err)
		}
		state = append(state, name+"="+string(content))
	}
	return strings.Join(state, "\n")
}

// writeHookExtension makes an extension and returns the config that runs it.
func writeHookExtension(t *testing.T, hook, script string) string {
	t.Helper()
	ext := t.TempDir()
	writeRepoFile(t, ext, "extension.yaml", "name: ext\nversion: 1.0.0\ndescription: d\nauthor: a\n"+
		"repository: https://github.com/test/test\nentry: hook.sh\nhooks: ["+hook+"]\n")
	writeRepoFile(t, ext, "hook.sh", "#!/bin/sh\n"+script)
	return "extensions:\n  - name: ext\n    path: \"" + ext + "\"\n    enabled: true\n"
}

// git does not show the change of a file with one of these bits. A tag on a
// commit with the old version is wrong, so the run stops before the first write.
func TestRegression_BumpAllRelease_HiddenVersionFile(t *testing.T) {
	const rootCfg = "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n"
	const sync = "  dependency-check:\n    enabled: true\n    auto-sync: true\n    files:\n" +
		"      - {path: package.json, field: version, format: json}\n"
	rootFiles := map[string]string{".sley.yaml": rootCfg, ".version": "1.0.0\n"}
	coordinated := releaseWorkspaceFiles()
	coordinated[".sley.yaml"] = rootCfg + "    prefix: v\nworkspace:\n  discovery:\n    enabled: true\n  versioning: coordinated\n"
	coordinated["web/.version"] = "1.0.0\n"

	rows := []struct {
		name   string
		files  map[string]string
		hidden string
		bit    string
		args   []string
	}{
		{name: "assume unchanged in a run with many modules", bit: "--assume-unchanged", args: []string{"patch", "--all"}},
		{name: "skip worktree in a run with many modules", bit: "--skip-worktree", args: []string{"patch", "--all"}},
		{name: "one selected module", args: []string{"patch", "--module", "web"}},
		{name: "equal versions with one tag", files: coordinated, args: []string{"patch", "--all"}},
		{name: "root module", files: rootFiles, hidden: ".version", args: []string{"patch"}},
		{name: "bump auto", files: rootFiles, hidden: ".version", args: []string{"auto"}},
		{
			name: "dependency file", hidden: "package.json", args: []string{"patch"},
			files: map[string]string{".sley.yaml": rootCfg + sync, ".version": "1.0.0\n", "package.json": "{\"version\": \"1.0.0\"}\n"},
		},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.files == nil {
				tt.files = releaseWorkspaceFiles()
			}
			if tt.hidden == "" {
				tt.hidden = "web/.version"
			}
			if tt.bit == "" {
				tt.bit = "--assume-unchanged"
			}
			initTagPrefixRepo(t, dir, tt.files)
			gitOutput(t, dir, "update-index", tt.bit, tt.hidden)
			var names []string
			for name := range tt.files {
				names = append(names, name)
			}
			slices.Sort(names)
			before := repoState(t, dir, names...)

			out, err := runSley(t, dir, append([]string{"bump"}, tt.args...)...)
			if err == nil || !strings.Contains(fmt.Sprint(out, err), "git ignores changes to") {
				t.Errorf("got error %v, output %q, want the hidden file", err, out)
			}
			if got := repoState(t, dir, names...); got != before {
				t.Errorf("state changed: got %q, want %q", got, before)
			}
		})
	}
}

// The bit is on the target of a tracked symbolic link.
func TestRegression_BumpAllRelease_HiddenSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n",
		"real":       "1.0.0\n",
	})
	if err := os.Symlink("real", filepath.Join(dir, ".version")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	gitOutput(t, dir, "add", "-A")
	gitOutput(t, dir, "commit", "-qm", "link")
	gitOutput(t, dir, "update-index", "--assume-unchanged", "real")
	before := repoState(t, dir, "real")

	out, err := runSley(t, dir, "bump", "patch")
	if err == nil || !strings.Contains(fmt.Sprint(out, err), "git ignores changes to") {
		t.Errorf("got error %v, output %q, want the hidden file", err, out)
	}
	if got := repoState(t, dir, "real"); got != before {
		t.Errorf("state changed: got %q, want %q", got, before)
	}
}

// A refused bump must not keep the version that a pre-bump hook set.
func TestRegression_BumpAllRelease_HiddenFileRestoresHookVersion(t *testing.T) {
	dir := t.TempDir()
	cfg := "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n" +
		"  dependency-check:\n    enabled: true\n    auto-sync: true\n    files:\n" +
		"      - {path: package.json, field: version, format: json}\n" +
		writeHookExtension(t, "pre-bump", "echo 1.5.0 > '"+dir+"/.version'\necho '{\"success\": true}'\n")
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": cfg, ".version": "1.0.0\n", "package.json": "{\"version\": \"1.0.0\"}\n",
	})
	gitOutput(t, dir, "update-index", "--assume-unchanged", "package.json")
	before := repoState(t, dir, ".version", "package.json")

	out, err := runSley(t, dir, "bump", "auto")
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	// Without this line, the test also passes when the hook does not run.
	if !strings.Contains(fmt.Sprint(out, err), "Restored") {
		t.Errorf("got output %q, want the restored hook version", out)
	}
	if got := repoState(t, dir, ".version", "package.json"); got != before {
		t.Errorf("state changed: got %q, want %q", got, before)
	}
}

// git cannot commit the version of an ignored file. That module gets no tag and
// an error. The other modules get their release.
func TestRegression_BumpAllRelease_IgnoredVersionFile(t *testing.T) {
	coordinatedCfg := strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	rows := []struct {
		name    string
		config  string
		tracked bool
		wantErr bool
		files   string
		tags    string
	}{
		{name: "own tags", config: releaseWorkspaceCfg, wantErr: true, files: "api/.version", tags: "api/v1.0.1"},
		{name: "one shared tag", config: coordinatedCfg, wantErr: true, files: "api/.version", tags: "v1.0.1"},
		{name: "tracked file that matches .gitignore", config: releaseWorkspaceCfg, tracked: true, files: "api/.version\nweb/.version", tags: "api/v1.0.1\nweb/v1.0.1"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files[".sley.yaml"] = tt.config
			files["web/.version"] = "1.0.0\n"
			initTagPrefixRepo(t, dir, files)
			if !tt.tracked {
				gitOutput(t, dir, "rm", "-q", "--cached", "web/.version")
			}
			writeRepoFile(t, dir, ".gitignore", "web/.version\n")
			gitOutput(t, dir, "add", ".gitignore")
			gitOutput(t, dir, "commit", "-qm", "ignore")

			out, err := runSley(t, dir, "bump", "patch", "--all")
			if (err != nil) != tt.wantErr {
				t.Errorf("error: got %v, output: %s", err, out)
			}
			if tt.wantErr {
				for _, want := range []string{"git ignores this file", "no tag of their own: \"web\""} {
					if !strings.Contains(fmt.Sprint(out, err), want) {
						t.Errorf("got output %q, want %q", out, want)
					}
				}
			}
			for _, check := range []struct{ what, got, want string }{
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), tt.files},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// git add takes a file with conflict markers. The run stops before the first write.
func TestRegression_BumpAllRelease_UnmergedFile(t *testing.T) {
	rows := []struct {
		name string
		args []string
	}{
		{name: "all modules", args: []string{"--all"}},
		{name: "one module", args: []string{"--module", "api"}},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files["shared"] = "base\n"
			initTagPrefixRepo(t, dir, files)
			commit := func(content string) {
				t.Helper()
				writeRepoFile(t, dir, "shared", content)
				gitOutput(t, dir, "commit", "-qam", content)
			}
			gitOutput(t, dir, "checkout", "-qb", "other")
			commit("theirs\n")
			gitOutput(t, dir, "checkout", "-q", "-")
			commit("ours\n")
			merge := exec.Command("git", "merge", "other")
			merge.Dir = dir
			if out, err := merge.CombinedOutput(); err == nil {
				t.Fatalf("got a clean merge, want a conflict: %s", out)
			}
			before := repoState(t, dir, "api/.version", "web/.version", "shared")

			out, err := runSley(t, dir, append([]string{"bump", "patch"}, tt.args...)...)
			if err == nil || !strings.Contains(fmt.Sprint(out, err), "unmerged") {
				t.Errorf("got error %v, output %q, want the unmerged file", err, out)
			}
			if got := repoState(t, dir, "api/.version", "web/.version", "shared"); got != before {
				t.Errorf("state changed: got %q, want %q", got, before)
			}
		})
	}
}

// With tag-prereleases off, a pre-release gets no commit and no tag. No check
// for a tag applies to it.
func TestRegression_BumpAllRelease_Prerelease(t *testing.T) {
	const enabled = "    tag-prereleases: true\n"
	withTags := strings.Replace(releaseWorkspaceCfg, "    auto-create: true\n", "    auto-create: true\n"+enabled, 1)
	webOn := "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"{module_path}/v\"\n" + enabled

	rows := []struct {
		name    string
		config  string
		webCfg  string
		hidden  bool
		commits string
		tags    string
	}{
		{name: "off", config: releaseWorkspaceCfg, commits: "0"},
		{name: "off with a hidden file", config: releaseWorkspaceCfg, hidden: true, commits: "0"},
		{name: "on", config: withTags, commits: "1", tags: "api/v1.0.1-rc.1\nweb/v2.0.1-rc.1"},
		{name: "on for one module", config: releaseWorkspaceCfg, webCfg: webOn, commits: "1", tags: "web/v2.0.1-rc.1"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files[".sley.yaml"] = tt.config
			if tt.webCfg != "" {
				files["web/.sley.yaml"] = tt.webCfg
			}
			initTagPrefixRepo(t, dir, files)
			if tt.hidden {
				gitOutput(t, dir, "update-index", "--assume-unchanged", "web/.version")
			}
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, "bump", "patch", "--all", "--pre", "rc.1")
			if err != nil {
				t.Errorf("bump failed: %v, output: %s", err, out)
			}
			if got := strings.Contains(out, noPrereleaseLine); got != (tt.commits == "0") {
				t.Errorf("pre-release line shown: got %v, output %q", got, out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"new commits", gitOutput(t, dir, "rev-list", "--count", base+"..HEAD"), tt.commits},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// Only the final release of a chain of pre-releases gets a commit and a tag.
func TestRegression_BumpAllRelease_PrereleaseChain(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n",
		".version":   "1.0.0\n",
	})

	for _, args := range [][]string{{"patch", "--pre", "rc.1"}, {"pre"}, {"release"}} {
		if out, err := runSley(t, dir, append([]string{"bump"}, args...)...); err != nil {
			t.Fatalf("bump %v failed: %v, output: %s", args, err, out)
		}
	}

	for _, check := range []struct{ what, got, want string }{
		{"commits", gitOutput(t, dir, "rev-list", "--count", "HEAD"), "2"},
		{"tags", gitOutput(t, dir, "tag", "--list"), "v1.0.1"},
	} {
		if check.got != check.want {
			t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
		}
	}
}

// The commit and tag lines must not follow the JSON results, and --quiet must
// not show them.
func TestRegression_BumpAllRelease_MachineOutput(t *testing.T) {
	for _, flag := range []string{"--format=json", "--quiet"} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, releaseWorkspaceFiles())

			cmd := exec.Command(binaryPath, "bump", "patch", "--all", flag)
			cmd.Dir = dir
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("bump failed: %v, output: %s", err, out)
			}
			if flag == "--format=json" && !json.Valid(out) {
				t.Errorf("stdout is not JSON: %q", out)
			}
			for _, line := range []string{"Committed release changes", "Created tag"} {
				if strings.Contains(string(out), line) {
					t.Errorf("got %q in %q", line, out)
				}
			}
			if got, want := gitOutput(t, dir, "tag", "--list"), "api/v1.0.1\nweb/v2.0.1"; got != want {
				t.Errorf("tags: got %q, want %q", got, want)
			}
		})
	}
}

// The release commit takes all modified files, also those of a module that
// failed. The output must say so.
func TestRegression_BumpAllRelease_ModuleWithError(t *testing.T) {
	ext, dir := t.TempDir(), t.TempDir()
	for name, content := range map[string]string{
		"extension.yaml": "name: ext\nversion: 1.0.0\ndescription: d\nauthor: a\n" +
			"repository: https://github.com/test/test\nentry: hook.sh\nhooks: [post-bump]\n",
		"hook.sh": "#!/bin/sh\ncase \"$(cat)\" in\n*web*) echo partial > '" + dir + "/web/partial'; echo '{\"success\": false, \"message\": \"boom\"}' ;;\n" +
			"*) echo '{\"success\": true}' ;;\nesac\n",
	} {
		if err := os.WriteFile(filepath.Join(ext, name), []byte(content), 0o755); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
	}
	files := releaseWorkspaceFiles()
	files[".sley.yaml"] += "extensions:\n  - name: ext\n    path: \"" + ext + "\"\n    enabled: true\n"
	initTagPrefixRepo(t, dir, files)

	// The warning goes to stderr: stdout has the JSON results. Extension hooks
	// also print on stdout, after the results.
	cmd := exec.Command(binaryPath, "bump", "patch", "--all", "--format=json")
	cmd.Dir = dir
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := stderr.String()
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	for _, line := range []string{"no tag of their own", "Created tag"} {
		if strings.Contains(stdout.String(), line) {
			t.Errorf("got %q in %q", line, stdout.String())
		}
	}
	if want := "no tag of their own: \"web\". The release commit can include their files"; !strings.Contains(out, want) {
		t.Errorf("got output %q, want %q", out, want)
	}
	for _, check := range []struct{ what, got, want string }{
		{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), "api/.version\nweb/.version\nweb/partial"},
		{"tags", gitOutput(t, dir, "tag", "--list"), "api/v1.0.1"},
	} {
		if check.got != check.want {
			t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
		}
	}
}

// --quiet and --format=json also apply to a bump of one module.
func TestRegression_BumpAllRelease_QuietSingleModule(t *testing.T) {
	for _, args := range [][]string{{"patch", "--quiet"}, {"patch", "--format=json"}, {"auto", "--quiet"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n",
				".version":   "1.0.0\n",
			})

			out, err := runSley(t, dir, append([]string{"bump"}, args...)...)
			if err != nil {
				t.Fatalf("bump failed: %v, output: %s", err, out)
			}
			for _, line := range []string{"Committed release changes", "Created tag"} {
				if strings.Contains(out, line) {
					t.Errorf("got %q in %q", line, out)
				}
			}
			if got, want := gitOutput(t, dir, "tag", "--list"), "v1.0.1"; got != want {
				t.Errorf("tags: got %q, want %q", got, want)
			}
		})
	}
}

const noPrereleaseLine = "No commit and no tag for a pre-release"

func TestRegression_BumpAllRelease_PrereleaseMachineOutput(t *testing.T) {
	for _, flag := range []string{"--quiet", "--format=json"} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n",
				".version":   "1.0.0\n",
			})

			out, err := runSley(t, dir, "bump", "patch", "--pre", "rc.1", flag)
			if err != nil {
				t.Errorf("bump failed: %v, output: %s", err, out)
			}
			if strings.Contains(out, noPrereleaseLine) {
				t.Errorf("got output %q, want no pre-release line", out)
			}
		})
	}
}

// git add refuses a file in a submodule. Only that module loses its release.
func TestRegression_BumpAllRelease_SubmoduleVersionFile(t *testing.T) {
	coordinated := strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	rows := []struct {
		name, config, web, lib, files, tags string
	}{
		{name: "own tags", config: releaseWorkspaceCfg, web: "2.0.0", lib: "3.0.0", files: "api/.version\nweb/.version", tags: "api/v1.0.1\nweb/v2.0.1"},
		// The commit has no old version of the submodule file.
		{name: "shared tag", config: coordinated, web: "1.0.0", lib: "1.0.0", files: "api/.version\nweb/.version", tags: "v1.0.1"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files[".sley.yaml"] = tt.config
			files["web/.version"] = tt.web + "\n"
			initTagPrefixRepo(t, dir, files)
			sub := filepath.Join(dir, "libs", "lib")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			initTagPrefixRepo(t, sub, map[string]string{".version": tt.lib + "\n"})
			gitOutput(t, dir, "add", "libs/lib")
			gitOutput(t, dir, "commit", "-qm", "submodule")
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, "bump", "patch", "--all")
			if err == nil || !strings.Contains(fmt.Sprint(out, err), "submodule") {
				t.Errorf("got error %v, output %q, want the submodule file", err, out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"new commits", gitOutput(t, dir, "rev-list", "--count", base+"..HEAD"), "1"},
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), tt.files},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// The commit has the link, not its target. A tag needs the version in the commit.
func TestRegression_BumpAllRelease_SymlinkVersionFile(t *testing.T) {
	rows := []struct {
		name    string
		bump    string
		ignored bool
		tags    string
	}{
		{name: "ignored target", bump: "patch", ignored: true},
		// "bump auto" has the same exception as for a version file that git ignores.
		{name: "ignored target with bump auto", bump: "auto", ignored: true, tags: "v1.0.1"},
		{name: "tracked target", bump: "patch", tags: "v1.0.1"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n",
				"real":       "1.0.0\n",
			})
			if err := os.Symlink("real", filepath.Join(dir, ".version")); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			gitOutput(t, dir, "add", "-A")
			if tt.ignored {
				gitOutput(t, dir, "rm", "-q", "--cached", "real")
				writeRepoFile(t, dir, ".gitignore", "real\n")
				gitOutput(t, dir, "add", ".gitignore")
			}
			gitOutput(t, dir, "commit", "-qm", "link")

			out, err := runSley(t, dir, "bump", tt.bump)
			if (err != nil) != (tt.tags == "") {
				t.Errorf("error: got %v, output: %s", err, out)
			}
			if got := gitOutput(t, dir, "tag", "--list"); got != tt.tags {
				t.Errorf("tags: got %q, want %q", got, tt.tags)
			}
		})
	}
}

const tagManagerAuto = "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n"

// git has the name of the file, and the user can give another letter case.
func TestRegression_BumpAllRelease_LetterCase(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, "api/.version": "1.0.0\n"})
	if _, err := os.Stat(filepath.Join(dir, "API", ".version")); err != nil {
		t.Skip("the file system is case-sensitive")
	}

	out, err := runSley(t, dir, "bump", "patch", "--path", "API/.version")
	if err != nil {
		t.Errorf("bump failed: %v, output: %s", err, out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "v1.0.1" {
		t.Errorf("tags: got %q, want v1.0.1", got)
	}
}

// The check compares versions, not the bytes that git stores.
func TestRegression_BumpAllRelease_EqualVersionForms(t *testing.T) {
	rows := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{name: "v prefix from a commit hook", setup: func(t *testing.T, dir string) {
			hook := "#!/bin/sh\nprintf 'v1.0.1\\n' > .version\ngit add .version\n"
			if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-commit"), []byte(hook), 0o700); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
		}},
		{name: "clean filter", setup: func(t *testing.T, dir string) {
			gitOutput(t, dir, "config", "filter.enc.clean", "sed s/^/enc-/")
			gitOutput(t, dir, "config", "filter.enc.smudge", "sed s/^enc-//")
			writeRepoFile(t, dir, ".gitattributes", ".version filter=enc\n")
			gitOutput(t, dir, "add", "--renormalize", ".version", ".gitattributes")
			gitOutput(t, dir, "commit", "-qm", "filter")
		}},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, ".version": "1.0.0\n"})
			tt.setup(t, dir)

			out, err := runSley(t, dir, "bump", "patch")
			if err != nil {
				t.Errorf("bump failed: %v, output: %s", err, out)
			}
			if got := gitOutput(t, dir, "tag", "--list"); got != "v1.0.1" {
				t.Errorf("tags: got %q, want v1.0.1", got)
			}
		})
	}
}

// A link to an ignored file gets no release. The commit message and the output
// agree with that.
func TestRegression_BumpAllRelease_LinkToIgnoredTarget(t *testing.T) {
	dir := t.TempDir()
	files := releaseWorkspaceFiles()
	delete(files, "web/.version")
	files["web/real"] = "2.0.0\n"
	initTagPrefixRepo(t, dir, files)
	if err := os.Symlink("real", filepath.Join(dir, "web", ".version")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	gitOutput(t, dir, "rm", "-q", "--cached", "web/real")
	writeRepoFile(t, dir, ".gitignore", "web/real\n")
	gitOutput(t, dir, "add", "-A")
	gitOutput(t, dir, "commit", "-qm", "link")

	out, err := runSley(t, dir, "bump", "patch", "--all")
	if err == nil || !strings.Contains(out, "no tag of their own: \"web\"") {
		t.Errorf("got error %v, output %q, want the warning for web", err, out)
	}
	if got := gitOutput(t, dir, "log", "-1", "--format=%B"); strings.Contains(got, "web/") {
		t.Errorf("commit message lists a refused tag: %q", got)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "api/v1.0.1" {
		t.Errorf("tags: got %q, want api/v1.0.1", got)
	}
}

// git add refuses web/.version. It must not come back with the other files, and
// the commit has its old version, so a shared tag is wrong too.
func TestRegression_BumpAllRelease_RefusedFile(t *testing.T) {
	coordinated := strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	rows := []struct {
		name   string
		config string
		web    string
		tags   string
	}{
		{name: "own tags", config: releaseWorkspaceCfg, web: "2.0.0", tags: "api/v1.0.1"},
		{name: "shared tag", config: coordinated, web: "1.0.0"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files[".sley.yaml"] = tt.config
			files["web/.version"] = tt.web + "\n"
			initTagPrefixRepo(t, dir, files)
			// git refuses a file that the checkout would change to CRLF.
			writeRepoFile(t, dir, ".git/info/attributes", "web/.version text eol=crlf\n")
			gitOutput(t, dir, "config", "core.safecrlf", "true")
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, "bump", "patch", "--all")
			if err == nil {
				t.Errorf("got exit 0, want an error, output: %s", out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"new commits", gitOutput(t, dir, "rev-list", "--count", base+"..HEAD"), "1"},
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), "api/.version"},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// bump auto tags an ignored version file also behind a linked directory.
func TestRegression_BumpAllRelease_AutoIgnoredBehindLink(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml": "path: link/.version\n" + tagManagerAuto,
		".gitignore": "real/.version\n",
	})
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	writeRepoFile(t, dir, "real/.version", "1.0.0\n")
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	out, err := runSley(t, dir, "bump", "auto")
	if err != nil {
		t.Errorf("bump failed: %v, output: %s", err, out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "v1.0.1" {
		t.Errorf("tags: got %q, want v1.0.1", got)
	}
}

// A module without a tag of its own can also have a file that git add refuses.
// That file must not stop the release of the other modules.
func TestRegression_BumpAllRelease_RefusedFileWithoutTag(t *testing.T) {
	coordinated := strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	webPrereleases := "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"{module_path}/v\"\n    tag-prereleases: true\n"
	rows := []struct {
		name    string
		config  string
		web     string
		refused string
		hook    bool // the post-bump hook of web fails
		args    []string
		files   string
		tags    string
		output  string
	}{
		{name: "post-bump error, own tags", config: releaseWorkspaceCfg, web: "2.0.0", refused: "web/.version", hook: true, files: "api/.version", tags: "api/v1.0.1", output: "no tag of their own: \"web\"."},
		{name: "post-bump error, shared tag", config: coordinated, web: "1.0.0", refused: "web/.version", hook: true, files: "api/.version", output: "no tag of their own: \"web\"."},
		{name: "pre-release without a tag", config: releaseWorkspaceCfg, web: "2.0.0", refused: "api/.version", args: []string{"--pre", "rc.1"}, files: "web/.version", tags: "web/v2.0.1-rc.1", output: "no tag of their own: \"api\"."},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			files[".sley.yaml"] = tt.config
			files["web/.version"] = tt.web + "\n"
			if tt.hook {
				files[".sley.yaml"] += writeHookExtension(t, "post-bump", "case \"$(cat)\" in\n*web*) echo '{\"success\": false, \"message\": \"boom\"}' ;;\n*) echo '{\"success\": true}' ;;\nesac\n")
			} else {
				files["web/.sley.yaml"] = webPrereleases
			}
			initTagPrefixRepo(t, dir, files)
			writeRepoFile(t, dir, ".git/info/attributes", tt.refused+" text eol=crlf\n")
			gitOutput(t, dir, "config", "core.safecrlf", "true")
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, append([]string{"bump", "patch", "--all"}, tt.args...)...)
			if err == nil {
				t.Errorf("got exit 0, want an error, output: %s", out)
			}
			if !strings.Contains(fmt.Sprint(out, err), tt.output) {
				t.Errorf("got output %q and error %v, want %q", out, err, tt.output)
			}
			for _, check := range []struct{ what, got, want string }{
				{"new commits", gitOutput(t, dir, "rev-list", "--count", base+"..HEAD"), "1"},
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), tt.files},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}

// "bump auto" commits the link and can tag a target that git ignores.
func TestRegression_BumpAllRelease_AutoLinkToIgnoredTarget(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, ".gitignore": "real\n"})
	writeRepoFile(t, dir, "real", "1.0.0\n")
	if err := os.Symlink("real", filepath.Join(dir, ".version")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	gitOutput(t, dir, "add", ".version")
	gitOutput(t, dir, "commit", "-qm", "link")

	out, err := runSley(t, dir, "bump", "auto")
	if err != nil {
		t.Errorf("bump failed: %v, output: %s", err, out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "v1.0.1" {
		t.Errorf("tags: got %q, want v1.0.1", got)
	}
}

// Each git check must find the file when the path has another letter case.
func TestRegression_BumpAllRelease_OtherLetterCasePath(t *testing.T) {
	rows := []struct {
		name, ignore, bit string
		absolute          bool
		args              []string
		version, tags     string // version of the file and tags after the run
	}{
		{name: "absolute path", absolute: true, args: []string{"patch"}, version: "1.0.1", tags: "v1.0.1"},
		{name: "assume unchanged", bit: "--assume-unchanged", args: []string{"patch"}, version: "1.0.0"},
		{name: "skip worktree", bit: "--skip-worktree", args: []string{"patch"}, version: "1.0.0"},
		{name: "hidden file with an ignore rule", ignore: "api/\n", bit: "--assume-unchanged", args: []string{"auto"}, version: "1.0.0"},
		{name: "tracked file with an ignore rule", ignore: "api/.version\n", args: []string{"patch"}, version: "1.0.1", tags: "v1.0.1"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			dir := filepath.Join(base, "repo")
			initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, "api/.version": "1.0.0\n"})
			if _, err := os.Stat(filepath.Join(dir, "API")); err != nil {
				t.Skip("the file system is case-sensitive")
			}
			if tt.ignore != "" {
				writeRepoFile(t, dir, ".gitignore", tt.ignore)
				gitOutput(t, dir, "add", ".gitignore")
				gitOutput(t, dir, "commit", "-qm", "ignore")
			}
			if tt.bit != "" {
				gitOutput(t, dir, "update-index", tt.bit, "api/.version")
			}
			path := "API/.version"
			if tt.absolute {
				path = filepath.Join(base, "REPO", "api", ".version")
			}

			out, err := runSley(t, dir, append(append([]string{"bump"}, tt.args...), "--path", path)...)
			if (err == nil) != (tt.tags != "") {
				t.Errorf("got error %v, output: %s", err, out)
			}
			data, readErr := os.ReadFile(filepath.Join(dir, "api", ".version"))
			if readErr != nil {
				t.Fatalf("ReadFile: %v", readErr)
			}
			if got := strings.TrimSpace(string(data)); got != tt.version {
				t.Errorf("version: got %q, want %q", got, tt.version)
			}
			if got := gitOutput(t, dir, "tag", "--list"); got != tt.tags {
				t.Errorf("tags: got %q, want %q", got, tt.tags)
			}
		})
	}
}

// A link whose target cannot go into the commit must stop only its release.
func TestRegression_BumpAllRelease_RefusedLinkTarget(t *testing.T) {
	for _, kind := range []string{"refused by git add", "in a submodule", "outside the repository"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			delete(files, "web/.version")
			initTagPrefixRepo(t, dir, files)
			target := "real"
			switch kind {
			case "refused by git add":
				writeRepoFile(t, dir, "web/real", "2.0.0\n")
			case "in a submodule":
				lib := t.TempDir()
				initTagPrefixRepo(t, lib, map[string]string{"v": "2.0.0\n"})
				gitOutput(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
				target = "../lib/v"
			default:
				target = filepath.Join(t.TempDir(), "v")
				writeRepoFile(t, filepath.Dir(target), "v", "2.0.0\n")
			}
			if err := os.Symlink(target, filepath.Join(dir, "web", ".version")); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			gitOutput(t, dir, "add", "-A")
			gitOutput(t, dir, "commit", "-qm", "link")
			if kind == "refused by git add" {
				writeRepoFile(t, dir, ".git/info/attributes", "web/real text eol=crlf\n")
				gitOutput(t, dir, "config", "core.safecrlf", "true")
			}

			out, err := runSley(t, dir, "bump", "patch", "--all")
			if err == nil {
				t.Errorf("got exit 0, want an error, output: %s", out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"commit message", gitOutput(t, dir, "log", "--format=%B", "-1"), "chore(release): api/v1.0.1"},
				{"files of HEAD", gitOutput(t, dir, "show", "--name-only", "--format=", "HEAD"), "api/.version"},
				{"tags", gitOutput(t, dir, "tag", "--list"), "api/v1.0.1"},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q, output: %s", check.what, check.got, check.want, out)
				}
			}
		})
	}
}

// A pre-release without a tag needs no file in the commit. git refuses a file in
// a submodule, and the commit has no old version of it.
func TestRegression_BumpAllRelease_PrereleaseSubmoduleWithoutTag(t *testing.T) {
	dir := t.TempDir()
	files := releaseWorkspaceFiles()
	delete(files, "web/.version")
	delete(files, "web/.sley.yaml")
	files["api/.sley.yaml"] = "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    tag-prereleases: true\n    prefix: \"api/v\"\n"
	initTagPrefixRepo(t, dir, files)
	lib := t.TempDir()
	initTagPrefixRepo(t, lib, map[string]string{".version": "2.0.0\n", ".sley.yaml": "path: .version\n"})
	gitOutput(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "web")
	gitOutput(t, dir, "commit", "-qm", "submodule")

	out, err := runSley(t, dir, "bump", "patch", "--all", "--pre", "rc.1")
	if err != nil {
		t.Errorf("bump failed: %v, output: %s", err, out)
	}
	if !strings.Contains(out, "not in the release commit") {
		t.Errorf("got output %q, want the warning", out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "api/v1.0.1-rc.1" {
		t.Errorf("tags: got %q, want api/v1.0.1-rc.1", got)
	}
}

// linkToRefusedFile makes name a link to a file with version that
// git add refuses: in a submodule of dir, or outside of dir.
func linkToRefusedFile(t *testing.T, dir, name, kind, version string) {
	t.Helper()
	var target string
	if kind == "in a submodule" {
		lib := t.TempDir()
		initTagPrefixRepo(t, lib, map[string]string{"v": version + "\n"})
		gitOutput(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
		target = filepath.Join(dir, "lib", "v")
	} else {
		outside := t.TempDir()
		writeRepoFile(t, outside, "v", version+"\n")
		target = filepath.Join(outside, "v")
	}
	link := filepath.Join(dir, filepath.FromSlash(name))
	rel, err := filepath.Rel(filepath.Dir(link), target)
	if err != nil {
		t.Fatalf("Rel: %v", err)
	}
	if err := os.RemoveAll(link); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
}

func assertNoRelease(t *testing.T, dir, base, out string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	if got := gitOutput(t, dir, "rev-parse", "HEAD"); got != base {
		t.Errorf("got a new commit %q, output: %s", gitOutput(t, dir, "log", "--format=%s", "-1"), out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "" {
		t.Errorf("tags: got %q, want none, output: %s", got, out)
	}
}

func TestRegression_BumpAllRelease_AutoRefusedLinkTarget(t *testing.T) {
	for _, kind := range []string{"in a submodule", "outside the repository"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto})
			linkToRefusedFile(t, dir, ".version", kind, "2.0.0")
			gitOutput(t, dir, "add", "-A")
			gitOutput(t, dir, "commit", "-qm", "link")
			writeRepoFile(t, dir, "notes", "a change for the commit\n")
			base := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, "bump", "auto")
			assertNoRelease(t, dir, base, out, err)
		})
	}
}

// git check-ignore without the index does not know a submodule.
func TestRegression_BumpAllRelease_AutoIgnoredSubmoduleFile(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, ".gitignore": ".version\n"})
	lib := t.TempDir()
	initTagPrefixRepo(t, lib, map[string]string{".version": "2.0.0\n"})
	gitOutput(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	gitOutput(t, dir, "commit", "-qm", "submodule")
	base := gitOutput(t, dir, "rev-parse", "HEAD")

	out, err := runSley(t, dir, "bump", "auto", "--path", "lib/.version")
	assertNoRelease(t, dir, base, out, err)
}

// HEAD keeps the old file when git add refuses the target of a new link.
func TestRegression_BumpAllRelease_FileReplacedByLink(t *testing.T) {
	coordinated := strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	for _, kind := range []string{"in a submodule", "outside the repository"} {
		for _, pre := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s pre-release %v", kind, pre), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				files := releaseWorkspaceFiles()
				files[".sley.yaml"] = coordinated
				files["web/.version"] = "1.0.0\n"
				args := []string{"bump", "patch", "--all"}
				if pre {
					// api has a tag, and web has no tag and no new content in the commit.
					delete(files, "web/.sley.yaml")
					files["api/.sley.yaml"] = "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    tag-prereleases: true\n    prefix: \"api/v\"\n"
					args = append(args, "--pre", "rc.1")
				}
				initTagPrefixRepo(t, dir, files)
				linkToRefusedFile(t, dir, "web/.version", kind, "1.0.0")
				if kind == "in a submodule" {
					gitOutput(t, dir, "commit", "-qm", "submodule", "--", ".gitmodules", "lib")
				}

				out, err := runSley(t, dir, args...)
				if err == nil {
					t.Errorf("got exit 0, want an error, output: %s", out)
				}
				want := ""
				if pre {
					want = "api/v1.0.1-rc.1"
				}
				if got := gitOutput(t, dir, "tag", "--list"); got != want {
					t.Errorf("tags: got %q, want %q, output: %s", got, want, out)
				}
			})
		}
	}
}

func TestRegression_BumpAllRelease_RootEndsInSpace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo ")
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, ".version": "1.0.0\n"})

	out, err := runSley(t, dir, "bump", "patch")
	if err != nil {
		t.Errorf("bump failed: %v, output: %s", err, out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "v1.0.1" {
		t.Errorf("tags: got %q, want v1.0.1, output: %s", got, out)
	}
}

// A tag with an ignored link in the middle points to nothing.
func TestRegression_BumpAllRelease_IgnoredLinkInChain(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, ".gitignore": "current\n", "real": "1.0.0\n"})
	for _, link := range [][2]string{{"real", "current"}, {"current", ".version"}} {
		if err := os.Symlink(link[0], filepath.Join(dir, link[1])); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	gitOutput(t, dir, "add", ".version")
	gitOutput(t, dir, "commit", "-qm", "link")

	out, err := runSley(t, dir, "bump", "patch")
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "" {
		t.Errorf("tags: got %q, want none, output: %s", got, out)
	}
}

func TestRegression_BumpAllRelease_PrereleaseIgnoredWithoutTag(t *testing.T) {
	for _, kind := range []string{"ignored", "hidden"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			files := releaseWorkspaceFiles()
			delete(files, "web/.sley.yaml")
			files["api/.sley.yaml"] = "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    tag-prereleases: true\n    prefix: \"api/v\"\n"
			if kind == "ignored" {
				files[".gitignore"] = "web/.version\n"
			}
			initTagPrefixRepo(t, dir, files)
			if kind == "hidden" {
				gitOutput(t, dir, "update-index", "--assume-unchanged", "web/.version")
			}

			out, err := runSley(t, dir, "bump", "patch", "--all", "--pre", "rc.1")
			if err != nil {
				t.Errorf("bump failed: %v, output: %s", err, out)
			}
			if !strings.Contains(out, "release commit can lack the new version") {
				t.Errorf("got output %q, want the warning", out)
			}
		})
	}
}

func sharedTagFiles() map[string]string {
	files := releaseWorkspaceFiles()
	files[".sley.yaml"] = strings.NewReplacer("{module_path}/v", "v", "independent", "coordinated").Replace(releaseWorkspaceCfg)
	files["web/.version"] = "1.0.0\n"
	return files
}

func assertNoSharedTag(t *testing.T, dir, out string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	if got := gitOutput(t, dir, "tag", "--list"); got != "" {
		t.Errorf("tags: got %q, want none, output: %s", got, out)
	}
}

// HEAD keeps the old link when git add refuses the target of the new one.
func TestRegression_BumpAllRelease_LinkRepointed(t *testing.T) {
	for _, kind := range []string{"in a submodule", "outside the repository"} {
		for _, pre := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s pre-release %v", kind, pre), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				files := sharedTagFiles()
				args := []string{"bump", "patch", "--all"}
				want := ""
				if pre {
					// api has a tag, and web has a pre-release without a tag.
					delete(files, "web/.sley.yaml")
					files["api/.sley.yaml"] = "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    tag-prereleases: true\n    prefix: \"api/v\"\n"
					args = append(args, "--pre", "rc.1")
					want = "api/v1.0.1-rc.1"
				}
				delete(files, "web/.version")
				files["web/real"] = "1.0.0\n"
				initTagPrefixRepo(t, dir, files)
				if err := os.Symlink("real", filepath.Join(dir, "web", ".version")); err != nil {
					t.Fatalf("Symlink: %v", err)
				}
				gitOutput(t, dir, "add", "-A")
				gitOutput(t, dir, "commit", "-qm", "link")
				linkToRefusedFile(t, dir, "web/.version", kind, "1.0.0")
				if kind == "in a submodule" {
					gitOutput(t, dir, "commit", "-qm", "submodule", "--", ".gitmodules", "lib")
				}

				out, err := runSley(t, dir, args...)
				if err == nil {
					t.Errorf("got exit 0, want an error, output: %s", out)
				}
				if got := gitOutput(t, dir, "tag", "--list"); got != want {
					t.Errorf("tags: got %q, want %q, output: %s", got, want, out)
				}
			})
		}
	}
}

// git refuses the link in the submodule, and HEAD keeps the old file.
func TestRegression_BumpAllRelease_RefusedMiddleLink(t *testing.T) {
	dir := t.TempDir()
	files := sharedTagFiles()
	files["VERSION"] = "1.0.0\n"
	initTagPrefixRepo(t, dir, files)
	addSubmoduleLink(t, dir, "cur")
	link := filepath.Join(dir, "web", ".version")
	if err := os.Remove(link); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := os.Symlink("../lib/cur", link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	out, err := runSley(t, dir, "bump", "patch", "--all")
	assertNoSharedTag(t, dir, out, err)
}

// A release that git add refuses must leave nothing in the index.
func TestRegression_BumpAllRelease_RefusedLinkLeavesIndex(t *testing.T) {
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": tagManagerAuto, "VERSION": "1.0.0\n"})
	addSubmoduleLink(t, dir, ".version")
	base := gitOutput(t, dir, "rev-parse", "HEAD")

	out, err := runSley(t, dir, "bump", "patch", "--path", "lib/.version")
	assertNoRelease(t, dir, base, out, err)
	if got := gitOutput(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Errorf("index: got %q, want it empty, output: %s", got, out)
	}
}

// addSubmoduleLink adds the submodule lib with a link to VERSION of dir.
func addSubmoduleLink(t *testing.T, dir, name string) {
	t.Helper()
	lib := t.TempDir()
	initTagPrefixRepo(t, lib, map[string]string{"keep": "\n"})
	if err := os.Symlink("../VERSION", filepath.Join(lib, name)); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	gitOutput(t, lib, "add", "-A")
	gitOutput(t, lib, "commit", "-qm", "link")
	gitOutput(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	gitOutput(t, dir, "commit", "-qm", "submodule")
}
