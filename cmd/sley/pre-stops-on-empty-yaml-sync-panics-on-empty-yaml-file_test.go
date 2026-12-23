//go:build integration

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A dependency sync must report a YAML file with no data, not panic.
func TestRegression_PreStopsOnEmptyYAMLFile(t *testing.T) {
	const config = `path: .version
plugins:
  dependency-check:
    enabled: true
    auto-sync: true
    files:
      - path: chart.yaml
        field: version
        format: yaml
`

	// An empty want means that the file must not change and pre must fail.
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "empty file", content: ""},
		{name: "only a comment", content: "# app\n"},
		{name: "only a separator", content: "---\n"},
		{name: "empty first document", content: "---\n---\nversion: 1.2.0\n"},
		{name: "valid file", content: "version: 1.2.0\n", want: "version: 1.2.1-rc.1\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			version := writeVersionFile(t, dir, "1.2.0")
			chart := filepath.Join(dir, "chart.yaml")
			for path, content := range map[string]string{
				filepath.Join(dir, ".sley.yaml"): config,
				chart:                            tt.content,
			} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatalf("failed to write %s: %v", path, err)
				}
			}

			out, err := runSley(t, dir, "pre", "--label", "rc.1")

			if strings.Contains(out, "panic:") {
				t.Errorf("pre: got a panic:\n%s", out)
			}
			want := tt.want
			if want == "" {
				want = tt.content
				if err == nil || !strings.Contains(out, `failed to parse YAML in "chart.yaml"`) {
					t.Errorf("pre: got error %v, want a parse error that names chart.yaml:\n%s", err, out)
				}
			} else if err != nil {
				t.Errorf("pre: got error %v, want no error:\n%s", err, out)
			}

			got, err := os.ReadFile(chart)
			if err != nil {
				t.Fatalf("failed to read chart.yaml: %v", err)
			}
			if string(got) != want {
				t.Errorf("chart.yaml: got %q, want %q", got, want)
			}
			// pre checks the file before it changes .version.
			wantVersion := "1.2.1-rc.1\n"
			if tt.want == "" {
				wantVersion = "1.2.0\n"
			}
			if got, err := os.ReadFile(version); err != nil || string(got) != wantVersion {
				t.Errorf(".version: got %q (error %v), want %q", got, err, wantVersion)
			}
		})
	}
}
