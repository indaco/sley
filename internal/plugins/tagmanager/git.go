package tagmanager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/semver"
)

// OSGitTagOperations implements core.GitTagOperations using actual git commands.
type OSGitTagOperations struct {
	execCommandContext func(ctx context.Context, name string, arg ...string) *exec.Cmd
}

// NewOSGitTagOperations creates a new OSGitTagOperations with the default exec.CommandContext.
func NewOSGitTagOperations() *OSGitTagOperations {
	return &OSGitTagOperations{
		execCommandContext: exec.CommandContext,
	}
}

// Verify OSGitTagOperations implements core.GitTagOperations.
var _ core.GitTagOperations = (*OSGitTagOperations)(nil)

func (g *OSGitTagOperations) CreateAnnotatedTag(ctx context.Context, name, message string) error {
	cmd := g.execCommandContext(ctx, "git", "tag", "-a", name, "-m", message)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git tag (annotated) failed: %w", err)
	}
	return nil
}

func (g *OSGitTagOperations) CreateLightweightTag(ctx context.Context, name string) error {
	cmd := g.execCommandContext(ctx, "git", "tag", name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git tag (lightweight) failed: %w", err)
	}
	return nil
}

func (g *OSGitTagOperations) CreateSignedTag(ctx context.Context, name, message, keyID string) error {
	var args []string
	if keyID != "" {
		args = []string{"tag", "-s", "-u", keyID, name, "-m", message}
	} else {
		args = []string{"tag", "-s", name, "-m", message}
	}

	cmd := g.execCommandContext(ctx, "git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git tag (signed) failed: %w", err)
	}
	return nil
}

func (g *OSGitTagOperations) TagExists(ctx context.Context, name string) (bool, error) {
	if err := g.checkTagName(ctx, name); err != nil {
		return false, err
	}

	cmd := g.execCommandContext(ctx, "git", "tag", "-l", name)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("failed to list tags: %w", err)
	}

	// If the tag exists, git tag -l will output the tag name
	output := strings.TrimSpace(stdout.String())
	return output == name, nil
}

// checkTagName refuses a name early: git refuses it only after the release
// commit, or reads a leading "-" as an option.
func (g *OSGitTagOperations) checkTagName(ctx context.Context, name string) error {
	invalid := fmt.Errorf("%q is not a valid tag name", name)
	if strings.HasPrefix(name, "-") {
		return invalid
	}

	cmd := g.execCommandContext(ctx, "git", "check-ref-format", "refs/tags/"+name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return nil
	}
	// git refuses a name with exit code 1 and no message
	stderrMsg := strings.TrimSpace(stderr.String())
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 && stderrMsg == "" {
		return invalid
	}
	if stderrMsg != "" {
		err = fmt.Errorf("%s: %w", stderrMsg, err)
	}
	return fmt.Errorf("failed to check the tag name %q: %w", name, err)
}

func (g *OSGitTagOperations) GetLatestTag(ctx context.Context) (string, error) {
	cmd := g.execCommandContext(ctx, "git", "describe", "--tags", "--abbrev=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return "", fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return "", fmt.Errorf("no tags found: %w", err)
	}

	tag := strings.TrimSpace(stdout.String())
	if tag == "" {
		return "", fmt.Errorf("no tags found")
	}

	return tag, nil
}

// pushesSubmodulesOnly reports that git push uses the "only" mode.
func (g *OSGitTagOperations) pushesSubmodulesOnly(ctx context.Context) bool {
	// git push makes one mode from the two keys, and the last one wins
	cmd := g.execCommandContext(ctx, "git", "config", "--get-regexp", `^(push\.recursesubmodules|submodule\.recurse)$`)
	// git config reads GIT_CONFIG, but git push does not
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_CONFIG=") })
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	lines := strings.TrimSpace(string(out))
	return lines[strings.LastIndex(lines, "\n")+1:] == "push.recursesubmodules only"
}

func (g *OSGitTagOperations) PushTag(ctx context.Context, name string) error {
	// With push.followTags, git also pushes other local tags. Unlike
	// --no-follow-tags, -c also reaches the push that git starts in a submodule.
	args := []string{"-c", "push.followTags=false", "push"}
	// With "only", git pushes no tag and exits 0. "check" pushes the tag, but
	// still stops if a submodule commit is not on a remote.
	if g.pushesSubmodulesOnly(ctx) {
		args = append(args, "--recurse-submodules=check")
	}
	// A leading "+" in a short name forces the push
	cmd := g.execCommandContext(ctx, "git", append(args, "origin", "refs/tags/"+name)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git push tag failed: %w", err)
	}
	return nil
}

func (g *OSGitTagOperations) ListTags(ctx context.Context, pattern string) ([]string, error) {
	args := []string{"tag", "-l"}
	if pattern != "" {
		args = append(args, pattern)
	}

	cmd := g.execCommandContext(ctx, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return nil, fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return nil, fmt.Errorf("git tag list failed: %w", err)
	}

	output := strings.TrimSpace(stdout.String())
	if output == "" {
		return []string{}, nil
	}

	return strings.Split(output, "\n"), nil
}

func (g *OSGitTagOperations) DeleteTag(ctx context.Context, name string) error {
	cmd := g.execCommandContext(ctx, "git", "tag", "-d", name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git tag delete failed: %w", err)
	}
	return nil
}

// The delete and its dry run use the same flags, so that they agree.
const (
	noSubmodules = "--recurse-submodules=no"
	// With push.followTags, the delete also pushes other local tags
	noFollowTags = "--no-follow-tags"
)

func (g *OSGitTagOperations) DeleteRemoteTag(ctx context.Context, name string) error {
	// git can read a short name as a branch of the remote, and delete it
	ref := "refs/tags/" + name
	// git push exits 0 for a full ref that the remote does not have
	if err := g.checkRemoteRef(ctx, ref); err != nil {
		return err
	}

	// With push.recurseSubmodules=only, git pushes no tag and exits 0
	cmd := g.execCommandContext(ctx, "git", "push", noSubmodules, noFollowTags, "origin", "--delete", ref)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git push --delete tag failed: %w", err)
	}
	return nil
}

// checkRemoteRef returns an error if the delete of this ref must not run. It
// does a dry run of the delete, which reaches the same repositories with the
// same settings and matches the same refs.
func (g *OSGitTagOperations) checkRemoteRef(ctx context.Context, ref string) error {
	// The empty lease rejects each ref that exists. Each status line names the ref
	// that the delete matched.
	cmd := g.execCommandContext(ctx, "git", "push", noSubmodules, noFollowTags, "--dry-run", "--no-verify", "--porcelain",
		"--force-with-lease="+ref+":", "origin", "--delete", ref)
	// A remote helper with no dry run can fail here, for example for a missing
	// tag, with the message of git. Nothing is deleted.
	// The code reads a message of git, which must not be translated
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	found, other := rejectedRefs(stdout.String(), ref)
	if err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		// git exits 1 for a rejected ref. A repository with two matches has no
		// status line.
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exitErr.ExitCode() != 1 || !found && !other || strings.Contains(stderrMsg, "matches more than one") {
			if stderrMsg != "" {
				return fmt.Errorf("%s: %w", stderrMsg, err)
			}
			return fmt.Errorf("git push --dry-run failed: %w", err)
		}
	}
	// A remote helper that does not report the rejection gives the same line as
	// for a missing tag, so both are refused.
	if !found {
		return fmt.Errorf("unable to delete %q: %w", ref, core.ErrNoRemoteRef)
	}
	// The remote has the tag, so this is not ErrNoRemoteRef
	if other {
		return fmt.Errorf("unable to delete %q: the name also matches a different ref on the remote", ref)
	}
	return nil
}

// rejectedRefs reads the porcelain output of git push. found reports that the
// lease rejected ref, and other that the delete also matched a different ref.
func rejectedRefs(output, ref string) (found, other bool) {
	for line := range strings.Lines(output) {
		// A status line has a one-character flag, "<from>:<to>" and the summary,
		// with tabs between them. A "To <url>" line can also have tabs. Each flag
		// counts: "!" is a rejected ref, and "-" or "=" can be a ref for which a
		// remote helper does not report the rejection.
		fields := strings.Split(line, "\t")
		if len(fields) < 3 || len(fields[0]) != 1 {
			continue
		}
		switch _, to, _ := strings.Cut(fields[1], ":"); {
		case to != ref:
			other = true
		case fields[0] == "!":
			found = true
		}
	}
	return found, other
}

// OSGitCommitOperations implements core.GitCommitOperations using actual git commands.
type OSGitCommitOperations struct {
	execCommandContext func(ctx context.Context, name string, arg ...string) *exec.Cmd

	root struct {
		sync.Once
		path string
		err  error
	}
}

// NewOSGitCommitOperations creates a new OSGitCommitOperations with the default exec.CommandContext.
func NewOSGitCommitOperations() *OSGitCommitOperations {
	return &OSGitCommitOperations{
		execCommandContext: exec.CommandContext,
	}
}

// Verify OSGitCommitOperations implements core.GitCommitOperations.
var _ core.GitCommitOperations = (*OSGitCommitOperations)(nil)

func (g *OSGitCommitOperations) HasStagedChanges(ctx context.Context) (bool, error) {
	cmd := g.execCommandContext(ctx, "git", "diff", "--cached", "--quiet")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return false, nil
	}
	// Exit status 1 means that there is a difference.
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
		return true, nil
	}
	if stderrMsg := strings.TrimSpace(stderr.String()); stderrMsg != "" {
		return false, fmt.Errorf("%s: %w", stderrMsg, err)
	}
	return false, fmt.Errorf("git diff failed: %w", err)
}

// HidesChanges reports whether an index bit makes git ignore changes to path or
// to the target of it.
func (g *OSGitCommitOperations) HidesChanges(ctx context.Context, path string) bool {
	// git fails outside of a repository. No index bit applies there.
	files, _ := g.repoFiles(ctx, path)
	return slices.ContainsFunc(files, func(f repoFile) bool { return f.hidden })
}

// IgnoresFile reports whether an ignore rule keeps path or the target of it out
// of a commit. A tracked file is not ignored.
func (g *OSGitCommitOperations) IgnoresFile(ctx context.Context, path string) bool {
	files, _ := g.repoFiles(ctx, path)
	return slices.ContainsFunc(files, func(f repoFile) bool {
		return !f.tracked && g.matchesIgnoreRule(ctx, f.arg)
	})
}

func (g *OSGitCommitOperations) matchesIgnoreRule(ctx context.Context, path string) bool {
	// With the index, a path is also a pattern that a tracked file can match.
	if g.execCommandContext(ctx, "git", "check-ignore", "-q", "--no-index", "--", path).Run() != nil {
		return false
	}
	// Only the index shows a submodule. git then stops with exit status 128.
	err := g.execCommandContext(ctx, "git", "check-ignore", "-q", "--", path).Run()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	return !ok || exitErr.ExitCode() != 128
}

// CheckCommittedVersion reports an error when HEAD does not have version in the
// file at path. git commits a symbolic link and not its target, so the check
// reads the target. It returns core.ErrNotInCommit only when HEAD surely has no
// version of the file.
func (g *OSGitCommitOperations) CheckCommittedVersion(ctx context.Context, path, version string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("failed to resolve %q: %w", path, err)
	}
	files, err := g.repoFiles(ctx, path)
	if err != nil {
		return fmt.Errorf("%q: %w", path, err)
	}
	// git add can refuse a file, so HEAD can still have what was there before.
	for _, link := range files[:len(files)-1] {
		if link.name == "" {
			continue
		}
		if err := g.checkCommittedLink(ctx, link, version); err != nil {
			return err
		}
	}
	file := files[len(files)-1]
	if file.name == "" {
		return fmt.Errorf("%q: %w", file.arg, core.ErrNotInCommit)
	}
	out, err := g.committedContent(ctx, file.name)
	switch {
	case err != nil && !file.tracked:
		return fmt.Errorf("%q: %w", file.name, core.ErrNotInCommit)
	case err != nil:
		return fmt.Errorf("failed to read %q from the commit: %w", file.name, err)
	}
	return checkVersion(out, file.name, version)
}

// checkCommittedLink reports an error when HEAD has an old entry at the name of
// link: another link, or a normal file with another version.
func (g *OSGitCommitOperations) checkCommittedLink(ctx context.Context, link repoFile, version string) error {
	entry, err := g.execCommandContext(ctx, "git", "ls-tree", "-z", "--full-tree", "HEAD", "--", statusPrefix+link.name).Output()
	if err != nil {
		return fmt.Errorf("failed to read %q from the commit: %w", link.name, err)
	}
	switch {
	case bytes.HasPrefix(entry, []byte("120000")):
		old, err := g.execCommandContext(ctx, "git", "cat-file", "blob", "HEAD:"+link.name).Output()
		if err != nil {
			return fmt.Errorf("failed to read %q from the commit: %w", link.name, err)
		}
		now, err := os.Readlink(link.arg)
		if err != nil {
			return fmt.Errorf("failed to read the link %q: %w", link.name, err)
		}
		if string(old) != filepath.ToSlash(now) {
			return fmt.Errorf("the commit has another link in %q", link.name)
		}
	// The mode of a normal file starts with "100".
	case bytes.HasPrefix(entry, []byte("100")):
		out, err := g.committedContent(ctx, link.name)
		if err != nil {
			return fmt.Errorf("failed to read %q from the commit: %w", link.name, err)
		}
		return checkVersion(out, link.name, version)
	}
	return nil
}

func checkVersion(out []byte, name, version string) error {
	got := strings.TrimSpace(string(out))
	if v, err := semver.ParseVersion(got); err != nil || v.String() != version {
		return fmt.Errorf("the commit has version %q in %q, not %q", got, name, version)
	}
	return nil
}

// committedContent returns the file at name in HEAD, as a checkout writes it.
func (g *OSGitCommitOperations) committedContent(ctx context.Context, name string) ([]byte, error) {
	cmd := g.execCommandContext(ctx, "git", "cat-file", "--filters", "HEAD:"+name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", strings.TrimSpace(stderr.String()), err)
	}
	return out, nil
}

func (g *OSGitCommitOperations) StageFiles(ctx context.Context, files ...string) error {
	if len(files) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, files...)
	cmd := g.execCommandContext(ctx, "git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git add failed: %w", err)
	}
	return nil
}

// StageFile adds the file at path, and the files that it leads to when path is a
// link. One git add takes all of them. git can stage some and still report an
// error, for example with add.ignoreErrors.
func (g *OSGitCommitOperations) StageFile(ctx context.Context, path string) error {
	files, err := g.repoFiles(ctx, path)
	if err != nil {
		return err
	}
	pathspecs := make([]string, len(files))
	for i, f := range files {
		pathspecs[i] = f.pathspec()
	}
	return g.StageFiles(ctx, pathspecs...)
}

func (g *OSGitCommitOperations) Commit(ctx context.Context, message string) error {
	cmd := g.execCommandContext(ctx, "git", "commit", "-m", message)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg == "" {
			// git reports some refusals on stdout only.
			stderrMsg = strings.TrimSpace(stdout.String())
		}
		if stderrMsg != "" {
			return fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return fmt.Errorf("git commit failed: %w", err)
	}
	return nil
}

func (g *OSGitCommitOperations) GetModifiedFiles(ctx context.Context, exclude ...string) ([]string, error) {
	files, err := g.statusFiles(ctx)
	if err != nil || len(exclude) == 0 {
		return files, err
	}
	// The status paths start at the repo root.
	root, err := g.topLevel(ctx)
	if err != nil {
		return nil, err
	}
	var excluded []string
	for _, path := range exclude {
		refused, err := g.repoFiles(ctx, path)
		if err != nil {
			return nil, err
		}
		for _, f := range refused {
			excluded = append(excluded, f.arg)
		}
	}
	full := func(file string) string {
		return filepath.Join(root, strings.TrimPrefix(file, statusPrefix))
	}

	// A collapsed directory can hide an excluded file. Only such a directory is
	// expanded, because a list of all untracked files can be too long for git.
	var listed []string
	for _, file := range files {
		if !strings.HasSuffix(file, "/") || !holdsEntry(full(file), excluded) {
			listed = append(listed, file)
			continue
		}
		inside, err := g.statusFiles(ctx, "--untracked-files=all", "--", file)
		if err != nil {
			return nil, err
		}
		listed = append(listed, inside...)
	}

	return slices.DeleteFunc(listed, func(file string) bool {
		return slices.ContainsFunc(excluded, func(path string) bool { return sameEntry(full(file), path) })
	}), nil
}

// statusFiles returns the pathspecs of the files that git status lists.
func (g *OSGitCommitOperations) statusFiles(ctx context.Context, options ...string) ([]string, error) {
	cmd := g.execCommandContext(ctx, "git", append([]string{"status", "--porcelain", "-z"}, options...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		stderrMsg := strings.TrimSpace(stderr.String())
		if stderrMsg != "" {
			return nil, fmt.Errorf("%s: %w", stderrMsg, err)
		}
		return nil, fmt.Errorf("git status failed: %w", err)
	}

	return statusPathspecs(stdout.String())
}

const statusPrefix = ":(top,literal)"

// isUnmerged reports a status with a merge conflict. git add takes such a file,
// with its conflict markers, as resolved.
func isUnmerged(x, y byte) bool {
	return x == 'U' || y == 'U' || (x == y && (x == 'A' || x == 'D'))
}

// statusPathspecs reads the output of "git status --porcelain -z". Each entry
// is "XY path", and X is a space for a change that is not staged.
func statusPathspecs(output string) ([]string, error) {
	files := []string{}
	// The paths start at the repo root and are not patterns
	add := func(path string) { files = append(files, statusPrefix+path) }

	fields := strings.Split(output, "\x00")
	for i := 0; i < len(fields); i++ {
		if len(fields[i]) < 4 {
			continue
		}
		x, y, path := fields[i][0], fields[i][1], fields[i][3:]
		if isUnmerged(x, y) {
			return nil, fmt.Errorf("unmerged path %q: resolve the merge conflict first", path)
		}
		// git add cannot find a path that is deleted in the index
		if x != 'D' || y != ' ' {
			add(path)
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++ // the old name follows
			if y == 'R' && i < len(fields) {
				add(fields[i]) // its removal is not staged
			}
		}
	}
	return files, nil
}

// defaultGitTagOps is the default git tag operations instance used by package-level functions.
var defaultGitTagOps = NewOSGitTagOperations()

// ListTags returns all git tags matching a pattern (package-level convenience function).
func ListTags(pattern string) ([]string, error) {
	return defaultGitTagOps.ListTags(context.Background(), pattern)
}

// DeleteTag deletes a local git tag (package-level convenience function).
func DeleteTag(name string) error {
	return defaultGitTagOps.DeleteTag(context.Background(), name)
}
