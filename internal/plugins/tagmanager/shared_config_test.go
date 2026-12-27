package tagmanager

import (
	"cmp"
	"testing"
)

func TestSharedConfig(t *testing.T) {
	root := &Config{Prefix: "v", Push: true, Sign: true, Annotate: true, SigningKey: "ROOT", MessageTemplate: "root"}
	module := Config{Prefix: "x-", SigningKey: "MOD", MessageTemplate: "mod"}
	other := Config{Prefix: "x-", Push: true, Sign: true, Annotate: true, SigningKey: "OTHER", MessageTemplate: "other"}

	// The prefix is the one of the module, because it is part of the tag name.
	rootValues := *root
	rootValues.Prefix = "x-"
	pushes := module
	pushes.Push = true
	signs := pushes
	signs.Sign = true
	quiet := Config{Prefix: "x-", Sign: true, SigningKey: "MOD", MessageTemplate: "mod"}
	noPush := *root
	noPush.Push = false
	unsigned := *root
	unsigned.Sign = false
	prefix := module
	prefix.Prefix = "y-"

	tests := []struct {
		name    string
		root    *Config // nil: root
		own     *Config // nil: the first of sharing
		sharing []*Config
		want    Config
	}{
		{name: "push agrees, sign differs, root off", root: &noPush, sharing: []*Config{&signs, &pushes},
			want: Config{Prefix: "x-", Sign: true, SigningKey: "MOD", MessageTemplate: "mod"}},
		{name: "push agrees, sign differs, root on", sharing: []*Config{&signs, &pushes},
			want: Config{Prefix: "x-", Push: true, Sign: true, SigningKey: "MOD", MessageTemplate: "mod"}},
		{name: "push agrees, sign differs, root pushes unsigned", root: &unsigned, sharing: []*Config{&signs, &pushes},
			want: Config{Prefix: "x-", Push: true, SigningKey: "MOD", MessageTemplate: "mod"}},
		{name: "push off agrees, sign differs", sharing: []*Config{&quiet, &module},
			want: Config{Prefix: "x-", Sign: true, SigningKey: "MOD", MessageTemplate: "mod"}},
		{name: "prefix of own, not of the first", own: &prefix, sharing: []*Config{&module, &prefix}, want: prefix},
		{name: "one module", sharing: []*Config{&module}, want: module},
		{name: "all agree", sharing: []*Config{&module, &module}, want: module},
		{name: "all differ", sharing: []*Config{&module, &other}, want: rootValues},
		{name: "one differs from the others", sharing: []*Config{&module, &module, &other}, want: rootValues},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SharedConfig(cmp.Or(tt.root, root), cmp.Or(tt.own, tt.sharing[0]), tt.sharing)
			if *got != tt.want {
				t.Errorf("got %+v, want %+v", *got, tt.want)
			}
		})
	}
}
