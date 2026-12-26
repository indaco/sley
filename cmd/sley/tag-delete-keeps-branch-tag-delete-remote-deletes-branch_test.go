//go:build integration

package main

import (
	"cmp"
	"net/http/cgi" //nolint:gosec // G504 is about Go before 1.6.3
	"net/http/httptest"
	"os"
	"path/filepath"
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
		tag     = "refs/tags/v1.0.0"
		branch  = "refs/heads/refs/tags/v1.0.0"
		missing = "remote ref does not exist"
		taken   = "also matches a different ref"
	)

	// Each list has the refs that the repository has in addition to main.
	tests := []struct {
		name    string
		fetch   []string
		push    [][]string
		refusal string
	}{
		{name: "tag only on the fetch repository", fetch: []string{tag}, push: [][]string{nil}, refusal: missing},
		{name: "tag only on the push repository", push: [][]string{{tag}}},
		{name: "tag only on the second push repository", push: [][]string{nil, {tag}}},
		{name: "branch that starts with refs/tags/ on the second push repository", push: [][]string{{tag}, {branch}}, refusal: taken},
		{name: "tag and that branch on the second push repository", push: [][]string{{tag}, {tag, branch}}, refusal: "matches more than one"},
		{name: "longer ref that the delete cannot match", push: [][]string{{tag}, {"refs/foo/refs/tags/v1.0.0"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := initTagDeleteRepo(t)
			gitOutput(t, dir, "remote", "add", "origin", newBareRemote(t, dir, t.TempDir(), tt.fetch...))
			remotes := make([]string, len(tt.push))
			for i, refs := range tt.push {
				remotes[i] = newBareRemote(t, dir, t.TempDir(), refs...)
				gitOutput(t, dir, "config", "--add", "remote.origin.pushurl", remotes[i])
			}

			assertTagDelete(t, dir, tt.refusal)

			for i, refs := range tt.push {
				if tt.refusal == "" {
					refs = slices.DeleteFunc(slices.Clone(refs), func(ref string) bool { return ref == tag })
				}
				assertRemoteRefs(t, remotes[i], refs...)
			}
		})
	}
}

// The check must reach the repository in the same way as the delete.
func TestRegression_TagDeleteRemoteKeepsBranch_Config(t *testing.T) {
	const tag = "refs/tags/v1.0.0"

	// pushInsteadOf sends the delete to the real host, and insteadOf sends the
	// fetch to the mirror.
	mirrored := func(t *testing.T, dir string, mirrorRefs, hostRefs []string) (string, string) {
		mirrorRoot, hostRoot := t.TempDir(), t.TempDir()
		mirror := newBareRemote(t, dir, filepath.Join(mirrorRoot, "r.git"), mirrorRefs...)
		host := newBareRemote(t, dir, filepath.Join(hostRoot, "r.git"), hostRefs...)
		gitOutput(t, dir, "remote", "add", "origin", host)
		gitOutput(t, dir, "config", "url."+mirrorRoot+"/.insteadOf", hostRoot+"/")
		gitOutput(t, dir, "config", "url."+hostRoot+"/.pushInsteadOf", hostRoot+"/")
		return mirror, host
	}

	t.Run("insteadOf with the tag only on the mirror", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		mirror, host := mirrored(t, dir, []string{tag}, nil)

		assertTagDelete(t, dir, "remote ref does not exist")
		assertRemoteRefs(t, mirror, tag)
		assertRemoteRefs(t, host)
	})

	t.Run("insteadOf with the tag only on the real host", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		_, host := mirrored(t, dir, nil, []string{tag})

		assertTagDelete(t, dir, "")
		assertRemoteRefs(t, host)
	})

	t.Run("origin only in the environment", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		remote := newBareRemote(t, dir, t.TempDir(), tag)
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "remote.origin.url")
		t.Setenv("GIT_CONFIG_VALUE_0", remote)

		assertTagDelete(t, dir, "")
		assertRemoteRefs(t, remote)
	})

	t.Run("push.recurseSubmodules that pushes nothing", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		remote := newBareRemote(t, dir, t.TempDir(), tag)
		gitOutput(t, dir, "remote", "add", "origin", remote)
		gitOutput(t, dir, "config", "push.recurseSubmodules", "only")

		assertTagDelete(t, dir, "")
		assertRemoteRefs(t, remote)
	})

	t.Run("push.followTags with a tag that is not on the remote", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		remote := newBareRemote(t, dir, t.TempDir(), tag)
		gitOutput(t, dir, "remote", "add", "origin", remote)
		gitOutput(t, dir, "tag", "-a", "v0.9.0", "-m", "not pushed")
		gitOutput(t, dir, "config", "push.followTags", "true")

		assertTagDelete(t, dir, "")
		assertRemoteRefs(t, remote)
	})

	t.Run("origin behind remote.origin.proxy", func(t *testing.T) {
		dir := initTagDeleteRepo(t)
		backend := filepath.Join(gitOutput(t, dir, "--exec-path"), "git-http-backend")
		if _, err := os.Stat(backend); err != nil {
			// A skip does not show in CI, because go test prints only "ok".
			if os.Getenv("CI") != "" {
				t.Fatalf("this test needs git-http-backend: %v", err)
			}
			t.Skipf("this test needs git-http-backend: %v", err)
		}
		// A match of NO_PROXY goes around remote.origin.proxy.
		t.Setenv("NO_PROXY", "")
		t.Setenv("no_proxy", "")
		root := t.TempDir()
		remote := newBareRemote(t, dir, filepath.Join(root, "r.git"), tag)
		gitOutput(t, remote, "config", "http.receivepack", "true")
		proxy := httptest.NewServer(&cgi.Handler{
			Path: backend,
			Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
		})
		t.Cleanup(proxy.Close)
		// The host does not exist, so only the proxy can reach it.
		gitOutput(t, dir, "remote", "add", "origin", "http://host.invalid/r.git")
		gitOutput(t, dir, "config", "remote.origin.proxy", proxy.URL)

		assertTagDelete(t, dir, "")
		assertRemoteRefs(t, remote)
	})
}

func initTagDeleteRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".version":   "1.0.0\n",
		".sley.yaml": "plugins:\n  tag-manager:\n    enabled: true\n",
	})
	gitOutput(t, dir, "update-ref", "refs/tags/v1.0.0", "HEAD")
	return dir
}

// newBareRemote makes a repository with main and the refs. A tag must come
// before a branch that starts with refs/tags/.
func newBareRemote(t *testing.T, dir, path string, refs ...string) string {
	t.Helper()
	gitOutput(t, dir, "init", "-q", "--bare", path)
	gitOutput(t, dir, "push", "-q", path, "HEAD:refs/heads/main")
	for _, ref := range refs {
		gitOutput(t, dir, "push", "-q", path, "HEAD:"+ref)
	}
	return path
}

// assertTagDelete runs the delete. An empty refusal means that it must succeed.
func assertTagDelete(t *testing.T, dir, refusal string) {
	t.Helper()
	out, err := runSley(t, dir, "tag", "delete", "v1.0.0", "--remote")

	if refusal == "" {
		if err != nil || !strings.Contains(out, "Deleted remote tag") {
			t.Errorf("got error %v and output %q, want a deleted remote tag", err, out)
		}
	} else if err == nil || !strings.Contains(out, refusal) {
		t.Errorf("got error %v and output %q, want %q", err, out, refusal)
	}
}

// assertRemoteRefs checks that the remote has main, these refs and no other ref.
func assertRemoteRefs(t *testing.T, remote string, refs ...string) {
	t.Helper()
	want := append([]string{"refs/heads/main"}, refs...)
	slices.Sort(want)
	got := strings.Fields(gitOutput(t, remote, "for-each-ref", "--format=%(refname)"))
	if !slices.Equal(got, want) {
		t.Errorf("got refs of %s %v, want %v", remote, got, want)
	}
}
