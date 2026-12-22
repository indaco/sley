package gitenv

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

func init() { unset() }

// unset removes the variables that git lists as local to one repository.
func unset() {
	// Without git, no test can touch a repository.
	out, err := exec.CommandContext(context.Background(), "git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		return
	}
	for name := range strings.FieldsSeq(string(out)) {
		_ = os.Unsetenv(name)
	}
}
