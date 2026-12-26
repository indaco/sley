//go:build integration

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// assertTag checks if v1.0.0 is in the repository at dir.
func assertTag(t *testing.T, dir, where string, want bool) {
	t.Helper()
	if got := gitOutput(t, dir, "tag", "--list", "v1.0.0") != ""; got != want {
		t.Errorf("%s tag: got present=%t, want present=%t", where, got, want)
	}
}

func TestRegression_TagDeleteRemoteRetry(t *testing.T) {
	tests := []struct {
		name string
		// breakRemote makes the remote step fail and returns the repair.
		breakRemote func(t *testing.T, dir, remote string) func()
	}{
		{name: "remote not available", breakRemote: func(t *testing.T, dir, remote string) func() {
			gitOutput(t, dir, "remote", "set-url", "origin", filepath.Join(remote, "missing"))
			return func() { gitOutput(t, dir, "remote", "set-url", "origin", remote) }
		}},
		{name: "remote rejects the delete", breakRemote: func(t *testing.T, _, remote string) func() {
			hook := filepath.Join(remote, "hooks", "pre-receive")
			if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
				t.Fatalf("failed to create the hooks directory: %v", err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatalf("failed to write the hook: %v", err)
			}
			return func() {
				if err := os.Remove(hook); err != nil {
					t.Fatalf("failed to remove the hook: %v", err)
				}
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := initTagDeleteRepo(t)
			remote := newBareRemote(t, dir, t.TempDir(), "refs/tags/v1.0.0")
			gitOutput(t, dir, "remote", "add", "origin", remote)
			// A global core.hooksPath would skip the hook of the remote
			gitOutput(t, remote, "config", "core.hooksPath", "hooks")
			repair := tt.breakRemote(t, dir, remote)

			out, err := runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")
			if err == nil || !strings.Contains(out, "failed to delete remote tag, local tag v1.0.0 kept") {
				t.Fatalf("got error %v, output %q, want %q", err, out, "failed to delete remote tag, local tag v1.0.0 kept")
			}
			assertTag(t, remote, "remote", true)
			assertTag(t, dir, "local", true)

			repair()
			out, err = runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")
			if err != nil || !strings.Contains(out, "Deleted remote tag") {
				t.Fatalf("second run: got error %v, output %q, want %q", err, out, "Deleted remote tag")
			}
			assertTag(t, remote, "remote", false)
			assertTag(t, dir, "local", false)
		})
	}
}

func TestRegression_TagDeleteRemoteRetry_LocalLocked(t *testing.T) {
	// The lock file works only with the files ref format
	t.Setenv("GIT_DEFAULT_REF_FORMAT", "files")
	dir := initTagDeleteRepo(t)
	remote := newBareRemote(t, dir, t.TempDir(), "refs/tags/v1.0.0")
	gitOutput(t, dir, "remote", "add", "origin", remote)
	lock := filepath.Join(dir, ".git", "refs", "tags", "v1.0.0.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatalf("failed to lock the tag: %v", err)
	}

	out, err := runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")
	want := `remote tag is deleted, run 'sley tag delete <tag-name>' without --remote`
	if err == nil || !strings.Contains(out, want) {
		t.Fatalf("got error %v, output %q, want %q", err, out, want)
	}
	assertTag(t, remote, "remote", false)
	assertTag(t, dir, "local", true)

	if err := os.Remove(lock); err != nil {
		t.Fatalf("failed to remove the lock: %v", err)
	}
	out, err = runSley(t, dir, "tag", "delete", "v1.0.0")
	if err != nil {
		t.Fatalf("delete without --remote: got error %v, output %q, want no error", err, out)
	}
	assertTag(t, dir, "local", false)
}

func TestRegression_TagDeleteRemoteRetry_NotPushed(t *testing.T) {
	dir := initTagDeleteRepo(t)
	gitOutput(t, dir, "remote", "add", "origin", newBareRemote(t, dir, t.TempDir()))

	out, err := runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")
	if err == nil || !strings.Contains(out, "remote ref does not exist") {
		t.Fatalf("got error %v, output %q, want %q", err, out, "remote ref does not exist")
	}
	if want := "(if no push URL of origin shows the tag with 'git ls-remote --tags <push-url>', run 'sley tag delete <tag-name>' without --remote)"; !strings.Contains(out, want) {
		t.Errorf("got output %q, want %q", out, want)
	}
	assertTag(t, dir, "local", true)

	out, err = runSley(t, dir, "tag", "delete", "v1.0.0")
	if err != nil {
		t.Fatalf("delete without --remote: got error %v, output %q, want no error", err, out)
	}
	assertTag(t, dir, "local", false)
}
