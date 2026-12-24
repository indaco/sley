package tagmanager

import (
	"cmp"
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
func TestOSGitCommitOperations_CheckCommittedVersion_Absence(t *testing.T) {
	tests := []struct {
		name   string
		fail   string // the git command that fails
		listed string // the output of ls-files
		file   string
		absent bool
	}{
		{name: "no file", file: "file", absent: true},
		// On a case-sensitive file system this is not the same file.
		{name: "other file", file: "file", listed: "H other", absent: true},
		{name: "outside the repository", file: "../outside", absent: true},
		{name: "in the index only", file: "file", listed: "H file"},
		{name: "no repository", file: "file", fail: "rev-parse"},
		{name: "list error", file: "file", fail: "ls-files"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "repo")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatalf("Mkdir: %v", err)
			}
			t.Chdir(root)
			if err := os.WriteFile(tt.file, []byte("1.0.1\n"), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
				switch {
				case args[0] == tt.fail || args[0] == "cat-file":
					return exec.Command("false")
				case args[0] == "rev-parse":
					return exec.Command("printf", `%s\n`, root)
				case args[0] == "ls-files" && tt.listed != "":
					return exec.Command("printf", `%s\0`, tt.listed)
				}
				return exec.Command("true")
			})

			err := ops.CheckCommittedVersion(t.Context(), tt.file, "1.0.1")
			if err == nil {
				t.Fatal("got no error")
			}
			if got := errors.Is(err, core.ErrNotInCommit); got != tt.absent {
				t.Errorf("not in the commit: got %v, want %v, error %v", got, tt.absent, err)
			}
			// A file outside of the repository has no name there.
			if tt.absent && !strings.Contains(err.Error(), filepath.Base(tt.file)) {
				t.Errorf("error: got %v, want the file in it", err)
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
		{name: "no file in a new directory", untracked: "normal", exclude: []string{"a/.version"}, want: []string{"app/b/.version", "app/new/"}},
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
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("new", 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
		switch {
		case slices.Contains(args, "--untracked-files=all"):
			return exec.Command("false")
		case args[0] == "rev-parse":
			return exec.Command("printf", `%s\n`, root)
		case args[0] == "ls-files":
			return exec.Command("true")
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
		"file-link":     true, // the commit needs the target too
		"missing/file":  false,
	} {
		if got := NewOSGitCommitOperations().IgnoresFile(t.Context(), path); got != want {
			t.Errorf("IgnoresFile(%q) = %v, want %v", path, got, want)
		}
	}
}

// git compares the letter case of a path. A hard link gives a second name to the
// file on a file system that compares it too.
func TestOSGitCommitOperations_OtherLetterCase(t *testing.T) {
	run, write := gitRepo(t)
	write("api/.version", "1.0.1\n")
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	if _, err := os.Lstat("API/.version"); err != nil {
		if err := os.Mkdir("API", 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if err := os.Link("api/.version", "API/.version"); err != nil {
			t.Fatalf("Link: %v", err)
		}
	}
	write(".gitignore", "API/\napi/\n")
	ops := NewOSGitCommitOperations()

	if err := ops.CheckCommittedVersion(t.Context(), "API/.version", "1.0.1"); err != nil {
		t.Errorf("committed version: %v", err)
	}
	if ops.IgnoresFile(t.Context(), "API/.version") {
		t.Error("got ignored, want a tracked file")
	}
	if ops.HidesChanges(t.Context(), "API/.version") {
		t.Error("got hidden before the index bit")
	}
	run("update-index", "--skip-worktree", "api/.version")
	if !ops.HidesChanges(t.Context(), "API/.version") {
		t.Error("got not hidden, want the index bit")
	}
}

func TestOSGitCommitOperations_StageFile(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		refused bool // git add refuses the target of the link
		staged  string
		wantErr bool
	}{
		// "[x]" as a pattern also matches "x".
		{name: "name with pattern characters", path: "[x]/v", staged: "[x]/v"},
		{name: "link and target", path: "link", staged: "link\ntarget"},
		{name: "refused target", path: "link", refused: true, wantErr: true},
		{name: "outside the repository", path: "../outside", wantErr: true},
		{name: "no file", path: "missing", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, write := gitRepo(t)
			write("[x]/v", "1.0.0\n")
			write("x/v", "1.0.0\n")
			write("target", "1.0.0\n")
			write("old", "1.0.0\n")
			if err := os.Symlink("old", "link"); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			run("add", "-A")
			run("commit", "-qm", "init", "--no-verify")
			write("[x]/v", "1.0.1\n")
			write("x/v", "1.0.1\n")
			write("target", "1.0.1\n")
			if err := os.Remove("link"); err != nil {
				t.Fatalf("Remove: %v", err)
			}
			if err := os.Symlink("target", "link"); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			if tt.refused {
				write(".git/info/attributes", "target text eol=crlf\n")
				run("config", "core.safecrlf", "true")
			}

			err := NewOSGitCommitOperations().StageFile(t.Context(), tt.path)
			if (err != nil) != tt.wantErr {
				t.Errorf("error: got %v, want error %v", err, tt.wantErr)
			}
			out, err := exec.Command("git", "diff", "--cached", "--name-only").Output()
			if err != nil {
				t.Fatalf("git diff: %v", err)
			}
			if got := strings.TrimSpace(string(out)); got != tt.staged {
				t.Errorf("staged: got %q, want %q", got, tt.staged)
			}
		})
	}
}

func TestOSGitCommitOperations_StageFile_RootError(t *testing.T) {
	ops := createTestGitCommitOps(func(context.Context, string, ...string) *exec.Cmd {
		return exec.Command("false")
	})

	err := ops.StageFile(t.Context(), "file")
	if err == nil || !strings.Contains(err.Error(), "failed to find the repository root") {
		t.Errorf("got %v, want the root error", err)
	}
}

// git takes a long list of paths only up to a limit of the system. Only the new
// directory with the refused file is expanded.
func TestOSGitCommitOperations_GetModifiedFiles_ExpandsOnlyOneDirectory(t *testing.T) {
	run, write := gitRepo(t)
	write("kept", "")
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	run("config", "status.showUntrackedFiles", "normal")
	for _, name := range []string{"refused/deep/.version", "refused/other", "large/a", "large/b"} {
		write(name, "1.0.0\n")
	}

	got, err := NewOSGitCommitOperations().GetModifiedFiles(t.Context(), "refused/deep/.version")

	if err != nil {
		t.Fatalf("GetModifiedFiles() error = %v", err)
	}
	slices.Sort(got)
	if want := []string{statusPrefix + "large/", statusPrefix + "refused/other"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A list that can have an excluded file is not safe to stage.
func TestOSGitCommitOperations_GetModifiedFiles_ExcludeListError(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	ops := createTestGitCommitOps(func(_ context.Context, _ string, args ...string) *exec.Cmd {
		switch args[0] {
		case "rev-parse":
			return exec.Command("printf", `%s\n`, root)
		case "ls-files":
			return exec.Command("false")
		}
		return exec.Command("printf", `%s\0`, " M .version")
	})

	files, err := ops.GetModifiedFiles(t.Context(), "other")

	if err == nil || !strings.Contains(err.Error(), "failed to list the tracked files") || files != nil {
		t.Errorf("got %q and error %v, want the list error", files, err)
	}
}

func TestNameInRepo(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	for name, tt := range map[string]struct{ root, path, want string }{
		"file in the root":    {root: root, path: filepath.Join(root, "v"), want: "v"},
		"file in a folder":    {root: root, path: filepath.Join(root, "a", "v"), want: "a/v"},
		"outside of it":       {root: root, path: filepath.Join(outside, "v")},
		"root does not exist": {root: filepath.Join(root, "gone"), path: filepath.Join(root, "v")},
	} {
		if got := nameInRepo(tt.root, tt.path); got != tt.want {
			t.Errorf("%s: got %q, want %q", name, got, tt.want)
		}
	}
}

// The working directory can go away while sley runs.
func TestPathEntries_NoWorkingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	t.Setenv("PWD", "")
	if _, err := filepath.Abs("v"); err == nil {
		t.Skip("the system still gives the name of a removed directory")
	}

	if got := pathEntries("v"); !slices.Equal(got, []string{"v"}) {
		t.Errorf("got %q, want the path as given", got)
	}
}

// check-ignore reads a path as a pattern against the index. "[x]" also matches
// a tracked file in "x".
func TestOSGitCommitOperations_IgnoresFile_PatternCharacters(t *testing.T) {
	run, write := gitRepo(t)
	write(".gitignore", ".version\n")
	write("x/.version", "1.0.0\n")
	run("add", "-f", ".gitignore", "x/.version")
	write("[x]/.version", "1.0.0\n")

	if !NewOSGitCommitOperations().IgnoresFile(t.Context(), "[x]/.version") {
		t.Error("got not ignored, want ignored")
	}
}

// replacedFilesRepo commits files and links at version 1.0.0, then puts links
// with other targets at some of their names.
func replacedFilesRepo(t *testing.T, outside string) {
	t.Helper()
	run, write := gitRepo(t)
	write("file", "1.0.0\n")
	write("kept", "1.0.0\n")
	write("untracked target", "1.0.0\n")
	for name, target := range map[string]string{"link": outside, "chain": filepath.Join(filepath.Dir(outside), "back")} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(outside), "back")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	write("other", "1.0.1\n")
	if err := os.Symlink("file", "moved"); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	for name, target := range map[string]string{"hop": "file", "middle": "hop"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	// git reads a ":" at the start of a path as pathspec magic.
	if err := os.Mkdir(":d", 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Symlink("../file", ":d/moved"); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	write("new", "1.0.1\n")
	for name, target := range map[string]string{"file": outside, "untracked target": "new", "moved": "other", "hop": "other", "kept": "other", ":d/moved": "../other"} {
		if err := os.Remove(name); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
}

// HEAD has a normal file or a link where the work tree now has a new link.
func TestOSGitCommitOperations_CheckCommittedVersion_ReplacedFile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "v")
	if err := os.WriteFile(outside, []byte("1.0.1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tests := []struct {
		name    string
		fail    string // the git command that fails
		path    string // for a row with a failing command, when not "file"
		wantErr string
		absent  bool
	}{
		{name: "file", wantErr: `the commit has version "1.0.0" in "file", not "1.0.1"`},
		{name: "link", absent: true},
		// The link in the middle is outside of the repository.
		{name: "chain", absent: true},
		{name: "untracked target", wantErr: `the commit has version "1.0.0" in "untracked target"`},
		// HEAD has the target with the new version, and not the link to it.
		{name: "moved", wantErr: `the commit has another link in "moved"`},
		{name: "middle", wantErr: `the commit has another link in "hop"`},
		// HEAD has the target with the new version, and an old file at the link.
		{name: "kept", wantErr: `the commit has version "1.0.0" in "kept"`},
		{name: ":d/moved", wantErr: `the commit has another link in ":d/moved"`},
		{name: "list error", fail: "ls-tree", wantErr: `failed to read "file" from the commit`},
		{name: "read error", fail: "cat-file", wantErr: `failed to read "file" from the commit`},
		{name: "link read error", fail: "cat-file", path: "moved", wantErr: `failed to read "moved" from the commit`},
	}

	replacedFilesRepo(t, outside)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.name
			if tt.fail != "" {
				path = cmp.Or(tt.path, "file")
			}
			ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				if args[0] == tt.fail {
					return exec.CommandContext(ctx, "false")
				}
				return exec.CommandContext(ctx, name, args...)
			})

			err := ops.CheckCommittedVersion(t.Context(), path, "1.0.1")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error: got %v, want %q", err, tt.wantErr)
			}
			if got := errors.Is(err, core.ErrNotInCommit); got != tt.absent {
				t.Errorf("not in the commit: got %v, want %v", got, tt.absent)
			}
		})
	}
}

func TestOSGitCommitOperations_RootNotReadable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("file", []byte("1.0.1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ops := createTestGitCommitOps(func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "printf", `%s\n`, "/no/such/root")
	})

	err := ops.CheckCommittedVersion(t.Context(), "file", "1.0.1")
	if err == nil || errors.Is(err, core.ErrNotInCommit) || !strings.Contains(err.Error(), "failed to find the repository root") {
		t.Errorf("got %v, want a root error", err)
	}
}

// git refuses a path outside of the repository, also for a link in a chain.
func TestOSGitCommitOperations_StageFile_OutsideMiddleLink(t *testing.T) {
	_, write := gitRepo(t)
	write("real", "1.0.1\n")
	target, err := filepath.Abs("real")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "middle")
	for name, target := range map[string]string{outside: target, "link": outside} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	if err := NewOSGitCommitOperations().StageFile(t.Context(), "link"); err != nil {
		t.Fatalf("StageFile: %v", err)
	}
	out, err := exec.Command("git", "ls-files").Output()
	if err != nil || string(out) != "link\nreal\n" {
		t.Errorf("index: got %q, %v, want the link and the target", out, err)
	}
}

// HEAD has nothing at a name outside of the repository, so only the target counts.
func TestOSGitCommitOperations_CheckCommittedVersion_OutsideLink(t *testing.T) {
	run, write := gitRepo(t)
	write("real", "1.0.1\n")
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	target, err := filepath.Abs("real")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "v")
	if err := os.Symlink(target, outside); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	if err := NewOSGitCommitOperations().CheckCommittedVersion(t.Context(), outside, "1.0.1"); err != nil {
		t.Errorf("CheckCommittedVersion: %v", err)
	}
}

// A link that goes away during the check does not count as unchanged.
func TestOSGitCommitOperations_CheckCommittedVersion_LinkRemoved(t *testing.T) {
	run, write := gitRepo(t)
	write("real", "1.0.1\n")
	if err := os.Symlink("real", "link"); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	run("add", "-A")
	run("commit", "-qm", "init", "--no-verify")
	ops := createTestGitCommitOps(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if args[0] == "cat-file" {
			if err := os.Remove("link"); err != nil {
				t.Errorf("Remove: %v", err)
			}
		}
		return exec.CommandContext(ctx, name, args...)
	})

	err := ops.CheckCommittedVersion(t.Context(), "link", "1.0.1")
	if err == nil || errors.Is(err, core.ErrNotInCommit) || !strings.Contains(err.Error(), `failed to read the link "link"`) {
		t.Errorf("got %v, want a link error", err)
	}
}

// git has no content for a link outside of the repository.
func TestOSGitCommitOperations_RepoFiles_OutsideMiddleLink(t *testing.T) {
	_, write := gitRepo(t)
	write("real", "1.0.1\n")
	target, err := filepath.Abs("real")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "middle")
	for name, target := range map[string]string{outside: target, "link": outside} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	files, err := (&OSGitCommitOperations{execCommandContext: exec.CommandContext}).repoFiles(t.Context(), "link")
	if err != nil {
		t.Fatalf("repoFiles: %v", err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.name)
	}
	if want := []string{"link", "real"}; !slices.Equal(names, want) {
		t.Errorf("got %q, want %q", names, want)
	}
}

// ".." after a linked directory leaves the directory that the link leads to.
func TestPathEntries_ParentOfLinkedDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	t.Chdir(dir)
	if err := os.MkdirAll("a/b", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for _, name := range []string{"a/real", "real"} {
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	for name, target := range map[string]string{"down": "a/b", "v": "down/../real"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	want := []string{filepath.Join(dir, "v"), filepath.Join(dir, "a", "real")}
	if got := pathEntries("v"); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
