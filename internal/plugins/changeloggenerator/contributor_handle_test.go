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
		{name: "unguarded custom format falls back to the name", format: "- @{{.Username}}", remote: remote, want: "- Doe, Jane (ACME)\n"},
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
		{name: "execution error with commit", format: "{{.Missing}}", hash: "abc1234", remote: remote, want: first + " in [abc1234](" + base + "/commit/abc1234)\n"},
		{name: "execution error with commit, no host", format: "{{.Missing}}", hash: "abc1234", remote: &RemoteInfo{Owner: "acme"}, want: first + " in abc1234\n"},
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
			const key = "git log --format=%ae\x1f%an --end-of-options v1.0.0"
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

func TestNewContributorLinks_UseRemoteHost(t *testing.T) {
	remote := &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"}
	octo := Contributor{Name: "Octo", Username: "octo", Host: "github.com"}
	g := newContributorGenerator(t, &ContributorsConfig{})

	for _, tt := range []struct {
		name string
		nc   NewContributor
		want string
	}{
		{"PR", NewContributor{Contributor: octo, PRNumber: "7"}, "(https://github.example.com/acme/app/pull/7)"},
		{"commit", NewContributor{Contributor: octo, FirstCommit: CommitInfo{ShortHash: "abc"}}, "(https://github.example.com/acme/app/commit/abc)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var sb strings.Builder
			g.writeNewContributorEntry(&sb, &tt.nc, remote)
			got := sb.String()
			if !strings.Contains(got, tt.want) || !strings.Contains(got, "(https://github.com/octo)") {
				t.Errorf("got %q, want profile on github.com and %q", got, tt.want)
			}
		})
	}
}

func TestExtractUsername_BotNoreply(t *testing.T) {
	for _, email := range []string{
		"49699333+dependabot[bot]@users.noreply.github.com",
		"renovate[bot]@noreply.gitlab.com",
		"x[bot]@noreply.codeberg.org",
	} {
		// The author name is a valid handle of some other account: do not guess.
		if user, host := extractUsername(email, "Renovate", nil); user != "" || host != "" {
			t.Errorf("extractUsername(%q) = %q, %q, want empty", email, user, host)
		}
	}
}

func TestGetContributors_OneEntryPerIdentity(t *testing.T) {
	g := NewGitOps()
	g.Usernames = map[string]string{"work@example.com": "JDoe", "home@example.com": "jdoe"}

	got := g.getContributors([]CommitInfo{
		{Author: "J Work", AuthorEmail: "work@example.com"},
		{Author: "J Home", AuthorEmail: "home@example.com"},
		{Author: noHandleName, AuthorEmail: "a@example.com"},
		{Author: noHandleName, AuthorEmail: "b@example.com"},
		{Author: "Roe, John", AuthorEmail: "c@example.com"},
		{Author: "  ", AuthorEmail: "blank@example.com"},
	})

	var names []string
	for _, c := range got {
		names = append(names, c.Name)
	}
	if want := []string{"J Work", noHandleName, "Roe, John"}; !slices.Equal(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

func TestGetNewContributors_SamePerson(t *testing.T) {
	commit := func(name, email string) CommitInfo { return CommitInfo{Author: name, AuthorEmail: email} }

	tests := []struct {
		name    string
		history string
		commits []CommitInfo
		want    int
	}{
		{"new email, same name", "old@example.com" + s + noHandleName, []CommitInfo{commit(noHandleName, "new@example.com")}, 0},
		{"same email, name is now a handle", "a@example.com" + s + noHandleName, []CommitInfo{commit("jdoe", "a@example.com")}, 0},
		{"same email, name is no longer a handle", "a@example.com" + s + "jdoe", []CommitInfo{commit(noHandleName, "a@example.com")}, 0},
		{"username differs in case", "1+JDoe@users.noreply.github.com" + s + "J", []CommitInfo{commit("jdoe", "a@example.com")}, 0},
		{"two emails in one release", "", []CommitInfo{commit(noHandleName, "a@example.com"), commit(noHandleName, "b@example.com")}, 1},
		{"shared email, two handles", "", []CommitInfo{commit("alice", "dev@x.com"), commit("bob", "dev@x.com")}, 2},
		{"shared email, other handle in history", "dev@x.com" + s + "alice", []CommitInfo{commit("bob", "dev@x.com")}, 1},
		{"a name is not a username", "1+renovate[bot]@users.noreply.github.com" + s + "Renovate", []CommitInfo{commit("renovate", "r@x.com")}, 1},
		{"shared email, no username first", "dev@x.com" + s + "alice", []CommitInfo{commit(noHandleName, "dev@x.com"), commit("bob", "dev@x.com")}, 1},
		{"shared email, no username last", "dev@x.com" + s + "alice", []CommitInfo{commit("bob", "dev@x.com"), commit(noHandleName, "dev@x.com")}, 1},
		{"shared email, only no username", "dev@x.com" + s + "alice", []CommitInfo{commit(noHandleName, "dev@x.com")}, 0},
		{"a known name makes the joined username known", "old@x.com" + s + noHandleName, []CommitInfo{commit(noHandleName, "dev@x.com"), commit("bob", "dev@x.com")}, 0},
		{"a shared email after a name change", "a@x.com" + s + "Doe, Jane (ACME)", []CommitInfo{commit("Doe, Jane (NewCo)", "a@x.com"), commit("Doe, Jane (NewCo)", "b@x.com"), commit("jdoe", "b@x.com")}, 0},
		{"two shared addresses", "a@x.com" + s + "Doe, Ann", []CommitInfo{commit("Doe, Jo", "b@x.com"), commit("bob", "b@x.com"), commit("Doe, Jo", "c@x.com"), commit("carol", "b@x.com"), commit("Doe, Ann", "c@x.com")}, 0},
		{"two shared addresses, other order", "a@x.com" + s + "Doe, Ann", []CommitInfo{commit("Doe, Ann", "c@x.com"), commit("carol", "b@x.com"), commit("bob", "b@x.com"), commit("Doe, Jo", "c@x.com"), commit("Doe, Jo", "b@x.com")}, 0},
		{"blank author takes no email from a release author", "", []CommitInfo{commit("  ", "x@x.com"), commit("jdoe", "x@x.com")}, 1},
		{"blank author in the history takes no email", "dev@x.com" + s + "  ", []CommitInfo{commit("bob", "dev@x.com")}, 1},
		{"blank author takes no email from the history", "dev@x.com" + s + "alice", []CommitInfo{commit("  ", "dev@x.com"), commit("bob", "dev@x.com")}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewGitOps()
			g.ExecCommandFn = fakeExecCommand
			const key = "git log --format=%ae\x1f%an --end-of-options v1.0.0"
			fakeGitCommands[key] = tt.history
			t.Cleanup(func() { delete(fakeGitCommands, key) })

			got, err := g.getNewContributors(tt.commits, "v1.0.0")
			if err != nil {
				t.Fatalf("getNewContributors: %v", err)
			}
			if len(got) != tt.want {
				t.Errorf("got %+v, want %d entries", got, tt.want)
			}
		})
	}
}

// A repository with no host and no provider keeps the host of the contributor.
func TestNewContributorLinks_NoRemoteHost(t *testing.T) {
	g := newContributorGenerator(t, &ContributorsConfig{})
	var sb strings.Builder
	g.writeNewContributorEntry(&sb, &NewContributor{
		Contributor: Contributor{Name: "J", Username: "jdoe", Host: "github.com"},
		PRNumber:    "7",
	}, &RemoteInfo{Owner: "acme", Repo: "app"})

	if want := "(https://github.com/acme/app/pull/7)"; !strings.Contains(sb.String(), want) {
		t.Errorf("got %q, want it to contain %q", sb.String(), want)
	}
}

func TestGetContributors_JoinedUsername(t *testing.T) {
	got := NewGitOps().getContributors([]CommitInfo{
		{Author: "Doe, Jane", AuthorEmail: "a@x.com"},
		{Author: "jdoe", AuthorEmail: "a@x.com"},
	})
	if len(got) != 1 || got[0].Name != "Doe, Jane" || got[0].Username != "jdoe" {
		t.Errorf("got %+v, want the newest name with the username jdoe", got)
	}
}

func TestGetContributors_JoinsIdentities(t *testing.T) {
	commit := func(name, email string) CommitInfo { return CommitInfo{Author: name, AuthorEmail: email} }

	tests := []struct {
		name    string
		commits []CommitInfo
		want    int
	}{
		{"blank author takes no email", []CommitInfo{commit("  ", "x@x.com"), commit("jdoe", "x@x.com")}, 1},
		{"the last commit links two identities", []CommitInfo{commit("Doe, Jane", "a@x.com"), commit("jdoe", "b@x.com"), commit("jdoe", "a@x.com")}, 1},
		{"two people", []CommitInfo{commit("alice", "a@x.com"), commit("bob", "b@x.com")}, 2},
		{"two people share one address", []CommitInfo{commit("alice", "alice@h.com"), commit("bob", "bob@h.com"), commit("alice", "dev@x.com"), commit("bob", "dev@x.com")}, 2},
		{"two usernames with only one address", []CommitInfo{commit("alice", "dev@x.com"), commit("bob", "dev@x.com")}, 2},
		{"no username joins one username only", []CommitInfo{commit("Doe, Jane", "a@x.com"), commit("Doe, Jane", "b@x.com"), commit("alice", "a@x.com"), commit("bob", "b@x.com")}, 2},
		{"an empty email joins nothing", []CommitInfo{commit("Doe, Jane", ""), commit("alice", "")}, 2},
		{"no username does not link two usernames", []CommitInfo{commit("Doe, Jane", "dev@x.com"), commit("alice", "dev@x.com"), commit("bob", "dev@x.com"), commit("bob", "bob@h.com")}, 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewGitOps().getContributors(tt.commits); len(got) != tt.want {
				t.Errorf("got %v, want %d", got, tt.want)
			}
		})
	}
}

// git log gives the newest commit first. The entry must show the oldest one.
func TestGetNewContributors_OldestCommit(t *testing.T) {
	commit := func(name, email, hash, subject string) CommitInfo {
		return CommitInfo{Author: name, AuthorEmail: email, ShortHash: hash, Subject: subject}
	}

	tests := []struct {
		name    string
		commits []CommitInfo
		wantPR  string
	}{
		{"same username", []CommitInfo{
			commit("jdoe", "a@example.com", "bbb", "feat: two (#11)"),
			commit("jdoe", "a@example.com", "aaa", "feat: one (#10)"),
		}, "10"},
		{"older commit joins by email", []CommitInfo{
			commit("jdoe", "a@example.com", "bbb", "feat: two (#11)"),
			commit(noHandleName, "a@example.com", "aaa", "feat: one (#10)"),
		}, "10"},
		{"older commit has another email", []CommitInfo{
			commit(noHandleName, "new@example.com", "bbb", "feat: two (#11)"),
			commit(noHandleName, "old@example.com", "aaa", "feat: one (#10)"),
		}, "10"},
		{"oldest commit has no number", []CommitInfo{
			commit("jdoe", "a@example.com", "bbb", "feat: two (#11)"),
			commit("jdoe", "a@example.com", "aaa", "feat: one"),
		}, ""},
		{"a later commit links two identities", []CommitInfo{
			commit(noHandleName, "a@example.com", "ccc", "feat: three (#12)"),
			commit("jdoe", "b@example.com", "bbb", "feat: two (#11)"),
			commit("jdoe", "a@example.com", "aaa", "feat: one (#10)"),
		}, "10"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewGitOps()
			g.GetHistoricalContributorsFn = func(string) (map[string]struct{}, error) {
				return map[string]struct{}{}, nil
			}

			got, err := g.getNewContributors(tt.commits, "v1.0.0")
			if err != nil {
				t.Fatalf("getNewContributors: %v", err)
			}
			if len(got) != 1 || got[0].PRNumber != tt.wantPR || got[0].FirstCommit.ShortHash != "aaa" {
				t.Errorf("got %+v, want one entry from aaa with PR %q", got, tt.wantPR)
			}
		})
	}
}

func TestGetNewContributors_Alternating(t *testing.T) {
	g := NewGitOps()
	g.GetHistoricalContributorsFn = func(string) (map[string]struct{}, error) {
		return map[string]struct{}{}, nil
	}

	got, err := g.getNewContributors([]CommitInfo{
		{Author: "alice", AuthorEmail: "a@x.com", Subject: "feat: d (#4)"},
		{Author: "bob", AuthorEmail: "b@x.com", Subject: "feat: c (#3)"},
		{Author: "alice", AuthorEmail: "a@x.com", Subject: "feat: b (#2)"},
		{Author: "bob", AuthorEmail: "b@x.com", Subject: "feat: a (#1)"},
	}, "v1.0.0")
	if err != nil {
		t.Fatalf("getNewContributors: %v", err)
	}
	if len(got) != 2 || got[0].Name != "alice" || got[0].PRNumber != "2" || got[1].Name != "bob" || got[1].PRNumber != "1" {
		t.Errorf("got %+v, want alice from #2 and bob from #1", got)
	}
}
