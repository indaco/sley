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
		{"link", "a](u)[b", `a\](u)\[b`},
		{"bracket joined to a URL", "a](http://evil.example)[b", `a\](http://evil.example)%5Bb`},
		{"image", "![x](u)", `!\[x\](u)`},
		{"HTML and autolink", "<a href=x> <http://e>", `\<a href=x> \<http://e>`},
		{"backslash cannot cancel an escape", `\[x](u)`, `\\\[x\](u)`},
		{"code span is kept", "use `a[0]` and `Vec<T>` [x]", "use `a[0]` and `Vec<T>` \\[x\\]"},
		{"double backtick span", "``a`[b]`` [c]", "``a`[b]`` \\[c\\]"},
		{"unclosed backtick", "` [x]", "\\` \\[x\\]"},
		{"run lengths differ", "`` [x] `", "\\`\\` \\[x\\] \\`"},
		{"carriage return cannot break a code span", "`\r<b>`", "` <b>`"},
		{"line feed", "a\nb", "a b"},
		{"tilde fence", "~~~ x", `\~~~ x`},
		{"URL takes no backtick", "www.a.com/` [c](u) `", "www.a.com/%60 \\[c\\](u) \\`"},
		{"brackets in a URL", `https://a.com/?f[]=1\ [x]`, `https://a.com/?f%5B%5D=1%5C \[x\]`},
		{"upper case www", "WWW.a.com/`", "WWW.a.com/%60"},
		{"HTML after a URL", "http://a.com/<b>", `http://a.com/%3Cb>`},
		{"link tag after a URL", `http://a.com/<a href="u">x</a>`, `http://a.com/%3Ca href="u">x\</a>`},
		{"URL in a code span", "`see http://a.com/?f[0]`", "`see http://a.com/?f[0]`"},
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
	const hostile = "a](http://evil.example) [b"
	const safe = `a\](http://evil.example) \[b`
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

func TestOutput_EscapesEmailAndPlainReference(t *testing.T) {
	g := newContributorGenerator(t, &ContributorsConfig{Format: "{{.Email}}", NewContributorsFormat: "{{.Email}}"})
	remote := &RemoteInfo{Host: "github.com", Owner: "acme", Repo: "app"}
	person := Contributor{Name: "n", Email: "[x](u)@example.com"}
	const want = `\[x\](u)@example.com`

	var sb strings.Builder
	g.writeContributorEntry(&sb, person, remote)
	g.writeNewContributorEntry(&sb, &NewContributor{Contributor: person}, remote)
	if got := strings.Count(sb.String(), want); got != 2 {
		t.Errorf("got %q, want %q twice", sb.String(), want)
	}
	if got, want := contributorRef("[x]", "", ""), `\[x\]`; got != want {
		t.Errorf("contributorRef: got %q, want %q", got, want)
	}
}
