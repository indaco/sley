package tagmanager

import "slices"

// SharedConfig gives the settings of a tag name that releases share. own has the
// settings of the release that makes the tag, and sharing has those of each
// release, also of own. A setting on which they all agree keeps their value, and
// the others take the value of root. The prefix stays the one of own, so the tag
// gets the name that the run checked. The order of sharing has no effect.
//
// If they agree to push but not to sign, root decides the push: their agreement
// is not sufficient to push a tag whose signature they do not agree on. A root
// with push on and sign off still pushes it unsigned.
func SharedConfig(root, own *Config, sharing []*Config) *Config {
	cfg := *own
	cfg.Push = agreed(root, sharing, func(c *Config) bool { return c.Push })
	sign := func(c *Config) bool { return c.Sign }
	if cfg.Push && !unanimous(sharing, sign) {
		cfg.Push = root.Push
	}
	cfg.Sign = agreed(root, sharing, sign)
	cfg.Annotate = agreed(root, sharing, func(c *Config) bool { return c.Annotate })
	cfg.SigningKey = agreed(root, sharing, func(c *Config) string { return c.SigningKey })
	cfg.MessageTemplate = agreed(root, sharing, func(c *Config) string { return c.MessageTemplate })
	return &cfg
}

func unanimous[T comparable](sharing []*Config, get func(*Config) T) bool {
	value := get(sharing[0])
	return !slices.ContainsFunc(sharing, func(c *Config) bool { return get(c) != value })
}

func agreed[T comparable](root *Config, sharing []*Config, get func(*Config) T) T {
	if unanimous(sharing, get) {
		return get(sharing[0])
	}
	return get(root)
}
