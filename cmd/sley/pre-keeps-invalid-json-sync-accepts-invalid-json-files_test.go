//go:build integration

package main

import (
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
