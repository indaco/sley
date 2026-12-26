package tagmanager

import "testing"

func TestSharedConfig(t *testing.T) {
	root := &Config{Prefix: "v", Push: true, Sign: true, Annotate: true, SigningKey: "ROOT", MessageTemplate: "root"}
	module := Config{Prefix: "x-", SigningKey: "MOD", MessageTemplate: "mod"}
	other := Config{Prefix: "x-", Push: true, Sign: true, Annotate: true, SigningKey: "OTHER", MessageTemplate: "other"}

	// The prefix is the one of the modules, because it is part of the tag name.
	rootValues := *root
	rootValues.Prefix = "x-"

	tests := []struct {
		name    string
		sharing []*Config
		want    Config
	}{
		{name: "one module", sharing: []*Config{&module}, want: module},
		{name: "all agree", sharing: []*Config{&module, &module}, want: module},
		{name: "all differ", sharing: []*Config{&module, &other}, want: rootValues},
		{name: "one differs from the others", sharing: []*Config{&module, &module, &other}, want: rootValues},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SharedConfig(root, tt.sharing); *got != tt.want {
				t.Errorf("got %+v, want %+v", *got, tt.want)
			}
		})
	}
}
