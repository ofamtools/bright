package entry

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/store"
)

// opener is how a command opens the database. Help needs none, and a command that only says
// what it would do must not write, create or seed anything.
func opener(args []string) (open func(string) (*store.Store, error), seed bool) {
	switch {
	case asksForHelp(args):
		return func(string) (*store.Store, error) { return store.Open(":memory:") }, false
	case onlyPlans(args):
		return store.OpenReadOnly, false
	}
	return store.Open, true
}

// asksForHelp looks only where the CLI does: further on, "--help" can be the text of a record.
func asksForHelp(args []string) bool {
	help := func(arg string) bool { return arg == "--help" || arg == "-h" }
	return slices.ContainsFunc(args[:min(len(args), 2)], help) || len(args) == 3 && help(args[2]) ||
		len(args) > 0 && args[0] == "help"
}

// onlyPlans is true for topic.sort_older without run or stop, however it is called.
func onlyPlans(args []string) bool {
	at := slices.Index(args, "topic.sort_older")
	if at < 0 && len(args) > 1 && args[0] == "topic" && args[1] == "sort_older" {
		at = 1
	}
	return at >= 0 && !slices.ContainsFunc(args[at+1:], func(arg string) bool {
		return strings.Contains(arg, "run") || strings.Contains(arg, "stop")
	})
}
