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
	"unicode"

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

func (g *OSGitTagOperations) PushTag(ctx context.Context, name string) error {
	// A leading "+" in a short name forces the push
	cmd := g.execCommandContext(ctx, "git", "push", "origin", "refs/tags/"+name)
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

func (g *OSGitTagOperations) DeleteRemoteTag(ctx context.Context, name string) error {
	cmd := g.execCommandContext(ctx, "git", "push", "origin", "--delete", name)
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

// OSGitCommitOperations implements core.GitCommitOperations using actual git commands.
type OSGitCommitOperations struct {
	execCommandContext func(ctx context.Context, name string, arg ...string) *exec.Cmd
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

func (g *OSGitCommitOperations) HidesChanges(ctx context.Context, path string) bool {
	if g.hasHiddenBit(ctx, path) {
		return true
	}
	// The bit can be on the target of a symbolic link.
	target, err := filepath.EvalSymlinks(path)
	return err == nil && target != path && g.hasHiddenBit(ctx, target)
}

func (g *OSGitCommitOperations) hasHiddenBit(ctx context.Context, path string) bool {
	out, err := g.execCommandContext(ctx, "git", "ls-files", "-v", "--", ":(literal)"+path).Output()
	// git fails for a path outside the repository. No index bit applies there.
	if err != nil || len(out) == 0 {
		return false
	}
	// A lowercase tag is "assume unchanged". "S" is "skip worktree".
	return out[0] == 'S' || unicode.IsLower(rune(out[0]))
}

// IgnoresFile reports whether an ignore rule keeps path out of a commit. A
// tracked file is not ignored.
func (g *OSGitCommitOperations) IgnoresFile(ctx context.Context, path string) bool {
	ignored := func(p string) bool {
		return g.execCommandContext(ctx, "git", "check-ignore", "-q", "--", p).Run() == nil
	}
	if ignored(path) {
		return true
	}
	// git cannot look behind a linked directory.
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	resolved := filepath.Join(dir, filepath.Base(path))
	return resolved != path && ignored(resolved)
}

// CheckCommittedVersion reports an error when HEAD does not have version in the
// file at path. git commits a symbolic link and not its target, so the check
// reads the target. It returns core.ErrNotInCommit when HEAD has no such file.
func (g *OSGitCommitOperations) CheckCommittedVersion(ctx context.Context, path, version string) error {
	rel, err := resolvedRelPath(path)
	if err != nil {
		return fmt.Errorf("failed to resolve %q: %w", path, err)
	}
	rel = filepath.ToSlash(rel)
	out, err := g.committedContent(ctx, rel)
	if err != nil {
		name, nameErr := g.committedName(ctx, rel)
		if nameErr != nil {
			return fmt.Errorf("%q: %w", rel, nameErr)
		}
		if out, err = g.committedContent(ctx, name); err != nil {
			return fmt.Errorf("failed to read %q from the commit: %w", rel, err)
		}
	}
	got := strings.TrimSpace(string(out))
	if v, err := semver.ParseVersion(got); err != nil || v.String() != version {
		return fmt.Errorf("the commit has version %q in %q, not %q", got, rel, version)
	}
	return nil
}

// committedContent returns the file at name in HEAD, as a checkout writes it.
func (g *OSGitCommitOperations) committedContent(ctx context.Context, name string) ([]byte, error) {
	cmd := g.execCommandContext(ctx, "git", "cat-file", "--filters", "HEAD:./"+name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", strings.TrimSpace(stderr.String()), err)
	}
	return out, nil
}

// committedName returns the name that HEAD has for the file at rel. On some
// file systems the letter case of rel can differ from the name in git. It
// returns core.ErrNotInCommit only when the absence of the file is sure.
func (g *OSGitCommitOperations) committedName(ctx context.Context, rel string) (string, error) {
	prefix, err := g.execCommandContext(ctx, "git", "rev-parse", "--show-prefix").Output()
	if err != nil {
		return "", fmt.Errorf("failed to find the repository root: %w", err)
	}
	// git lists no file outside of the repository.
	if !filepath.IsLocal(filepath.Join(strings.TrimSpace(string(prefix)), rel)) {
		return "", core.ErrNotInCommit
	}
	out, err := g.execCommandContext(ctx, "git", "ls-files", "-z", "--", ":(icase,literal)"+rel).Output()
	if err != nil {
		return "", fmt.Errorf("failed to list the tracked files: %w", err)
	}
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name == "" || (name != rel && !sameEntry(name, rel)) {
			continue
		}
		if err := g.execCommandContext(ctx, "git", "cat-file", "-e", "HEAD:./"+name).Run(); err != nil {
			return "", fmt.Errorf("failed to find %q in the commit: %w", name, err)
		}
		return name, nil
	}
	return "", core.ErrNotInCommit
}

// sameEntry reports whether two paths name the same directory entry.
func sameEntry(a, b string) bool {
	infoA, errA := os.Lstat(a)
	infoB, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// resolvedRelPath returns the target of path, relative to the working directory.
func resolvedRelPath(path string) (string, error) {
	var resolved [2]string
	for i, p := range []string{".", path} {
		abs, err := filepath.Abs(p)
		if err == nil {
			resolved[i], err = filepath.EvalSymlinks(abs)
		}
		if err != nil {
			return "", err
		}
	}
	return filepath.Rel(resolved[0], resolved[1])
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
	// A collapsed directory can hide an excluded file. Git collapses none when
	// the user hides untracked files, so the option cannot show them then.
	if slices.ContainsFunc(files, func(file string) bool { return strings.HasSuffix(file, "/") }) {
		if files, err = g.statusFiles(ctx, "--untracked-files=all"); err != nil {
			return nil, err
		}
	}

	// The status paths start at the repo root, and the excluded paths do not.
	cdup, err := g.execCommandContext(ctx, "git", "rev-parse", "--show-cdup").Output()
	if err != nil {
		return nil, fmt.Errorf("failed to find the repository root: %w", err)
	}
	root := strings.TrimSpace(string(cdup))
	return slices.DeleteFunc(files, func(file string) bool {
		full := filepath.Join(root, strings.TrimPrefix(file, statusPrefix))
		return slices.ContainsFunc(exclude, func(path string) bool { return sameEntry(full, path) })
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
