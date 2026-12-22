package gitenv

import (
	"os"
	"testing"
)

func TestUnset(t *testing.T) {
	names := []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"}
	for _, name := range names {
		t.Setenv(name, "/nowhere")
	}
	t.Setenv("GIT_AUTHOR_NAME", "kept")

	unset()

	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			t.Errorf("%s = %q, want unset", name, value)
		}
	}
	if got := os.Getenv("GIT_AUTHOR_NAME"); got != "kept" {
		t.Errorf("GIT_AUTHOR_NAME = %q, want kept", got)
	}
}

func TestUnset_NoGit(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv("GIT_DIR", "/nowhere")

	unset()

	if got := os.Getenv("GIT_DIR"); got != "/nowhere" {
		t.Errorf("GIT_DIR = %q, want it unchanged", got)
	}
}
