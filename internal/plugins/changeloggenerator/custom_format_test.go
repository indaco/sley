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
		{"empty field in a span", "`{{.PRNumber}}` {{.Name}}", "``[x](u)``", "`` ''\\[x\\](u)''"},
		{"escaped backticks", "\\`{{.Name}}\\`", "[x](u)", "\\`\\[x\\](u)\\`"},
		{"empty span before a double span", "`{{.PRNumber}}` ``{{.Name}}``", "[x](u)", "`` ``\\[x\\](u)``"},
		{"span over a blank line", "`\n\n{{.Name}}`", "[x](u)", "`\n\n\\[x\\](u)`"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{NewContributorsFormat: tt.format})
			var sb strings.Builder
			g.writeNewContributorEntry(&sb, &NewContributor{Contributor: Contributor{Name: tt.person}}, nil)
			if sb.String() != tt.want+"\n" {
				t.Errorf("got %q, want %q", sb.String(), tt.want)
			}
		})
	}
}

// A lost backtick pair must not free an escaped value.
func TestCustomFormat_UnescapeFailsClosed(t *testing.T) {
	person := Contributor{Name: "[x](http://evil.example)", Username: "u", Email: "a@b"}
	const rest = " `{{.Host}}`"

	tests := []struct {
		name, format string
	}{
		{"newline after a URL", "[@{{.Username}}](https://{{.Host}}/{{.Username}})\n`{{.Email}}` {{.Name}}" + rest},
		{"bracket after a URL", "[@](https://{{.Host}})`{{.Email}}` {{.Name}}" + rest},
		{"angle bracket after a URL", "<https://{{.Host}}>`{{.Email}}` {{.Name}}" + rest},
		{"span with a line break", "`{{.Email}}\n{{.Host}}` {{.Name}}" + rest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format})
			var sb strings.Builder
			g.writeContributorEntry(&sb, person, &RemoteInfo{Host: "h"})
			if !strings.Contains(sb.String(), `\[x\](`) {
				t.Errorf("got %q, want the name escaped", sb.String())
			}
		})
	}
}

// GitHub and GitLab read "$...$" as math. GitLab reads "$`...`$" as math, which takes a backtick from a code span.
func TestEscape_Dollar(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"math pairs", "a $x$ b", `a \$<span></span>x\$<span></span> b`},
		{"math takes a backtick", "$a`$ [click](http://evil.example) `", "\\$<span></span>a`$ [click](http://evil.example) `"},
		{"in a URL", "http://h/$x", "http://h/%24x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := escapeMarkdown(tt.in); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	g := newContributorGenerator(t, &ContributorsConfig{Format: "{{.Name}} `{{.Email}}`"})
	var sb strings.Builder
	g.writeContributorEntry(&sb, Contributor{Name: "$a", Email: "b$[x](u)@x"}, &RemoteInfo{Host: "h"})
	if want := "\\$<span></span>a `b$[x](u)@x`\n"; sb.String() != want {
		t.Errorf("got %q, want %q", sb.String(), want)
	}
}

func TestCustomFormat_NoUsername(t *testing.T) {
	const link = "- [@{{.Username}}](https://{{.Host}}/{{.Username}})"

	tests := []struct {
		name, format, user, want string
	}{
		{"unguarded", link, "", "- dependabot\\[bot\\]\n"},
		{"unguarded, with a username", link, "u", "- [@u](https://h/u)\n"},
		{"guarded with if", "- {{if .Username}}@{{.Username}}{{else}}{{.Name}}{{end}}", "", "- dependabot\\[bot\\]\n"},
		{"guarded with with", "- x{{with .Username}}@{{.}}{{end}}", "", "- x\n"},
		{"html", "- {{html .Username}}", "", "- dependabot\\[bot\\]\n"},
		{"urlquery", "- https://h/{{urlquery .Username}}", "", "- dependabot\\[bot\\]\n"},
		{"js", "- {{js .Username}}", "", "- dependabot\\[bot\\]\n"},
		{"printf q", `- {{printf "%q" .Username}}`, "", "- dependabot\\[bot\\]\n"},
		{"printf x", `- {{printf "%x" .Username}}`, "", "- dependabot\\[bot\\]\n"},
		{"print in a condition", "- {{if print .Username}}@{{end}}", "", "- dependabot\\[bot\\]\n"},
		{"urlquery, with a username", "- {{urlquery .Username}}", "u", "- u\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format, NewContributorsFormat: tt.format})
			person := Contributor{Name: "dependabot[bot]", Username: tt.user}

			var old, first strings.Builder
			g.writeContributorEntry(&old, person, &RemoteInfo{Host: "h"})
			g.writeNewContributorEntry(&first, &NewContributor{Contributor: person}, &RemoteInfo{Host: "h"})
			if old.String() != tt.want {
				t.Errorf("contributor: got %q, want %q", old.String(), tt.want)
			}
			// The plain new-contributor entry says more than the name.
			if !strings.Contains(first.String(), strings.TrimPrefix(strings.TrimSuffix(tt.want, "\n"), "- ")) || strings.Contains(first.String(), "[@](") {
				t.Errorf("new contributor: got %q, want %q", first.String(), tt.want)
			}
		})
	}
}

func TestCustomFormat_ConditionsSeeRawValues(t *testing.T) {
	const bot = "dependabot[bot]"

	tests := []struct {
		name, format, want string
	}{
		{"ne", `{{if ne .Name "dependabot[bot]"}}{{.Name}}{{end}}`, "\n"},
		{"eq on the email", `{{if eq .Email "a[b]@x"}}yes{{end}}`, "yes\n"},
		{"printf", `{{printf "%s" .Name}}`, "dependabot\\[bot\\]\n"},
		{"if", `{{if .Name}}{{.Name}}{{end}}`, "dependabot\\[bot\\]\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format, NewContributorsFormat: tt.format})
			person := Contributor{Name: bot, Email: "a[b]@x"}

			var old, first strings.Builder
			g.writeContributorEntry(&old, person, &RemoteInfo{Host: "h"})
			g.writeNewContributorEntry(&first, &NewContributor{Contributor: person}, nil)
			for _, got := range []string{old.String(), first.String()} {
				if got != tt.want {
					t.Errorf("got %q, want %q", got, tt.want)
				}
			}
		})
	}
}

// The quoting functions add backslashes. They must not undo the escaping.
func TestCustomFormat_QuotedName(t *testing.T) {
	for _, format := range []string{
		`{{printf "%q" .Name}}`,
		`{{.Name | printf "%+q"}}`,
		"{{js .Name}}",
		"{{js (print .Name)}}",
		`{{printf "%q" (print .Name)}}`,
		`{{.Name | print | printf "%q"}}`,
	} {
		t.Run(format, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: format, NewContributorsFormat: format})
			person := Contributor{Name: "[x](http://evil.example)", Host: "github.com"}

			var entry, first strings.Builder
			g.writeContributorEntry(&entry, person, nil)
			g.writeNewContributorEntry(&first, &NewContributor{Contributor: person}, nil)

			for _, got := range []string{entry.String(), first.String()} {
				for i := range got {
					n := i - len(strings.TrimRight(got[:i], `\`))
					if got[i] == '[' && n%2 == 0 {
						t.Errorf("live bracket at %d in %q", i, got)
					}
				}
				if !strings.Contains(got, "evil.example") {
					t.Errorf("name is missing in %q", got)
				}
			}
		})
	}
}

func TestParseRemoteURL_Credentials(t *testing.T) {
	for _, url := range []string{
		"https://x-access-token:SECRET@github.com/a/r.git",
		"https://u:p@SECRET@github.com/a/r",
		"git://SECRET@github.com/a/r.git",
	} {
		info, err := parseRemoteURL(url)
		if err != nil || info.Host != "github.com" || info.Provider != "github" {
			t.Errorf("parseRemoteURL(%q) = %+v, %v, want host github.com", url, info, err)
		}
	}

	_, err := parseRemoteURL("https://x:SECRET@gitlab.com/group/sub/app")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("got %v, want an error without the credentials", err)
	}
}

// A tag or autolink starts at the "<" that a format puts before an email.
func TestCustomFormat_EmailInAngleBrackets(t *testing.T) {
	tests := []struct {
		email, want string
	}{
		{"script", "<>"},
		{"a href=x@y", "<>"},
		{"a\tb@y", "<>"},
		{"a\vhref=x@y", "<>"},
		{"a@y\vb", "<>"},
		{"a\x00b@y", "<>"},
		{"a\x7fb@y", "<>"},
		{"b>x@y", "<>"},
		{"a@y><img", "<>"},
		{"a<b@y", "<>"},
		{`a"b@y`, "<>"},
		{"javascript:x@y", "<>"},
		{"a@y:1", "<>"},
		{"!x@y", "<>"},
		{"?x@y?", "<>"},
		{"/x@y", "<>"},
		{"", "<>"},
		{"root@host.(none)", "<root@host.(none)>"},
		{"_a.b@x.com", "<_a.b@x.com>"},
		{"123+u@users.noreply.github.com", "<123+u@users.noreply.github.com>"},
		{"49699333+dependabot[bot]@users.noreply.github.com", `<49699333+dependabot\[bot\]@users.noreply.github.com>`},
	}

	const format = "<{{.Email}}>"
	g := newContributorGenerator(t, &ContributorsConfig{Format: format, NewContributorsFormat: format})
	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			person := Contributor{Name: "n", Email: tt.email}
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

// "%#v" quotes like "%q". "%p" and "%w" print the raw value, so they get the
// default entry.
func TestCustomFormat_GoSyntaxAndPointerVerbs(t *testing.T) {
	for _, format := range []string{
		`{{printf "%#v" .Name}}`,
		`{{.Name | printf "%#v"}}`,
		`{{printf "%#v" (print .Name)}}`,
		`{{printf "%#v" .}}`,
		`{{printf "%p" .Name}}`,
		`{{.Name | print | printf "%p"}}`,
		`{{printf "%-8p" .}}`,
		`{{printf "%w" .Name}}`,
		`{{.Name | print | printf "%w"}}`,
		`{{printf "%w" .}}`,
	} {
		t.Run(format, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: format, NewContributorsFormat: format})
			person := Contributor{Name: "[x](http://evil.example)", Host: "github.com"}

			var entry, first strings.Builder
			g.writeContributorEntry(&entry, person, nil)
			g.writeNewContributorEntry(&first, &NewContributor{Contributor: person}, nil)

			for _, got := range []string{entry.String(), first.String()} {
				for i := range got {
					n := i - len(strings.TrimRight(got[:i], `\`))
					if got[i] == '[' && n%2 == 0 {
						t.Errorf("live bracket at %d in %q", i, got)
					}
				}
				if !strings.Contains(got, "evil.example") || strings.Contains(got, "%!") {
					t.Errorf("got %q, want the escaped name and no bad verb", got)
				}
			}
		})
	}
}

// The span that stops math must not show in a code span, or after a function
// that escapes for HTML or a URL.
func TestCustomFormat_Dollar(t *testing.T) {
	tests := []struct {
		format, name, want string
	}{
		{"`{{.Name}}`", `$x \$y`, "`$x \\$y`"},
		{"{{html .Name}}", "$<x>", `\$<span></span>&lt;x&gt;`},
		{"{{html (print .Name)}}", "$x", `\$<span></span>x`},
		{"{{urlquery .Name}}", "$x y", "%24x+y"},
		{"{{urlquery (print .Name)}}", "$x", "%24x"},
		{"{{urlquery .Name}}", "~~~", `\~~~`},
	}

	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			g := newContributorGenerator(t, &ContributorsConfig{Format: tt.format})
			var sb strings.Builder
			g.writeContributorEntry(&sb, Contributor{Name: tt.name}, &RemoteInfo{Host: "h"})
			if sb.String() != tt.want+"\n" {
				t.Errorf("got %q, want %q", sb.String(), tt.want)
			}
		})
	}
}
