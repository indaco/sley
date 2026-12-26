// Package core defines interfaces and types for dependency injection.
// These interfaces enable proper testing without global mutable state.
package core

import (
	"context"
	"errors"
	"io/fs"
)

// FileSystem abstracts file system operations for testability.
// All methods accept context.Context to support cancellation and timeouts.
type FileSystem interface {
	// ReadFile reads the entire file at path and returns its contents.
	ReadFile(ctx context.Context, path string) ([]byte, error)

	// WriteFile writes data to the file at path with the given permissions.
	WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error

	// Stat returns file info for the path.
	Stat(ctx context.Context, path string) (fs.FileInfo, error)

	// MkdirAll creates a directory path, along with any necessary parents.
	MkdirAll(ctx context.Context, path string, perm fs.FileMode) error

	// Remove removes the file or empty directory at path.
	Remove(ctx context.Context, path string) error

	// RemoveAll removes path and any children it contains.
	RemoveAll(ctx context.Context, path string) error

	// ReadDir reads the directory named by path and returns a list of directory entries.
	ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error)
}

// CommandExecutor abstracts command execution for testability.
type CommandExecutor interface {
	// Run executes a command and returns an error if it fails.
	Run(ctx context.Context, dir string, command string, args ...string) error

	// Output executes a command and returns its combined output.
	Output(ctx context.Context, dir string, command string, args ...string) (string, error)
}

// GitClient abstracts git operations for testability.
type GitClient interface {
	// DescribeTags returns the most recent tag reachable from HEAD.
	DescribeTags(ctx context.Context) (string, error)

	// Clone clones a repository to the given path.
	Clone(ctx context.Context, url string, path string) error

	// Pull updates the repository at path.
	Pull(ctx context.Context, path string) error

	// IsValidRepo checks if path is a valid git repository.
	IsValidRepo(path string) bool
}

// VersionReader abstracts version file reading operations.
type VersionReader interface {
	// Read reads a version from the given path.
	Read(ctx context.Context, path string) (string, error)
}

// VersionWriter abstracts version file writing operations.
type VersionWriter interface {
	// Write writes a version string to the given path.
	Write(ctx context.Context, path string, version string) error
}

// VersionManager combines reading and writing operations.
type VersionManager interface {
	VersionReader
	VersionWriter

	// Initialize creates a version file if it doesn't exist.
	Initialize(ctx context.Context, path string) (created bool, err error)
}

// HookRunner abstracts hook execution.
type HookRunner interface {
	// Run executes a hook and returns an error if it fails.
	Run(ctx context.Context) error

	// Name returns the hook's name for logging/error reporting.
	Name() string
}

// Marshaler abstracts data marshaling operations (YAML, JSON, etc.).
type Marshaler interface {
	Marshal(v any) ([]byte, error)
}

// Unmarshaler abstracts data unmarshaling operations.
type Unmarshaler interface {
	Unmarshal(data []byte, v any) error
}

// MarshalUnmarshaler combines marshaling and unmarshaling.
type MarshalUnmarshaler interface {
	Marshaler
	Unmarshaler
}

// GitTagOperations abstracts git tag operations for testability.
type GitTagOperations interface {
	// CreateAnnotatedTag creates an annotated git tag with the given name and message.
	CreateAnnotatedTag(ctx context.Context, name, message string) error

	// CreateLightweightTag creates a lightweight git tag with the given name.
	CreateLightweightTag(ctx context.Context, name string) error

	// CreateSignedTag creates a GPG-signed git tag with the given name, message, and optional key ID.
	// If keyID is empty, git uses the default signing key from user.signingkey config.
	CreateSignedTag(ctx context.Context, name, message, keyID string) error

	// TagExists checks if a git tag with the given name exists.
	TagExists(ctx context.Context, name string) (bool, error)

	// GetLatestTag returns the most recent semver tag from git.
	GetLatestTag(ctx context.Context) (string, error)

	// PushTag pushes a specific tag to the remote.
	PushTag(ctx context.Context, name string) error

	// ListTags returns all git tags matching a pattern.
	ListTags(ctx context.Context, pattern string) ([]string, error)

	// DeleteTag deletes a local git tag.
	DeleteTag(ctx context.Context, name string) error

	// DeleteRemoteTag deletes a tag from the remote repository.
	DeleteRemoteTag(ctx context.Context, name string) error
}

// ErrNoRemoteRef is the refusal to delete a tag that no repository of the remote reports.
var ErrNoRemoteRef = errors.New("remote ref does not exist")

// ErrNotInCommit reports a file that the last commit does not have.
var ErrNotInCommit = errors.New("the commit does not have the file")

// GitCommitOperations provides git staging and commit capabilities.
type GitCommitOperations interface {
	// StageFiles stages the specified files for commit (git add).
	StageFiles(ctx context.Context, files ...string) error

	// StageFile stages one release file and, when it is a symbolic link, each
	// file that it leads to. After an error, git can have some of them staged.
	StageFile(ctx context.Context, path string) error
	// Commit creates a commit with the given message (git commit -m).
	Commit(ctx context.Context, message string) error
	// GetModifiedFiles returns the pathspecs of the uncommitted changes, for git add.
	// The result does not have the files in exclude.
	GetModifiedFiles(ctx context.Context, exclude ...string) ([]string, error)
	// HasStagedChanges reports whether the index differs from HEAD.
	HasStagedChanges(ctx context.Context) (bool, error)
	// HidesChanges reports whether an index bit makes git ignore changes to path
	// or to its link target.
	HidesChanges(ctx context.Context, path string) bool

	// IgnoresFile reports whether an ignore rule keeps path or its link target
	// out of a commit.
	IgnoresFile(ctx context.Context, path string) bool

	// CheckCommittedVersion reports an error when HEAD does not have version in
	// the file at path or, for a symbolic link, in its target. The error is
	// ErrNotInCommit when HEAD has no version of the file: no target, and no
	// old file or old link at the name of a link.
	CheckCommittedVersion(ctx context.Context, path, version string) error
}

// GitCommitReader reads git commit information.
type GitCommitReader interface {
	// GetCommits returns commits between two references.
	GetCommits(since, until string) ([]string, error)
}

// GitBranchReader reads git branch information.
type GitBranchReader interface {
	// GetCurrentBranch returns the current git branch name.
	GetCurrentBranch(ctx context.Context) (string, error)
}

// FileCopier abstracts file and directory copy operations.
type FileCopier interface {
	// CopyDir recursively copies a directory from src to dst.
	CopyDir(src, dst string) error

	// CopyFile copies a single file from src to dst with given permissions.
	CopyFile(src, dst string, perm FileMode) error
}

// FileMode is an alias for fs.FileMode to avoid import cycles.
type FileMode = fs.FileMode

// UserDirProvider provides user directory information.
type UserDirProvider interface {
	// HomeDir returns the current user's home directory.
	HomeDir() (string, error)
}
