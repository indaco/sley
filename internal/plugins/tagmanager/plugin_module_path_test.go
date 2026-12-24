package tagmanager

import (
	"context"
	"testing"

	"github.com/indaco/sley/internal/semver"
)

func TestSetModulePath_Templates(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{"no module path", "", "[]"},
		{"module", "cobra", "[cobra]"},
		{"nested module", "services/api", "[services/api]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tagMessage, commitMessage string
			p := NewTagManagerWithOps(&Config{
				Prefix:                "v",
				Annotate:              true,
				MessageTemplate:       "[{module_path}]",
				CommitMessageTemplate: "[{module_path}]",
			}, &MockGitTagOperations{
				TagExistsFn: func(context.Context, string) (bool, error) { return false, nil },
				CreateAnnotatedTagFn: func(_ context.Context, _, msg string) error {
					tagMessage = msg
					return nil
				},
			}, &MockGitCommitOperations{
				GetModifiedFilesFn: func(context.Context) ([]string, error) { return []string{"f"}, nil },
				StageFilesFn:       func(context.Context, ...string) error { return nil },
				CommitFn: func(_ context.Context, msg string) error {
					commitMessage = msg
					return nil
				},
			})
			p.SetModulePath(tt.path)
			version := semver.SemVersion{Major: 1}

			if got := p.FormatTagMessage(version); got != tt.want {
				t.Errorf("FormatTagMessage: got %q, want %q", got, tt.want)
			}
			if err := p.CreateTag(version, ""); err != nil {
				t.Fatalf("CreateTag: %v", err)
			}
			if tagMessage != tt.want {
				t.Errorf("tag message: got %q, want %q", tagMessage, tt.want)
			}
			if _, err := p.CommitChanges([]TemplateData{p.TemplateData(version)}, nil); err != nil {
				t.Fatalf("CommitChanges: %v", err)
			}
			if commitMessage != tt.want {
				t.Errorf("commit message: got %q, want %q", commitMessage, tt.want)
			}
		})
	}
}
