//go:build integration

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The version rules must apply to the version that a bump writes, also when a
// pre-bump hook sets it.
func TestRegression_BumpValidatesVersionAfterHooks(t *testing.T) {
	const (
		config = `path: .version
plugins:
  commit-parser: false
  version-validator:
    enabled: true
    rules:
      - {type: require-even-minor, enabled: true}
  dependency-check:
    enabled: true
    auto-sync: true
    files:
      - {path: package.json, field: version, format: json}
extensions:
  - name: ext
    path: "%s"
    enabled: true
`
		workspaceConfig = "workspace:\n  discovery: {enabled: true, recursive: true}\n"
		manifest        = `name: ext
version: 1.0.0
description: d
author: a
repository: https://github.com/test/test
entry: hook.sh
hooks: [pre-bump]
`
		packageJSON = `{"version": "1.2.0"}` + "\n"
		refusal     = "stable releases must have even minor version numbers"

		createPackage = `echo '{"version": "1.2.0"}' > package.json`
		secondRun     = `if [ -f ran ]; then echo 1.3.0 > ma/.version; fi; touch ran`
	)

	// want holds .version, or ma/.version and then mb/.version.
	tests := []struct {
		name    string
		args    []string
		start   string // defaults to 1.2.0
		hook    string
		want    []string
		multi   bool
		refused bool
		noPkg   bool // the hook creates package.json
		retry   bool // an invalid package.json fails the first run
	}{
		{name: "auto, hook creates a sync file", args: []string{"auto"}, hook: createPackage, noPkg: true, want: []string{"1.2.1"}},
		{name: "auto, hook writes a refused version", args: []string{"auto"}, hook: "echo 1.3.0 > .version", refused: true, want: []string{"1.2.0"}},
		{name: "auto, hook repairs a refused version", args: []string{"auto"}, start: "1.3.0", hook: "echo 1.4.0 > .version", want: []string{"1.4.0"}},
		{name: "auto skip hooks still validates", args: []string{"auto", "--skip-hooks"}, start: "1.3.0", hook: "echo 1.4.0 > .version", refused: true, want: []string{"1.3.0"}},
		{name: "patch all, hook writes a refused version", args: []string{"patch", "--all"}, hook: "echo 1.3.0 > ma/.version", multi: true, refused: true, want: []string{"1.3.0", "1.2.0"}},
		{name: "patch all, later hook changes the first module", args: []string{"patch", "--all"}, hook: secondRun, multi: true, refused: true, want: []string{"1.3.0", "1.2.0"}},
		{name: "patch all, hook writes a permitted version", args: []string{"patch", "--all"}, hook: "echo 1.4.0 > ma/.version", multi: true, want: []string{"1.4.1", "1.2.1"}},
		{name: "auto all, hook writes a refused version", args: []string{"auto", "--all"}, hook: "echo 1.3.0 > ma/.version", multi: true, refused: true, want: []string{"1.2.0", "1.2.0"}},
		{name: "auto all keeps the hook version", args: []string{"auto", "--all"}, hook: "echo 1.4.0 > ma/.version", multi: true, want: []string{"1.4.0", "1.2.1"}},
		{name: "auto all parallel with label keeps the hook version", args: []string{"auto", "--all", "--parallel", "--label", "major"}, hook: "echo 1.4.0 > ma/.version", multi: true, want: []string{"1.4.0", "2.0.0"}},
		{name: "auto module keeps the hook version", args: []string{"auto", "--module", "ma"}, hook: "echo 1.4.0 > ma/.version", multi: true, want: []string{"1.4.0", "1.2.0"}},
		{name: "patch module, hook writes a refused version", args: []string{"patch", "--module", "ma"}, hook: "echo 1.3.0 > ma/.version", multi: true, refused: true, want: []string{"1.3.0", "1.2.0"}},
		{name: "auto retry", args: []string{"auto"}, hook: "echo 1.4.0 > .version", retry: true, want: []string{"1.4.0"}},
		{name: "auto all retry", args: []string{"auto", "--all"}, hook: "echo 1.4.0 > ma/.version", multi: true, retry: true, want: []string{"1.4.0", "1.2.1"}},
		{name: "auto module retry", args: []string{"auto", "--module", "ma"}, hook: "echo 1.4.0 > ma/.version", multi: true, retry: true, want: []string{"1.4.0", "1.2.0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			ext := filepath.Join(dir, "ext")
			start := tt.start
			if start == "" {
				start = "1.2.0"
			}
			write := func(name, content string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatalf("failed to create the directory of %s: %v", name, err)
				}
				if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
					t.Fatalf("failed to write %s: %v", name, err)
				}
			}

			cfg := fmt.Sprintf(config, ext)
			versions := []string{".version"}
			if tt.multi {
				cfg += workspaceConfig
				versions = []string{"ma/.version", "mb/.version"}
			}
			write(".sley.yaml", cfg)
			write("ext/extension.yaml", manifest)
			write("ext/hook.sh", "#!/bin/sh\ncat > /dev/null\ncd '"+dir+"'\n"+tt.hook+"\necho '{\"success\": true}'\n")
			if !tt.noPkg {
				write("package.json", packageJSON)
			}
			for _, name := range versions {
				write(name, start+"\n")
			}

			check := func(want []string) {
				t.Helper()
				for i, name := range versions {
					got, err := os.ReadFile(filepath.Join(dir, name))
					if err != nil || string(got) != want[i]+"\n" {
						t.Errorf("%s: got %q (error %v), want %q", name, got, err, want[i]+"\n")
					}
				}
			}

			args := append([]string{"bump"}, tt.args...)
			if tt.retry {
				write("package.json", "{bad")
				if out, err := runSley(t, dir, args...); err == nil {
					t.Errorf("first run: got no error, want a failure:\n%s", out)
				}
				before := make([]string, len(versions))
				for i := range before {
					before[i] = start
				}
				check(before)
				write("package.json", packageJSON)
			}

			out, err := runSley(t, dir, args...)

			if tt.refused {
				if err == nil || !strings.Contains(out, refusal) {
					t.Errorf("got error %v, want the version refused:\n%s", err, out)
				}
			} else if err != nil {
				t.Errorf("got error %v, want no error:\n%s", err, out)
			}
			check(tt.want)
		})
	}
}
