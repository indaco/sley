//go:build integration

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A release tag must have the name of the module that owns the version file.
func TestRegression_BumpModuleTagPrefix(t *testing.T) {
	rows := []struct {
		name    string
		file    string
		args    []string
		tag     string
		modPath string
	}{
		{"root", ".version", []string{"patch", "--path", ".version"}, "v1.0.6", ""},
		{"module", "cobra/.version", []string{"patch", "--module", "cobra"}, "cobra/v1.0.6", "cobra"},
		{"nested module", "services/api/.version", []string{"patch", "--module", "api"}, "services/api/v1.0.6", "services/api"},
		{"module prefix", "own/.version", []string{"patch", "--module", "own"}, "own-1.0.6", "own"},
		{"auto with path", "cobra/.version", []string{"auto", "--label", "patch", "--path", "cobra/.version"}, "cobra/v1.0.6", "cobra"},
		{"auto with module prefix", "own/.version", []string{"auto", "--label", "patch", "--path", "own/.version"}, "own-1.0.6", "own"},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			dir := setupTagPrefixRepo(t)
			stageVersion(t, dir, tt.file, "1.0.5")

			out, err := runSley(t, dir, append([]string{"bump"}, tt.args...)...)
			if err != nil {
				t.Fatalf("bump failed: %v, output: %s", err, out)
			}
			if got := gitOutput(t, dir, "tag"); got != tt.tag {
				t.Errorf("tags: got %q, want %q", got, tt.tag)
			}
			want := "release " + tt.tag + " [" + tt.modPath + "]"
			if got := gitOutput(t, dir, "log", "-1", "--format=%s"); got != want {
				t.Errorf("subject: got %q, want %q", got, want)
			}
		})
	}

	t.Run("two modules with one version", func(t *testing.T) {
		dir := setupTagPrefixRepo(t)
		for file, module := range map[string]string{"cobra/.version": "cobra", "services/api/.version": "api"} {
			stageVersion(t, dir, file, "1.0.5")
			if out, err := runSley(t, dir, "bump", "patch", "--module", module); err != nil {
				t.Fatalf("bump %s failed: %v, output: %s", module, err, out)
			}
		}
		want := "cobra/v1.0.6\nservices/api/v1.0.6"
		if got := gitOutput(t, dir, "tag"); got != want {
			t.Errorf("tags: got %q, want %q", got, want)
		}
	})

	// The bump must not stage a version file that git ignores.
	t.Run("auto with ignored version file", func(t *testing.T) {
		dir := t.TempDir()
		initTagPrefixRepo(t, dir, map[string]string{
			".sley.yaml": tagPrefixConfig,
			".gitignore": ".version\n",
			".version":   "1.0.0\n",
		})

		out, err := runSley(t, dir, "bump", "auto", "--label", "patch", "--path", ".version")
		if err != nil {
			t.Fatalf("bump failed: %v, output: %s", err, out)
		}
		if got := gitOutput(t, dir, "tag"); got != "v1.0.1" {
			t.Errorf("tags: got %q, want %q", got, "v1.0.1")
		}
	})
}

// The check before the write must use the tag name of the module.
func TestRegression_BumpModuleTagPrefix_ExistingTags(t *testing.T) {
	// Each command path must check the tag of the module before the write.
	for name, args := range map[string][]string{
		"module tag exists":               {"patch", "--module", "cobra"},
		"module tag exists, path":         {"patch", "--path", "cobra/.version"},
		"module tag exists, auto by path": {"auto", "--label", "patch", "--path", "cobra/.version"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupTagPrefixRepo(t)
			gitOutput(t, dir, "tag", "cobra/v1.0.6")
			stageVersion(t, dir, "cobra/.version", "1.0.5")

			out, err := runSley(t, dir, append([]string{"bump"}, args...)...)
			if err == nil || !strings.Contains(out, "already exists") {
				t.Errorf("got error %v, output %q, want %q", err, out, "already exists")
			}
			if got := readModuleVersion(t, dir, "cobra"); got != "1.0.5" {
				t.Errorf("version: got %q, want %q", got, "1.0.5")
			}
		})
	}

	t.Run("root tag exists", func(t *testing.T) {
		dir := setupTagPrefixRepo(t)
		gitOutput(t, dir, "tag", "v1.0.6")
		stageVersion(t, dir, "cobra/.version", "1.0.5")

		if out, err := runSley(t, dir, "bump", "patch", "--module", "cobra"); err != nil {
			t.Fatalf("bump failed: %v, output: %s", err, out)
		}
		want := "cobra/v1.0.6\nv1.0.6"
		if got := gitOutput(t, dir, "tag"); got != want {
			t.Errorf("tags: got %q, want %q", got, want)
		}
	})
}

// git cannot create a tag when a different tag uses a part of its path.
func TestRegression_BumpModuleTagPrefix_ConflictingTags(t *testing.T) {
	rows := []struct {
		name    string
		tag     string
		file    string
		module  string
		refused bool
	}{
		{"tag on the module path", "cobra", "cobra/.version", "cobra", true},
		{"tag on a middle path", "services", "services/api/.version", "api", true},
		{"tag below the name", "cobra/v1.0.6/x", "cobra/.version", "cobra", true},
		{"longer similar name", "cobra2", "cobra/.version", "cobra", false},
		{"shorter similar name", "cob", "cobra/.version", "cobra", false},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			dir := setupTagPrefixRepo(t)
			gitOutput(t, dir, "tag", tt.tag)
			stageVersion(t, dir, tt.file, "1.0.5")
			head := gitOutput(t, dir, "rev-parse", "HEAD")

			out, err := runSley(t, dir, "bump", "patch", "--module", tt.module)
			if !tt.refused {
				if err != nil {
					t.Fatalf("bump failed: %v, output: %s", err, out)
				}
				if got := gitOutput(t, dir, "tag", "-l", "cobra/v1.0.6"); got != "cobra/v1.0.6" {
					t.Errorf("tag: got %q, want %q", got, "cobra/v1.0.6")
				}
				return
			}
			if err == nil || !strings.Contains(out, "exists") {
				t.Errorf("got error %v, output %q, want %q", err, out, "exists")
			}
			if got := readModuleVersion(t, dir, filepath.Dir(tt.file)); got != "1.0.5" {
				t.Errorf("version: got %q, want %q", got, "1.0.5")
			}
			if now := gitOutput(t, dir, "rev-parse", "HEAD"); now != head {
				t.Errorf("HEAD: got %s, want %s", now, head)
			}
		})
	}
}

// The tag name comes from a directory name, so git can refuse or misread it.
func TestRegression_BumpModuleTagPrefix_UnsafeNames(t *testing.T) {
	// A tag name that git refuses must stop the bump before the write.
	for _, module := range []string{".github/tool", "--format=x", "x..y"} {
		t.Run("refused tag name "+module, func(t *testing.T) {
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".sley.yaml":         tagPrefixConfig,
				module + "/.version": "1.0.0\n",
			})
			stageVersion(t, dir, module+"/.version", "1.0.5")

			assertBumpRefused(t, dir, dir, module+"/.version", "1.0.5", "patch", "--path="+module+"/.version")
		})
	}

	// From a symlinked directory, a physical path gives a name with "..".
	for _, command := range [][]string{{"patch"}, {"auto", "--label", "patch"}} {
		t.Run("refused tag name from symlink, "+command[0], func(t *testing.T) {
			dir := setupTagPrefixRepo(t)
			stageVersion(t, dir, "cobra/.version", "1.0.5")
			physical, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatalf("EvalSymlinks: %v", err)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(physical, link); err != nil {
				t.Fatalf("Symlink: %v", err)
			}

			command = append(command, "--path", filepath.Join(physical, "cobra", ".version"))
			assertBumpRefused(t, dir, link, "cobra/.version", "1.0.5", command...)
		})
	}

	// A "+" at the start of a refspec forces the push of a different tag.
	t.Run("push of a tag name with plus", func(t *testing.T) {
		remote := t.TempDir()
		gitOutput(t, remote, "init", "-q", "--bare")
		dir := t.TempDir()
		initTagPrefixRepo(t, dir, map[string]string{
			".sley.yaml":      tagPrefixConfig + "    push: true\n",
			"+cobra/.version": "1.0.0\n",
		})
		gitOutput(t, dir, "remote", "add", "origin", remote)
		gitOutput(t, dir, "tag", "cobra/v1.0.6")
		stageVersion(t, dir, "+cobra/.version", "1.0.5")

		if out, err := runSley(t, dir, "bump", "patch", "--path", "+cobra/.version"); err != nil {
			t.Fatalf("bump failed: %v, output: %s", err, out)
		}
		if got := gitOutput(t, remote, "tag"); got != "+cobra/v1.0.6" {
			t.Errorf("remote tags: got %q, want %q", got, "+cobra/v1.0.6")
		}
	})
}

const tagPrefixConfig = `plugins:
  tag-manager:
    enabled: true
    auto-create: true
    prefix: "{module_path}/v"
    commit-message-template: "release {tag} [{module_path}]"
`

func setupTagPrefixRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml":            tagPrefixConfig + "workspace:\n  versioning: independent\n  discovery:\n    enabled: true\n",
		".version":              "1.0.0\n",
		"cobra/.version":        "1.0.0\n",
		"services/api/.version": "1.0.0\n",
		"own/.version":          "1.0.0\n",
		"own/.sley.yaml":        "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n    prefix: \"own-\"\n",
	})
	return dir
}

func initTagPrefixRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("failed to create directory for %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
	}
	gitOutput(t, dir, "init", "-q")
	gitOutput(t, dir, "config", "user.name", "Test")
	gitOutput(t, dir, "config", "user.email", "test@example.com")
	gitOutput(t, dir, "config", "commit.gpgsign", "false")
	gitOutput(t, dir, "config", "tag.gpgsign", "false")
	// A global hook of the developer must not run on the test commits
	gitOutput(t, dir, "config", "core.hooksPath", ".git/hooks")
	gitOutput(t, dir, "add", "-A")
	gitOutput(t, dir, "commit", "-qm", "init")
}

// assertBumpRefused runs a bump in workdir and checks that dir did not change.
func assertBumpRefused(t *testing.T, dir, workdir, file, version string, args ...string) {
	t.Helper()
	head := gitOutput(t, dir, "rev-parse", "HEAD")

	out, err := runSley(t, workdir, append([]string{"bump"}, args...)...)
	if err == nil || !strings.Contains(out, "not a valid tag name") {
		t.Errorf("got error %v, output %q, want %q", err, out, "not a valid tag name")
	}
	got, readErr := os.ReadFile(filepath.Join(dir, file))
	if readErr != nil || strings.TrimSpace(string(got)) != version {
		t.Errorf("version: got %q (error %v), want %q", got, readErr, version)
	}
	if now := gitOutput(t, dir, "rev-parse", "HEAD"); now != head {
		t.Errorf("HEAD: got %s, want %s", now, head)
	}
}

// stageVersion writes and stages a version before the bump.
func stageVersion(t *testing.T, dir, file, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(version+"\n"), 0o644); err != nil {
		t.Fatalf("failed to write %s: %v", file, err)
	}
	gitOutput(t, dir, "add", "--", file)
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v, output: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
