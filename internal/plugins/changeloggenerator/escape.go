package changeloggenerator

import "strings"

// escapeMarkdown stops text from git (author names, commit subjects) from adding
// markdown links or HTML to the changelog. Bare URLs and @mentions stay: authors
// write them on purpose.
// Code spans stay as they are, because a backslash shows there as a character.
func escapeMarkdown(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); {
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
