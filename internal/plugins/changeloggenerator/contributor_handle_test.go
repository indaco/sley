package changeloggenerator

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
)

const noHandleName = "Doe, Jane (ACME)"

func newContributorGenerator(t *testing.T, contrib *ContributorsConfig) *Generator {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Contributors = contrib
	g, err := NewGenerator(cfg, NewGitOps())
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	return g
}

func TestWriteContributorEntry_NoUsername(t *testing.T) {
	remote := &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"}
	contrib := Contributor{Name: noHandleName, Email: "jane.doe@example.com"}
	plain := "- " + noHandleName + "\n"

	tests := []struct {
		name     string
		format   string
		showName bool
		remote   *RemoteInfo
		want     string
	}{
		{name: "default format", showName: true, remote: remote, want: plain},
		{name: "default format without name", remote: remote, want: plain},
		{name: "no remote", showName: true, want: plain},
		{name: "custom format without username", format: "* {{.Name}} <{{.Host}}>", remote: remote, want: "* " + noHandleName + " <github.example.com>\n"},
		{name: "custom format with username runs as is", format: "- @{{.Username}}", remote: remote, want: "- @\n"},
		{name: "template parse error", format: "{{.Name", remote: remote, want: plain},
		{name: "template execution error", format: "{{.Missing}}", remote: remote, want: plain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format, ShowName: tt.showName})

			var sb strings.Builder
			g.writeContributorEntry(&sb, contrib, tt.remote)

			if got := sb.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWriteNewContributorEntry_NoUsername(t *testing.T) {
	remote := &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"}
	base := "https://github.example.com/acme/app"
	first := "* " + noHandleName + " made their first contribution"

	tests := []struct {
		name   string
		format string
		pr     string
		hash   string
		remote *RemoteInfo
		want   string
	}{
		{name: "PR", pr: "7", remote: remote, want: first + " in [#7](" + base + "/pull/7)\n"},
		{name: "commit", hash: "abc1234", remote: remote, want: first + " in [abc1234](" + base + "/commit/abc1234)\n"},
		{name: "no remote", pr: "7", want: first + " in #7\n"},
		{name: "parse error with PR", format: "{{.Name", pr: "7", remote: remote, want: first + " in [#7](" + base + "/pull/7)\n"},
		{name: "parse error with PR, no remote", format: "{{.Name", pr: "7", want: first + " in #7\n"},
		{name: "execution error with commit", format: "{{.Missing}}", hash: "abc1234", remote: remote, want: first + " in abc1234\n"},
		{name: "execution error with nothing", format: "{{.Missing}}", remote: remote, want: first + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{NewContributorsFormat: tt.format})
			nc := NewContributor{
				Contributor: Contributor{Name: noHandleName},
				PRNumber:    tt.pr,
				FirstCommit: CommitInfo{ShortHash: tt.hash},
			}

			var sb strings.Builder
			g.writeNewContributorEntry(&sb, &nc, tt.remote)

			if got := sb.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A guessed username has no host of its own.
func TestWriteNewContributorFallback_GuessedUsername(t *testing.T) {
	g := newContributorGenerator(t, &ContributorsConfig{NewContributorsFormat: "{{.Name"})
	nc := NewContributor{Contributor: Contributor{Name: "New Person", Username: "newperson"}, PRNumber: "7"}

	var sb strings.Builder
	g.writeNewContributorEntry(&sb, &nc, &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"})

	want := "* @newperson made their first contribution in [#7](https://github.example.com/acme/app/pull/7)\n"
	if got := sb.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFormatGitHubCommitEntry_NoUsername(t *testing.T) {
	tests := []struct {
		name   string
		author string
		want   string
	}{
		{name: "plain name", author: noHandleName, want: "* one by " + noHandleName + " in #7\n"},
		{name: "empty author", author: "", want: "* one in #7\n"},
		{name: "blank author", author: "   ", want: "* one in #7\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &GroupedCommit{
				ParsedCommit: &ParsedCommit{
					CommitInfo:  CommitInfo{Author: tt.author, AuthorEmail: "jane.doe@example.com"},
					Description: "one",
					PRNumber:    "7",
				},
			}

			if got := formatGitHubCommitEntry(c, nil, nil); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetNewContributors_NoUsername(t *testing.T) {
	jane := CommitInfo{Author: noHandleName, AuthorEmail: "Jane.Doe@example.com", ShortHash: "a1", Subject: "feat: one"}
	john := CommitInfo{Author: "Roe, John", AuthorEmail: "john@example.com", ShortHash: "b1", Subject: "feat: two"}

	tests := []struct {
		name    string
		history []string
		extra   []CommitInfo
		want    []string
	}{
		{name: "two authors stay separate and are listed once", want: []string{"Jane.Doe@example.com", "john@example.com"}},
		{name: "blank author name is skipped", extra: []CommitInfo{{Author: "  ", AuthorEmail: "blank@example.com"}}, want: []string{"Jane.Doe@example.com", "john@example.com"}},
		{name: "email in history, other case", history: []string{"jane.doe@EXAMPLE.com" + s + noHandleName}, want: []string{"john@example.com"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewGitOps()
			g.ExecCommandFn = fakeExecCommand
			const key = "git log --format=%ae\x1f%an v1.0.0"
			fakeGitCommands[key] = strings.Join(tt.history, "\n")
			t.Cleanup(func() { delete(fakeGitCommands, key) })

			again := jane
			again.ShortHash = "a2"
			got, err := g.getNewContributors(append([]CommitInfo{jane, again, john}, tt.extra...), "v1.0.0")
			if err != nil {
				t.Fatalf("getNewContributors: %v", err)
			}

			var emails []string
			for _, nc := range got {
				emails = append(emails, nc.Email)
				if nc.Username != "" {
					t.Errorf("username = %q, want empty", nc.Username)
				}
			}
			if !slices.Equal(emails, tt.want) {
				t.Errorf("got %v, want %v", emails, tt.want)
			}
		})
	}
}

func TestUsernamesMap_Outputs(t *testing.T) {
	usernames := map[string]string{"jane.doe@example.com": "jdoe"}
	remote := &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"}
	commit := CommitInfo{Author: noHandleName, AuthorEmail: "Jane.Doe@example.com"}

	g := NewGitOps()
	g.Usernames = usernames

	t.Run("contributors", func(t *testing.T) {
		got := g.GetContributorsFn([]CommitInfo{commit})
		if len(got) != 1 || got[0].Username != "jdoe" {
			t.Errorf("got %+v, want username jdoe", got)
		}
	})

	t.Run("new contributors", func(t *testing.T) {
		g.GetHistoricalContributorsFn = func(string) (map[string]struct{}, error) { return nil, nil }
		got, err := g.getNewContributors([]CommitInfo{commit}, "v1.0.0")
		if err != nil {
			t.Fatalf("getNewContributors: %v", err)
		}
		if len(got) != 1 || got[0].Username != "jdoe" {
			t.Errorf("got %+v, want username jdoe", got)
		}
	})

	grouped := map[string][]*GroupedCommit{"x": {{ParsedCommit: &ParsedCommit{CommitInfo: commit, Description: "one"}}}}
	breaking := map[string][]*GroupedCommit{"x": {{ParsedCommit: &ParsedCommit{CommitInfo: commit, Description: "one", Breaking: true}}}}
	for _, tt := range []struct {
		name    string
		contrib *ContributorsConfig
		grouped map[string][]*GroupedCommit
		want    string
	}{
		{name: "github format", contrib: &ContributorsConfig{Usernames: usernames}, grouped: grouped, want: "* one by @jdoe\n"},
		{name: "github format breaking", contrib: &ContributorsConfig{Usernames: usernames}, grouped: breaking, want: "* one by @jdoe\n"},
		{name: "github format without contributors config", grouped: grouped, want: "* one by " + noHandleName + "\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &GitHubFormatter{config: &Config{Contributors: tt.contrib}}
			got := f.FormatChangelog("v1.1.0", "v1.0.0", tt.grouped, []string{"x"}, remote)
			if !strings.Contains(got, tt.want) {
				t.Errorf("got %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestUsernamesConfig_Wiring(t *testing.T) {
	cfg := &config.ChangelogGeneratorConfig{
		Enabled: true,
		Contributors: &config.ContributorsConfig{
			Enabled: true,
			Usernames: map[string]string{
				"Jane.Doe@Example.com": "jdoe",
				"B@example.com":        "upper",
				"b@example.com":        "lower",
			},
		},
	}
	// Keys that differ only in case: the last one in sorted order wins.
	want := map[string]string{"jane.doe@example.com": "jdoe", "b@example.com": "lower"}

	p, err := NewChangelogGenerator(FromConfigStruct(cfg))
	if err != nil {
		t.Fatalf("NewChangelogGenerator: %v", err)
	}
	if !maps.Equal(p.gitOps.Usernames, want) {
		t.Errorf("got %v, want %v", p.gitOps.Usernames, want)
	}

	t.Run("no contributors config", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Contributors = nil
		p, err := NewChangelogGenerator(cfg)
		if err != nil {
			t.Fatalf("NewChangelogGenerator: %v", err)
		}
		if p.gitOps.Usernames != nil {
			t.Errorf("got %v, want nil", p.gitOps.Usernames)
		}
	})
}
