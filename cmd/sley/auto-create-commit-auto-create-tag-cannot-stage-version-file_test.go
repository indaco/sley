//go:build integration

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The release commit must hold each changed file, under its correct name.
func TestRegression_AutoCreateTag(t *testing.T) {
	const config = "plugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n"

	tests := []struct {
		name    string
		files   []string // tracked, besides the version file and the config
		staged  []string // git commands before the bump
		changed []string // files with a change that is not staged
		module  string   // directory of the version file and the run
		version string   // version that is staged before the bump
		args    []string // default: "patch"
		want    []string // "git show --name-status" of the release commit
	}{
		{name: "clean version file", want: []string{"M\t.version"}},
		{name: "bump auto", args: []string{"auto", "--label", "patch"}, want: []string{"M\t.version"}},
		{
			name:    "cut name is a file",
			version: "1.0.1",
			files:   []string{"notes.txt", "otes.txt"},
			changed: []string{"notes.txt"},
			want:    []string{"M\t.version", "M\tnotes.txt"},
		},
		{name: "subdirectory", module: "app", want: []string{"M\tapp/.version"}},
		{
			name:    "name with a space",
			version: "1.0.1",
			files:   []string{"a b.txt"},
			changed: []string{"a b.txt"},
			want:    []string{"M\t.version", "M\ta b.txt"},
		},
		{
			name:    "name with pattern characters",
			version: "1.0.1",
			files:   []string{"*.txt", "other.txt"},
			changed: []string{"*.txt"},
			want:    []string{"M\t*.txt", "M\t.version"},
		},
		{
			name:    "staged rename",
			version: "1.0.1",
			files:   []string{"old.txt"},
			staged:  []string{"mv old.txt new.txt"},
			want:    []string{"M\t.version", "R100\told.txt\tnew.txt"},
		},
		{
			name:    "staged deletion",
			version: "1.0.1",
			files:   []string{"gone.txt"},
			staged:  []string{"rm -q gone.txt"},
			want:    []string{"D\tgone.txt", "M\t.version"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			work := filepath.Join(dir, tt.module)
			versionFile := filepath.Join(tt.module, ".version")
			files := map[string]string{
				versionFile:                            "1.0.0\n",
				filepath.Join(tt.module, ".sley.yaml"): config,
			}
			for _, name := range tt.files {
				files[name] = name + "\n"
			}
			initTagPrefixRepo(t, dir, files)
			want := "v1.0.1"
			if tt.version != "" {
				// The version file then has no cut name, so the row has one fault only
				stageVersion(t, dir, versionFile, tt.version)
				want = "v1.0.2"
			}
			for _, command := range tt.staged {
				gitOutput(t, dir, strings.Fields(command)...)
			}
			for _, name := range tt.changed {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("changed\n"), 0o644); err != nil {
					t.Fatalf("failed to change %s: %v", name, err)
				}
			}

			args := tt.args
			if args == nil {
				args = []string{"patch"}
			}
			out, err := runSley(t, work, append([]string{"bump"}, args...)...)
			if err != nil {
				t.Fatalf("bump failed: %v, output: %s", err, out)
			}
			got := strings.Split(gitOutput(t, dir, "show", "--name-status", "--format=", "HEAD"), "\n")
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("commit: got %q, want %q", got, tt.want)
			}
			if tags := gitOutput(t, dir, "tag", "--points-at", "HEAD"); tags != want {
				t.Errorf("tags on HEAD: got %q, want %q", tags, want)
			}
			if status := gitOutput(t, dir, "status", "--porcelain"); status != "" {
				t.Errorf("status: got %q, want none", status)
			}
		})
	}
	// An ignored version file gives no release commit
	t.Run("ignored version file", func(t *testing.T) {
		dir := t.TempDir()
		initTagPrefixRepo(t, dir, map[string]string{".sley.yaml": config, ".gitignore": ".version\n"})
		writeVersionFile(t, dir, "1.0.0")
		head := gitOutput(t, dir, "rev-parse", "HEAD")

		out, err := runSley(t, dir, "bump", "auto", "--label", "patch")
		if err != nil {
			t.Fatalf("bump failed: %v, output: %s", err, out)
		}
		if now := gitOutput(t, dir, "rev-parse", "HEAD"); now != head {
			t.Errorf("HEAD: got %s, want %s", now, head)
		}
		if tags := gitOutput(t, dir, "tag", "--points-at", "HEAD"); tags != "v1.0.1" {
			t.Errorf("tags on HEAD: got %q, want %q", tags, "v1.0.1")
		}
	})
}
