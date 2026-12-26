//go:build integration

package main

import "testing"

// A pre-release bump makes a commit and a tag only when tag-prereleases is on.
// The rows with a tag make sure that other bumps still get one.
func TestRegression_BumpTagPrereleases(t *testing.T) {
	const config = "path: .version\nplugins:\n  tag-manager:\n    enabled: true\n    auto-create: true\n"
	const on, off = "    tag-prereleases: true\n", "    tag-prereleases: false\n"

	tests := []struct {
		name    string
		option  string
		args    []string
		version string
		tags    string
		commits string
	}{
		{"off", off, []string{"pre", "--label", "rc"}, "1.0.5-rc.1", "", "1"},
		{"not set", "", []string{"pre", "--label", "rc"}, "1.0.5-rc.1", "", "1"},
		{"off with pre flag", off, []string{"patch", "--pre", "rc.1"}, "1.0.6-rc.1", "", "1"},
		{"on", on, []string{"pre", "--label", "rc"}, "1.0.5-rc.1", "v1.0.5-rc.1", "2"},
		{"off, stable", off, []string{"patch"}, "1.0.6", "v1.0.6", "2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			initTagPrefixRepo(t, dir, map[string]string{
				".version":   "1.0.0\n",
				".sley.yaml": config + tt.option,
			})
			gitOutput(t, dir, "config", "core.hooksPath", ".git/hooks")
			writeVersionFile(t, dir, "1.0.5")
			gitOutput(t, dir, "add", ".version")

			out, err := runSley(t, dir, append([]string{"bump"}, tt.args...)...)
			if err != nil {
				t.Fatalf("bump failed: %v, output: %s", err, out)
			}
			for _, check := range []struct{ what, got, want string }{
				{"version", readVersionFile(t, dir), tt.version},
				{"tags", gitOutput(t, dir, "tag", "--list"), tt.tags},
				{"commits", gitOutput(t, dir, "rev-list", "--count", "HEAD"), tt.commits},
			} {
				if check.got != check.want {
					t.Errorf("%s: got %q, want %q", check.what, check.got, check.want)
				}
			}
		})
	}
}
