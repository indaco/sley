package changeloggenerator

import (
	"fmt"
	"strings"
	"time"
)

// GitHubFormatter implements the GitHub release changelog format.
// Key features:
// - Single "What's Changed" section (no grouping by type)
// - Inline contributor attribution per commit (@username)
// - PR references inline (in #123)
// - Simple, flat list style using * instead of -
type GitHubFormatter struct {
	config *Config
}

// FormatChangelog generates the changelog in GitHub release format.
func (f *GitHubFormatter) FormatChangelog(
	version string,
	previousVersion string,
	grouped map[string][]*GroupedCommit,
	sortedKeys []string,
	remote *RemoteInfo,
) string {
	var sb strings.Builder

	// Version header with "v" prefix (like grouped format)
	date := time.Now().Format("2006-01-02")
	fmt.Fprintf(&sb, "## %s - %s\n\n", version, date)

	// Separate breaking changes from regular changes
	var breakingChanges []*GroupedCommit
	var regularChanges []*GroupedCommit

	for _, label := range sortedKeys {
		commits := grouped[label]
		for _, c := range commits {
			if c.Breaking {
				breakingChanges = append(breakingChanges, c)
			} else {
				regularChanges = append(regularChanges, c)
			}
		}
	}

	var usernames map[string]string
	if f.config.Contributors != nil {
		usernames = f.config.Contributors.Usernames
	}

	// Write breaking changes section first if there are any
	if len(breakingChanges) > 0 {
		sb.WriteString(f.formatBreakingChangesHeader())
		for _, c := range breakingChanges {
			entry := formatGitHubCommitEntry(c, remote, usernames)
			sb.WriteString(entry)
		}
		sb.WriteString("\n")
	}

	// Write regular changes section if there are any
	if len(regularChanges) > 0 {
		sb.WriteString("### What's Changed\n\n")
		for _, c := range regularChanges {
			entry := formatGitHubCommitEntry(c, remote, usernames)
			sb.WriteString(entry)
		}
		sb.WriteString("\n")
	}

	// If there are no changes at all, still show the What's Changed header
	if len(breakingChanges) == 0 && len(regularChanges) == 0 {
		sb.WriteString("### What's Changed\n\n")
		sb.WriteString("\n")
	}

	return sb.String()
}

// formatGitHubCommitEntry formats a single commit entry in GitHub style.
// Format: * **{scope}:** {description} by @{username} (or the name) in #{pr_number}
func formatGitHubCommitEntry(c *GroupedCommit, remote *RemoteInfo, usernames map[string]string) string {
	var sb strings.Builder

	// Use * bullet (GitHub style)
	sb.WriteString("* ")

	// Add scope if present (bold)
	if c.Scope != "" {
		fmt.Fprintf(&sb, "**%s:** ", escapeMarkdown(c.Scope))
	}

	// Add description
	sb.WriteString(escapeMarkdown(c.Description))

	// Attribute the author by username, else by name
	username, _ := extractUsername(c.AuthorEmail, c.Author, usernames)
	if username != "" {
		fmt.Fprintf(&sb, " by @%s", username)
	} else if name := strings.TrimSpace(c.Author); name != "" {
		fmt.Fprintf(&sb, " by %s", escapeMarkdown(name))
	}

	// Add PR reference if present
	if c.PRNumber != "" {
		fmt.Fprintf(&sb, " in #%s", c.PRNumber)
	}

	sb.WriteString("\n")
	return sb.String()
}

// formatBreakingChangesHeader returns the breaking changes section header.
// If a custom icon is configured, it is used; otherwise just "Breaking Changes" is shown.
func (f *GitHubFormatter) formatBreakingChangesHeader() string {
	if f.config.BreakingChangesIcon != "" {
		return fmt.Sprintf("### %s Breaking Changes\n\n", f.config.BreakingChangesIcon)
	}
	return "### Breaking Changes\n\n"
}
