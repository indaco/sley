// Package gitenv keeps tests away from the repository that runs them. Git sets
// GIT_DIR and related variables for hooks, for example in a linked worktree.
// Each git command of a test then uses that repository, not its own directory.
//
// Each test package that runs git imports it for its side effect:
//
//	import _ "github.com/indaco/sley/internal/testutils/gitenv"
package gitenv
