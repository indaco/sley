//go:build integration

package main

import (
	"fmt"
	"os"
	"path/filepath"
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
		tags      string
	}{
		{
			name: "two modules", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			files:   "api/.version\nweb/.version",
			subject: "chore(release): api/v1.0.6, web/v2.0.6",
			tags:    "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "parallel", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			args:    []string{"--parallel"},
			files:   "api/.version\nweb/.version",
			subject: "chore(release): api/v1.0.6, web/v2.0.6",
			tags:    "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "untracked modules", config: independent, web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			untracked: true,
			files:     "api/.sley.yaml\napi/.version\nweb/.sley.yaml\nweb/.version",
			subject:   "chore(release): api/v1.0.6, web/v2.0.6",
			tags:      "api/v1.0.6\nweb/v2.0.6",
		},
		{
			name: "versioned changelog",
			config: tagManager + "    prefix: \"{module_path}/v\"\n" +
				"  changelog-generator:\n    enabled: true\n    mode: versioned\n" + workspaceCfg + "independent\n",
			web: "2.0.0", bumped: [2]string{"1.0.5", "2.0.5"},
			files:   ".changes/api/v1.0.6.md\n.changes/web/v2.0.6.md\napi/.version\nweb/.version",
			subject: "chore(release): api/v1.0.6, web/v2.0.6",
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

// git does not show the change of a file with one of these bits. A tag on a
// commit with the old version is wrong.
func TestRegression_BumpAllRelease_HiddenVersionFile(t *testing.T) {
	rows := []struct {
		name string
		bit  string
		args []string
		tags string
	}{
		{name: "assume unchanged in a run with many modules", bit: "--assume-unchanged", args: []string{"--all"}, tags: "api/v1.0.1"},
		{name: "skip worktree in a run with many modules", bit: "--skip-worktree", args: []string{"--all"}, tags: "api/v1.0.1"},
		{name: "one module", bit: "--assume-unchanged", args: []string{"--module", "web"}, tags: ""},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, releaseWorkspaceFiles())
			gitOutput(t, dir, "update-index", tt.bit, "web/.version")

			out, err := runSley(t, dir, append([]string{"bump", "patch"}, tt.args...)...)
			if err == nil {
				t.Errorf("got exit 0, want an error, output: %s", out)
			}
			if !strings.Contains(fmt.Sprint(out, err), "git ignores changes to") {
				t.Errorf("error does not name the cause: %s %v", out, err)
			}
			if got := gitOutput(t, dir, "tag", "--list"); got != tt.tags {
				t.Errorf("tags: got %q, want %q", got, tt.tags)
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

	out, err := runSley(t, dir, "bump", "patch", "--all")
	if err == nil {
		t.Errorf("got exit 0, want an error, output: %s", out)
	}
	if want := "no tag of their own: web. The release commit can include their files"; !strings.Contains(out, want) {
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
