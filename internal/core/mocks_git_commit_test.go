package core

import (
	"context"
	"errors"
	"testing"
)

func TestMockGitCommitOperations_HasStagedChanges(t *testing.T) {
	stagedErr := errors.New("index is broken")

	tests := []struct {
		name    string
		mock    *MockGitCommitOperations
		want    bool
		wantErr error
	}{
		{name: "zero value", mock: NewMockGitCommitOperations(), want: true},
		{name: "nothing staged", mock: &MockGitCommitOperations{NothingStaged: true}},
		{name: "error", mock: &MockGitCommitOperations{HasStagedErr: stagedErr}, wantErr: stagedErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.mock.HasStagedChanges(t.Context())
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("got (%v, %v), want (%v, %v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestMockGitCommitOperations_HidesChanges(t *testing.T) {
	mock := &MockGitCommitOperations{HiddenFiles: []string{".version"}}

	for path, want := range map[string]bool{".version": true, "other": false} {
		if got := mock.HidesChanges(t.Context(), path); got != want {
			t.Errorf("%s: got %v, want %v", path, got, want)
		}
	}
}

func TestMockGitCommitOperations_IgnoresFile(t *testing.T) {
	mock := &MockGitCommitOperations{IgnoredFiles: []string{".version"}}

	for path, want := range map[string]bool{".version": true, "other": false} {
		if got := mock.IgnoresFile(t.Context(), path); got != want {
			t.Errorf("%s: got %v, want %v", path, got, want)
		}
	}
}

func TestMockGitCommitOperations_CheckCommittedVersion(t *testing.T) {
	mock := &MockGitCommitOperations{StaleFiles: []string{".version"}}

	for path, wantErr := range map[string]bool{".version": true, "other": false} {
		if err := mock.CheckCommittedVersion(t.Context(), path, "1.0.0"); (err != nil) != wantErr {
			t.Errorf("%s: got %v", path, err)
		}
	}
}

func TestMockGitCommitOperations_GetModifiedFiles(t *testing.T) {
	mock := &MockGitCommitOperations{ModifiedFiles: []string{".version"}}
	if got, err := mock.GetModifiedFiles(t.Context()); err != nil || len(got) != 1 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestMockGitCommitOperations_StageFile(t *testing.T) {
	m := &MockGitCommitOperations{StageFilesErr: errors.New("refused")}

	if err := m.StageFile(context.Background(), "v"); !errors.Is(err, m.StageFilesErr) {
		t.Errorf("got %v, want the stage error", err)
	}
}
