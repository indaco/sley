package changeloggenerator

import (
	"strings"
	"testing"
)

func TestEscapeMarkdown(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain", "Doe, Jane (ACME) *x* a_b", "Doe, Jane (ACME) *x* a_b"},
		{"link", "a](http://evil.example)[b", `a\](http://evil.example)\[b`},
		{"image", "![x](u)", `!\[x\](u)`},
		{"HTML and autolink", "<a href=x> <http://e>", `\<a href=x> \<http://e>`},
		{"backslash cannot cancel an escape", `\[x](u)`, `\\\[x\](u)`},
		{"code span is kept", "use `a[0]` and `Vec<T>` [x]", "use `a[0]` and `Vec<T>` \\[x\\]"},
		{"double backtick span", "``a`[b]`` [c]", "``a`[b]`` \\[c\\]"},
		{"unclosed backtick", "` [x]", "\\` \\[x\\]"},
		{"run lengths differ", "`` [x] `", "\\`\\` \\[x\\] \\`"},
		{"non-ASCII", "José [1]", `José \[1\]`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := escapeMarkdown(tt.in); got != tt.want {
				t.Errorf("escapeMarkdown(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestOutput_EscapesAuthorAndCommitText(t *testing.T) {
	const hostile = "a](http://evil.example)[b"
	const safe = `a\](http://evil.example)\[b`
	remote := &RemoteInfo{Host: "github.example.com", Owner: "acme", Repo: "app"}
	c := &GroupedCommit{ParsedCommit: &ParsedCommit{
		CommitInfo:  CommitInfo{Author: hostile, AuthorEmail: "x@example.com"},
		Scope:       "[s]",
		Description: "<d>",
	}}
	g := newContributorGenerator(t, &ContributorsConfig{ShowName: true})
	custom := newContributorGenerator(t, &ContributorsConfig{Format: "{{.Name}}", NewContributorsFormat: "{{.Name}}"})

	entry := func(write func(*strings.Builder)) string {
		var sb strings.Builder
		write(&sb)
		return sb.String()
	}
	person := Contributor{Name: hostile}

	tests := []struct {
		name string
		got  string
		want []string
	}{
		{"grouped", formatCommitEntry(c, remote), []string{`\[s\]`, `\<d>`}},
		{"github", formatGitHubCommitEntry(c, remote, nil), []string{`\[s\]`, `\<d>`, "by " + safe}},
		{"minimal", formatMinimalCommitEntry(c), []string{`\<d>`}},
		{"contributor", entry(func(sb *strings.Builder) { g.writeContributorEntry(sb, person, remote) }), []string{safe}},
		{"contributor, custom format", entry(func(sb *strings.Builder) { custom.writeContributorEntry(sb, person, remote) }), []string{safe}},
		{"new contributor", entry(func(sb *strings.Builder) {
			g.writeNewContributorEntry(sb, &NewContributor{Contributor: person}, remote)
		}), []string{safe}},
		{"new contributor, custom format", entry(func(sb *strings.Builder) {
			custom.writeNewContributorEntry(sb, &NewContributor{Contributor: person}, remote)
		}), []string{safe}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.got, want) {
					t.Errorf("got %q, want it to contain %q", tt.got, want)
				}
			}
		})
	}
}

// A backtick in one field must not open a code span that ends in the next one:
// the text between them then stays unescaped and can hold a link.
func TestOutput_BacktickCannotJoinFields(t *testing.T) {
	c := &ParsedCommit{
		CommitInfo:  CommitInfo{ShortHash: "abc1234", Author: "`[x](http://evil.example)`", AuthorEmail: "a@example.com"},
		Scope:       "`",
		Description: "`[y](http://evil.example)` and `",
	}

	tests := []struct {
		name string
		got  string
		want []string
	}{
		{"grouped", formatCommitEntry(&GroupedCommit{ParsedCommit: c}, nil), []string{"**\\`:** `[y]", "and \\`"}},
		{"github", formatGitHubCommitEntry(&GroupedCommit{ParsedCommit: c}, nil, nil), []string{"**\\`:** `[y]", "and \\` by `[x]"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.got, want) {
					t.Errorf("got %q, want it to contain %q", tt.got, want)
				}
			}
		})
	}
}
