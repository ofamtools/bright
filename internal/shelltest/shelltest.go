// Package shelltest gives tests that start zsh a zsh setup of their own, so that neither the
// setup of the user nor the questions of a zsh without one are part of the test.
package shelltest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Main runs the tests of a package. Call it from TestMain: os.Exit(shelltest.Main(m)).
func Main(m *testing.M) int {
	dir, err := os.MkdirTemp("", "mabuchii-shelltest-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	// Without any startup file zsh runs zsh-newuser-install, which asks.
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), nil, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = os.Setenv("ZDOTDIR", dir)
	// The /etc/zsh/zshrc of Ubuntu runs compinit, which asks about directories that others can
	// write, as on the machines of GitHub. This is its own switch to leave that out.
	_ = os.Setenv("skip_global_compinit", "1")
	return m.Run()
}
