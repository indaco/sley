package config

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/indaco/sley/internal/core"
)

func TestContributorsConfig_ExcludeFromYAML(t *testing.T) {
	var cfg ContributorsConfig
	if err := yaml.Unmarshal([]byte("enabled: true\nexclude:\n  - \"[bot]\"\n  - renovate\n"), &cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"[bot]", "renovate"}; !slices.Equal(cfg.Exclude, want) {
		t.Errorf("Exclude = %v, want %v", cfg.Exclude, want)
	}
}

func TestValidator_ContributorExclude(t *testing.T) {
	v := &Validator{}
	v.validateContributorExclude([]string{"[bot]", "", "  "})

	var messages []string
	for _, r := range v.validations {
		if r.Passed {
			t.Errorf("unexpected pass: %q", r.Message)
		}
		messages = append(messages, r.Message)
	}
	got := strings.Join(messages, "; ")
	if want := "contributors exclude: entry 2 is blank; contributors exclude: entry 3 is blank"; got != want {
		t.Errorf("messages = %q, want %q", got, want)
	}
}

func TestValidator_ChangelogGeneratorBlankExclude(t *testing.T) {
	cfg := &Config{Plugins: &PluginConfig{ChangelogGenerator: &ChangelogGeneratorConfig{
		Enabled:      true,
		Contributors: &ContributorsConfig{Enabled: true, Exclude: []string{" "}},
	}}}

	results, err := NewValidator(core.NewMockFileSystem(), cfg, "", ".").Validate(context.Background())
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	want := "contributors exclude: entry 1 is blank"
	if !slices.ContainsFunc(results, func(r ValidationResult) bool { return !r.Passed && r.Message == want }) {
		t.Errorf("results = %+v, want a failure %q", results, want)
	}
}
