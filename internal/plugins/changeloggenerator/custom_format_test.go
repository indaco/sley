package changeloggenerator

import (
	"strings"
	"testing"
)

func TestNewContributorLinks_ProviderPaths(t *testing.T) {
	tests := []struct {
		provider, host, pr, commit string
	}{
		{"github", "github.com", "https://github.com/a/r/pull/7", "https://github.com/a/r/commit/abc"},
		{"gitlab", "gitlab.com", "https://gitlab.com/a/r/-/merge_requests/7", "https://gitlab.com/a/r/-/commit/abc"},
		{"bitbucket", "bitbucket.org", "https://bitbucket.org/a/r/pull-requests/7", "https://bitbucket.org/a/r/commits/abc"},
		{"sourcehut", "sr.ht", "https://sr.ht/a/r/pull/7", "https://git.sr.ht/a/r/commit/abc"},
	}

	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			remote := &RemoteInfo{Provider: tt.provider, Host: tt.host, Owner: "a", Repo: "r"}
			for want, nc := range map[string]NewContributor{
				tt.pr:     {PRNumber: "7"},
				tt.commit: {FirstCommit: CommitInfo{ShortHash: "abc"}},
			} {
				var sb strings.Builder
				newContributorGenerator(t, &ContributorsConfig{}).writeNewContributorEntry(&sb, &nc, remote)
				if !strings.Contains(sb.String(), "("+want+")") {
					t.Errorf("got %q, want a link to %s", sb.String(), want)
				}
			}
		})
	}
}

func TestCustomFormat_ValuesInCodeSpans(t *testing.T) {
	person := Contributor{Name: "a_b[x] `[y](u)` `", Email: "c[d]@x.com"}
	raw := "`a_b[x] '[y](u)' '` `c[d]@x.com`"

	tests := []struct {
		name, format, want string
	}{
		{"in a code span", "`{{.Name}}` `{{.Email}}`", raw},
		{"in a double backtick span", "``{{.Name}}``", "``a_b[x] '[y](u)' '``"},
		{"outside", "{{.Email}}", `c\[d\]@x.com`},
		{"unclosed backtick", "`{{.Email}}", "`" + `c\[d\]@x.com`},
		{"backtick in a URL opens no span", "http://h/`{{.Email}}`", "http://h/`" + `c\[d\]@x.com` + "`"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format, NewContributorsFormat: tt.format})
			var old, first strings.Builder
			g.writeContributorEntry(&old, person, &RemoteInfo{Host: "h"})
			g.writeNewContributorEntry(&first, &NewContributor{Contributor: person}, nil)
			for _, got := range []string{old.String(), first.String()} {
				if got != tt.want+"\n" {
					t.Errorf("got %q, want %q", got, tt.want)
				}
			}
		})
	}
}

// Shapes where the spans of the rendered line are not the spans of the format.
func TestCustomFormat_NoLiveLink(t *testing.T) {
	tests := []struct {
		name, format, person, want string
	}{
		{"empty field in a span", "`{{.Username}}` {{.Name}}", "``[x](u)``", "`` ''\\[x\\](u)''"},
		{"escaped backticks", "\\`{{.Name}}\\`", "[x](u)", "\\`\\[x\\](u)\\`"},
		{"empty span before a double span", "`{{.Username}}` ``{{.Name}}``", "[x](u)", "`` ``\\[x\\](u)``"},
		{"span over a blank line", "`\n\n{{.Name}}`", "[x](u)", "`\n\n\\[x\\](u)`"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format})
			var sb strings.Builder
			g.writeContributorEntry(&sb, Contributor{Name: tt.person}, &RemoteInfo{Host: "h"})
			if sb.String() != tt.want+"\n" {
				t.Errorf("got %q, want %q", sb.String(), tt.want)
			}
		})
	}
}
