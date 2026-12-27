package tagmanager

import (
	"testing"

	"github.com/indaco/sley/internal/config"
)

func TestFromConfigStruct(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.TagManagerConfig
		want Config
	}{
		{name: "nil", want: *DefaultConfig()},
		{name: "empty", cfg: &config.TagManagerConfig{}, want: Config{
			Prefix: "v", Annotate: true, MessageTemplate: "Release {version}", CommitMessageTemplate: "chore(release): {tag}",
		}},
		{
			name: "each field",
			cfg: &config.TagManagerConfig{
				Enabled: true, AutoCreate: new(true), Prefix: "p", Annotate: new(false),
				Push: new(true), TagPrereleases: new(true), Sign: new(true), SigningKey: "key",
				MessageTemplate: "message", CommitMessageTemplate: "commit",
			},
			want: Config{
				Enabled: true, AutoCreate: true, Prefix: "p", Push: true, TagPrereleases: true,
				Sign: true, SigningKey: "key", MessageTemplate: "message", CommitMessageTemplate: "commit",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := *FromConfigStruct(tt.cfg); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTagManagerPlugin_SetConfig(t *testing.T) {
	plugin := NewTagManager(nil)
	cfg := &Config{Prefix: "module-"}

	plugin.SetConfig(cfg)

	if got := plugin.GetConfig(); got != cfg {
		t.Errorf("got %+v, want %+v", got, cfg)
	}
}
