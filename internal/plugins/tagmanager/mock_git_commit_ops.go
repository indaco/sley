package tagmanager

import (
	"context"

	"github.com/indaco/sley/internal/core"
)

// MockGitCommitOperations is a mock implementation of core.GitCommitOperations for testing.
type MockGitCommitOperations struct {
	StageFilesFn       func(ctx context.Context, files ...string) error
	CommitFn           func(ctx context.Context, message string) error
	GetModifiedFilesFn func(ctx context.Context) ([]string, error)
	// HasStagedChangesFn unset means that changes are staged.
	HasStagedChangesFn func(ctx context.Context) (bool, error)
	HidesChangesFn     func(ctx context.Context, path string) bool
	IgnoresFileFn      func(ctx context.Context, path string) bool

	Excluded []string // the paths that GetModifiedFiles left out

	CheckCommittedVersionFn func(ctx context.Context, path, version string) error
}

// Verify MockGitCommitOperations implements core.GitCommitOperations.
var _ core.GitCommitOperations = (*MockGitCommitOperations)(nil)

// StageFile implements core.GitCommitOperations.
func (m *MockGitCommitOperations) StageFile(ctx context.Context, path string) error {
	return m.StageFiles(ctx, path)
}

// StageFiles implements core.GitCommitOperations.
func (m *MockGitCommitOperations) StageFiles(ctx context.Context, files ...string) error {
	if m.StageFilesFn != nil {
		return m.StageFilesFn(ctx, files...)
	}
	return nil
}

// Commit implements core.GitCommitOperations.
func (m *MockGitCommitOperations) Commit(ctx context.Context, message string) error {
	if m.CommitFn != nil {
		return m.CommitFn(ctx, message)
	}
	return nil
}

// GetModifiedFiles implements core.GitCommitOperations.
func (m *MockGitCommitOperations) GetModifiedFiles(ctx context.Context, exclude ...string) ([]string, error) {
	m.Excluded = append(m.Excluded, exclude...)
	if m.GetModifiedFilesFn != nil {
		return m.GetModifiedFilesFn(ctx)
	}
	return []string{}, nil
}

// HasStagedChanges implements core.GitCommitOperations.
func (m *MockGitCommitOperations) HasStagedChanges(ctx context.Context) (bool, error) {
	if m.HasStagedChangesFn != nil {
		return m.HasStagedChangesFn(ctx)
	}
	return true, nil
}

// HidesChanges implements core.GitCommitOperations.
func (m *MockGitCommitOperations) HidesChanges(ctx context.Context, path string) bool {
	return m.HidesChangesFn != nil && m.HidesChangesFn(ctx, path)
}

// IgnoresFile implements core.GitCommitOperations.
func (m *MockGitCommitOperations) IgnoresFile(ctx context.Context, path string) bool {
	return m.IgnoresFileFn != nil && m.IgnoresFileFn(ctx, path)
}

// CheckCommittedVersion implements core.GitCommitOperations.
func (m *MockGitCommitOperations) CheckCommittedVersion(ctx context.Context, path, version string) error {
	if m.CheckCommittedVersionFn != nil {
		return m.CheckCommittedVersionFn(ctx, path, version)
	}
	return nil
}
