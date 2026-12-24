package tagmanager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// repoFile is one file behind a path: a symbolic link, or a file that it leads to.
type repoFile struct {
	arg     string // the path to give to git
	name    string // the name from the repository root, empty outside of it
	tracked bool
	hidden  bool // an index bit makes git ignore changes
}

// pathspec selects only this file.
func (f repoFile) pathspec() string {
	if f.name == "" {
		return f.arg
	}
	return statusPrefix + f.name
}

// repoFiles finds the files behind path, the target last. All git checks of a
// release file use this result, so that they agree on the file.
func (g *OSGitCommitOperations) repoFiles(ctx context.Context, path string) ([]repoFile, error) {
	root, err := g.topLevel(ctx)
	if err != nil {
		return nil, err
	}

	var files []repoFile
	entries := pathEntries(path)
	for i, entry := range entries {
		f := repoFile{arg: entry, name: nameInRepo(root, entry)}
		// git has no content for a link outside of the repository.
		if f.name == "" && i > 0 && i < len(entries)-1 {
			continue
		}
		if f.name != "" {
			if err := g.findInIndex(ctx, root, &f); err != nil {
				return nil, err
			}
			// git compares the letter case of a path, the file system can not.
			f.arg = filepath.Join(root, filepath.FromSlash(f.name))
		}
		files = append(files, f)
	}
	return files, nil
}

func (g *OSGitCommitOperations) topLevel(ctx context.Context) (string, error) {
	// The working directory does not change in a run, so git is asked one time.
	g.root.Do(func() { g.root.path, g.root.err = g.findTopLevel(ctx) })
	return g.root.path, g.root.err
}

func (g *OSGitCommitOperations) findTopLevel(ctx context.Context) (string, error) {
	out, err := g.execCommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("failed to find the repository root: %w", err)
	}
	// A directory name can end with a space.
	root := strings.TrimRight(string(out), "\r\n")
	// Without this, each file would seem to be outside of the repository.
	if _, err := os.Stat(root); err != nil {
		return "", fmt.Errorf("failed to find the repository root: %w", err)
	}
	return root, nil
}

// findInIndex sets the index state of f, and the name that git has for it.
func (g *OSGitCommitOperations) findInIndex(ctx context.Context, root string, f *repoFile) error {
	// The second search is for a file system that ignores the letter case.
	for _, magic := range []string{statusPrefix, ":(top,icase,literal)"} {
		out, err := g.execCommandContext(ctx, "git", "ls-files", "-v", "-z", "--full-name", "--", magic+f.name).Output()
		if err != nil {
			return fmt.Errorf("failed to list the tracked files: %w", err)
		}
		for entry := range strings.SplitSeq(string(out), "\x00") {
			// An entry is a status letter, a space and the name.
			if len(entry) < 3 {
				continue
			}
			name := entry[2:]
			if name != f.name && !sameEntry(filepath.Join(root, name), filepath.Join(root, f.name)) {
				continue
			}
			// A lowercase letter is "assume unchanged". "S" is "skip worktree".
			f.name, f.tracked, f.hidden = name, true, entry[0] == 'S' || unicode.IsLower(rune(entry[0]))
			return nil
		}
	}
	return nil
}

// pathEntries returns the absolute path, with its directory links resolved. When
// path is a link, each file that it leads to follows, the target last.
func pathEntries(path string) []string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return []string{path}
	}
	entries := []string{resolveDir(abs)}
	// A dangling link or a loop has no target.
	if _, err := filepath.EvalSymlinks(abs); err != nil {
		return entries
	}
	for next := entries[0]; ; {
		dest, err := os.Readlink(next)
		if err != nil {
			return entries
		}
		if !filepath.IsAbs(dest) {
			// filepath.Join would remove ".." before the links are resolved.
			dest = filepath.Dir(next) + string(filepath.Separator) + dest
		}
		next = resolveDir(dest)
		if !sameEntry(next, entries[len(entries)-1]) {
			entries = append(entries, next)
		}
	}
}

// resolveDir resolves the links of the directory of path, not of path itself.
func resolveDir(path string) string {
	dir, base := filepath.Split(path)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Join(dir, base)
}

// nameInRepo returns the name of path from root, with "/" separators, or "" for
// a path outside of root. It compares directories and not their names, because
// the letter case of path can differ.
func nameInRepo(root, path string) string {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return ""
	}
	name := filepath.Base(path)
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, rootInfo) {
			return filepath.ToSlash(name)
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
		name = filepath.Join(filepath.Base(dir), name)
	}
}

// sameEntry reports whether two paths name the same directory entry.
func sameEntry(a, b string) bool {
	infoA, errA := os.Lstat(a)
	infoB, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// holdsEntry reports whether the directory dir has one of the paths below it.
func holdsEntry(dir string, paths []string) bool {
	for _, path := range paths {
		for parent := filepath.Dir(path); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if sameEntry(parent, dir) {
				return true
			}
		}
	}
	return false
}
