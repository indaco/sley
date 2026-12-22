package changeloggenerator

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/template"

	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/printer"
	"github.com/indaco/sley/internal/semver"
)

// Generator handles changelog content generation.
type Generator struct {
	config    *Config
	remote    *RemoteInfo
	formatter Formatter
	gitOps    *GitOps

	// Template caches with thread-safe initialization via sync.Once.
	cachedContribTmpl    *template.Template
	contribTmplOnce      sync.Once
	contribTmplErr       error
	cachedNewContribTmpl *template.Template
	newContribTmplOnce   sync.Once
	newContribTmplErr    error
}

// NewGenerator creates a new changelog generator.
func NewGenerator(config *Config, gitOps *GitOps) (*Generator, error) {
	formatter, err := NewFormatter(config.Format, config)
	if err != nil {
		return nil, err
	}

	return &Generator{
		config:    config,
		formatter: formatter,
		gitOps:    gitOps,
	}, nil
}

// resolveRemote resolves repository info from config or git remote.
func (g *Generator) resolveRemote() (*RemoteInfo, error) {
	if g.remote != nil {
		return g.remote, nil
	}

	if g.config.Repository != nil {
		if g.config.Repository.Owner != "" && g.config.Repository.Repo != "" {
			g.remote = &RemoteInfo{
				Provider: g.config.Repository.Provider,
				Host:     g.config.Repository.Host,
				Owner:    g.config.Repository.Owner,
				Repo:     g.config.Repository.Repo,
			}
			// Fill in defaults if not specified
			if g.remote.Host == "" {
				g.remote.Host = getDefaultHost(g.remote.Provider)
			}
			if g.remote.Provider == "" {
				g.remote.Provider = getProviderFromHost(g.remote.Host)
			}
			return g.remote, nil
		}

		if g.config.Repository.AutoDetect {
			remote, err := g.gitOps.GetRemoteInfoFn()
			if err != nil {
				return nil, err
			}
			g.remote = remote
			return g.remote, nil
		}
	}

	return nil, fmt.Errorf("repository configuration not available")
}

// getDefaultHost returns the default host for a provider.
func getDefaultHost(provider string) string {
	switch provider {
	case "github":
		return "github.com"
	case "gitlab":
		return "gitlab.com"
	case "codeberg":
		return "codeberg.org"
	case "gitea":
		return "gitea.io"
	case "bitbucket":
		return "bitbucket.org"
	case "sourcehut":
		return "sr.ht"
	default:
		return ""
	}
}

// getProviderFromHost returns the provider name for a known host.
func getProviderFromHost(host string) string {
	if p, ok := KnownProviders[host]; ok {
		return p
	}
	return "custom"
}

// GenerateResult contains the generated changelog and any warnings.
type GenerateResult struct {
	Content                string
	SkippedNonConventional []*ParsedCommit
	HasEntries             bool // true if at least one commit group was populated
}

// GenerateVersionChangelog generates the changelog content for a version.
func (g *Generator) GenerateVersionChangelog(version, previousVersion string, commits []CommitInfo) (string, error) {
	result := g.GenerateVersionChangelogWithResult(version, previousVersion, commits)
	return result.Content, nil
}

// GenerateVersionChangelogWithResult generates the changelog content and returns detailed result.
func (g *Generator) GenerateVersionChangelogWithResult(version, previousVersion string, commits []CommitInfo) GenerateResult {
	// Parse and filter commits
	parsed := ParseCommits(commits)
	filtered := FilterCommits(parsed, g.config.ExcludePatterns)

	// Group commits with options
	groupResult := GroupCommitsWithOptions(filtered, g.config.Groups, g.config.IncludeNonConventional)
	grouped := groupResult.Grouped
	sortedKeys := SortedGroupKeys(grouped)

	// Resolve remote for links
	remote, _ := g.resolveRemote() // Ignore error, just won't have links

	// Use formatter to generate the main changelog content
	var sb strings.Builder
	content := g.formatter.FormatChangelog(version, previousVersion, grouped, sortedKeys, remote)
	sb.WriteString(content)

	credited := g.creditedCommits(commits)

	// New Contributors section (before Full Changelog link)
	if g.config.Contributors != nil && g.config.Contributors.Enabled && g.config.Contributors.ShowNewContributors {
		newContributors, err := g.gitOps.GetNewContributorsFn(credited, previousVersion)
		if err == nil && len(newContributors) > 0 {
			g.writeNewContributorsSection(&sb, newContributors, remote)
		}
	}

	// Full Changelog link
	if remote != nil && previousVersion != "" {
		compareURL := buildCompareURL(remote, previousVersion, version)
		if compareURL != "" {
			fmt.Fprintf(&sb, "**Full Changelog:** [%s...%s](%s)\n\n", previousVersion, version, compareURL)
		}
	}

	// Contributors section (applies to both formats)
	if g.config.Contributors != nil && g.config.Contributors.Enabled {
		contributors := g.gitOps.GetContributorsFn(credited)
		if len(contributors) > 0 {
			if g.config.Contributors.Icon != "" {
				fmt.Fprintf(&sb, "### %s Contributors\n\n", g.config.Contributors.Icon)
			} else {
				sb.WriteString("### Contributors\n\n")
			}
			for _, contrib := range contributors {
				g.writeContributorEntry(&sb, contrib, remote)
			}
			sb.WriteString("\n")
		}
	}

	return GenerateResult{
		Content:                sb.String(),
		SkippedNonConventional: groupResult.SkippedNonConventional,
		HasEntries:             len(grouped) > 0,
	}
}

// creditedCommits returns the commits whose authors the contributor sections
// can list.
func (g *Generator) creditedCommits(commits []CommitInfo) []CommitInfo {
	contrib := g.config.Contributors
	if contrib == nil || len(contrib.Exclude) == 0 {
		return commits
	}
	return slices.DeleteFunc(slices.Clone(commits), func(c CommitInfo) bool {
		username, _ := extractUsername(c.AuthorEmail, c.Author, contrib.Usernames)
		author := []string{strings.ToLower(c.Author), strings.ToLower(c.AuthorEmail), strings.ToLower(username)}
		return slices.ContainsFunc(contrib.Exclude, func(entry string) bool {
			// Each string contains "", so a blank entry would exclude all authors.
			if strings.TrimSpace(entry) == "" {
				return false
			}
			entry = strings.ToLower(entry)
			return slices.ContainsFunc(author, func(value string) bool { return strings.Contains(value, entry) })
		})
	})
}

// contributorTemplateData holds data for contributor template rendering.
type contributorTemplateData struct {
	Name     mdText
	Username any // string, or probeUser
	Email    mdText
	Host     string
}

// writeContributorEntry writes a contributor entry to the builder using the configured format template.
func (g *Generator) writeContributorEntry(sb *strings.Builder, contrib Contributor, remote *RemoteInfo) {
	// Determine the host for URL generation
	host := ""
	if remote != nil {
		host = remote.Host
	}
	if contrib.Host != "" {
		host = contrib.Host
	}

	// If no host available, fall back to simple format
	if host == "" {
		fmt.Fprintf(sb, "- %s\n", contributorRef(contrib.Name, contrib.Username, ""))
		return
	}

	// Get format template
	format := g.config.Contributors.Format
	if format == "" {
		if g.config.Contributors.ShowName {
			format = DefaultContributorFormat
		} else {
			format = DefaultContributorFormatNoName
		}
	}

	// Parse template once (thread-safe)
	g.contribTmplOnce.Do(func() {
		g.cachedContribTmpl, g.contribTmplErr = template.New("contributor").Funcs(formatFuncs).Parse(format)
	})
	if g.contribTmplErr != nil {
		fmt.Fprintf(sb, "- %s\n", contributorRef(contrib.Name, contrib.Username, host))
		return
	}
	tmpl := g.cachedContribTmpl

	data := contributorTemplateData{
		Name:     mdText(contrib.Name),
		Username: contrib.Username,
		Email:    emailText(contrib.Email),
		Host:     host,
	}

	out, ok := execFormat(tmpl, contrib.Username, func(username any) any {
		data.Username = username
		return data
	})
	if !ok {
		fmt.Fprintf(sb, "- %s\n", contributorRef(contrib.Name, contrib.Username, host))
		return
	}

	sb.WriteString(unescapeCodeSpans(out))
	sb.WriteString("\n")
}

// execFormat renders a format. It fails on an execution error, and on a format
// that prints a missing username in any form.
func execFormat(tmpl *template.Template, username string, data func(username any) any) (string, bool) {
	var out bytes.Buffer
	if tmpl.Execute(&out, data(username)) != nil {
		return "", false
	}
	if username == "" {
		var probe bytes.Buffer
		if tmpl.Execute(&probe, data(probeUser(""))) != nil || probe.String() != out.String() {
			return "", false
		}
	}
	return out.String(), true
}

// newContributorTemplateData holds data for new contributor template rendering.
type newContributorTemplateData struct {
	Name       mdText
	Username   any // string, or probeUser
	Email      mdText
	Host       string
	PRNumber   string
	CommitHash string
}

// writeNewContributorsSection writes the new contributors section.
func (g *Generator) writeNewContributorsSection(sb *strings.Builder, newContributors []NewContributor, remote *RemoteInfo) {
	// Section header
	icon := g.config.Contributors.NewContributorsIcon
	if icon != "" {
		fmt.Fprintf(sb, "### %s New Contributors\n\n", icon)
	} else {
		sb.WriteString("### New Contributors\n\n")
	}

	for i := range newContributors {
		g.writeNewContributorEntry(sb, &newContributors[i], remote)
	}
	sb.WriteString("\n")
}

// writeNewContributorEntry writes a single new contributor entry.
func (g *Generator) writeNewContributorEntry(sb *strings.Builder, nc *NewContributor, remote *RemoteInfo) {
	// Determine the host for URL generation
	host := ""
	if remote != nil {
		host = remote.Host
	}
	if nc.Host != "" {
		host = nc.Host
	}

	// Get format template
	format := g.config.Contributors.NewContributorsFormat
	if format == "" {
		format = g.getDefaultNewContributorFormat(remote)
	}

	// Parse template once (thread-safe)
	g.newContribTmplOnce.Do(func() {
		g.cachedNewContribTmpl, g.newContribTmplErr = template.New("newContributor").Funcs(formatFuncs).Parse(format)
	})
	if g.newContribTmplErr != nil {
		g.writeNewContributorFallback(sb, nc, remote)
		return
	}
	tmpl := g.cachedNewContribTmpl

	data := newContributorTemplateData{
		Name:       mdText(nc.Name),
		Username:   nc.Username,
		Email:      emailText(nc.Email),
		Host:       host,
		PRNumber:   nc.PRNumber,
		CommitHash: nc.FirstCommit.ShortHash,
	}

	out, ok := execFormat(tmpl, nc.Username, func(username any) any {
		data.Username = username
		return data
	})
	if !ok {
		g.writeNewContributorFallback(sb, nc, remote)
		return
	}

	sb.WriteString(unescapeCodeSpans(out))
	sb.WriteString("\n")
}

// getDefaultNewContributorFormat returns the default template based on remote availability.
func (g *Generator) getDefaultNewContributorFormat(remote *RemoteInfo) string {
	if remote != nil {
		// The PR and commit are on the remote. {{.Host}} is the host of the
		// profile, the only one known for a remote with no host.
		links := *remote
		links.Host = cmp.Or(remote.Host, "{{.Host}}")
		prURL := buildPRURL(&links, "{{.PRNumber}}")
		commitURL := buildCommitURL(&links, "{{.CommitHash}}")
		return "* {{if .Username}}[@{{.Username}}](https://{{.Host}}/{{.Username}}){{else}}{{.Name}}{{end}} made their first contribution{{if .PRNumber}} in [#{{.PRNumber}}](" + prURL + "){{else}}{{if .CommitHash}} in [{{.CommitHash}}](" + commitURL + "){{end}}{{end}}"
	}
	// Without remote info, simpler format
	return "* {{if .Username}}@{{.Username}}{{else}}{{.Name}}{{end}} made their first contribution{{if .PRNumber}} in #{{.PRNumber}}{{else}}{{if .CommitHash}} in {{.CommitHash}}{{end}}{{end}}"
}

// writeNewContributorFallback writes a simple entry when template fails.
func (g *Generator) writeNewContributorFallback(sb *strings.Builder, nc *NewContributor, remote *RemoteInfo) {
	// nc.Host is empty for a username that does not come from a noreply email.
	// Such an entry gets no profile link here.
	ref := contributorRef(nc.Name, nc.Username, nc.Host)

	switch {
	case nc.PRNumber != "":
		if remote != nil {
			prURL := buildPRURL(remote, nc.PRNumber)
			fmt.Fprintf(sb, "* %s made their first contribution in [#%s](%s)\n", ref, nc.PRNumber, prURL)
		} else {
			fmt.Fprintf(sb, "* %s made their first contribution in #%s\n", ref, nc.PRNumber)
		}
	case nc.FirstCommit.ShortHash != "":
		if remote != nil && remote.Host != "" {
			commitURL := buildCommitURL(remote, nc.FirstCommit.ShortHash)
			fmt.Fprintf(sb, "* %s made their first contribution in [%s](%s)\n", ref, nc.FirstCommit.ShortHash, commitURL)
		} else {
			fmt.Fprintf(sb, "* %s made their first contribution in %s\n", ref, nc.FirstCommit.ShortHash)
		}
	default:
		fmt.Fprintf(sb, "* %s made their first contribution\n", ref)
	}
}

// contributorRef returns the profile link, the handle when there is no host,
// or the plain name when there is no username.
func contributorRef(name, username, host string) string {
	switch {
	case username == "":
		return escapeMarkdown(name)
	case host == "":
		return "@" + username
	default:
		return fmt.Sprintf("[@%s](https://%s/%s)", username, host, username)
	}
}

// WriteVersionedFile writes the changelog to a version-specific file.
func (g *Generator) WriteVersionedFile(version, content string) error {
	dir := g.config.ChangesDir
	if err := os.MkdirAll(dir, core.PermDirDefault); err != nil {
		return fmt.Errorf("failed to create changes directory %q: %w", dir, err)
	}

	filename := fmt.Sprintf("%s.md", version)
	path := filepath.Join(dir, filename)

	// Normalize content: trim trailing whitespace and ensure single trailing newline
	normalizedContent := strings.TrimRight(content, "\n\r\t ") + "\n"

	if err := os.WriteFile(path, []byte(normalizedContent), core.PermPublicRead); err != nil { //nolint:gosec // G306: changelog is a public, committed file
		return fmt.Errorf("failed to write changelog file %q: %w", path, err)
	}

	return nil
}

// WriteUnifiedChangelog writes to the unified CHANGELOG.md file.
func (g *Generator) WriteUnifiedChangelog(newContent string) error {
	path := g.config.ChangelogPath

	var existingContent string

	// Read existing content if file exists
	if data, err := os.ReadFile(path); err == nil {
		existingContent = string(data)
	}

	var finalContent string

	if existingContent == "" {
		// Create new changelog with header
		header := g.getDefaultHeader()
		finalContent = header + "\n\n" + strings.TrimRight(newContent, "\n\r\t ")
	} else {
		// Insert new content after header
		finalContent = g.insertAfterHeader(existingContent, newContent)
	}

	// Normalize: trim trailing whitespace and ensure single trailing newline
	finalContent = strings.TrimRight(finalContent, "\n\r\t ") + "\n"

	if err := os.WriteFile(path, []byte(finalContent), core.PermPublicRead); err != nil { //nolint:gosec // G703: path is the changelog file path from plugin config
		return fmt.Errorf("failed to write changelog %q: %w", path, err)
	}

	return nil
}

// getDefaultHeader returns the default changelog header.
func (g *Generator) getDefaultHeader() string {
	// Try to read custom header template
	if g.config.HeaderTemplate != "" {
		data, err := os.ReadFile(g.config.HeaderTemplate)
		if err != nil {
			printer.PrintWarning(fmt.Sprintf("Warning: header-template %q not found, using default header", g.config.HeaderTemplate))
		} else {
			return strings.TrimSpace(string(data))
		}
	}

	return `# Changelog

All notable changes to this project will be documented in this file.

This project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). The changelog is generated and managed by [sley](https://github.com/indaco/sley).`
}

// insertAfterHeader inserts new content after the changelog header.
func (g *Generator) insertAfterHeader(existing, newContent string) string {
	lines := strings.Split(existing, "\n")

	// Find the first version header (## v... or ## [v...)
	insertIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			insertIdx = i
			break
		}
	}

	if insertIdx == -1 {
		// No existing version found, append after header
		return existing + "\n" + newContent
	}

	// Insert new content before the first version
	before := strings.Join(lines[:insertIdx], "\n")
	after := strings.Join(lines[insertIdx:], "\n")

	// Ensure proper spacing
	before = strings.TrimRight(before, "\n") + "\n\n"

	return before + newContent + after
}

// collectVersionFiles returns all version files in the directory.
// collectVersionFiles returns all version files in the directory, recursing
// into subdirectories to find module-scoped files (e.g. .changes/mymod/v0.1.0.md).
func collectVersionFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "v") && strings.HasSuffix(name, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read changes directory %q: %w", dir, err)
	}
	return files, nil
}

// buildMergedContent concatenates all version file contents with a header.
// Files in subdirectories get a "## <module>" section header prepended.
func (g *Generator) buildMergedContent(files []string) string {
	var sb strings.Builder
	sb.WriteString(g.getDefaultHeader())
	sb.WriteString("\n\n")

	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		content := strings.TrimRight(string(data), "\n\r\t ")

		// Derive module name from the path relative to ChangesDir
		// and inject it into the version heading.
		if moduleName := moduleNameFromPath(g.config.ChangesDir, file); moduleName != "" {
			content = prefixVersionHeading(content, moduleName)
			sb.WriteString(content)
			sb.WriteString("\n\n")
		} else {
			sb.WriteString(content)
			sb.WriteString("\n\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n\r\t ") + "\n"
}

// moduleNameFromPath derives the module name from a version file's path
// relative to the changes directory. Returns "" for top-level files.
func moduleNameFromPath(changesDir, filePath string) string {
	rel, err := filepath.Rel(changesDir, filePath)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return ""
	}
	return filepath.ToSlash(dir)
}

// prefixVersionHeading injects a module name into the first ## heading of
// changelog content. "## v0.1.0 - date" becomes "## <module> - v0.1.0 - date".
// If no ## heading is found, the content is returned unchanged.
func prefixVersionHeading(content, moduleName string) string {
	const h2 = "## "
	before, after, ok := strings.Cut(content, h2)
	if !ok {
		return content
	}
	return before + h2 + moduleName + " - " + after
}

// MergeVersionedFiles merges all versioned changelog files into a unified CHANGELOG.md.
func (g *Generator) MergeVersionedFiles() error {
	files, err := collectVersionFiles(g.config.ChangesDir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}

	sortVersionFiles(files)
	content := g.buildMergedContent(files)

	if err := os.WriteFile(g.config.ChangelogPath, []byte(content), core.PermPublicRead); err != nil { //nolint:gosec // G306: changelog is a public, committed file
		return fmt.Errorf("failed to write unified changelog %q: %w", g.config.ChangelogPath, err)
	}
	return nil
}

// sortVersionFiles sorts version files by semantic version (newest first).
func sortVersionFiles(files []string) {
	sort.Slice(files, func(i, j int) bool {
		vi := extractVersion(files[i])
		vj := extractVersion(files[j])
		// Descending order: higher version first.
		return vi.Compare(vj) > 0
	})
}

// extractVersion parses a semantic version from a version file path.
// It expects filenames like "v0.10.0.md" and strips the directory, "v" prefix,
// and ".md" suffix before parsing. If parsing fails, it returns a zero-value
// SemVersion so that unparseable filenames sort to the end.
func extractVersion(path string) semver.SemVersion {
	base := filepath.Base(path)             // "v0.10.0.md"
	name := strings.TrimSuffix(base, ".md") // "v0.10.0"
	v, err := semver.ParseVersion(name)
	if err != nil {
		return semver.SemVersion{}
	}
	return v
}
