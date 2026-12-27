package tag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/clix"
	"github.com/indaco/sley/internal/config"
	"github.com/indaco/sley/internal/workspace"
	"github.com/urfave/cli/v3"
)

// writeModules makes modules a and b, version 1.0.0, in a new working directory.
// A module with a non-empty entry in sections gets that .sley.yaml.
func writeModules(t *testing.T, sections ...string) []*workspace.Module {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	var modules []*workspace.Module
	for i, name := range []string{"a", "b"} {
		modules = append(modules, makeModule(t, root, name, "1.0.0"))
		if sections[i] == "" {
			continue
		}
		section := "plugins:\n  tag-manager:\n    enabled: true\n" + sections[i]
		if err := os.WriteFile(filepath.Join(name, ".sley.yaml"), []byte(section), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return modules
}

// recordingTagOps writes each git tag write to the log. fail names the calls of
// TagExists, counted from 1, that return an error.
func recordingTagOps(log *[]string, fail ...int) *mockGitTagOps {
	add := func(format string, args ...any) { *log = append(*log, fmt.Sprintf(format, args...)) }
	calls := 0
	return &mockGitTagOps{
		tagExists: func(context.Context, string) (bool, error) {
			calls++
			if slices.Contains(fail, calls) {
				return false, errors.New("boom")
			}
			// A tag that this run made exists for the next module.
			return slices.ContainsFunc(*log, func(s string) bool { return strings.Contains(s, " v1.0.0") }), nil
		},
		createAnnotatedTag: func(_ context.Context, n, m string) error { add("annotated %s %s", n, m); return nil },
		createLightweight:  func(_ context.Context, n string) error { add("lightweight %s", n); return nil },
		createSignedTag:    func(_ context.Context, n, m, _ string) error { add("signed %s %s", n, m); return nil },
		pushTag:            func(_ context.Context, n string) error { add("push %s", n); return nil },
	}
}

const invalidSection = "    push: [\n"

func TestCreateTagsForAllModules_SharedTagName(t *testing.T) {
	const (
		off = "    push: false\n    sign: false\n    message-template: \"mod {version}\"\n"
		on  = "    push: true\n    sign: true\n    message-template: \"mod {version}\"\n"
	)
	rootOnWant := []string{"signed v1.0.0 root 1.0.0", "push v1.0.0"}
	rootOffWant := []string{"annotated v1.0.0 root 1.0.0"}
	tests := []struct {
		name    string
		rootOn  bool
		a, b    string
		args    []string
		fail    []int
		want    []string
		wantErr bool
	}{
		{name: "first module off", rootOn: true, a: off, want: rootOnWant},
		{name: "second module off", rootOn: true, b: off, want: rootOnWant},
		{name: "first module on", a: on, want: rootOffWant},
		{name: "second module on", b: on, want: rootOffWant},
		{name: "first module fails", rootOn: true, b: off, fail: []int{1}, want: rootOnWant, wantErr: true},
		{name: "first module fails, root off", b: on, fail: []int{1}, want: rootOffWant, wantErr: true},
		{name: "modules agree off, root on", rootOn: true, a: off, b: off, want: []string{"annotated v1.0.0 mod 1.0.0"}},
		{name: "modules agree on, root off", a: on, b: on, want: []string{"signed v1.0.0 mod 1.0.0", "push v1.0.0"}},
		{name: "one setting agrees", rootOn: true, a: off, b: "    push: false\n", want: []string{"signed v1.0.0 root 1.0.0"}},
		{name: "push agrees, sign differs", a: on, b: "    push: true\n    message-template: \"mod {version}\"\n", want: []string{"annotated v1.0.0 mod 1.0.0"}},
		{name: "first module fails, modules agree", rootOn: true, a: off, b: off, fail: []int{1}, want: []string{"annotated v1.0.0 mod 1.0.0"}, wantErr: true},
		{name: "flags win", a: off, args: []string{"--push", "--message", "cli"}, want: []string{"annotated v1.0.0 cli", "push v1.0.0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modules := writeModules(t, tt.a, tt.b)
			cfg := &config.Config{Plugins: &config.PluginConfig{TagManager: &config.TagManagerConfig{
				Enabled: true, Prefix: "v", Annotate: new(true), Push: &tt.rootOn, Sign: &tt.rootOn,
				MessageTemplate: "root {version}",
			}}}
			var log []string
			err := runCreateAll(t, NewTagCommand(recordingTagOps(&log, tt.fail...)), cfg, modules, tt.args...)

			if (err != nil) != tt.wantErr {
				t.Fatalf("got error %v, want error %v", err, tt.wantErr)
			}
			if !slices.Equal(log, tt.want) {
				t.Errorf("got %q, want %q", log, tt.want)
			}
		})
	}
}

func TestTagCommands_InvalidModuleConfig(t *testing.T) {
	cfg := defaultTagEnabledConfig(t)
	cfg.Path = filepath.Join("a", ".version")

	tests := []struct {
		name string
		a, b string
		run  func(t *testing.T, tc *TagCommand, modules []*workspace.Module) error
		bad  string
	}{
		{name: "create", a: invalidSection, bad: "a", run: func(t *testing.T, tc *TagCommand, _ []*workspace.Module) error {
			return tc.createTagForPath(t.Context(), &cli.Command{}, cfg, cfg.Path)
		}},
		{name: "create all, first module", a: invalidSection, bad: "a", run: func(t *testing.T, tc *TagCommand, m []*workspace.Module) error {
			return runCreateAll(t, tc, cfg, m)
		}},
		{name: "create all, last module", b: invalidSection, bad: "b", run: func(t *testing.T, tc *TagCommand, m []*workspace.Module) error {
			return runCreateAll(t, tc, cfg, m)
		}},
		{name: "list", a: invalidSection, bad: "a", run: func(t *testing.T, tc *TagCommand, _ []*workspace.Module) error {
			return tc.listCmd(cfg).Run(t.Context(), []string{"list"})
		}},
		{name: "push", a: invalidSection, bad: "a", run: func(t *testing.T, tc *TagCommand, _ []*workspace.Module) error {
			return tc.pushCmd(cfg).Run(t.Context(), []string{"push"})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modules := writeModules(t, tt.a, tt.b)
			var log []string
			ops := recordingTagOps(&log)
			ops.listTags = func(context.Context, string) ([]string, error) {
				log = append(log, "list")
				return nil, nil
			}

			err := tt.run(t, NewTagCommand(ops), modules)

			want := "failed to load module config " + filepath.Join(tt.bad, ".sley.yaml")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got error %v, want one with %q", err, want)
			}
			if len(log) > 0 {
				t.Errorf("got git calls %q, want none", log)
			}
		})
	}
}

// runCreateAll runs "tag create --all" on the modules with the given flags.
func runCreateAll(t *testing.T, tc *TagCommand, cfg *config.Config, modules []*workspace.Module, args ...string) error {
	t.Helper()
	cmd := tc.createCmd(cfg)
	cmd.Action = func(ctx context.Context, cmd *cli.Command) error {
		return tc.createTagsForAllModules(ctx, cmd, cfg, &clix.ExecutionContext{Modules: modules})
	}
	return cmd.Run(t.Context(), append([]string{"create"}, args...))
}

func TestCreateTag_ModuleConfigWithoutSettings(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "comment only": "# nothing\n"} {
		t.Run(name, func(t *testing.T) {
			writeModules(t, "", "")
			if err := os.WriteFile(filepath.Join("a", ".sley.yaml"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			var log []string
			tc := NewTagCommand(recordingTagOps(&log))

			err := tc.createTagForPath(t.Context(), &cli.Command{}, defaultTagEnabledConfig(t), filepath.Join("a", ".version"))

			if err != nil || len(log) != 1 {
				t.Errorf("got error %v, git writes %q; want one tag", err, log)
			}
		})
	}
}
