package config

import "regexp"

// The union of the host rules. A self-hosted provider is not known, so there
// are no rules for each provider.
var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_.-]*[A-Za-z0-9_-])?$`)

// IsValidUsername reports whether s can be a handle on a git host.
func IsValidUsername(s string) bool {
	return usernameRe.MatchString(s)
}
