//go:build integration

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An author name that cannot be a handle must not become one.
func TestRegression_ContributorHandle(t *testing.T) {
	for _, format := range []string{"grouped", "github"} {
		t.Run(format, func(t *testing.T) {
			out := contributorChangelog(t, format, "")

			want := []string{
				"- Doe, Jane (ACME)\n",
				"* Doe, Jane (ACME) made their first contribution",
				"https://github.example.com/janeroe",
				"https://github.com/octo",
			}
			if format == "github" {
				want = append(want, "one by Doe, Jane (ACME)")
			}
			for _, bad := range []string{"@doe,jane", "github.example.com/doe"} {
				if strings.Contains(out, bad) {
					t.Errorf("changelog contains %q, the author name became a handle:\n%s", bad, out)
				}
			}
			for _, w := range want {
				if !strings.Contains(out, w) {
					t.Errorf("changelog does not contain %q:\n%s", w, out)
				}
			}
		})

		t.Run(format+" with usernames map", func(t *testing.T) {
			out := contributorChangelog(t, format, "      usernames:\n        Jane.Doe@example.com: jdoe\n")

			want := "[@jdoe](https://github.example.com/jdoe)"
			if !strings.Contains(out, want) {
				t.Errorf("changelog does not contain %q:\n%s", want, out)
			}
		})
	}
}

// contributorChangelog bumps a repository with three authors and returns the changelog.
func contributorChangelog(t *testing.T, format, usernames string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	dir := t.TempDir()

	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	git("init", "-q", "-b", "main")
	git("config", "user.name", "Release Bot")
	git("config", "user.email", "1+bot@users.noreply.github.com")
	git("remote", "add", "origin", "https://github.example.com/acme/app.git")

	writeVersionFile(t, dir, "1.0.0")
	cfg := fmt.Sprintf(`path: .version
plugins:
  changelog-generator:
    enabled: true
    mode: versioned
    format: %s
    repository:
      auto-detect: true
    contributors:
      enabled: true
%s`, format, usernames)
	if err := os.WriteFile(filepath.Join(dir, ".sley.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	git("add", "-A")
	git("commit", "-qm", "chore: init")
	git("tag", "v1.0.0")
	for _, c := range [][2]string{
		{"feat: one", "Doe, Jane (ACME) <jane.doe@example.com>"},
		{"feat: two", "Jane Roe <jane.roe@example.com>"},
		{"feat: three", "Octo <1+octo@users.noreply.github.com>"},
	} {
		git("commit", "-q", "--allow-empty", "-m", c[0], "--author", c[1])
	}

	if out, err := runSley(t, dir, "bump", "minor"); err != nil {
		t.Fatalf("bump failed: %v\n%s", err, out)
	}

	out, err := os.ReadFile(filepath.Join(dir, ".changes", "v1.1.0.md"))
	if err != nil {
		t.Fatalf("failed to read changelog: %v", err)
	}
	return string(out)
}
