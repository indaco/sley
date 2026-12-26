//go:build integration

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tagSection builds a .sley.yaml with a tag-manager section.
func tagSection(settings ...string) string {
	var s strings.Builder
	s.WriteString("plugins:\n  tag-manager:\n    enabled: true\n")
	for _, setting := range settings {
		s.WriteString("    " + setting + "\n")
	}
	return s.String()
}

// setupModuleSettingsRepo makes modules cobra, with its own config, and kong,
// without one. It returns the repository and its bare remote.
func setupModuleSettingsRepo(t *testing.T, root, module string) (dir, remote string) {
	t.Helper()
	dir, remote = t.TempDir(), t.TempDir()
	initTagPrefixRepo(t, dir, map[string]string{
		".sley.yaml":       root + "workspace:\n  versioning: independent\n  discovery:\n    enabled: true\n",
		"cobra/.version":   "1.0.0\n",
		"cobra/.sley.yaml": module,
		"kong/.version":    "1.0.0\n",
	})
	gitOutput(t, remote, "init", "-q", "--bare")
	gitOutput(t, dir, "remote", "add", "origin", remote)
	// With followTags, a push of one tag also takes older annotated tags
	gitOutput(t, dir, "config", "push.followTags", "false")
	return dir, remote
}

// releaseState describes the tags, remote tags, commit and versions of a repo.
func releaseState(t *testing.T, dir, remote string) string {
	t.Helper()
	const format = "--format=%(refname:short):%(objecttype)"
	list := func(repo string) string {
		return strings.Join(strings.Fields(gitOutput(t, repo, "for-each-ref", format, "refs/tags")), " ")
	}
	return fmt.Sprintf("tags=[%s] remote=[%s] subject=%q cobra=%s",
		list(dir), list(remote), strings.TrimSpace(gitOutput(t, dir, "log", "-1", "--format=%s")),
		readModuleVersion(t, dir, "cobra"))
}

func TestRegression_BumpModuleTagSettings(t *testing.T) {
	const (
		auto     = "auto-create: true"
		noAuto   = "auto-create: false"
		light    = "annotate: false"
		annotate = "annotate: true"
		push     = "push: true"
		noPush   = "push: false"
		release  = "chore(release): v1.0.6"
	)
	state := func(tags, remote, subject, version string) string {
		return fmt.Sprintf("tags=[%s] remote=[%s] subject=%q cobra=%s", tags, remote, subject, version)
	}

	tests := []struct {
		name     string
		root     []string
		module   []string
		existing bool // the tag v1.0.6 exists before the bump
		wantErr  bool
		want     string
	}{
		{name: "annotate off in module", root: []string{auto}, module: []string{auto, light},
			want: state("v1.0.6:commit", "", release, "1.0.6")},
		{name: "annotate on in module", root: []string{auto, light}, module: []string{auto, annotate},
			want: state("v1.0.6:tag", "", release, "1.0.6")},
		{name: "push off in module", root: []string{auto, push}, module: []string{auto, noPush},
			want: state("v1.0.6:tag", "", release, "1.0.6")},
		{name: "push on in module", root: []string{auto}, module: []string{auto, push},
			want: state("v1.0.6:tag", "v1.0.6:tag", release, "1.0.6")},
		{name: "commit template of module", root: []string{auto}, module: []string{auto, `commit-message-template: "mod {version}"`},
			want: state("v1.0.6:tag", "", "mod 1.0.6", "1.0.6")},
		{name: "auto-create off in module", root: []string{auto}, module: []string{noAuto},
			want: state("", "", "init", "1.0.6")},
		{name: "auto-create on in module", module: []string{auto},
			want: state("v1.0.6:tag", "", release, "1.0.6")},
		{name: "existing tag, auto-create off in module", root: []string{auto}, module: []string{noAuto}, existing: true,
			want: state("v1.0.6:commit", "", "init", "1.0.6")},
		{name: "existing tag, auto-create on in module", module: []string{auto}, existing: true, wantErr: true,
			want: state("v1.0.6:commit", "", "init", "1.0.5")},
		{name: "only prefix keeps root values", root: []string{auto, light, push}, module: []string{`prefix: "cobra/v"`},
			want: state("cobra/v1.0.6:commit", "cobra/v1.0.6:commit", "chore(release): cobra/v1.0.6", "1.0.6")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, remote := setupModuleSettingsRepo(t, tagSection(tt.root...), tagSection(tt.module...))
			if tt.existing {
				gitOutput(t, dir, "tag", "v1.0.6")
			}
			stageVersion(t, dir, "cobra/.version", "1.0.5")

			out, err := runSley(t, dir, "bump", "patch", "--module", "cobra")
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error %v, output: %s", err, tt.wantErr, out)
			}
			// A module with auto-create off is not a pre-release without a tag
			if strings.Contains(out, "pre-release") {
				t.Errorf("got a pre-release message for a stable version: %s", out)
			}
			if got := releaseState(t, dir, remote); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}

	t.Run("module settings stay in their module", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, tagSection(auto, push), tagSection(noPush, `prefix: "cobra/v"`))
		for _, module := range []string{"cobra", "kong"} {
			stageVersion(t, dir, filepath.Join(module, ".version"), "1.0.5")
			if out, err := runSley(t, dir, "bump", "patch", "--module", module); err != nil {
				t.Fatalf("bump %s: %v, output: %s", module, err, out)
			}
		}
		want := state("cobra/v1.0.6:tag v1.0.6:tag", "v1.0.6:tag", release, "1.0.6")
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}

func TestRegression_BumpModuleTagSettingsInOneRun(t *testing.T) {
	const (
		auto     = "auto-create: true"
		noAuto   = "auto-create: false"
		template = `commit-message-template: "cobra {version}"`
		rootTmpl = `commit-message-template: "all {version}"`
		prefix   = `prefix: "cobra/v"`
	)
	tests := []struct {
		name   string
		root   []string
		module []string
		args   []string
		want   string
	}{
		{name: "all: one module off", root: []string{auto, rootTmpl}, module: []string{noAuto, prefix, template},
			args: []string{"patch", "--all"},
			want: `tags=[v1.0.1:tag] remote=[] subject="all 1.0.1" cobra=1.0.1`},
		{name: "all: only one module on", root: []string{rootTmpl}, module: []string{auto, prefix, template},
			args: []string{"patch", "--all"},
			want: `tags=[cobra/v1.0.1:tag] remote=[] subject="cobra 1.0.1" cobra=1.0.1`},
		{name: "all: two tags use the root template", root: []string{auto, rootTmpl},
			module: []string{prefix, template, "annotate: false", "push: true"},
			args:   []string{"patch", "--all"},
			want:   `tags=[cobra/v1.0.1:commit v1.0.1:tag] remote=[cobra/v1.0.1:commit] subject="all 1.0.1" cobra=1.0.1`},
		{name: "all: a shared tag uses the root settings", root: []string{auto, "push: true"},
			module: []string{"push: false", "annotate: false"},
			args:   []string{"patch", "--all"},
			want:   `tags=[v1.0.1:tag] remote=[v1.0.1:tag] subject="chore(release): v1.0.1" cobra=1.0.1`},
		{name: "path: module settings apply", root: []string{auto, "push: true"},
			module: []string{"annotate: false", "push: false"},
			args:   []string{"patch", "--path", "cobra/.version"},
			want:   `tags=[v1.0.1:commit] remote=[] subject="chore(release): v1.0.1" cobra=1.0.1`},
		{name: "auto: module on, root off", module: []string{auto},
			args: []string{"auto", "--module", "cobra"},
			want: `tags=[v1.0.1:tag] remote=[] subject="chore(release): v1.0.1" cobra=1.0.1`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, remote := setupModuleSettingsRepo(t, tagSection(tt.root...), tagSection(tt.module...))

			out, err := runSley(t, dir, append([]string{"bump"}, tt.args...)...)
			if err != nil {
				t.Fatalf("bump: %v, output: %s", err, out)
			}
			if got := releaseState(t, dir, remote); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
			// One commit takes the files of all modules
			if status := gitOutput(t, dir, "status", "--porcelain"); strings.Contains(out, "Committed") && status != "" {
				t.Errorf("got uncommitted files: %s", status)
			}
		})
	}
}

// A module section with some settings takes the others from the root, also in
// the tag commands.
func TestRegression_BumpModuleTagSettingsInheritedByTagCommands(t *testing.T) {
	const prefix = `prefix: "release-"`
	root := tagSection("auto-create: true", prefix, "annotate: false", "push: true")
	module := tagSection("annotate: false")
	run := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		out, err := runSley(t, dir, args...)
		if err != nil {
			t.Fatalf("sley %v: %v, output: %s", args, err, out)
		}
		return out
	}
	const want = `tags=[release-1.0.0:commit] remote=[release-1.0.0:commit] subject="init" cobra=1.0.0`

	t.Run("bump", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, root, module)
		run(t, dir, "bump", "patch", "--all")
		want := `tags=[release-1.0.1:commit] remote=[release-1.0.1:commit] subject="chore(release): release-1.0.1" cobra=1.0.1`
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("tag create and list", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, root, module)
		run(t, dir, "tag", "create", "--module", "cobra")
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		if out := run(t, dir, "tag", "list", "--module", "cobra"); !strings.Contains(out, "release-1.0.0") {
			t.Errorf("tag list: got %q, want release-1.0.0", out)
		}
	})

	t.Run("tag push", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, root, module)
		gitOutput(t, dir, "tag", "release-1.0.0")
		run(t, dir, "tag", "push", "--module", "cobra")
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}

func TestRegression_TagCreateModuleSettings(t *testing.T) {
	root := tagSection("auto-create: true", "annotate: false")

	t.Run("an invalid module config stops the run", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, root, tagSection("push: ["))
		out, err := runSley(t, dir, "tag", "create", "--all")
		if err == nil || !strings.Contains(out, "failed to load module config cobra/.sley.yaml") {
			t.Errorf("got error %v, output: %s", err, out)
		}
		want := `tags=[] remote=[] subject="init" cobra=1.0.0`
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("a shared tag uses the root settings", func(t *testing.T) {
		dir, remote := setupModuleSettingsRepo(t, root, tagSection("annotate: true", "push: true"))
		if out, err := runSley(t, dir, "tag", "create", "--all"); err != nil {
			t.Fatalf("sley tag create --all: %v, output: %s", err, out)
		}
		want := `tags=[v1.0.0:commit] remote=[] subject="init" cobra=1.0.0`
		if got := releaseState(t, dir, remote); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}

// A post-bump extension can change a module config after sley read it. The run
// keeps the settings that it read before the version files changed.
func TestRegression_BumpKeepsModuleTagSettingsThatItRead(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not found")
	}
	damage := []struct{ name, command string }{
		{"emptied", `: > "$config"`},
		{"invalid", `echo 'plugins: [' > "$config"`},
		{"deleted", `rm -f "$config"`},
	}
	const (
		cobraTags = "tags=[cobra/v1.0.1:tag] remote=[cobra/v1.0.1:tag]"
		allTags   = "tags=[cobra/v1.0.1:tag kong/v1.0.1:tag] remote=[cobra/v1.0.1:tag]"
	)
	runs := []struct {
		name string
		args []string
		tags string
	}{
		{"all modules", []string{"bump", "patch", "--all"}, allTags},
		{"one path", []string{"bump", "patch", "--path", "cobra/.version"}, cobraTags},
		{"auto for one path", []string{"bump", "auto", "--path", "cobra/.version"}, cobraTags},
	}
	root := tagSection("auto-create: true", `prefix: "{module_path}/v"`)
	module := tagSection("sign: true", "push: true")

	for _, run := range runs {
		for _, change := range damage {
			t.Run(run.name+", config "+change.name, func(t *testing.T) {
				key := filepath.Join(t.TempDir(), "key")
				if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
					t.Fatalf("ssh-keygen: %v, output: %s", err, out)
				}
				config := filepath.Join(t.TempDir(), "config")
				hook := writeHookExtension(t, "post-bump",
					"config=\"$(cat '"+config+"')\"\n"+change.command+"\necho '{\"success\": true}'\n")
				dir, remote := setupModuleSettingsRepo(t, root+hook, module)
				writeRepoFile(t, filepath.Dir(config), "config", filepath.Join(dir, "cobra", ".sley.yaml"))
				gitOutput(t, dir, "config", "gpg.format", "ssh")
				gitOutput(t, dir, "config", "user.signingkey", key)

				out, err := runSley(t, dir, run.args...)
				if err != nil {
					t.Fatalf("sley %v: %v, output: %s", run.args, err, out)
				}
				got := releaseState(t, dir, remote)
				if !strings.HasPrefix(got, run.tags+" ") {
					t.Errorf("got  %s\nwant %s, output: %s", got, run.tags, out)
				}
				if tag := gitOutput(t, dir, "cat-file", "tag", "cobra/v1.0.1"); !strings.Contains(tag, "SIGNATURE") {
					t.Errorf("got an unsigned tag: %s", tag)
				}
			})
		}
	}
}

// A post-bump extension can damage the config of a later module. That module
// keeps the post-bump extension that sley read before the version files changed.
func TestRegression_BumpKeepsModuleExtensionThatItRead(t *testing.T) {
	damage := []struct{ name, command string }{
		{"emptied", `: > kong/.sley.yaml`},
		{"invalid", `echo 'plugins: [' > kong/.sley.yaml`},
		{"deleted", `rm -f kong/.sley.yaml`},
	}
	managers := []struct{ name, root, module, tags string }{
		{"tag manager on", tagSection("auto-create: true", `prefix: "{module_path}/v"`), tagSection("push: true"),
			"tags=[cobra/v1.0.1:tag kong/v1.0.1:tag] remote=[kong/v1.0.1:tag]"},
		{"tag manager off", "", "", "tags=[] remote=[]"},
	}
	for _, manager := range managers {
		for _, change := range damage {
			t.Run(manager.name+", config "+change.name, func(t *testing.T) {
				marker := filepath.Join(t.TempDir(), "ran")
				dir, remote := setupModuleSettingsRepo(t, manager.root, "")
				// The hook runs in the directory of the repository
				breaker := writeHookExtension(t, "post-bump",
					"(cd '"+dir+"' && "+change.command+")\necho '{\"success\": true}'\n")
				writeRepoFile(t, dir, "cobra/.sley.yaml", breaker)
				writeRepoFile(t, dir, "kong/.sley.yaml", manager.module+
					writeHookExtension(t, "post-bump", "touch '"+marker+"'\necho '{\"success\": true}'\n"))
				gitOutput(t, dir, "add", "-A")
				gitOutput(t, dir, "commit", "-qm", "chore: add extensions")

				out, err := runSley(t, dir, "bump", "patch", "--all")
				if err != nil {
					t.Fatalf("sley bump: %v, output: %s", err, out)
				}
				if _, err := os.Stat(marker); err != nil {
					t.Errorf("the extension of kong did not run: %v, output: %s", err, out)
				}
				if got := releaseState(t, dir, remote); !strings.HasPrefix(got, manager.tags+" ") {
					t.Errorf("got  %s\nwant %s, output: %s", got, manager.tags, out)
				}
			})
		}
	}
}

// The module config is read after all pre-bump extensions, so the run uses a
// change that an extension makes.
func TestRegression_BumpReadsTagSettingsAfterPreBumpExtensions(t *testing.T) {
	root := tagSection("auto-create: true", `prefix: "{module_path}/v"`)
	before := tagSection("annotate: false", "push: false")
	after := tagSection("annotate: true", "push: true")
	runs := []struct {
		name string
		args []string
		// --all takes the extension of kong: it changes the config of a module
		// whose own extensions ran before.
		inModule bool
		tags     string
	}{
		{"all modules", []string{"bump", "patch", "--all"}, true,
			"tags=[cobra/v1.0.1:tag kong/v1.0.1:tag] remote=[cobra/v1.0.1:tag]"},
		{"one path", []string{"bump", "patch", "--path", "cobra/.version"}, false,
			"tags=[cobra/v1.0.1:tag] remote=[cobra/v1.0.1:tag]"},
		{"auto for one path", []string{"bump", "auto", "--path", "cobra/.version"}, false,
			"tags=[cobra/v1.0.1:tag] remote=[cobra/v1.0.1:tag]"},
	}
	for _, run := range runs {
		t.Run(run.name, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "after.yaml")
			marker := filepath.Join(t.TempDir(), "ran")
			writeRepoFile(t, filepath.Dir(source), "after.yaml", after+
				writeHookExtension(t, "post-bump", "touch '"+marker+"'\necho '{\"success\": true}'\n"))
			dir, remote := setupModuleSettingsRepo(t, root, before)
			hook := writeHookExtension(t, "pre-bump",
				"cp '"+source+"' '"+filepath.Join(dir, "cobra", ".sley.yaml")+"'\necho '{\"success\": true}'\n")
			if run.inModule {
				writeRepoFile(t, dir, "kong/.sley.yaml", hook)
			} else {
				writeRepoFile(t, dir, ".sley.yaml", hook+root+
					"workspace:\n  versioning: independent\n  discovery:\n    enabled: true\n")
			}
			gitOutput(t, dir, "add", "-A")
			gitOutput(t, dir, "commit", "-qm", "chore: add extension")

			out, err := runSley(t, dir, run.args...)
			if err != nil {
				t.Fatalf("sley %v: %v, output: %s", run.args, err, out)
			}
			if got := releaseState(t, dir, remote); !strings.HasPrefix(got, run.tags+" ") {
				t.Errorf("got  %s\nwant %s, output: %s", got, run.tags, out)
			}
			// --path takes the extensions of the root only
			if _, err := os.Stat(marker); (err == nil) != run.inModule {
				t.Errorf("new extension of cobra: got stat error %v, want a run: %t, output: %s", err, run.inModule, out)
			}
		})
	}
}
