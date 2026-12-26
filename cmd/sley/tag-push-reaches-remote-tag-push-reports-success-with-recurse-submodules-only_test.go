//go:build integration

package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegression_TagPushReachesRemoteWithSubmodulesOnly(t *testing.T) {
	const enabled = "plugins:\n  tag-manager:\n    enabled: true\n"
	const push = enabled + "    push: true\n"
	const autoPush = enabled + "    auto-create: true\n    push: true\n"
	const modules = "    prefix: \"{module_path}/v\"\n" +
		"workspace:\n  discovery:\n    enabled: true\n  versioning: independent\n"
	one := map[string]string{".version": "1.0.0\n"}
	two := map[string]string{
		"a/.version": "1.0.0\n", "a/.sley.yaml": "path: .version\n",
		"b/.version": "1.0.0\n", "b/.sley.yaml": "path: .version\n",
	}

	tests := []struct {
		name     string
		config   string
		files    map[string]string
		localTag string
		// gitConfig sets GIT_CONFIG, which git push does not read
		gitConfig bool
		// followTags sets push.followTags with a second annotated tag
		followTags bool
		args       []string
		tags       []string
	}{
		{name: "tag push with a name", config: enabled, files: one, localTag: "v1.0.0",
			args: []string{"tag", "push", "v1.0.0"}, tags: []string{"v1.0.0"}},
		{name: "tag push", config: enabled, files: one, localTag: "v1.0.0",
			args: []string{"tag", "push"}, tags: []string{"v1.0.0"}},
		{name: "tag create with --push", config: enabled, files: one,
			args: []string{"tag", "create", "--push"}, tags: []string{"v1.0.0"}},
		{name: "tag create with push in the config", config: push, files: one,
			args: []string{"tag", "create"}, tags: []string{"v1.0.0"}},
		{name: "tag create --all", config: enabled + modules, files: two,
			args: []string{"tag", "create", "--all", "--push"}, tags: []string{"a/v1.0.0", "b/v1.0.0"}},
		{name: "bump patch", config: autoPush, files: one,
			args: []string{"bump", "patch"}, tags: []string{"v1.0.1"}},
		{name: "bump patch --all", config: autoPush + modules, files: two,
			args: []string{"bump", "patch", "--all"}, tags: []string{"a/v1.0.1", "b/v1.0.1"}},
		{name: "tag push with GIT_CONFIG set", config: enabled, files: one, localTag: "v1.0.0", gitConfig: true,
			args: []string{"tag", "push", "v1.0.0"}, tags: []string{"v1.0.0"}},
		{name: "tag push with push.followTags", config: enabled, files: one, localTag: "v1.0.0", followTags: true,
			args: []string{"tag", "push", "v1.0.0"}, tags: []string{"v1.0.0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{".sley.yaml": tt.config}
			maps.Copy(files, tt.files)
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, files)
			remote := newBareRemote(t, dir, t.TempDir())
			gitOutput(t, dir, "remote", "add", "origin", remote)
			if tt.localTag != "" {
				gitOutput(t, dir, "tag", tt.localTag)
			}
			// Set this after the setup push, which it would turn into a no-op.
			gitOutput(t, dir, "config", "push.recurseSubmodules", "only")
			if tt.gitConfig {
				t.Setenv("GIT_CONFIG", os.DevNull)
			}

			if tt.followTags {
				gitOutput(t, dir, "tag", "-a", "private-wip", "-m", "wip")
				gitOutput(t, dir, "config", "push.followTags", "true")
			}

			out, err := runSley(t, dir, tt.args...)
			if err != nil {
				t.Fatalf("sley %v failed: %v, output: %s", tt.args, err, out)
			}

			refs := make([]string, 0, len(tt.tags))
			for _, tag := range tt.tags {
				refs = append(refs, "refs/tags/"+tag)
			}
			assertRemoteRefs(t, remote, refs...)
		})
	}
}

func TestRegression_TagPushKeepsSubmoduleCheck(t *testing.T) {
	tests := []struct {
		mode string
		// recurseOff sets submodule.recurse=false after mode, which replaces it
		recurseOff bool
		// followTags gives the submodule push.followTags and one more annotated tag
		followTags bool
		// libTags are the tags that git itself puts on the submodule remote
		libTags string
	}{
		{mode: "check"},
		{mode: "only"},
		{mode: "only", recurseOff: true},
		{mode: "on-demand", followTags: true, libTags: "v2.0.0"},
	}

	for _, tt := range tests {
		name := tt.mode
		if tt.recurseOff {
			name += " then submodule.recurse=false"
		}
		t.Run(name, func(t *testing.T) {
			dir := initTagDeleteRepo(t)
			addSubmoduleLink(t, dir, "link")
			remote := newBareRemote(t, dir, t.TempDir())
			gitOutput(t, dir, "remote", "add", "origin", remote)

			// A submodule commit that is not on the remote of the submodule
			lib := filepath.Join(dir, "lib")
			// The submodule has its own config, so a global hook can still run there
			gitOutput(t, lib, "config", "core.hooksPath", os.DevNull)
			if err := os.WriteFile(filepath.Join(lib, "new"), []byte("new\n"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			gitOutput(t, lib, "add", "new")
			gitOutput(t, lib, "-c", "user.name=test", "-c", "user.email=test@example.com",
				"-c", "commit.gpgsign=false", "commit", "-qm", "not pushed")
			// git pushes a submodule tag with this name, if it pushes the submodule
			gitOutput(t, lib, "-c", "tag.gpgsign=false", "tag", "v2.0.0")
			if tt.followTags {
				gitOutput(t, lib, "-c", "user.name=test", "-c", "user.email=test@example.com",
					"-c", "tag.gpgsign=false", "tag", "-a", "private-wip", "-m", "wip")
				gitOutput(t, lib, "config", "push.followTags", "true")
			}
			gitOutput(t, dir, "add", "lib")
			gitOutput(t, dir, "commit", "-qm", "update the submodule")
			gitOutput(t, dir, "tag", "v2.0.0")
			gitOutput(t, dir, "config", "push.recurseSubmodules", tt.mode)
			if tt.recurseOff {
				gitOutput(t, dir, "config", "submodule.recurse", "false")
			}

			out, err := runSley(t, dir, "tag", "push", "v2.0.0")
			if tt.recurseOff {
				// git pushes the tag and checks no submodule
				if err != nil {
					t.Fatalf("sley tag push failed: %v, output: %s", err, out)
				}
				assertRemoteRefs(t, remote, "refs/tags/v2.0.0")
			} else if err == nil || strings.Contains(out, "Pushed tag") {
				t.Errorf("got error %v and output %q, want a refused push", err, out)
			}
			if !tt.recurseOff {
				assertRemoteRefs(t, remote)
			}
			libRemote := gitOutput(t, lib, "remote", "get-url", "origin")
			if tags := gitOutput(t, libRemote, "tag"); tags != tt.libTags {
				t.Errorf("got tags %q on the submodule remote, want %q", tags, tt.libTags)
			}
		})
	}
}
