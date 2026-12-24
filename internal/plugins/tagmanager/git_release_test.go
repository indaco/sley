package tagmanager

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/core"
)

// gitRepo makes a repository in a temporary directory and goes into it.
func gitRepo(t *testing.T) (run func(args ...string), write func(name, content string)) {
	t.Helper()
	t.Chdir(t.TempDir())
	run = func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write = func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	run("init", "-q")
	return run, write
}

func TestOSGitCommitOperations_CommittedContent(t *testing.T) {
	run, write := gitRepo(t)
	write(".gitattributes", "enc filter=enc\nbroken filter=broken\n")
	run("config", "filter.enc.clean", "tr 0-9 a-j")
	run("config", "filter.enc.smudge", "tr a-j 0-9")
	for name, content := range map[string]string{
		"prefixed": "v1.0.1\n", "enc": "1.0.1\n", "broken": "1.0.1\n",
		"invalid": "one\n", "dir/.version": "1.0.1\n",
	} {
		write(name, content)
	}
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	run("config", "filter.broken.smudge", "false")
	run("config", "filter.broken.required", "true")
	write("untracked", "1.0.1\n")

	tests := []struct {
		name    string
		path    string
		wantErr string // empty: no error
		absent  bool
	}{
		{name: "v prefix", path: "prefixed"},
		{name: "clean filter", path: "enc"},
		{name: "not a version", path: "invalid", wantErr: `the commit has version "one" in "invalid", not "1.0.1"`},
		{name: "filter error", path: "broken", wantErr: `failed to read "broken" from the commit`},
		{name: "not in the commit", path: "untracked", wantErr: `"untracked"`, absent: true},
	}
	// Only some file systems ignore the letter case.
	if _, err := os.Stat("DIR/.version"); err == nil {
		tests = append(tests, struct {
			name, path, wantErr string
			absent              bool
		}{name: "other letter case", path: "DIR/.version"})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := NewOSGitCommitOperations().CheckCommittedVersion(t.Context(), tt.path, "1.0.1")
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error: got %v, want %q", err, tt.wantErr)
			}
			if got := errors.Is(err, core.ErrNotInCommit); got != tt.absent {
				t.Errorf("not in the commit: got %v, want %v", got, tt.absent)
			}
		})
	}
}

// Only a file that is proven absent can leave a shared tag to other modules.
func TestOSGitCommitOperations_CommittedName_NoName(t *testing.T) {
	tests := []struct {
		name   string
		fail   string // the git command that fails
		listed string // the output of ls-files
		file   string
		absent bool
	}{
		{name: "no file", file: "file", absent: true},
		// On a case-sensitive file system this is not the same file.
		{name: "other file", file: "file", listed: "other", absent: true},
		{name: "outside the repository", file: "../file", fail: "ls-files", absent: true}, // git cannot list it
		{name: "in the index only", file: "file", listed: "file"},
		{name: "no repository", file: "file", fail: "rev-parse"},
		{name: "list error", file: "file", fail: "ls-files"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
				switch {
				case args[0] == tt.fail || args[0] == "cat-file":
					return exec.Command("false")
				case args[0] == "ls-files" && tt.listed != "":
					return exec.Command("printf", `%s\0`, tt.listed)
				}
				return exec.Command("true")
			})

			name, err := ops.committedName(t.Context(), tt.file)

			if err == nil || name != "" {
				t.Fatalf("got %q and error %v, want an error", name, err)
			}
			if got := errors.Is(err, core.ErrNotInCommit); got != tt.absent {
				t.Errorf("not in the commit: got %v, want %v, error %v", got, tt.absent, err)
			}
		})
	}
}

func TestOSGitCommitOperations_GetModifiedFiles_Exclude(t *testing.T) {
	run, write := gitRepo(t)
	write("app/a/.version", "1.0.0\n")
	write("app/b/.version", "1.0.0\n")
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	write("app/a/.version", "1.0.1\n")
	write("app/b/.version", "1.0.1\n")
	write("app/new/.version", "1.0.0\n")
	write("app/new/other", "")
	t.Chdir("app")

	tests := []struct {
		name      string
		untracked string
		exclude   []string
		want      []string
	}{
		{name: "file in a new directory", untracked: "normal", exclude: []string{"a/.version", "new/.version", "missing"}, want: []string{"app/b/.version", "app/new/other"}},
		{name: "no file in a new directory", untracked: "normal", exclude: []string{"a/.version"}, want: []string{"app/b/.version", "app/new/.version", "app/new/other"}},
		// The user hides untracked files, so the commit must not get them.
		{name: "untracked files hidden", untracked: "no", exclude: []string{"a/.version"}, want: []string{"app/b/.version"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run("config", "status.showUntrackedFiles", tt.untracked)

			got, err := NewOSGitCommitOperations().GetModifiedFiles(t.Context(), tt.exclude...)

			if err != nil {
				t.Fatalf("GetModifiedFiles() error = %v", err)
			}
			slices.Sort(got)
			want := make([]string, 0, len(tt.want))
			for _, path := range tt.want {
				want = append(want, statusPrefix+path)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestOSGitCommitOperations_GetModifiedFiles_SecondStatusError(t *testing.T) {
	ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
		if slices.Contains(args, "--untracked-files=all") {
			return exec.Command("false")
		}
		return exec.Command("printf", `%s\0`, "?? new/")
	})

	files, err := ops.GetModifiedFiles(t.Context(), "new/.version")

	if err == nil || files != nil {
		t.Errorf("got %q and error %v, want the status error", files, err)
	}
}

func TestOSGitCommitOperations_GetModifiedFiles_RootError(t *testing.T) {
	ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
		if args[0] == "rev-parse" {
			return exec.Command("false")
		}
		return exec.Command("printf", `%s\0`, " M .version")
	})

	files, err := ops.GetModifiedFiles(t.Context(), "other")

	if err == nil || !strings.Contains(err.Error(), "failed to find the repository root") || files != nil {
		t.Errorf("got %q and error %v, want the root error", files, err)
	}
}

func TestOSGitCommitOperations_IgnoresFile_LinkedDirectory(t *testing.T) {
	run, write := gitRepo(t)
	write(".gitignore", "real/.version\n")
	write("real/.version", "1.0.0\n")
	write("real/kept", "")
	run("add", ".gitignore")
	for name, target := range map[string]string{"link": "real", "file-link": "real/.version"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	for path, want := range map[string]bool{
		"link/.version": true,
		"link/kept":     false,
		"file-link":     false, // git commits the link itself
		"missing/file":  false,
	} {
		if got := NewOSGitCommitOperations().IgnoresFile(t.Context(), path); got != want {
			t.Errorf("IgnoresFile(%q) = %v, want %v", path, got, want)
		}
	}
}
