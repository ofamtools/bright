package domain

import "strings"

// IsShellHarness reports whether harness names an interactive shell rather than an AI agent.
// An empty string returns false so legacy or test records that omit harness are not
// misclassified as shells; callers with explicit shell defaults check empty separately.
func IsShellHarness(harness string) bool {
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "shell", "zsh", "bash", "sh", "fish", "dash", "ksh", "nu":
		return true
	default:
		return false
	}
}
