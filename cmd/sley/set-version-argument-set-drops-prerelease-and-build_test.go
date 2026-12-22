//go:build integration

package main

import "testing"

// The parts of the version argument must reach the version file.
// A flag overrides its own part only.
func TestRegression_SetVersionArgument(t *testing.T) {
	const full = "1.2.3-rc.1+7"

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"full version", []string{full}, full},
		{"pre flag overrides", []string{full, "--pre", "beta.1"}, "1.2.3-beta.1+7"},
		{"meta flag overrides", []string{full, "--meta", "9"}, "1.2.3-rc.1+9"},
		{"empty pre clears", []string{full, "--pre", ""}, "1.2.3+7"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeVersionFile(t, dir, "0.1.0")

			out, err := runSley(t, dir, append([]string{"set"}, tt.args...)...)
			if err != nil {
				t.Fatalf("set failed: %v, output: %s", err, out)
			}
			if got := readVersionFile(t, dir); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("all modules", func(t *testing.T) {
		dir := t.TempDir()
		modules := map[string]string{"api": "1.0.0", "web": "2.0.0"}
		setupMultiModuleWorkspace(t, dir, modules)

		out, err := runSley(t, dir, "set", full, "--all", "--non-interactive")
		if err != nil {
			t.Fatalf("set failed: %v, output: %s", err, out)
		}
		for module := range modules {
			if got := readModuleVersion(t, dir, module); got != full {
				t.Errorf("%s: got %q, want %q", module, got, full)
			}
		}
	})
}
