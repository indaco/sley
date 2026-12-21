package changeloggenerator

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A tag name can start with "-". git must read it as a revision, not as an option.
func TestRevisionIsNotAnOption(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=a", "-c", "user.email=a@x.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "one"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	g := NewGitOps()
	g.ExecCommandFn = func(name string, arg ...string) *exec.Cmd {
		cmd := exec.Command(name, arg...)
		cmd.Dir = repo
		return cmd
	}

	out := t.TempDir()
	ref := "--output=" + filepath.Join(out, "written")
	_, _ = g.getCommitsWithMeta(ref, "HEAD")
	_, _ = g.getHistoricalContributors(ref)

	if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
		t.Errorf("git wrote %v (err %v)", files, err)
	}

	// A real tag with such a name must still work as a revision.
	for _, args := range [][]string{
		{"update-ref", "refs/tags/--output=x", "HEAD"},
		{"-c", "user.name=a", "-c", "user.email=a@x.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "two"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if commits, err := g.getCommitsWithMeta("--output=x", "HEAD"); err != nil || len(commits) != 1 {
		t.Errorf("dash tag range: got %v, %v", commits, err)
	}
	if keys, err := g.getHistoricalContributors("--output=x"); err != nil || len(keys) == 0 {
		t.Errorf("dash tag history: got %v, %v", keys, err)
	}

	commits, err := g.getCommitsWithMeta("HEAD", "HEAD")
	if err != nil || len(commits) != 0 {
		t.Errorf("empty range: got %v, %v", commits, err)
	}
	if keys, err := g.getHistoricalContributors("HEAD"); err != nil || len(keys) == 0 {
		t.Errorf("history: got %v, %v", keys, err)
	}
	if keys, err := g.getHistoricalContributors("no-such-ref"); err != nil || len(keys) != 0 {
		t.Errorf("unknown ref: got %v, %v", keys, err)
	}
}
