package changeloggenerator

import (
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/config"
)

func TestCreditedCommits(t *testing.T) {
	bot := CommitInfo{Author: "dependabot[bot]", AuthorEmail: "49699333+dependabot[bot]@users.noreply.github.com"}
	renovate := CommitInfo{Author: "Renovate Bot", AuthorEmail: "bot@renovateapp.com"}
	human := CommitInfo{Author: "Jane Doe", AuthorEmail: "jane@example.com"}
	commits := []CommitInfo{bot, human, renovate}
	all := []string{bot.Author, human.Author, renovate.Author}

	tests := []struct {
		name      string
		exclude   []string
		usernames map[string]string
		want      []string
	}{
		{name: "not set", want: all},
		{name: "full bot name", exclude: []string{"dependabot[bot]"}, want: []string{human.Author, renovate.Author}},
		{name: "bot marker is not a regex", exclude: []string{"[bot]"}, want: []string{human.Author, renovate.Author}},
		{name: "other case", exclude: []string{"DependaBot"}, want: []string{human.Author, renovate.Author}},
		{name: "email only", exclude: []string{"renovateapp.com"}, want: []string{bot.Author, human.Author}},
		{name: "username from name", exclude: []string{"renovatebot"}, want: []string{bot.Author, human.Author}},
		{
			name:      "username from map",
			exclude:   []string{"jdoe"},
			usernames: map[string]string{"jane@example.com": "JDoe"},
			want:      []string{bot.Author, renovate.Author},
		},
		{name: "several entries", exclude: []string{"[bot]", "renovate"}, want: []string{human.Author}},
		{name: "no match", exclude: []string{"snyk"}, want: all},
		{name: "blank entries", exclude: []string{"", " "}, want: all},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &Generator{config: &Config{Contributors: &ContributorsConfig{Exclude: tt.exclude, Usernames: tt.usernames}}}
			input := slices.Clone(commits)

			var got []string
			for _, c := range g.creditedCommits(input) {
				got = append(got, c.Author)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("creditedCommits() authors = %v, want %v", got, tt.want)
			}
			if !slices.Equal(input, commits) {
				t.Errorf("input commits changed: %v", input)
			}
		})
	}
}

func TestCreditedCommits_NoContributorsConfig(t *testing.T) {
	g := &Generator{config: &Config{}}
	if got := g.creditedCommits([]CommitInfo{{Author: "a"}}); len(got) != 1 {
		t.Errorf("creditedCommits() = %v, want the input", got)
	}
}

func TestGenerateVersionChangelog_ContributorExclude(t *testing.T) {
	bot := CommitInfo{Subject: "chore: bump lib", Author: "dependabot[bot]", AuthorEmail: "49699333+dependabot[bot]@users.noreply.github.com"}
	human := CommitInfo{Subject: "feat: add thing", Author: "Jane Doe", AuthorEmail: "jane@example.com"}

	tests := []struct {
		name         string
		commits      []CommitInfo
		wantSections bool
	}{
		{name: "bot and human", commits: []CommitInfo{bot, human}, wantSections: true},
		{name: "bot only", commits: []CommitInfo{bot}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := FromConfigStruct(&config.ChangelogGeneratorConfig{
				Contributors: &config.ContributorsConfig{Enabled: true, Exclude: []string{"[bot]"}},
			})
			gitOps := NewGitOps()
			gitOps.GetHistoricalContributorsFn = func(string) (map[string]struct{}, error) {
				return map[string]struct{}{}, nil
			}
			g, err := NewGenerator(cfg, gitOps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got, err := g.GenerateVersionChangelog("v1.1.0", "v1.0.0", tt.commits)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if !strings.Contains(got, "bump lib") {
				t.Errorf("bot entry is missing:\n%s", got)
			}
			for _, header := range []string{"### New Contributors", "### Contributors"} {
				if strings.Contains(got, header) != tt.wantSections {
					t.Errorf("header %q present = %v, want %v:\n%s", header, !tt.wantSections, tt.wantSections, got)
				}
			}
			if strings.Contains(got, "dependabot") {
				t.Errorf("bot is credited:\n%s", got)
			}
		})
	}
}
