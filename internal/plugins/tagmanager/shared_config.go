package tagmanager

import "slices"

// SharedConfig gives the settings of a tag name that releases share. sharing has
// the settings of each of them. A setting on which they all agree keeps their
// value, and the others take the value of root. The order has no effect.
func SharedConfig(root *Config, sharing []*Config) *Config {
	cfg := *sharing[0] // the tag name makes the prefix the same for all
	cfg.Push = agreed(root, sharing, func(c *Config) bool { return c.Push })
	cfg.Sign = agreed(root, sharing, func(c *Config) bool { return c.Sign })
	cfg.Annotate = agreed(root, sharing, func(c *Config) bool { return c.Annotate })
	cfg.SigningKey = agreed(root, sharing, func(c *Config) string { return c.SigningKey })
	cfg.MessageTemplate = agreed(root, sharing, func(c *Config) string { return c.MessageTemplate })
	return &cfg
}

func agreed[T comparable](root *Config, sharing []*Config, get func(*Config) T) T {
	value := get(sharing[0])
	if slices.ContainsFunc(sharing, func(c *Config) bool { return get(c) != value }) {
		return get(root)
	}
	return value
}
