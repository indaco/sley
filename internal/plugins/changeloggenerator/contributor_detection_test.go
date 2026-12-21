package changeloggenerator

import (
	"os/exec"
	"testing"
)

func TestExtractUsername_GitLabPrivateEmail(t *testing.T) {
	tests := []struct {
		email, user string
	}{
		{"123-jdoe@users.noreply.gitlab.com", "jdoe"},
		{"123-j-doe@users.noreply.gitlab.com", "j-doe"},
		{"jdoe@users.noreply.gitlab.com", "jdoe"},
		{"2024-jdoe@noreply.gitlab.com", "2024-jdoe"},
		{"123-bot[bot]@users.noreply.gitlab.com", ""},
	}

	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			if user, _ := extractUsername(tt.email, "Doe, Jane", nil); user != tt.user {
				t.Errorf("got %q, want %q", user, tt.user)
			}
		})
	}
}

func TestGetNewContributors_OrderDoesNotMatter(t *testing.T) {
	g := NewGitOps()
	g.GetHistoricalContributorsFn = func(string) (map[string]struct{}, error) {
		_, keep := newContributorKeys("old@x.com", "Jroe", "jroe")
		keys := map[string]struct{}{}
		addKeys(keys, keep)
		return keys, nil
	}
	// The newest commit comes first. Only the older one is tied to the history,
	// through its email.
	newer := CommitInfo{Author: "Roe, Jane", AuthorEmail: "new@x.com"}
	older := CommitInfo{Author: "Roe, Jane", AuthorEmail: "old@x.com"}

	for name, commits := range map[string][]CommitInfo{"newest first": {newer, older}, "oldest first": {older, newer}} {
		t.Run(name, func(t *testing.T) {
			got, err := g.getNewContributors(commits, "v1.0.0")
			if err != nil || len(got) != 0 {
				t.Errorf("got %v, %v, want none", got, err)
			}
		})
	}
}

func TestGetRemoteInfo_SSHAlias(t *testing.T) {
	tests := []struct {
		name, url, ssh, host, provider string
	}{
		{"alias", "git@github-work:a/r.git", "user git\nhostname github.com\n", "github.com", "github"},
		{"port 443 host", "git@gh:a/r.git", "hostname ssh.github.com\n", "github.com", "github"},
		{"GitLab port 443 host", "git@gl:a/r.git", "hostname altssh.gitlab.com\n", "gitlab.com", "gitlab"},
		{"no hostname line", "git@gh:a/r.git", "user git\n", "gh", "custom"},
		{"ssh fails", "git@gh:a/r.git", "", "gh", "custom"},
		{"full host is not asked", "git@example.org:a/r.git", "hostname github.com\n", "example.org", "custom"},
		{"https is not asked", "https://gh/a/r.git", "hostname github.com\n", "gh", "custom"},
		{"unsafe name is not asked", "git@-oProxyCommand=x:a/r.git", "hostname github.com\n", "-oProxyCommand=x", "custom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewGitOps()
			g.ExecCommandFn = func(name string, _ ...string) *exec.Cmd {
				switch {
				case name == "git":
					return exec.Command("printf", "%s", tt.url)
				case tt.ssh == "":
					return exec.Command("false")
				default:
					return exec.Command("printf", "%s", tt.ssh)
				}
			}

			got, err := g.getRemoteInfo()
			if err != nil || got.Host != tt.host || got.Provider != tt.provider {
				t.Errorf("got %+v, %v, want host %q provider %q", got, err, tt.host, tt.provider)
			}
		})
	}
}
