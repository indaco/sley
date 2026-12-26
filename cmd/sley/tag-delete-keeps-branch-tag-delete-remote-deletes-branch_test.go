//go:build integration

package main

import (
	"slices"
	"strings"
	"testing"
)

func TestRegression_TagDeleteRemoteKeepsBranch(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		branch  string
		pushed  bool
		deleted bool
	}{
		{name: "branch with the tag name", tag: "v1.0.0", branch: "v1.0.0"},
		{name: "branch with the module tag name", tag: "cobra/v1.0.0", branch: "cobra/v1.0.0"},
		{name: "tag that starts with heads/", tag: "heads/dev", branch: "dev"},
		{name: "tag that starts with refs/heads/", tag: "refs/heads/dev", branch: "dev"},
		{name: "branch that starts with refs/tags/", tag: "v1.0.0", branch: "refs/tags/v1.0.0"},
		{name: "tag and branch on the remote", tag: "v1.0.0", branch: "v1.0.0", pushed: true, deleted: true},
		{name: "pushed tag that starts with heads/", tag: "heads/dev", branch: "dev", pushed: true, deleted: true},
		{name: "pushed tag, no branch", tag: "v1.0.0", pushed: true, deleted: true},
		{name: "pushed tag that starts with a plus", tag: "+x", pushed: true, deleted: true},
		{name: "local tag, no branch", tag: "v1.0.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remote := t.TempDir()
			gitOutput(t, remote, "init", "-q", "--bare")

			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".version":   "1.0.0\n",
				".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n",
			})
			gitOutput(t, dir, "remote", "add", "origin", remote)

			// Full names, so that no setup step depends on how git reads a short name.
			tagRef := "refs/tags/" + tt.tag
			gitOutput(t, dir, "update-ref", tagRef, "HEAD")
			gitOutput(t, dir, "push", "-q", "origin", "HEAD:refs/heads/main")
			want := []string{"refs/heads/main"}
			if tt.branch != "" {
				gitOutput(t, dir, "push", "-q", "origin", "HEAD:refs/heads/"+tt.branch)
				want = append(want, "refs/heads/"+tt.branch)
			}
			if tt.pushed {
				gitOutput(t, dir, "push", "-q", "origin", tagRef+":"+tagRef)
			}
			slices.Sort(want)

			out, err := runSley(t, dir, "tag", "delete", tt.tag, "--remote")

			if tt.deleted {
				if err != nil || !strings.Contains(out, "Deleted remote tag") {
					t.Errorf("got error %v and output %q, want a deleted remote tag", err, out)
				}
			} else if err == nil || !strings.Contains(out, "remote ref does not exist") || strings.Contains(out, "Deleted remote tag") {
				t.Errorf("got error %v and output %q, want %q", err, out, "remote ref does not exist")
			}

			got := strings.Fields(gitOutput(t, remote, "for-each-ref", "--format=%(refname)"))
			if !slices.Equal(got, want) {
				t.Errorf("got remote refs %v, want %v", got, want)
			}
		})
	}
}
