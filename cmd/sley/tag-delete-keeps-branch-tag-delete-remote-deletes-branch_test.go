//go:build integration

package main

import (
	"cmp"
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
		refusal string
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
		{name: "pushed tag and a branch that starts with refs/tags/", tag: "v1.0.0", branch: "refs/tags/v1.0.0", pushed: true, refusal: "matches more than one"},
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
			// The tag goes first: git reads its ref as a branch that starts with refs/tags/.
			if tt.pushed {
				gitOutput(t, dir, "push", "-q", "origin", tagRef+":"+tagRef)
			}
			if tt.branch != "" {
				gitOutput(t, dir, "push", "-q", "origin", "HEAD:refs/heads/"+tt.branch)
				want = append(want, "refs/heads/"+tt.branch)
			}
			if tt.refusal != "" {
				want = append(want, tagRef)
			}
			slices.Sort(want)

			out, err := runSley(t, dir, "tag", "delete", tt.tag, "--remote")

			refusal := cmp.Or(tt.refusal, "remote ref does not exist")

			if tt.deleted {
				if err != nil || !strings.Contains(out, "Deleted remote tag") {
					t.Errorf("got error %v and output %q, want a deleted remote tag", err, out)
				}
			} else if err == nil || !strings.Contains(out, refusal) || strings.Contains(out, "Deleted remote tag") {
				t.Errorf("got error %v and output %q, want %q", err, out, refusal)
			}

			got := strings.Fields(gitOutput(t, remote, "for-each-ref", "--format=%(refname)"))
			if !slices.Equal(got, want) {
				t.Errorf("got remote refs %v, want %v", got, want)
			}
		})
	}
}

// git push writes to the push URLs of origin, not to the URL that git fetches.
func TestRegression_TagDeleteRemoteKeepsBranch_PushURL(t *testing.T) {
	const (
		tag    = "refs/tags/v1.0.0"
		branch = "refs/heads/refs/tags/v1.0.0"
		main   = "refs/heads/main"
	)

	// Each value is the ref that the repository has in addition to main.
	tests := []struct {
		name    string
		fetch   string
		push    []string
		deleted bool
	}{
		{name: "tag only on the fetch repository", fetch: tag, push: []string{""}},
		{name: "tag only on the push repository", push: []string{tag}, deleted: true},
		{name: "tag only on the second push repository", push: []string{"", tag}, deleted: true},
		{name: "branch that starts with refs/tags/ on the second push repository", push: []string{tag, branch}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".version":   "1.0.0\n",
				".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n",
			})
			gitOutput(t, dir, "update-ref", tag, "HEAD")

			newRemote := func(ref string) string {
				remote := t.TempDir()
				gitOutput(t, remote, "init", "-q", "--bare")
				gitOutput(t, dir, "push", "-q", remote, "HEAD:"+main)
				if ref != "" {
					gitOutput(t, dir, "push", "-q", remote, "HEAD:"+ref)
				}
				return remote
			}
			gitOutput(t, dir, "remote", "add", "origin", newRemote(tt.fetch))
			remotes := make([]string, len(tt.push))
			for i, ref := range tt.push {
				remotes[i] = newRemote(ref)
				gitOutput(t, dir, "config", "--add", "remote.origin.pushurl", remotes[i])
			}

			out, err := runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")

			if tt.deleted {
				if err != nil || !strings.Contains(out, "Deleted remote tag") {
					t.Errorf("got error %v and output %q, want a deleted remote tag", err, out)
				}
			} else if err == nil || !strings.Contains(out, "remote ref does not exist") {
				t.Errorf("got error %v and output %q, want %q", err, out, "remote ref does not exist")
			}

			for i, ref := range tt.push {
				want := []string{main}
				if ref != "" && (!tt.deleted || ref != tag) {
					want = append(want, ref)
				}
				got := strings.Fields(gitOutput(t, remotes[i], "for-each-ref", "--format=%(refname)"))
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("push repository %d: got refs %v, want %v", i, got, want)
				}
			}
		})
	}
}
