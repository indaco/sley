//go:build integration

package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A dependency sync must not edit a JSON file that it cannot parse.
func TestRegression_PreKeepsInvalidJSONFile(t *testing.T) {
	const obj = `{"name": "app", "version": "1.2.0"}` + "\n"
	const config = `path: .version
plugins:
  dependency-check:
    enabled: true
    auto-sync: true
    files:
      - path: package.json
        field: version
        format: json
`

	// An empty want means that the file must not change and pre must fail.
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "conflict markers", content: "<<<<<<< a\n" + obj + "=======\n" + obj + ">>>>>>> b\n"},
		{name: "damaged start", content: "{bad\n"},
		{name: "byte order mark", content: "\ufeff" + obj},
		{name: "leading comment", content: "// app\n" + obj},
		{name: "trailing comma", content: `{"version": "1.2.0",}` + "\n"},
		{name: "empty file", content: ""},
		{name: "valid file", content: obj, want: `{"name": "app", "version": "1.2.1-rc.1"}` + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeVersionFile(t, dir, "1.2.0")
			pkg := filepath.Join(dir, "package.json")
			for path, content := range map[string]string{
				filepath.Join(dir, ".sley.yaml"): config,
				pkg:                              tt.content,
			} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatalf("failed to write %s: %v", path, err)
				}
			}

			out, err := runSley(t, dir, "pre", "--label", "rc.1")

			want := tt.want
			if want == "" {
				want = tt.content
				if err == nil || !strings.Contains(out, "package.json") {
					t.Errorf("pre: got error %v, want an error that names package.json:\n%s", err, out)
				}
			} else if err != nil {
				t.Errorf("pre: got error %v, want no error:\n%s", err, out)
			}

			got, err := os.ReadFile(pkg)
			if err != nil {
				t.Fatalf("failed to read package.json: %v", err)
			}
			if string(got) != want {
				t.Errorf("package.json: got %q, want %q", got, want)
			}
		})
	}
}

// A JSON file that the sync refuses must stop pre before it changes any file.
func TestRegression_PreChecksJSONFilesBeforeWrite(t *testing.T) {
	const valid = `{"version": "1.2.0"}` + "\n"
	const files = `plugins:
  dependency-check:
    enabled: true
    auto-sync: %t
    files:
      - {path: a.json, field: version, format: json}
      - {path: b.json, field: version, format: json}
`

	tests := []struct {
		name     string
		versions []string // .version files that exist
		args     []string
		autoSync bool
		bad      string // content of b.json
		wantErr  bool
	}{
		{name: "one module", versions: []string{".version"}, autoSync: true, bad: "{bad\n", wantErr: true},
		{name: "wrong shape", versions: []string{".version"}, autoSync: true, bad: "42\n", wantErr: true},
		{name: "duplicate key", versions: []string{".version"}, autoSync: true, bad: `{"version":"1","version":"1"}`, wantErr: true},
		{name: "no version file yet", autoSync: true, bad: "{bad\n", wantErr: true},
		{name: "several modules", versions: []string{"api/.version", "web/.version"}, args: []string{"--all"}, autoSync: true, bad: "{bad\n", wantErr: true},
		{name: "no auto-sync", versions: []string{".version"}, bad: "{bad\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("failed to create the directory of %s: %v", name, err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatalf("failed to write %s: %v", name, err)
				}
			}
			config := fmt.Sprintf(files, tt.autoSync)
			if tt.args == nil {
				config = "path: .version\n" + config
			}
			write(".sley.yaml", config)
			write("a.json", valid)
			write("b.json", tt.bad)
			for _, v := range tt.versions {
				write(v, "1.2.0\n")
			}

			out, err := runSley(t, dir, append([]string{"pre", "--label", "rc.1"}, tt.args...)...)

			if (err != nil) != tt.wantErr {
				t.Fatalf("pre: got error %v, want error %t:\n%s", err, tt.wantErr, out)
			}
			if !tt.wantErr {
				return
			}
			if !strings.Contains(out, "b.json") {
				t.Errorf("pre: got output %q, want one that names b.json", out)
			}
			want := map[string]string{"a.json": valid, "b.json": tt.bad}
			for _, v := range tt.versions {
				want[v] = "1.2.0\n"
			}
			for name, content := range want {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != content {
					t.Errorf("%s: got %q (error %v), want %q", name, got, err, content)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, ".version")); len(tt.versions) == 0 && err == nil {
				t.Error(".version: got a new file, want none")
			}
		})
	}
}

// The consistency check accepts a duplicate key, so bump must run the writer check too.
func TestRegression_BumpChecksJSONFilesBeforeWrite(t *testing.T) {
	const valid = `{"version": "1.2.0"}` + "\n"
	const duplicate = `{"version": "x", "version": "x"}` + "\n"
	const config = `plugins:
  dependency-check:
    enabled: true
    auto-sync: true
    files:
      - {path: a.json, field: version, format: json}
      - {path: b.json, field: version, format: json}
`

	tests := []struct {
		name     string
		versions []string
		args     []string
	}{
		{name: "one module", versions: []string{".version"}, args: []string{"bump", "patch"}},
		{name: "auto", versions: []string{".version"}, args: []string{"bump", "auto"}},
		{name: "several modules", versions: []string{"api/.version", "web/.version"}, args: []string{"bump", "patch", "--all"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			want := map[string]string{"a.json": valid, "b.json": duplicate}
			for _, v := range tt.versions {
				want[v] = "1.2.0\n"
			}
			files := map[string]string{".sley.yaml": config}
			if len(tt.versions) == 1 {
				files[".sley.yaml"] = "path: .version\n" + config
			}
			maps.Copy(files, want)
			for name, content := range files {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("failed to create the directory of %s: %v", name, err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatalf("failed to write %s: %v", name, err)
				}
			}

			out, err := runSley(t, dir, tt.args...)

			if err == nil || !strings.Contains(out, "b.json") {
				t.Errorf("bump: got error %v, want an error that names b.json:\n%s", err, out)
			}
			for name, content := range want {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != content {
					t.Errorf("%s: got %q (error %v), want %q", name, got, err, content)
				}
			}
		})
	}
}
