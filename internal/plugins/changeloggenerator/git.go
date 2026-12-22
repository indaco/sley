package changeloggenerator

import (
	"bytes"
	"fmt"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/git"
)

// fieldSep is the ASCII unit separator used as a delimiter in git log format strings.
// This character cannot appear in commit messages, avoiding parsing corruption
// that would occur with common characters like pipe (|).
const fieldSep = "\x1f"

// Pre-compiled regexes for URL parsing (compiled once at package init).
var (
	// Remote URL formats
	userInfoRe    = regexp.MustCompile(`//[^/]*@`)
	sshRemoteRe   = regexp.MustCompile(`git@([^:]+):([^/]+)/([^/]+?)(?:\.git)?$`)
	httpsRemoteRe = regexp.MustCompile(`https?://([^/]+)/([^/]+)/([^/]+?)(?:\.git)?$`)
	gitRemoteRe   = regexp.MustCompile(`git://([^/]+)/([^/]+)/([^/]+?)(?:\.git)?$`)

	// Noreply email formats for username extraction
	githubNoreplyRe = regexp.MustCompile(`(?:\d+\+)?([^@]+)@users\.noreply\.github\.com`)
	gitlabNoreplyRe = regexp.MustCompile(`([^@]+)@noreply\.gitlab\.com`)
	// GitLab puts the account ID before the username: 123-jdoe.
	gitlabUsersNoreplyRe = regexp.MustCompile(`(?:\d+-)?([^@]+)@users\.noreply\.gitlab\.com`)
	codebergNoreplyRe    = regexp.MustCompile(`([^@]+)@noreply\.codeberg\.org`)
)

// CommitInfo represents a git commit with metadata.
type CommitInfo struct {
	Hash        string
	ShortHash   string
	Subject     string
	Author      string
	AuthorEmail string
}

// RemoteInfo holds parsed git remote information.
// Supports multiple providers: github, gitlab, codeberg, gitea, bitbucket, etc.
type RemoteInfo struct {
	Provider string // github, gitlab, codeberg, gitea, bitbucket, custom
	Host     string // e.g., github.com, gitlab.com, codeberg.org
	Owner    string
	Repo     string
}

// KnownProviders maps hostnames to provider names.
var KnownProviders = map[string]string{
	"github.com":    "github",
	"gitlab.com":    "gitlab",
	"codeberg.org":  "codeberg",
	"gitea.io":      "gitea",
	"bitbucket.org": "bitbucket",
	"sr.ht":         "sourcehut",
}

// ExecCommandFunc is the function signature for creating exec.Cmd instances.
type ExecCommandFunc func(name string, arg ...string) *exec.Cmd

// GitOps encapsulates git operations with injectable dependencies.
// Each function field can be overridden in tests without shared mutable state.
type GitOps struct {
	ExecCommandFn               ExecCommandFunc
	GetCommitsWithMetaFn        func(since, until string) ([]CommitInfo, error)
	GetRemoteInfoFn             func() (*RemoteInfo, error)
	GetLatestTagFn              func() (string, error)
	GetContributorsFn           func(commits []CommitInfo) []Contributor
	GetHistoricalContributorsFn func(beforeRef string) (map[string]struct{}, error)
	GetNewContributorsFn        func(commits []CommitInfo, previousVersion string) ([]NewContributor, error)

	// ModulePath scopes git log to commits touching this directory.
	// Empty means no path filtering (all commits).
	ModulePath string
	// TagPrefix scopes tag resolution to tags matching this prefix.
	// Empty means use the latest tag globally.
	TagPrefix string
	// Usernames maps lowercase commit emails to usernames.
	Usernames map[string]string
}

// NewGitOps creates a new GitOps with default implementations.
func NewGitOps() *GitOps {
	g := &GitOps{}
	g.ExecCommandFn = exec.Command
	g.GetCommitsWithMetaFn = g.getCommitsWithMeta
	g.GetRemoteInfoFn = g.getRemoteInfo
	g.GetLatestTagFn = g.getLatestTag
	g.GetContributorsFn = g.getContributors
	g.GetHistoricalContributorsFn = g.getHistoricalContributors
	g.GetNewContributorsFn = g.getNewContributors
	return g
}

// GetLatestTag is a convenience function that creates a default GitOps and returns the latest tag.
func GetLatestTag() (string, error) {
	return NewGitOps().GetLatestTagFn()
}

// getCommitsWithMeta retrieves commits between two refs with full metadata.
// Format: hash|short_hash|subject|author|email
func (g *GitOps) getCommitsWithMeta(since, until string) ([]CommitInfo, error) {
	if until == "" {
		until = "HEAD"
	}

	if since == "" {
		lastTag, err := g.getLatestTag()
		if err != nil {
			// No tags found - fall back to a safe recent range.
			// Use HEAD~10 if enough commits exist, otherwise use the repo root.
			since = git.SafeFallbackSince(g.ExecCommandFn, 10)
		} else {
			since = lastTag
		}
	}

	revRange := since + ".." + until
	format := "%H" + fieldSep + "%h" + fieldSep + "%s" + fieldSep + "%an" + fieldSep + "%ae"
	// A tag name can start with "-", so end the options before the revision.
	args := []string{"log", "--pretty=format:" + format, "--end-of-options", revRange}
	// Scope to module path if set (only commits touching this directory)
	if g.ModulePath != "" {
		args = append(args, "--", g.ModulePath)
	}
	cmd := g.ExecCommandFn("git", args...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	output, err := cmd.Output()
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return nil, fmt.Errorf("git log failed: %s: %w", stderrMsg, err)
		}
		return nil, fmt.Errorf("git log failed: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []CommitInfo{}, nil
	}

	commits := make([]CommitInfo, 0, len(lines))
	for _, line := range lines {
		parts := strings.SplitN(line, fieldSep, 5)
		if len(parts) < 5 {
			continue // Skip malformed lines
		}
		commits = append(commits, CommitInfo{
			Hash:        parts[0],
			ShortHash:   parts[1],
			Subject:     parts[2],
			Author:      parts[3],
			AuthorEmail: parts[4],
		})
	}

	return commits, nil
}

// getLatestTag returns the most recent git tag.
// When TagPrefix is set, only tags matching that prefix are considered.
func (g *GitOps) getLatestTag() (string, error) {
	if g.TagPrefix != "" {
		return g.getLatestTagWithPrefix(g.TagPrefix)
	}

	cmd := g.ExecCommandFn("git", "describe", "--tags", "--abbrev=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return "", fmt.Errorf("git describe failed: %s: %w", stderrMsg, err)
		}
		return "", fmt.Errorf("git describe failed: %w", err)
	}

	tag := strings.TrimSpace(string(out))
	if tag == "" {
		return "", fmt.Errorf("no tags found")
	}

	return tag, nil
}

// getLatestTagWithPrefix returns the most recent tag matching the given prefix.
// Uses git tag --list with version sorting to find the latest match.
func (g *GitOps) getLatestTagWithPrefix(prefix string) (string, error) {
	cmd := g.ExecCommandFn("git", "tag", "--list", prefix+"*", "--sort=-v:refname")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return "", fmt.Errorf("git tag list failed: %s: %w", stderrMsg, err)
		}
		return "", fmt.Errorf("git tag list failed: %w", err)
	}

	output := strings.TrimSpace(string(out))
	if output == "" {
		return "", fmt.Errorf("no tags found matching prefix %q", prefix)
	}

	// First line is the latest tag (sorted by version descending)
	tag, _, _ := strings.Cut(output, "\n")
	return strings.TrimSpace(tag), nil
}

// getRemoteInfo parses the owner/repo from git remote origin.
// Supports multiple git hosting providers.
func (g *GitOps) getRemoteInfo() (*RemoteInfo, error) {
	cmd := g.ExecCommandFn("git", "remote", "get-url", "origin")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return nil, fmt.Errorf("git remote get-url failed: %s: %w", stderrMsg, err)
		}
		return nil, fmt.Errorf("git remote get-url failed: %w", err)
	}

	url := strings.TrimSpace(string(out))
	info, err := parseRemoteURL(url)
	if err != nil || !sshRemoteRe.MatchString(url) || info.Provider != "custom" || !sshAliasRe.MatchString(info.Host) {
		return info, err
	}
	return buildRemoteInfo(g.webHost(info.Host), info.Owner, info.Repo), nil
}

// sshAliasRe matches a host that can be a name from the SSH config. The first
// character keeps options away from ssh.
var sshAliasRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// webHost returns the web host for the host of an SSH remote. A link with an SSH
// alias in it does not work in a browser.
func (g *GitOps) webHost(alias string) string {
	host := g.resolveSSHAlias(alias)
	// An address or a local name has no web pages, and it can be private.
	if _, err := netip.ParseAddr(host); err == nil || !strings.Contains(host, ".") {
		return alias
	}
	// A dotted name can be a real web host that SSH sends to another machine.
	if strings.Contains(alias, ".") && KnownProviders[host] == "" {
		return alias
	}
	return host
}

// resolveSSHAlias returns the host that ssh connects to for alias, or alias when
// ssh cannot tell.
func (g *GitOps) resolveSSHAlias(alias string) string {
	var out bytes.Buffer
	cmd := g.ExecCommandFn("ssh", "-G", alias)
	cmd.Stdout = &out
	// A child of "Match exec" can keep the pipe open after ssh stops.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return alias
	}
	timer := time.AfterFunc(sshTimeout, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	if err := cmd.Wait(); err != nil {
		return alias
	}
	for line := range strings.Lines(out.String()) {
		host, ok := strings.CutPrefix(strings.TrimSpace(line), "hostname ")
		if !ok {
			continue
		}
		// These take SSH connections and have no web pages.
		switch host {
		case "ssh.github.com":
			return "github.com"
		case "altssh.gitlab.com":
			return "gitlab.com"
		case "altssh.bitbucket.org", "ssh.bitbucket.org":
			return "bitbucket.org"
		}
		return host
	}
	return alias
}

// parseRemoteURL extracts host, owner and repo from various git URL formats.
// Supports any git hosting provider with standard URL formats:
// - git@host:owner/repo.git (SSH)
// - https://host/owner/repo.git (HTTPS)
// - git://host/owner/repo.git (Git protocol)
func parseRemoteURL(url string) (*RemoteInfo, error) {
	// SSH format: git@host:owner/repo.git
	if matches := sshRemoteRe.FindStringSubmatch(url); len(matches) == 4 {
		return buildRemoteInfo(matches[1], matches[2], matches[3]), nil
	}

	// HTTPS format: https://host/owner/repo.git or https://host/owner/repo
	if matches := httpsRemoteRe.FindStringSubmatch(url); len(matches) == 4 {
		return buildRemoteInfo(matches[1], matches[2], matches[3]), nil
	}

	// Git protocol: git://host/owner/repo.git
	if matches := gitRemoteRe.FindStringSubmatch(url); len(matches) == 4 {
		return buildRemoteInfo(matches[1], matches[2], matches[3]), nil
	}

	return nil, fmt.Errorf("could not parse remote URL: %s", userInfoRe.ReplaceAllString(url, "//"))
}

// buildRemoteInfo creates a RemoteInfo with provider detection.
func buildRemoteInfo(host, owner, repo string) *RemoteInfo {
	// A URL can carry a token before "@". It must not get into a link.
	host = host[strings.LastIndex(host, "@")+1:]
	provider := "custom"
	if p, ok := KnownProviders[host]; ok {
		provider = p
	}
	return &RemoteInfo{
		Provider: provider,
		Host:     host,
		Owner:    owner,
		Repo:     repo,
	}
}

// Contributor represents a unique contributor.
type Contributor struct {
	Name     string
	Username string
	Email    string
	Host     string // The git host for URL generation
}

// getContributors lists each person once, with the name of the newest commit.
// A person whose commits all share a key with a listed one is left out, so that
// an email address gives one entry.
func (g *GitOps) getContributors(commits []CommitInfo) []Contributor {
	people := groupByPerson(commits, g.Usernames)
	contributors := make([]Contributor, 0, len(people))
	for _, person := range people {
		contributors = append(contributors, contributorOf(person))
	}

	return contributors
}

type authoredCommit struct {
	CommitInfo
	username, host string
}

// groupByPerson returns the commits of each person, in the order of their newest
// commit. Commits with one username are one person. Commits with no username join
// by name or email, then join at most one username that has their email: two
// usernames never become one person, also when they share an address.
func groupByPerson(commits []CommitInfo, usernames map[string]string) [][]authoredCommit {
	var authors []authoredCommit
	for _, c := range commits {
		username, host := extractUsername(c.AuthorEmail, c.Author, usernames)
		if !isBlank(username, c.Author) {
			authors = append(authors, authoredCommit{c, username, host})
		}
	}

	parent := make([]int, len(authors))
	for i := range parent {
		parent[i] = i
	}
	root := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}

	byKey := make(map[string]int)
	owner := make(map[string]int) // email to the first commit with a username
	for i, a := range authors {
		var keys []string
		if a.username == "" {
			keys = identities(a.AuthorEmail, a.Author, "")
		} else {
			keys = identities("", "", a.username)
			if _, ok := owner[strings.ToLower(a.AuthorEmail)]; !ok && a.AuthorEmail != "" {
				owner[strings.ToLower(a.AuthorEmail)] = i
			}
		}
		for _, key := range keys {
			if j, ok := byKey[key]; ok {
				parent[root(i)] = root(j)
			} else {
				byKey[key] = i
			}
		}
	}

	join := make(map[int]int) // group with no username to the commit it joins
	for i, a := range authors {
		j, ok := owner[strings.ToLower(a.AuthorEmail)]
		if !ok || a.username != "" {
			continue
		}
		if _, done := join[root(i)]; !done {
			join[root(i)] = j
		}
	}
	for r, j := range join {
		parent[r] = root(j)
	}

	var people [][]authoredCommit
	index := make(map[int]int)
	for i, a := range authors {
		n, ok := index[root(i)]
		if !ok {
			n = len(people)
			index[root(i)] = n
			people = append(people, nil)
		}
		people[n] = append(people[n], a)
	}
	return people
}

// contributorOf describes a person: the name and email of the newest commit, and
// the newest username.
func contributorOf(person []authoredCommit) Contributor {
	c := Contributor{Name: person[0].Author, Email: person[0].AuthorEmail}
	for _, a := range person {
		if a.username != "" {
			c.Username, c.Host = a.username, a.host
			break
		}
	}
	return c
}

// extractUsername returns the username and host of a commit author. The sources,
// in order: the usernames map, a noreply email address, the author name.
// The username is empty when no source gives a valid one.
func extractUsername(email, authorName string, usernames map[string]string) (username string, host string) {
	// An empty host means the host of the remote.
	if mapped := usernames[strings.ToLower(email)]; config.IsValidUsername(mapped) {
		return mapped, ""
	}

	// GitHub noreply format: 12345+username@users.noreply.github.com
	// or: username@users.noreply.github.com
	if matches := githubNoreplyRe.FindStringSubmatch(email); len(matches) == 2 {
		return noreplyUser(matches[1], "github.com")
	}

	// GitLab noreply format: username@noreply.gitlab.com
	if matches := gitlabNoreplyRe.FindStringSubmatch(email); len(matches) == 2 {
		return noreplyUser(matches[1], "gitlab.com")
	}

	if matches := gitlabUsersNoreplyRe.FindStringSubmatch(email); len(matches) == 2 {
		return noreplyUser(matches[1], "gitlab.com")
	}

	// Codeberg noreply format: username@noreply.codeberg.org
	if matches := codebergNoreplyRe.FindStringSubmatch(email); len(matches) == 2 {
		return noreplyUser(matches[1], "codeberg.org")
	}

	// Guess from the author name. A name such as "Doe, Jane (ACME)" gives no
	// handle: a wrong one makes a link to a profile that cannot exist.
	if guess := strings.ToLower(strings.ReplaceAll(authorName, " ", "")); config.IsValidUsername(guess) {
		return guess, ""
	}

	return "", ""
}

// noreplyUser rejects a noreply name that is not a handle, such as
// "dependabot[bot]". The author name is not used then: it can be another account.
func noreplyUser(name, host string) (username, userHost string) {
	if !config.IsValidUsername(name) {
		return "", ""
	}
	return name, host
}

// NewContributor represents a first-time contributor with their first contribution details.
type NewContributor struct {
	Contributor
	FirstCommit CommitInfo // The commit that introduced this contributor
	PRNumber    string     // PR number if available (extracted from commit message)
}

// isBlank reports whether there is nothing to print for an author. Such a commit
// gives no keys: its email can belong to a real contributor.
func isBlank(username, name string) bool {
	return username == "" && strings.TrimSpace(name) == ""
}

// identities returns the keys of one commit author, because people change their
// email or their name. Without a username the name is a key: two people with one
// such name then count as one, which is better than a "new contributor" on each
// new email.
func identities(email, name, username string) []string {
	var ids []string
	if email != "" {
		ids = append(ids, strings.ToLower(email))
	}
	if username != "" {
		ids = append(ids, strings.ToLower(username))
	} else if name = strings.TrimSpace(name); name != "" {
		// A username cannot contain ":".
		ids = append(ids, "name:"+strings.ToLower(name))
	}
	return ids
}

// newContributorKeys returns the keys to look for and the keys to keep for one
// commit author. In the New Contributors section an email alone joins two authors
// only when one of them has no username, because two people can share one
// address.
func newContributorKeys(email, name, username string) (find, keep []string) {
	email = strings.ToLower(email)
	if username == "" {
		keep = identities("", name, "")
		find = slices.Clone(keep)
		if email != "" {
			find = append(find, "any:"+email)
			keep = append(keep, "any:"+email, "anon:"+email)
		}
		return find, keep
	}

	keep = identities("", "", username)
	find = slices.Clone(keep)
	if email != "" {
		find = append(find, "anon:"+email)
		keep = append(keep, "any:"+email)
	}
	return find, keep
}

// hasAny reports whether seen holds one of the keys.
func hasAny(seen map[string]struct{}, keys []string) bool {
	return slices.ContainsFunc(keys, func(key string) bool {
		_, ok := seen[key]
		return ok
	})
}

// addKeys adds keys to seen.
func addKeys(seen map[string]struct{}, keys []string) {
	for _, key := range keys {
		seen[key] = struct{}{}
	}
}

// getHistoricalContributors returns the keys of all contributors before a given ref.
// This is used to determine if a contributor is new (first-time) in this release.
func (g *GitOps) getHistoricalContributors(beforeRef string) (map[string]struct{}, error) {
	if beforeRef == "" {
		return make(map[string]struct{}), nil
	}

	// git log --format="%ae|%an" beforeRef
	// Returns all author emails and names from the beginning of history up to beforeRef
	cmd := g.ExecCommandFn("git", "log", "--format=%ae"+fieldSep+"%an", "--end-of-options", beforeRef)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	output, err := cmd.Output()
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		// If the ref doesn't exist (e.g., first release), return empty set
		if strings.Contains(stderrMsg, "unknown revision") ||
			strings.Contains(stderrMsg, "bad revision") {
			return make(map[string]struct{}), nil
		}
		return nil, fmt.Errorf("git log failed: %w", err)
	}

	keys := make(map[string]struct{})
	for line := range strings.SplitSeq(strings.TrimSpace(string(output)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, fieldSep, 2)
		if len(parts) < 2 {
			continue
		}
		email, authorName := parts[0], parts[1]
		username, _ := extractUsername(email, authorName, g.Usernames)
		if isBlank(username, authorName) {
			continue
		}
		_, keep := newContributorKeys(email, authorName, username)
		addKeys(keys, keep)
	}

	return keys, nil
}

// prNumberExtractRe extracts PR number from commit messages like "(#123)" or "Merge pull request #123".
var prNumberExtractRe = regexp.MustCompile(`#(\d+)`)

// markKnown adds to historical the keys of each release author who is in it.
// An author with no username is found by name, or by an email that such an author
// used: an email of a username alone can be shared.
// It repeats until nothing changes, so that the commit order has no effect.
func markKnown(historical map[string]struct{}, commits []CommitInfo, usernames map[string]string) {
	for size := -1; size != len(historical); {
		size = len(historical)
		for _, c := range commits {
			username, _ := extractUsername(c.AuthorEmail, c.Author, usernames)
			if isBlank(username, c.Author) {
				continue
			}
			find, keep := newContributorKeys(c.AuthorEmail, c.Author, username)
			if username == "" {
				find = identities("", c.Author, "")
				if c.AuthorEmail != "" {
					find = append(find, "anon:"+strings.ToLower(c.AuthorEmail))
				}
			}
			if hasAny(historical, find) {
				addKeys(historical, keep)
			}
		}
	}
}

// getNewContributors identifies first-time contributors in a set of commits.
// It checks if the contributor has any commits before previousVersion.
func (g *GitOps) getNewContributors(commits []CommitInfo, previousVersion string) ([]NewContributor, error) {
	// When previousVersion is empty, resolve it from the latest tag so that
	// historical contributor lookup covers all prior history.
	if previousVersion == "" {
		if tag, err := g.GetLatestTagFn(); err == nil {
			previousVersion = tag
		}
	}

	// Get historical contributors (before this release)
	historical, err := g.GetHistoricalContributorsFn(previousVersion)
	if err != nil {
		return nil, fmt.Errorf("failed to get historical contributors: %w", err)
	}

	markKnown(historical, commits, g.Usernames)

	var newContributors []NewContributor
	for _, person := range groupByPerson(commits, g.Usernames) {
		// Any one of the identities can be in the history. With a username, a
		// commit that has none counts by its name only: the email can be shared.
		named := slices.ContainsFunc(person, func(c authoredCommit) bool { return c.username != "" })
		if slices.ContainsFunc(person, func(c authoredCommit) bool {
			find, _ := newContributorKeys(c.AuthorEmail, c.Author, c.username)
			if named && c.username == "" {
				find = identities("", c.Author, "")
			}
			return hasAny(historical, find)
		}) {
			continue
		}

		// The commits are newest first, so the last one is the first contribution.
		first := person[len(person)-1].CommitInfo
		nc := NewContributor{Contributor: contributorOf(person), FirstCommit: first}
		if matches := prNumberExtractRe.FindStringSubmatch(first.Subject); len(matches) == 2 {
			nc.PRNumber = matches[1]
		}
		newContributors = append(newContributors, nc)
	}

	return newContributors, nil
}

// sshTimeout bounds "ssh -G", which can run commands from the SSH config.
var sshTimeout = core.TimeoutShort
