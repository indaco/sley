package core

import (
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
