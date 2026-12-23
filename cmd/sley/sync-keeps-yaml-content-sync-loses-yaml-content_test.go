//go:build integration

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A dependency sync must change only the version text of a YAML file. A file
// that it refuses must stop the command before a file changes.
func TestRegression_SyncKeepsYAMLContent(t *testing.T) {
	const config = `path: .version
plugins:
  dependency-check:
    enabled: true
    auto-sync: true
    files:
      - path: a.json
        field: version
        format: json
      - path: chart.yaml
        field: version
        format: yaml
`

	// The chart is before + version + after. A refused chart is only before.
	rows := []struct {
		name    string
		before  string
		after   string
		refused bool
	}{
		{name: "second document", before: "version: ", after: "\n---\nkind: ConfigMap\n"},
		{name: "comments and values", before: "# top\nz: 1.10\nversion: \"", after: "\" # keep\nm: 0755\n"},
		{name: "byte order mark", before: "\ufeffversion: ", after: "\n"},
		{name: "map value", before: "version:\n  major: 1\n", refused: true},
		{name: "missing field", before: "name: app\n", refused: true},
		{name: "invalid YAML", before: "a: [\n", refused: true},
	}
	commands := []struct {
		args []string
		want string
	}{
		{args: []string{"pre", "--label", "rc.1"}, want: "1.2.1-rc.1"},
		{args: []string{"bump", "patch"}, want: "1.2.1"},
	}

	for _, row := range rows {
		for _, command := range commands {
			t.Run(row.name+"/"+command.args[0], func(t *testing.T) {
				chart := func(version string) string {
					if row.refused {
						return row.before
					}
					return row.before + version + row.after
				}
				files := func(version string) map[string]string {
					return map[string]string{
						".version":   version + "\n",
						"a.json":     `{"version":"` + version + `"}` + "\n",
						"chart.yaml": chart(version),
					}
				}

				dir := t.TempDir()
				start := files("1.2.0")
				start[".sley.yaml"] = config
				for name, content := range start {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
						t.Fatalf("failed to write %s: %v", name, err)
					}
				}

				out, err := runSley(t, dir, command.args...)

				if (err != nil) != row.refused {
					t.Errorf("got error %v, want refused %t:\n%s", err, row.refused, out)
				}
				want := command.want
				if row.refused {
					want = "1.2.0"
				}
				for name, wantContent := range files(want) {
					got, err := os.ReadFile(filepath.Join(dir, name))
					if err != nil {
						t.Fatalf("failed to read %s: %v", name, err)
					}
					if string(got) != wantContent {
						t.Errorf("%s: got %q, want %q\n%s", name, got, wantContent, out)
					}
				}
			})
		}
	}
}
