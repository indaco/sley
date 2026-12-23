package depsync

import (
	"testing"

	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/dependencycheck"
	"github.com/indaco/sley/internal/semver"
)

func TestDeriveDependencyName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "version file returns parent dir",
			path:     "subdir/.version",
			expected: "subdir",
		},
		{
			name:     "nested version file returns parent dir",
			path:     "a/b/c/.version",
			expected: "c",
		},
		{
			name:     "package.json returns filename",
			path:     "frontend/package.json",
			expected: "package.json",
		},
		{
			name:     "plain filename",
			path:     "go.mod",
			expected: "go.mod",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := operations.DeriveDependencyName(tt.path)
			if got != tt.expected {
				t.Errorf("deriveDependencyName(%q) = %q, want %q", tt.path, got, tt.expected)
			}
		})
	}
}

func TestSyncDependencies_NilChecker(t *testing.T) {
	t.Parallel()
	registry := plugins.NewPluginRegistry()
	ver := semver.SemVersion{Major: 1, Minor: 0, Patch: 0}

	err := SyncDependencies(registry, ver)
	if err != nil {
		t.Errorf("expected nil error when no dependency checker, got %v", err)
	}
}

func TestCheckDependencies_RefusedFile(t *testing.T) {
	t.Parallel()
	registry := plugins.NewPluginRegistry()
	checker := dependencycheck.NewDependencyChecker(&dependencycheck.Config{
		Enabled:  true,
		AutoSync: true,
		Files:    []dependencycheck.FileConfig{{Path: "no-such-file.json", Field: "version", Format: "json"}},
	})
	if err := registry.RegisterDependencyChecker(checker); err != nil {
		t.Fatalf("failed to register the checker: %v", err)
	}

	if err := CheckDependencies(registry); err == nil {
		t.Error("CheckDependencies(): got nil, want an error")
	}
}
