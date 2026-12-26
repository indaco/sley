package tagmanager

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/core"
)

// createTestGitTagOps creates an OSGitTagOperations with a custom exec.CommandContext for testing.
func createTestGitTagOps(mockExec func(ctx context.Context, name string, args ...string) *exec.Cmd) *OSGitTagOperations {
	return &OSGitTagOperations{
		execCommandContext: mockExec,
	}
}

func TestOSGitTagOperations_CreateAnnotatedTag(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			// Verify correct arguments
			if name != "git" {
				t.Errorf("expected git command, got %s", name)
			}
			if len(args) < 4 || args[0] != "tag" || args[1] != "-a" || args[2] != "v1.0.0" {
				t.Errorf("unexpected args: %v", args)
			}
			return exec.Command("true")
		})

		err := ops.CreateAnnotatedTag(context.Background(), "v1.0.0", "Release 1.0.0")
		if err != nil {
			t.Errorf("CreateAnnotatedTag() error = %v", err)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'tag already exists' >&2 && exit 1")
		})

		err := ops.CreateAnnotatedTag(context.Background(), "v1.0.0", "Release 1.0.0")
		if err == nil {
			t.Error("CreateAnnotatedTag() expected error")
		}
		if err.Error() == "" {
			t.Error("expected error message")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.CreateAnnotatedTag(context.Background(), "v1.0.0", "Release 1.0.0")
		if err == nil {
			t.Error("CreateAnnotatedTag() expected error")
		}
	})
}

func TestOSGitTagOperations_CreateLightweightTag(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if name != "git" || len(args) < 2 || args[0] != "tag" {
				t.Errorf("unexpected command: %s %v", name, args)
			}
			return exec.Command("true")
		})

		err := ops.CreateLightweightTag(context.Background(), "v1.0.0")
		if err != nil {
			t.Errorf("CreateLightweightTag() error = %v", err)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'error' >&2 && exit 1")
		})

		err := ops.CreateLightweightTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("CreateLightweightTag() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.CreateLightweightTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("CreateLightweightTag() expected error")
		}
	})
}

func TestOSGitTagOperations_CreateSignedTag_WithoutKey(t *testing.T) {

	ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if name != "git" {
			t.Errorf("expected git command, got %s", name)
		}
		if len(args) < 5 || args[0] != "tag" || args[1] != "-s" || args[2] != "v1.0.0" {
			t.Errorf("unexpected args: %v", args)
		}
		if slices.Contains(args, "-u") {
			t.Error("unexpected -u flag when no key specified")
		}
		return exec.Command("true")
	})

	err := ops.CreateSignedTag(context.Background(), "v1.0.0", "Release 1.0.0", "")
	if err != nil {
		t.Errorf("CreateSignedTag() error = %v", err)
	}
}

func TestOSGitTagOperations_CreateSignedTag_WithKey(t *testing.T) {

	ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if name != "git" {
			t.Errorf("expected git command, got %s", name)
		}
		if len(args) < 7 || args[0] != "tag" || args[1] != "-s" || args[2] != "-u" || args[3] != "ABC123" {
			t.Errorf("unexpected args: %v", args)
		}
		return exec.Command("true")
	})

	err := ops.CreateSignedTag(context.Background(), "v1.0.0", "Release 1.0.0", "ABC123")
	if err != nil {
		t.Errorf("CreateSignedTag() error = %v", err)
	}
}

func TestOSGitTagOperations_CreateSignedTag_ErrorWithStderr(t *testing.T) {

	ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "echo 'gpg: signing failed: No secret key' >&2 && exit 1")
	})

	err := ops.CreateSignedTag(context.Background(), "v1.0.0", "Release 1.0.0", "")
	if err == nil {
		t.Error("CreateSignedTag() expected error")
	}
	if err.Error() == "" {
		t.Error("expected error message")
	}
}

func TestOSGitTagOperations_CreateSignedTag_ErrorWithoutStderr(t *testing.T) {

	ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.Command("false")
	})

	err := ops.CreateSignedTag(context.Background(), "v1.0.0", "Release 1.0.0", "")
	if err == nil {
		t.Error("CreateSignedTag() expected error")
	}
}

func TestOSGitTagOperations_TagExists(t *testing.T) {

	t.Run("tag exists", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "v1.0.0")
		})

		exists, err := ops.TagExists(context.Background(), "v1.0.0")
		if err != nil {
			t.Errorf("TagExists() error = %v", err)
		}
		if !exists {
			t.Error("TagExists() expected true")
		}
	})

	t.Run("tag does not exist", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "")
		})

		exists, err := ops.TagExists(context.Background(), "v1.0.0")
		if err != nil {
			t.Errorf("TagExists() error = %v", err)
		}
		if exists {
			t.Error("TagExists() expected false")
		}
	})

	t.Run("error", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if args[0] == "check-ref-format" {
				return exec.Command("true")
			}
			return exec.Command("false")
		})

		_, err := ops.TagExists(context.Background(), "v1.0.0")
		if err == nil || !strings.Contains(err.Error(), "failed to list tags") {
			t.Errorf("TagExists() error = %v, want %q", err, "failed to list tags")
		}
	})

	// A check that cannot run says nothing about the name.
	checkFailures := []struct {
		name string
		cmd  []string
		want string
	}{
		{"check cannot start", []string{"/nonexistent/git"}, "no such file"},
		{"check fails", []string{"sh", "-c", "echo 'fatal: bad config' >&2; exit 128"}, "fatal: bad config: exit status 128"},
		{"check fails without stderr", []string{"sh", "-c", "exit 128"}, "exit status 128"},
		{"check exits 1 with stderr", []string{"sh", "-c", "echo 'xcrun: error: x' >&2; exit 1"}, "xcrun: error: x: exit status 1"},
	}
	for _, tt := range checkFailures {
		t.Run(tt.name, func(t *testing.T) {
			ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				return exec.Command(tt.cmd[0], tt.cmd[1:]...)
			})

			_, err := ops.TagExists(context.Background(), "v1.0.0")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("TagExists() error = %v, want one with %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "not a valid tag name") {
				t.Errorf("TagExists() error = %v, want no report of an invalid name", err)
			}
		})
	}
}

func TestOSGitTagOperations_GetLatestTag(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "v1.2.3")
		})

		tag, err := ops.GetLatestTag(context.Background())
		if err != nil {
			t.Errorf("GetLatestTag() error = %v", err)
		}
		if tag != "v1.2.3" {
			t.Errorf("GetLatestTag() = %q, want %q", tag, "v1.2.3")
		}
	})

	t.Run("empty output", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "")
		})

		_, err := ops.GetLatestTag(context.Background())
		if err == nil {
			t.Error("GetLatestTag() expected error for empty output")
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'fatal: No names found' >&2 && exit 128")
		})

		_, err := ops.GetLatestTag(context.Background())
		if err == nil {
			t.Error("GetLatestTag() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		_, err := ops.GetLatestTag(context.Background())
		if err == nil {
			t.Error("GetLatestTag() expected error")
		}
	})
}

func TestOSGitTagOperations_PushTag(t *testing.T) {
	const query = `git config --get-regexp ^(push\.recursesubmodules|submodule\.recurse)$`
	// The full ref keeps a leading "+" from forcing the push
	const plain = "git -c push.followTags=false push origin refs/tags/v1.0.0"
	const checked = "git -c push.followTags=false push --recurse-submodules=check origin refs/tags/v1.0.0"

	tests := []struct {
		name   string
		config string // shell script that stands for git config
		push   string
	}{
		{name: "not set", config: "exit 1", push: plain},
		{name: "config not readable", config: "echo push.recursesubmodules only; exit 128", push: plain},
		{name: "empty", config: "echo push.recursesubmodules", push: plain},
		{name: "no", config: "echo push.recursesubmodules no", push: plain},
		{name: "check", config: "echo push.recursesubmodules check", push: plain},
		{name: "on-demand", config: "echo push.recursesubmodules on-demand", push: plain},
		{name: "value that git refuses", config: "echo push.recursesubmodules Only", push: plain},
		{name: "only", config: "echo push.recursesubmodules only", push: checked},
		{name: "only after submodule.recurse", config: "echo submodule.recurse false; echo push.recursesubmodules only", push: checked},
		{name: "only, then submodule.recurse false", config: "echo push.recursesubmodules only; echo submodule.recurse false", push: plain},
		{name: "only, then submodule.recurse true", config: "echo push.recursesubmodules only; echo submodule.recurse true", push: plain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				got = append(got, name+" "+strings.Join(args, " "))
				if args[0] == "config" {
					return exec.Command("sh", "-c", tt.config)
				}
				return exec.Command("true")
			})

			if err := ops.PushTag(context.Background(), "v1.0.0"); err != nil {
				t.Errorf("PushTag() error = %v", err)
			}
			if want := []string{query, tt.push}; !slices.Equal(got, want) {
				t.Errorf("got commands %q, want %q", got, want)
			}
		})
	}

	t.Run("query does not read GIT_CONFIG", func(t *testing.T) {
		t.Setenv("GIT_CONFIG", "other")
		// Other variables give settings that git push also reads
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

		var query *exec.Cmd
		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("true")
			if args[0] == "config" {
				query = cmd
			}
			return cmd
		})

		if err := ops.PushTag(context.Background(), "v1.0.0"); err != nil {
			t.Fatalf("PushTag() error = %v", err)
		}
		env := query.Environ()
		if slices.Contains(env, "GIT_CONFIG=other") || !slices.Contains(env, "GIT_CONFIG_NOSYSTEM=1") {
			t.Errorf("got environment %q, want no GIT_CONFIG and GIT_CONFIG_NOSYSTEM=1", env)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'remote rejected' >&2 && exit 1")
		})

		err := ops.PushTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("PushTag() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.PushTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("PushTag() expected error")
		}
	})
}

func TestOSGitTagOperations_ListTags(t *testing.T) {

	t.Run("list all tags", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("printf", "v1.0.0\nv1.1.0\nv2.0.0")
		})

		tags, err := ops.ListTags(context.Background(), "")
		if err != nil {
			t.Errorf("ListTags() error = %v", err)
		}
		if len(tags) != 3 {
			t.Errorf("ListTags() returned %d tags, want 3", len(tags))
		}
	})

	t.Run("list with pattern", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			// Verify pattern is passed
			if len(args) < 3 || args[2] != "v1.*" {
				t.Errorf("expected pattern v1.*, got args: %v", args)
			}
			return exec.Command("printf", "v1.0.0\nv1.1.0")
		})

		tags, err := ops.ListTags(context.Background(), "v1.*")
		if err != nil {
			t.Errorf("ListTags() error = %v", err)
		}
		if len(tags) != 2 {
			t.Errorf("ListTags() returned %d tags, want 2", len(tags))
		}
	})

	t.Run("empty result", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "")
		})

		tags, err := ops.ListTags(context.Background(), "nonexistent*")
		if err != nil {
			t.Errorf("ListTags() error = %v", err)
		}
		if len(tags) != 0 {
			t.Errorf("ListTags() returned %d tags, want 0", len(tags))
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'git error' >&2 && exit 1")
		})

		_, err := ops.ListTags(context.Background(), "")
		if err == nil {
			t.Error("ListTags() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		_, err := ops.ListTags(context.Background(), "")
		if err == nil {
			t.Error("ListTags() expected error")
		}
	})
}

func TestOSGitTagOperations_DeleteTag(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if name != "git" || len(args) < 3 || args[0] != "tag" || args[1] != "-d" {
				t.Errorf("unexpected command: %s %v", name, args)
			}
			return exec.Command("true")
		})

		err := ops.DeleteTag(context.Background(), "v1.0.0")
		if err != nil {
			t.Errorf("DeleteTag() error = %v", err)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'tag not found' >&2 && exit 1")
		})

		err := ops.DeleteTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("DeleteTag() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.DeleteTag(context.Background(), "v1.0.0")
		if err == nil {
			t.Error("DeleteTag() expected error")
		}
	})
}

func TestOSGitTagOperations_DeleteRemoteTag(t *testing.T) {
	const (
		ref    = "refs/tags/v1.0.0"
		check  = "git push --recurse-submodules=no --no-follow-tags --dry-run --no-verify --porcelain --force-with-lease=" + ref + ": origin --delete " + ref
		push   = "git push --recurse-submodules=no --no-follow-tags origin --delete " + ref
		tag    = `printf 'To /a\n!\t(delete):refs/tags/v1.0.0\t[rejected] (stale info)\nDone\n'; exit 1`
		none   = `printf 'To /a\n-\t:refs/tags/v1.0.0\t[deleted]\nDone\n'`
		longer = `printf 'To /a\n!\t(delete):refs/heads/refs/tags/v1.0.0\t[rejected] (stale info)\nDone\n'; exit 1`
		gone   = `unable to delete "refs/tags/v1.0.0": remote ref does not exist`
		both   = `unable to delete "refs/tags/v1.0.0": the name also matches a different ref on the remote`
	)

	tests := []struct {
		name    string
		check   string
		push    string
		wantErr string
		pushed  bool
		noRef   bool
	}{
		{name: "success", check: tag, push: "true", pushed: true},
		{name: "push error with stderr", check: tag, push: "echo 'remote rejected' >&2; exit 1", pushed: true, wantErr: "remote rejected: exit status 1"},
		{name: "push error without stderr", check: tag, push: "exit 1", pushed: true, wantErr: "git push --delete tag failed: exit status 1"},
		{name: "tag on one of two repositories", check: none + "; " + tag, push: "true", pushed: true},
		{name: "tag not on the remote", check: none, wantErr: gone, noRef: true},
		{name: "no status line", check: "true", wantErr: gone, noRef: true},
		{name: "only a longer ref", check: longer, wantErr: gone, noRef: true},
		{name: "longer ref on one of two repositories", check: none + "; " + longer, wantErr: gone, noRef: true},
		{name: "longer ref that a remote reports as unknown", check: `printf -- '-\t:refs/heads/refs/tags/v1.0.0\t[deleted]\n'; ` + tag, wantErr: both},
		{name: "longer ref that a remote reports as up to date", check: `printf -- '=\t:refs/heads/refs/tags/v1.0.0\t[up to date]\n'; ` + tag, wantErr: both},
		{name: "push URL with tabs", check: `printf 'To /a\tb\tc\n'; ` + tag, push: "true", pushed: true},
		{name: "tag and longer ref on two repositories", check: tag[:len(tag)-len("; exit 1")] + "; " + longer, wantErr: both},
		{name: "tag and a second match on one repository", check: "echo 'dst refspec matches more than one' >&2; " + tag, wantErr: "dst refspec matches more than one: exit status 1"},
		{name: "rejected with exit 1 and no status line", check: "echo 'access denied' >&2; exit 1", wantErr: "access denied: exit status 1"},
		{name: "failure after the status of the tag", check: "echo 'no route' >&2; " + tag[:len(tag)-1] + "128", wantErr: "no route: exit status 128"},
		{name: "failure without stderr", check: "exit 128", wantErr: "git push --dry-run failed: exit status 128"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			var cmds []*exec.Cmd
			ops := createTestGitTagOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				command := name + " " + strings.Join(args, " ")
				got = append(got, command)
				script := map[string]string{check: tt.check, push: tt.push}[command]
				cmds = append(cmds, exec.Command("sh", "-c", script))
				return cmds[len(cmds)-1]
			})

			err := ops.DeleteRemoteTag(context.Background(), "v1.0.0")

			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tt.wantErr {
				t.Errorf("got error %q, want %q", gotErr, tt.wantErr)
			}
			if got := errors.Is(err, core.ErrNoRemoteRef); got != tt.noRef {
				t.Errorf("errors.Is(err, core.ErrNoRemoteRef) got %t, want %t", got, tt.noRef)
			}
			want := []string{check}
			if tt.pushed {
				want = append(want, push)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got commands %q, want %q", got, want)
			}
			// The check reads a message of git
			if !slices.Contains(cmds[0].Env, "LC_ALL=C") {
				t.Errorf("got check environment without LC_ALL=C")
			}
		})
	}
}

func TestNewOSGitTagOperations(t *testing.T) {

	ops := NewOSGitTagOperations()
	if ops == nil {
		t.Fatal("NewOSGitTagOperations() returned nil")
	}
	if ops.execCommandContext == nil {
		t.Error("execCommandContext should not be nil")
	}
}

// createTestGitCommitOps creates an OSGitCommitOperations with a custom exec.CommandContext for testing.
func createTestGitCommitOps(mockExec func(ctx context.Context, name string, args ...string) *exec.Cmd) *OSGitCommitOperations {
	return &OSGitCommitOperations{
		execCommandContext: mockExec,
	}
}

func TestNewOSGitCommitOperations(t *testing.T) {

	ops := NewOSGitCommitOperations()
	if ops == nil {
		t.Fatal("NewOSGitCommitOperations() returned nil")
	}
	if ops.execCommandContext == nil {
		t.Error("execCommandContext should not be nil")
	}
}

func TestOSGitCommitOperations_StageFiles(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if name != "git" {
				t.Errorf("expected git command, got %s", name)
			}
			if len(args) < 3 || args[0] != "add" || args[1] != "--" {
				t.Errorf("unexpected args: %v", args)
			}
			return exec.Command("true")
		})

		err := ops.StageFiles(context.Background(), "file1.txt", "file2.txt")
		if err != nil {
			t.Errorf("StageFiles() error = %v", err)
		}
	})

	t.Run("empty files", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			t.Error("exec should not be called for empty files")
			return exec.Command("true")
		})

		err := ops.StageFiles(context.Background())
		if err != nil {
			t.Errorf("StageFiles() error = %v", err)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'pathspec not found' >&2 && exit 1")
		})

		err := ops.StageFiles(context.Background(), "nonexistent.txt")
		if err == nil {
			t.Error("StageFiles() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.StageFiles(context.Background(), "file.txt")
		if err == nil {
			t.Error("StageFiles() expected error")
		}
	})
}

func TestOSGitCommitOperations_Commit(t *testing.T) {

	t.Run("success", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if name != "git" {
				t.Errorf("expected git command, got %s", name)
			}
			if len(args) < 3 || args[0] != "commit" || args[1] != "-m" {
				t.Errorf("unexpected args: %v", args)
			}
			if args[2] != "chore(release): v1.0.0" {
				t.Errorf("unexpected message: %s", args[2])
			}
			return exec.Command("true")
		})

		err := ops.Commit(context.Background(), "chore(release): v1.0.0")
		if err != nil {
			t.Errorf("Commit() error = %v", err)
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'nothing to commit' >&2 && exit 1")
		})

		err := ops.Commit(context.Background(), "some message")
		if err == nil {
			t.Error("Commit() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		err := ops.Commit(context.Background(), "some message")
		if err == nil {
			t.Error("Commit() expected error")
		}
	})
}

func TestOSGitCommitOperations_GetModifiedFiles(t *testing.T) {

	t.Run("paths", func(t *testing.T) {
		tests := []struct {
			name  string
			lines []string // git status --porcelain -z
			want  []string
		}{
			{"unstaged change", []string{" M .version", " M a b.txt"}, []string{".version", "a b.txt"}},
			{"staged and changed again", []string{"MM .version"}, []string{".version"}},
			{"staged change", []string{"M  .version", "A  new.txt"}, []string{".version", "new.txt"}},
			{"untracked", []string{"?? dir/"}, []string{"dir/"}},
			{"unstaged deletion", []string{" D gone.txt"}, []string{"gone.txt"}},
			{"staged deletion", []string{"D  gone.txt"}, []string{}},
			{"staged rename", []string{"R  new.txt", "old.txt", " M .version"}, []string{"new.txt", ".version"}},
			{"staged copy", []string{"C  copy.txt", "source.txt"}, []string{"copy.txt"}},
			{"unstaged rename", []string{" R new.txt", "old.txt"}, []string{"new.txt", "old.txt"}},
			{"unstaged copy", []string{" C copy.txt", "source.txt"}, []string{"copy.txt"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var gotArgs []string
				ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
					gotArgs = args
					return exec.Command("printf", append([]string{`%s\0`}, tt.lines...)...)
				})

				files, err := ops.GetModifiedFiles(context.Background())
				if err != nil {
					t.Fatalf("GetModifiedFiles() error = %v", err)
				}
				want := make([]string, 0, len(tt.want))
				for _, path := range tt.want {
					want = append(want, ":(top,literal)"+path)
				}
				if !slices.Equal(files, want) {
					t.Errorf("GetModifiedFiles() = %q, want %q", files, want)
				}
				if wantArgs := []string{"status", "--porcelain", "-z"}; !slices.Equal(gotArgs, wantArgs) {
					t.Errorf("git args = %q, want %q", gotArgs, wantArgs)
				}
			})
		}
	})

	t.Run("unmerged", func(t *testing.T) {
		for _, state := range []string{"DD", "AU", "UD", "UA", "DU", "AA", "UU"} {
			ops := createTestGitCommitOps(func(context.Context, string, ...string) *exec.Cmd {
				return exec.Command("printf", `%s\0`, " M .version", state+" shared")
			})

			files, err := ops.GetModifiedFiles(t.Context())
			if err == nil || !strings.Contains(err.Error(), `unmerged path "shared"`) || files != nil {
				t.Errorf("%s: got %q and error %v, want the unmerged path", state, files, err)
			}
		}
	})

	t.Run("no modified files", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("echo", "")
		})

		files, err := ops.GetModifiedFiles(context.Background())
		if err != nil {
			t.Errorf("GetModifiedFiles() error = %v", err)
		}
		if len(files) != 0 {
			t.Errorf("GetModifiedFiles() returned %d files, want 0", len(files))
		}
	})

	t.Run("error with stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "echo 'not a git repo' >&2 && exit 128")
		})

		_, err := ops.GetModifiedFiles(context.Background())
		if err == nil {
			t.Error("GetModifiedFiles() expected error")
		}
	})

	t.Run("error without stderr", func(t *testing.T) {

		ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("false")
		})

		_, err := ops.GetModifiedFiles(context.Background())
		if err == nil {
			t.Error("GetModifiedFiles() expected error")
		}
	})
}

func TestOSGitTagOperations_TagExists_RefusedName(t *testing.T) {
	ops := NewOSGitTagOperations()
	names := []string{
		"",
		"--format=x/v1.0.6",
		"-d/v1.0.6",
		".github/tool/v1.0.6",
		"../cobra/v1.0.6",
		"x..y/v1.0.6",
		"a~b/v1.0.6",
		"app[1]/v1.0.6",
		"my app/v1.0.6",
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			_, err := ops.TagExists(t.Context(), name)
			if err == nil || !strings.Contains(err.Error(), "not a valid tag name") {
				t.Errorf("got error %v, want %q", err, "not a valid tag name")
			}
		})
	}
}
