package changeloggenerator

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"text/template"
)

// GitHub reads "\$" as the start of math. An empty element after it stops that.
// The backslash is for GitLab.
const dollar = `\$<span></span>`

var (
	unescaper = strings.NewReplacer(dollar, `$`, `\\`, `\`, `\[`, `[`, `\]`, `]`, `\<`, `<`, `\~`, `~`, `\$`, `$`)

	// A renderer can treat a bare carriage return as a line end. It then breaks
	// a code span.
	lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")
	// A URL takes a backslash in it as text, so an escape there does nothing.
	// Percent-encoding works and keeps the link.
	urlChars = strings.NewReplacer("`", "%60", "[", "%5B", "]", "%5D", "<", "%3C", `\`, "%5C", "$", "%24")
)

// escapeMarkdown stops text from git (author names, commit subjects) from adding
// markdown links, HTML or "$" math to the changelog. Bare URLs and @mentions stay: authors
// write them on purpose.
// Code spans stay as they are, because a backslash shows there as a character.
func escapeMarkdown(s string) string {
	s = lineBreaks.Replace(s)

	var sb strings.Builder
	// After a list marker, "~~~" opens a code block.
	if strings.HasPrefix(s, "~~~") {
		sb.WriteByte('\\')
	}
	for i := 0; i < len(s); {
		// A bare URL takes the backticks in it, so they open no code span.
		if startsURL(s[i:]) {
			n := strings.IndexAny(s[i:], " \t")
			if n < 0 {
				n = len(s) - i
			}
			sb.WriteString(urlChars.Replace(s[i : i+n]))
			i += n
			continue
		}

		switch s[i] {
		case '`':
			n := backtickRun(s[i:])
			closing := indexBacktickRun(s[i+n:], n)
			if closing < 0 {
				// An open run can close in a later field on the same line. The
				// text between them is then a code span, and our escapes fail.
				sb.WriteString(strings.Repeat("\\`", n))
				i += n
				continue
			}
			end := i + n + closing + n
			sb.WriteString(s[i:end])
			i = end
			continue
		case '$':
			sb.WriteString(dollar)
			i++
			continue
		case '\\', '[', ']', '<':
			sb.WriteByte('\\')
		}
		sb.WriteByte(s[i])
		i++
	}
	return sb.String()
}

// escapeName is escapeMarkdown for a name or email. A format can put one next to
// backticks of its own, so it keeps none that could open or close a span there.
func escapeName(s string) string {
	return escapeMarkdown(strings.ReplaceAll(s, "`", "'"))
}

// plainAddress matches an email that cannot make an HTML tag or an autolink
// after a "<".
// Spaces and control characters are out: a renderer can read "\v" as the space
// before a tag attribute, and "\s" does not match it.
var plainAddress = regexp.MustCompile(`^[^\x00-\x20\x7f@:<>"!?/][^\x00-\x20\x7f@:<>"]*@[^\x00-\x20\x7f@:<>"]+$`)

// emailText is the email that a format can print. Other text prints as nothing.
func emailText(s string) mdText {
	if !plainAddress.MatchString(s) {
		return ""
	}
	return mdText(s)
}

// mdText is a name or email in a format template. A condition compares the raw
// value, and only the printed text is escaped.
type mdText string

// quotes reports whether the verb puts the value in quotes: "%q" and "%#v".
func quotes(f fmt.State, verb rune) bool {
	return verb == 'q' || (verb == 'v' && f.Flag('#'))
}

// Format quotes before it escapes. The other order doubles the backslash of an
// escape, and the link is live again.
func (s mdText) Format(f fmt.State, verb rune) {
	v := string(s)
	if quotes(f, verb) {
		v, verb = strconv.Quote(v), 's'
	}
	fmt.Fprintf(f, fmt.FormatString(f, verb), escapeName(v))
}

// printed is a string that "print" already escaped. Only quoting changes it, for
// the same reason as in mdText.
type printed string

func (s printed) Format(f fmt.State, verb rune) {
	v := string(s)
	if quotes(f, verb) {
		v, verb = escapeMarkdown(strconv.Quote(unescaper.Replace(v))), 's'
	}
	fmt.Fprintf(f, fmt.FormatString(f, verb), v)
}

// formatFuncs replaces the functions that can add a backslash before an escape.
var formatFuncs = template.FuncMap{
	"printf": func(format string, args ...any) (string, error) {
		for i, a := range args {
			if s, ok := a.(string); ok {
				args[i] = printed(s)
			}
		}
		out := fmt.Sprintf(format, args...)
		// "%p" and "%w" skip Format and print the raw value.
		if strings.Contains(out, "%!p(") || strings.Contains(out, "%!w(") {
			return "", errors.New(`printf: "%p" and "%w" are not supported`)
		}
		return out, nil
	},
	"js": func(args ...any) string {
		return escapeMarkdown(template.JSEscaper(unescaper.Replace(fmt.Sprint(args...))))
	},
	"html": func(args ...any) string {
		return escapeMarkdown(template.HTMLEscaper(unescaper.Replace(fmt.Sprint(args...))))
	},
	// "~" stays in a query, and "~~~" can open a code block.
	"urlquery": func(args ...any) string {
		return escapeMarkdown(template.URLQueryEscaper(unescaper.Replace(fmt.Sprint(args...))))
	},
}

// probeUser stands for a missing username in a second run of a format. It is
// empty for a condition and "x" when printed, so the two outputs differ only if
// the format prints the username.
type probeUser string

func (u probeUser) String() string { return cmp.Or(string(u), "x") }

// unescapeCodeSpans removes our escapes from the code spans of a rendered line,
// because a backslash shows there. Only the rendered line tells where they are.
// Where the pairing of backticks is not sure, the rest stays as it is: a visible
// backslash does less harm than a live link.
func unescapeCodeSpans(line string) string {
	var sb strings.Builder
	for i := 0; i < len(line); {
		n := 1
		switch {
		case line[i] == '\\':
			// An escaped backtick opens no span.
			n = min(2, len(line)-i)
		case startsURL(line[i:]):
			if n = strings.IndexAny(line[i:], " \t"); n < 0 {
				n = len(line) - i
			}
			if strings.ContainsAny(line[i:i+n], "`\n") {
				return sb.String() + line[i:]
			}
		case line[i] == '`':
			n = backtickRun(line[i:])
			closing := indexBacktickRun(line[i+n:], n)
			if closing < 0 {
				break
			}
			// A line break can end the block, and the span with it.
			span := line[i+n : i+n+closing]
			if strings.Contains(span, "\n") {
				return sb.String() + line[i:]
			}
			sb.WriteString(line[i:i+n] + unescaper.Replace(span) + line[i:i+n])
			i += n + closing + n
			continue
		}
		sb.WriteString(line[i : i+n])
		i += n
	}
	return sb.String()
}

// startsURL reports whether s starts at a part that makes a renderer link bare text.
func startsURL(s string) bool {
	return strings.HasPrefix(s, "://") || (len(s) >= 4 && strings.EqualFold(s[:4], "www."))
}

// backtickRun returns the number of backticks at the start of s.
func backtickRun(s string) int {
	return len(s) - len(strings.TrimLeft(s, "`"))
}

// indexBacktickRun returns the index of the first run of exactly n backticks, or -1.
func indexBacktickRun(s string, n int) int {
	for i := 0; i < len(s); {
		run := backtickRun(s[i:])
		if run == n {
			return i
		}
		i += max(run, 1)
	}
	return -1
}
