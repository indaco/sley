package changeloggenerator

import "strings"

var (
	// A renderer can treat a bare carriage return as a line end. It then breaks
	// a code span.
	lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")
	// A URL takes a backslash in it as text, so an escape there does nothing.
	// Percent-encoding works and keeps the link.
	urlChars = strings.NewReplacer("`", "%60", "[", "%5B", "]", "%5D", "<", "%3C", `\`, "%5C")
)

// escapeMarkdown stops text from git (author names, commit subjects) from adding
// markdown links or HTML to the changelog. Bare URLs and @mentions stay: authors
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
		case '\\', '[', ']', '<':
			sb.WriteByte('\\')
		}
		sb.WriteByte(s[i])
		i++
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
