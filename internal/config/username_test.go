package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/indaco/sley/internal/core"
)

func TestIsValidUsername(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"simple", "jdoe", true},
		{"single character", "j", true},
		{"single underscore", "_", true},
		{"digits", "42", true},
		{"inner punctuation", "Jane_Doe-Roe.Jr", true},
		{"trailing hyphen", "jdoe-", true},
		{"trailing underscore", "jdoe_", true},
		{"empty", "", false},
		{"space", "jane doe", false},
		{"leading at sign", "@jdoe", false},
		{"leading hyphen", "-jdoe", false},
		{"leading dot", ".jdoe", false},
		{"trailing dot", "jdoe.", false},
		{"slash", "a/b", false},
		{"brackets", "dependabot[bot]", false},
		{"non-ASCII", "josé", false},
		{"trailing newline", "jdoe\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsValidUsername(tt.in); got != tt.want {
				t.Errorf("IsValidUsername(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestLoadConfig_ContributorUsernames(t *testing.T) {
	dir := t.TempDir()
	yaml := `path: .version
plugins:
  changelog-generator:
    enabled: true
    contributors:
      enabled: true
      usernames:
        Jane.Doe@example.com: jdoe
`
	if err := os.WriteFile(filepath.Join(dir, ".sley.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfigFromDir(dir)
	if err != nil {
		t.Fatalf("LoadConfigFromDir: %v", err)
	}

	want := map[string]string{"Jane.Doe@example.com": "jdoe"}
	if got := cfg.Plugins.ChangelogGenerator.Contributors.Usernames; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestValidator_ChangelogGeneratorUsernames(t *testing.T) {
	tests := []struct {
		name      string
		usernames map[string]string
		want      []string
	}{
		{name: "nil map"},
		{name: "valid map", usernames: map[string]string{"jane@example.com": "jdoe"}},
		{
			name:      "key without at sign",
			usernames: map[string]string{"jane": "jdoe"},
			want:      []string{`usernames: key "jane" is not an email address`},
		},
		{
			name:      "bad values",
			usernames: map[string]string{"b@example.com": "@jdoe", "a@example.com": ""},
			want: []string{
				`usernames: "" for "a@example.com" is not a valid username`,
				`usernames: "@jdoe" for "b@example.com" is not a valid username`,
			},
		},
		{
			name:      "keys that differ only in case",
			usernames: map[string]string{"a@example.com": "x", "A@example.com": "y"},
			want:      []string{`usernames: keys "A@example.com" and "a@example.com" differ only in case`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Plugins: &PluginConfig{ChangelogGenerator: &ChangelogGeneratorConfig{
				Enabled:      true,
				Contributors: &ContributorsConfig{Usernames: tt.usernames},
			}}}

			results, err := NewValidator(core.NewMockFileSystem(), cfg, "", ".").Validate(t.Context())
			if err != nil {
				t.Fatalf("Validate: %v", err)
			}

			var got []string
			for _, r := range results {
				if r.Category == "Plugin: changelog-generator" && !r.Passed && !r.Warning {
					got = append(got, r.Message)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
