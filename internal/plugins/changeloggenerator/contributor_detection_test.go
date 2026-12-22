package changeloggenerator

import (
	"os/exec"
	"reflect"
	"testing"
	"time"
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
	// asked is the host that ssh must get, or "" when ssh must not run.
	tests := []struct {
		name, url, ssh, asked, host, provider string
	}{
		{"alias", "git@github-work:a/r.git", "user git\nhostname github.com\n", "github-work", "github.com", "github"},
		{"dotted alias", "git@github.com-work:a/r.git", "hostname github.com\n", "github.com-work", "github.com", "github"},
		{"port 443 host", "git@gh:a/r.git", "hostname ssh.github.com\n", "gh", "github.com", "github"},
		{"GitLab port 443 host", "git@gl:a/r.git", "hostname altssh.gitlab.com\n", "gl", "gitlab.com", "gitlab"},
		{"Bitbucket port 443 host", "git@bb:a/r.git", "hostname altssh.bitbucket.org\n", "bb", "bitbucket.org", "bitbucket"},
		{"Bitbucket SSH host", "git@bb:a/r.git", "hostname ssh.bitbucket.org\n", "bb", "bitbucket.org", "bitbucket"},
		{"dotless alias of a self-hosted host", "git@work:a/r.git", "hostname github.example.com\n", "work", "github.example.com", "custom"},
		{"IP address", "git@gitserver:a/r.git", "hostname 10.0.0.5\n", "gitserver", "gitserver", "custom"},
		{"IPv6 address", "git@gitserver:a/r.git", "hostname ::ffff:10.0.0.5\n", "gitserver", "gitserver", "custom"},
		{"localhost", "git@gitserver:a/r.git", "hostname localhost\n", "gitserver", "gitserver", "custom"},
		{"dotted self-hosted host keeps its name", "git@git.example.org:a/r.git", "hostname node1.example.org\n", "git.example.org", "git.example.org", "custom"},
		{"no hostname line", "git@gh:a/r.git", "user git\n", "gh", "gh", "custom"},
		{"ssh fails", "git@gh:a/r.git", "", "gh", "gh", "custom"},
		{"known host is not asked", "git@gitlab.com:a/r.git", "hostname github.com\n", "", "gitlab.com", "gitlab"},
		{"https is not asked", "https://gh/a/r.git", "hostname github.com\n", "", "gh", "custom"},
		{"unsafe name is not asked", "git@-oProxyCommand=x:a/r.git", "hostname github.com\n", "", "-oProxyCommand=x", "custom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked [][]string
			g := NewGitOps()
			g.ExecCommandFn = func(name string, args ...string) *exec.Cmd {
				if name == "git" {
					return exec.Command("printf", "%s", tt.url)
				}
				asked = append(asked, append([]string{name}, args...))
				if tt.ssh == "" {
					return exec.Command("false")
				}
				return exec.Command("printf", "%s", tt.ssh)
			}

			got, err := g.getRemoteInfo()
			if err != nil || got.Host != tt.host || got.Provider != tt.provider {
				t.Errorf("got %+v, %v, want host %q provider %q", got, err, tt.host, tt.provider)
			}
			var want [][]string
			if tt.asked != "" {
				want = [][]string{{"ssh", "-G", tt.asked}}
			}
			if !reflect.DeepEqual(asked, want) {
				t.Errorf("ssh calls %q, want %q", asked, want)
			}
		})
	}
}

func TestResolveSSHAlias_Timeout(t *testing.T) {
	defer func(d time.Duration) { sshTimeout = d }(sshTimeout)
	sshTimeout = 50 * time.Millisecond

	g := NewGitOps()
	g.ExecCommandFn = func(string, ...string) *exec.Cmd { return exec.Command("sleep", "30") }

	start := time.Now()
	if got := g.resolveSSHAlias("gh"); got != "gh" || time.Since(start) > 10*time.Second {
		t.Errorf("got %q after %v, want the alias at once", got, time.Since(start))
	}
}

func TestResolveSSHAlias_NoSSH(t *testing.T) {
	g := NewGitOps()
	g.ExecCommandFn = func(string, ...string) *exec.Cmd { return exec.Command("sley-no-such-ssh") }

	if got := g.resolveSSHAlias("work"); got != "work" {
		t.Errorf("got %q, want the alias", got)
	}
}

// A child of "Match exec" keeps the pipe open after ssh stops.
func TestResolveSSHAlias_OpenPipe(t *testing.T) {
	g := NewGitOps()
	g.ExecCommandFn = func(string, ...string) *exec.Cmd { return exec.Command("sh", "-c", "sleep 5 &") }

	start := time.Now()
	if got := g.resolveSSHAlias("work"); got != "work" {
		t.Errorf("got %q, want the alias", got)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("waited %v for the child", d)
	}
}
