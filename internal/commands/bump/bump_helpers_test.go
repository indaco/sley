package bump

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/apperrors"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/core"
	"github.com/indaco/sley/internal/operations"
	"github.com/indaco/sley/internal/plugins"
	"github.com/indaco/sley/internal/plugins/dependencycheck"
	"github.com/indaco/sley/internal/plugins/tagmanager"
	"github.com/indaco/sley/internal/semver"
	"github.com/indaco/sley/internal/testutils"
	"github.com/indaco/sley/internal/workspace"
)

/* ------------------------------------------------------------------------- */
/* MOCK IMPLEMENTATIONS FOR HELPER TESTS                                     */
/* ------------------------------------------------------------------------- */

// mockTagManager implements tagmanager.TagManager for testing
type mockTagManager struct {
	validateErr       error
	createErr         error
	autoCreateEnabled bool
}

func (m *mockTagManager) Name() string                                    { return "mock-tag-manager" }
func (m *mockTagManager) Description() string                             { return "mock tag manager" }
func (m *mockTagManager) Version() string                                 { return "1.0.0" }
func (m *mockTagManager) ValidateTagAvailable(v semver.SemVersion) error  { return m.validateErr }
func (m *mockTagManager) CreateTag(v semver.SemVersion, msg string) error { return m.createErr }
func (m *mockTagManager) FormatTagName(v semver.SemVersion) string        { return "v" + v.String() }
func (m *mockTagManager) TagExists(v semver.SemVersion) (bool, error)     { return false, nil }
func (m *mockTagManager) GetLatestTag() (semver.SemVersion, error)        { return semver.SemVersion{}, nil }
func (m *mockTagManager) IsAutoCreateEnabled() bool                       { return m.autoCreateEnabled }
func (m *mockTagManager) GetConfig() *tagmanager.Config                   { return tagmanager.DefaultConfig() }
func (m *mockTagManager) TemplateData(v semver.SemVersion) tagmanager.TemplateData {
	return tagmanager.NewTemplateData(v, "v", "")
}
func (m *mockTagManager) HidesChanges(string) bool { return false }
func (m *mockTagManager) IgnoresFile(string) bool  { return false }
func (m *mockTagManager) StageFile(string) error   { return nil }
func (m *mockTagManager) CheckCommittedVersion(string, semver.SemVersion) error {
	return nil
}
func (m *mockTagManager) CheckUnmerged() error { return nil }
func (m *mockTagManager) ShouldCreateTag(semver.SemVersion) bool {
	return true
}
func (m *mockTagManager) CommitChanges(_ []tagmanager.TemplateData, _ []string) (bool, error) {
	return true, nil
}

// mockVersionValidator implements versionvalidator.VersionValidator for testing
type mockVersionValidator struct {
	validateErr error
}

func (m *mockVersionValidator) Name() string        { return "mock-version-validator" }
func (m *mockVersionValidator) Description() string { return "mock version validator" }
func (m *mockVersionValidator) Version() string     { return "1.0.0" }
func (m *mockVersionValidator) Validate(newV, prevV semver.SemVersion, bumpType string) error {
	return m.validateErr
}
func (m *mockVersionValidator) ValidateSet(v semver.SemVersion) error { return nil }
func (m *mockVersionValidator) IsEnabled() bool                       { return true }

// mockReleaseGate implements releasegate.ReleaseGate for testing
type mockReleaseGate struct {
	validateErr error
}

func (m *mockReleaseGate) Name() string        { return "mock-release-gate" }
func (m *mockReleaseGate) Description() string { return "mock release gate" }
func (m *mockReleaseGate) Version() string     { return "1.0.0" }
func (m *mockReleaseGate) ValidateRelease(newV, prevV semver.SemVersion, bumpType string) error {
	return m.validateErr
}
func (m *mockReleaseGate) IsEnabled() bool { return true }

/* ------------------------------------------------------------------------- */
/* HELPER FUNCTION TESTS                                                     */
/* ------------------------------------------------------------------------- */

func TestCalculateNewBuild(t *testing.T) {

	tests := []struct {
		name         string
		meta         string
		preserveMeta bool
		currentBuild string
		expected     string
	}{
		{"new meta overrides", "ci.123", false, "old.456", "ci.123"},
		{"new meta with preserve", "ci.123", true, "old.456", "ci.123"},
		{"preserve existing", "", true, "old.456", "old.456"},
		{"clear when not preserving", "", false, "old.456", ""},
		{"empty when no current", "", true, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			result := calculateNewBuild(tt.meta, tt.preserveMeta, tt.currentBuild)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestExtractVersionPointers(t *testing.T) {

	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name          string
		version       semver.SemVersion
		expectedPre   *string
		expectedBuild *string
	}{
		{
			name:          "both populated",
			version:       semver.SemVersion{Major: 1, Minor: 2, Patch: 3, PreRelease: "alpha.1", Build: "ci.99"},
			expectedPre:   strPtr("alpha.1"),
			expectedBuild: strPtr("ci.99"),
		},
		{
			name:          "only prerelease",
			version:       semver.SemVersion{Major: 1, Minor: 2, Patch: 3, PreRelease: "beta.2"},
			expectedPre:   strPtr("beta.2"),
			expectedBuild: nil,
		},
		{
			name:          "only build",
			version:       semver.SemVersion{Major: 1, Minor: 2, Patch: 3, Build: "build.42"},
			expectedPre:   nil,
			expectedBuild: strPtr("build.42"),
		},
		{
			name:          "both empty",
			version:       semver.SemVersion{Major: 1, Minor: 2, Patch: 3},
			expectedPre:   nil,
			expectedBuild: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			pre, build := extractVersionPointers(tt.version)
			assertStringPtr(t, "prerelease", tt.expectedPre, pre)
			assertStringPtr(t, "build", tt.expectedBuild, build)
		})
	}
}

func assertStringPtr(t *testing.T, name string, expected, actual *string) {
	t.Helper()
	if expected == nil && actual != nil {
		t.Errorf("expected %s pointer to be nil, got %q", name, *actual)
	}
	if expected != nil && actual == nil {
		t.Errorf("expected %s pointer to be %q, got nil", name, *expected)
	}
	if expected != nil && actual != nil && *expected != *actual {
		t.Errorf("expected %s %q, got %q", name, *expected, *actual)
	}
}

func TestPromotePreRelease(t *testing.T) {

	tests := []struct {
		name         string
		current      semver.SemVersion
		preserveMeta bool
		expected     semver.SemVersion
	}{
		{
			name:         "promote without preserving meta",
			current:      semver.SemVersion{Major: 1, Minor: 2, Patch: 3, PreRelease: "alpha.1", Build: "ci.99"},
			preserveMeta: false,
			expected:     semver.SemVersion{Major: 1, Minor: 2, Patch: 3},
		},
		{
			name:         "promote with preserving meta",
			current:      semver.SemVersion{Major: 1, Minor: 2, Patch: 3, PreRelease: "alpha.1", Build: "ci.99"},
			preserveMeta: true,
			expected:     semver.SemVersion{Major: 1, Minor: 2, Patch: 3, Build: "ci.99"},
		},
		{
			name:         "promote without meta",
			current:      semver.SemVersion{Major: 2, Minor: 0, Patch: 0, PreRelease: "rc.1"},
			preserveMeta: true,
			expected:     semver.SemVersion{Major: 2, Minor: 0, Patch: 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			result := promotePreRelease(tt.current, tt.preserveMeta)
			if result.String() != tt.expected.String() {
				t.Errorf("expected %q, got %q", tt.expected.String(), result.String())
			}
		})
	}
}

func TestSetBuildMetadata(t *testing.T) {

	tests := []struct {
		name     string
		current  semver.SemVersion
		next     semver.SemVersion
		meta     string
		preserve bool
		expected string
	}{
		{
			name:     "set new meta",
			current:  semver.SemVersion{Major: 1, Minor: 2, Patch: 3, Build: "old"},
			next:     semver.SemVersion{Major: 1, Minor: 2, Patch: 4},
			meta:     "new",
			preserve: false,
			expected: "new",
		},
		{
			name:     "preserve meta",
			current:  semver.SemVersion{Major: 1, Minor: 2, Patch: 3, Build: "old"},
			next:     semver.SemVersion{Major: 1, Minor: 2, Patch: 4},
			meta:     "",
			preserve: true,
			expected: "old",
		},
		{
			name:     "clear meta",
			current:  semver.SemVersion{Major: 1, Minor: 2, Patch: 3, Build: "old"},
			next:     semver.SemVersion{Major: 1, Minor: 2, Patch: 4},
			meta:     "",
			preserve: false,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			result := setBuildMetadata(tt.current, tt.next, tt.meta, tt.preserve)
			if result.Build != tt.expected {
				t.Errorf("expected build %q, got %q", tt.expected, result.Build)
			}
		})
	}
}

func TestModuleInfoFromPath(t *testing.T) {

	tests := []struct {
		name     string
		path     string
		wantNil  bool
		wantDir  string
		wantName string
	}{
		{
			name:    "current directory version file",
			path:    ".version",
			wantNil: true,
		},
		{
			name:    "dot path version file",
			path:    "./.version",
			wantNil: true,
		},
		{
			name:     "subdirectory version file",
			path:     "packages/app/.version",
			wantNil:  false,
			wantDir:  "packages/app",
			wantName: "app",
		},
		{
			name:     "absolute path version file",
			path:     "/project/packages/lib/.version",
			wantNil:  false,
			wantDir:  "/project/packages/lib",
			wantName: "lib",
		},
		{
			name:     "nested module path",
			path:     "apps/frontend/web/.version",
			wantNil:  false,
			wantDir:  "apps/frontend/web",
			wantName: "web",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			result := moduleInfoFromPath(tt.path)

			if tt.wantNil {
				if result != nil {
					t.Errorf("expected nil, got %+v", result)
				}
				return
			}

			if result == nil {
				t.Errorf("expected non-nil result, got nil")
				return
			}

			if result.Dir != tt.wantDir {
				t.Errorf("expected Dir=%q, got %q", tt.wantDir, result.Dir)
			}
			if result.Name != tt.wantName {
				t.Errorf("expected Name=%q, got %q", tt.wantName, result.Name)
			}
		})
	}
}

func TestExecutePreBumpValidations_RefusedDependencyFile(t *testing.T) {
	t.Parallel()
	pkg := filepath.Join(t.TempDir(), "package.json")
	if err := os.WriteFile(pkg, []byte(`{"version": "x", "version": "x"}`), 0o600); err != nil {
		t.Fatalf("failed to write package.json: %v", err)
	}
	registry := plugins.NewPluginRegistry()
	checker := dependencycheck.NewDependencyChecker(&dependencycheck.Config{
		Enabled:  true,
		AutoSync: true,
		Files:    []dependencycheck.FileConfig{{Path: pkg, Field: "version", Format: "json"}},
	})
	if err := registry.RegisterDependencyChecker(checker); err != nil {
		t.Fatalf("failed to register the checker: %v", err)
	}

	_, err := executePreBumpValidations(registry, semver.SemVersion{Major: 1}, semver.SemVersion{}, "major", "", nil)

	if err == nil || !strings.Contains(err.Error(), "package.json") {
		t.Errorf("executePreBumpValidations(): got error %v, want one that names package.json", err)
	}
}

func TestSnapshotVersionFiles(t *testing.T) {
	const original = "1.2.3"
	cause := errors.New("refused")

	tests := []struct {
		name     string
		change   func(path string) error
		wantWarn bool
		wantFail bool // the file cannot be written back
	}{
		{name: "not changed", change: func(path string) error { return os.Chmod(path, 0o400) }},
		{name: "changed", change: func(path string) error { return os.WriteFile(path, []byte("2.0.0\n"), 0o600) }, wantWarn: true},
		{name: "only a newline added", change: func(path string) error { return os.WriteFile(path, []byte(original+"\n"), 0o600) }, wantWarn: true},
		{name: "deleted", change: os.Remove, wantWarn: true},
		{name: "cannot be written", change: func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Mkdir(path, 0o700)
		}, wantFail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".version")
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatalf("failed to write the version file: %v", err)
			}
			restore, err := snapshotVersionFiles(path)
			if err != nil {
				t.Fatalf("snapshotVersionFiles: got error %v", err)
			}
			if err := tt.change(path); err != nil {
				t.Fatalf("failed to change the version file: %v", err)
			}

			var got error
			out, err := testutils.CaptureStdout(func() { got = restore(cause) })
			if err != nil {
				t.Fatalf("failed to capture the output: %v", err)
			}

			if !errors.Is(got, cause) || !strings.HasPrefix(got.Error(), cause.Error()) {
				t.Errorf("restore: got error %v, want the cause first", got)
			}
			fileErr, failed := errors.AsType[*apperrors.FileError](got)
			if failed != tt.wantFail || (failed && fileErr.Op != "restore") {
				t.Errorf("restore: got error %v, want a restore error %t", got, tt.wantFail)
			}
			if warned := strings.Contains(out, "Restored "+path); warned != tt.wantWarn {
				t.Errorf("output %q: got warning %t, want %t", out, warned, tt.wantWarn)
			}
			if tt.wantFail {
				return
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != original {
				t.Errorf("version file: got %q (error %v), want %q", data, err, original)
			}
		})
	}
}

func TestSnapshotVersionFiles_ReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")

	restore, err := snapshotVersionFiles(path)

	if fileErr, ok := errors.AsType[*apperrors.FileError](err); !ok || fileErr.Op != "read" || restore != nil {
		t.Errorf("snapshotVersionFiles: got error %v, want a read error and no function", err)
	}
}

// Without a copy of the version files, sley cannot restore them. No hook runs.
func TestPreBumpPhase_StopsWhenTheVersionFileCannotBeRead(t *testing.T) {
	// A missing file fails at Stat, and a directory fails at ReadFile.
	for name, path := range map[string]string{"missing": filepath.Join(t.TempDir(), "missing"), "directory": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "ran")
			cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "touch '"+marker+"'")}}
			registry := plugins.NewPluginRegistry()

			_, _, _, singleErr := runAutoPreBumpPhase(t.Context(), cfg, registry, path, semver.SemVersion{}, semver.SemVersion{}, false)
			_, _, multiErr := runPreBumpPhase(t.Context(), cfg, registry, nil, []*workspace.Module{{Path: path}}, "auto", false, true)

			for mode, err := range map[string]error{"single module": singleErr, "multi-module": multiErr} {
				if fileErr, ok := errors.AsType[*apperrors.FileError](err); !ok || fileErr.Op != "read" {
					t.Errorf("%s: got error %v, want a read error", mode, err)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("marker: got error %v, want no hook run", err)
			}
		})
	}
}

func TestSnapshotVersionFiles_ContinuesAfterAFailedRestore(t *testing.T) {
	dir := t.TempDir()
	blocked, changed := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, path := range []string{blocked, changed} {
		if err := os.WriteFile(path, []byte("1.2.3\n"), 0o600); err != nil {
			t.Fatalf("failed to write %s: %v", path, err)
		}
	}
	restore, err := snapshotVersionFiles(blocked, changed)
	if err != nil {
		t.Fatalf("snapshotVersionFiles: got error %v", err)
	}
	// A directory cannot be written, also by root.
	if err := errors.Join(os.Remove(blocked), os.Mkdir(blocked, 0o700), os.WriteFile(changed, []byte("2.0.0\n"), 0o600)); err != nil {
		t.Fatalf("failed to change the files: %v", err)
	}

	got := restore(errors.New("refused"))

	if fileErr, ok := errors.AsType[*apperrors.FileError](got); !ok || fileErr.Path != blocked {
		t.Errorf("restore: got error %v, want a restore error for %s", got, blocked)
	}
	if data, err := os.ReadFile(changed); err != nil || string(data) != "1.2.3\n" {
		t.Errorf("%s: got %q (error %v), want %q", changed, data, err, "1.2.3\n")
	}
}

// A deleted file comes back with the mode that it had.
func TestSnapshotVersionFiles_KeepsTheMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".version")
	if err := os.WriteFile(path, []byte("1.2.3\n"), 0o600); err != nil {
		t.Fatalf("failed to write the version file: %v", err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatalf("failed to set the mode: %v", err)
	}
	restore, err := snapshotVersionFiles(path)
	if err != nil {
		t.Fatalf("snapshotVersionFiles: got error %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("failed to delete the version file: %v", err)
	}
	cause := errors.New("refused")

	if got := restore(cause); got.Error() != cause.Error() {
		t.Errorf("restore: got error %v, want only the cause", got)
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o666 {
		t.Errorf("mode: got %v (error %v), want -rw-rw-rw-", info, err)
	}
}

// A hook can leave a version file read-only.
func TestSnapshotVersionFiles_RestoresAReadOnlyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".version")
	if err := os.WriteFile(path, []byte("1.2.3\n"), 0o600); err != nil {
		t.Fatalf("failed to write the version file: %v", err)
	}
	restore, err := snapshotVersionFiles(path)
	if err != nil {
		t.Fatalf("snapshotVersionFiles: got error %v", err)
	}
	if err := errors.Join(os.WriteFile(path, []byte("2.0.0\n"), 0o600), os.Chmod(path, 0o400)); err != nil {
		t.Fatalf("failed to change the file: %v", err)
	}
	cause := errors.New("refused")

	if got := restore(cause); got.Error() != cause.Error() {
		t.Errorf("restore: got error %v, want only the cause", got)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "1.2.3\n" {
		t.Errorf("content: got %q (error %v), want %q", data, err, "1.2.3\n")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode: got %v (error %v), want -rw-------", info, err)
	}
}

// A version file can be read-only before the hooks.
func TestSnapshotVersionFiles_RestoresAFileThatWasReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".version")
	if err := os.WriteFile(path, []byte("1.2.3\n"), 0o400); err != nil {
		t.Fatalf("failed to write the version file: %v", err)
	}
	restore, err := snapshotVersionFiles(path)
	if err != nil {
		t.Fatalf("snapshotVersionFiles: got error %v", err)
	}
	if err := errors.Join(os.Chmod(path, 0o600), os.WriteFile(path, []byte("2.0.0\n"), 0o600), os.Chmod(path, 0o400)); err != nil {
		t.Fatalf("failed to change the file: %v", err)
	}
	cause := errors.New("refused")

	if got := restore(cause); got.Error() != cause.Error() {
		t.Errorf("restore: got error %v, want only the cause", got)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "1.2.3\n" {
		t.Errorf("content: got %q (error %v), want %q", data, err, "1.2.3\n")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o400 {
		t.Errorf("mode: got %v (error %v), want -r--------", info, err)
	}
}

// The restore must not change a directory that took the place of the file.
func TestSnapshotVersionFiles_LeavesADirectoryAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".version")
	if err := os.WriteFile(path, []byte("1.2.3\n"), 0o600); err != nil {
		t.Fatalf("failed to write the version file: %v", err)
	}
	restore, err := snapshotVersionFiles(path)
	if err != nil {
		t.Fatalf("snapshotVersionFiles: got error %v", err)
	}
	if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
		t.Fatalf("failed to change the file: %v", err)
	}

	if got := restore(errors.New("refused")); !strings.Contains(got.Error(), "restore") {
		t.Errorf("restore: got error %v, want a restore error", got)
	}

	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("mode: got %v (error %v), want drwx------", info, err)
	}
}

// A version file that sley cannot read before the hooks stops the bump.
func TestPreBumpPhase_StopsOnAnUnreadableVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".version")
	marker := filepath.Join(dir, "ran")
	if err := os.WriteFile(path, []byte("bad\n"), 0o600); err != nil {
		t.Fatalf("failed to write the version file: %v", err)
	}
	cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, "touch '"+marker+"'")}}
	registry := plugins.NewPluginRegistry()
	op := operations.NewBumpOperation(core.NewOSFileSystem(), semver.NewDefaultBumper(), operations.BumpPatch, "", "", false)

	_, _, err := runPreBumpPhase(t.Context(), cfg, registry, op, []*workspace.Module{{Name: "ma", Path: path}}, "patch", false, false)

	if err == nil || !strings.Contains(err.Error(), "module ma: preview failed") {
		t.Errorf("got error %v, want a preview error", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("marker: got error %v, want no hook run", err)
	}
}

// The shared hook script must not hide a broken test hook.
func TestWritePreBumpHook_ResultOfTheBody(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantFail bool
	}{
		{name: "syntax error", body: "if", wantFail: true},
		{name: "last command fails", body: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{Extensions: []config.ExtensionConfig{writePreBumpHook(t, dir, tt.body)}}

			err := runPreBumpExtensionHooks(t.Context(), cfg, filepath.Join(dir, ".version"), "1.2.4", "1.2.3", "patch", false)

			if (err != nil) != tt.wantFail {
				t.Errorf("hook: got error %v, want a failure: %t", err, tt.wantFail)
			}
		})
	}
}
