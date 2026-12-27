package config

import (
	"reflect"
	"testing"
)

func TestMergeConfig_TagManagerSettings(t *testing.T) {
	root := TagManagerConfig{
		Enabled: true, AutoCreate: new(true), Prefix: "r", Annotate: new(true),
		TagPrereleases: new(true), Push: new(true), Sign: new(true), SigningKey: "ROOT", MessageTemplate: "rm",
		CommitMessageTemplate: "rc",
	}
	module := TagManagerConfig{
		AutoCreate: new(false), Prefix: "m", Annotate: new(false),
		TagPrereleases: new(false), Push: new(false), Sign: new(false), SigningKey: "MOD", MessageTemplate: "mm",
		CommitMessageTemplate: "mc",
	}
	// enabled is a root setting
	all := module
	all.Enabled = true
	onlyPrefix := root
	onlyPrefix.Prefix = "m"
	rootOff := root
	rootOff.Enabled = false

	tests := []struct {
		name         string
		root, module *TagManagerConfig
		want         *TagManagerConfig
	}{
		{name: "module sets all", root: &root, module: &module, want: &all},
		{name: "only prefix", root: &root, module: &TagManagerConfig{Prefix: "m"}, want: &onlyPrefix},
		{name: "empty section", root: &root, module: &TagManagerConfig{}, want: &root},
		{name: "enabled in module only", root: &rootOff, module: &TagManagerConfig{Enabled: true}, want: &rootOff},
		{name: "no module section", root: &root, want: &root},
		{name: "no root section", module: &module, want: &module},
		{name: "no section"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MergeConfig(
				&Config{Plugins: &PluginConfig{TagManager: tt.root}},
				&Config{Plugins: &PluginConfig{TagManager: tt.module}},
			).Plugins.TagManager
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}

	// A new field must get a value here, or the merge can lose it unseen.
	for name, section := range map[string]TagManagerConfig{"root": root, "module": all} {
		v := reflect.ValueOf(section)
		for field, value := range v.Fields() {
			if value.IsZero() {
				t.Errorf("%s: field %s has no test value", name, field.Name)
			}
		}
	}
}

func TestTagManagerConfig_GetPushAndSign(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value *bool
		want  bool
	}{{name: "not set"}, {name: "false", value: new(false)}, {name: "true", value: new(true), want: true}} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &TagManagerConfig{Push: tt.value, Sign: tt.value}
			if got := cfg.GetPush(); got != tt.want {
				t.Errorf("GetPush: got %v, want %v", got, tt.want)
			}
			if got := cfg.GetSign(); got != tt.want {
				t.Errorf("GetSign: got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMergeConfig_BlankCommitTemplate(t *testing.T) {
	section := func(template string) *Config {
		return &Config{Plugins: &PluginConfig{TagManager: &TagManagerConfig{CommitMessageTemplate: template}}}
	}

	got := MergeConfig(section("root {tag}"), section("  \t")).Plugins.TagManager.CommitMessageTemplate

	if got != "root {tag}" {
		t.Errorf("got %q, want %q", got, "root {tag}")
	}
}

func TestTagManagerConfig_GetCommitMessageTemplate_Blank(t *testing.T) {
	cfg := &TagManagerConfig{CommitMessageTemplate: "  "}

	if got, want := cfg.GetCommitMessageTemplate(), "chore(release): {tag}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
