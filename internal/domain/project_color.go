package domain

import (
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
)

// ProjectAutoColors returns the automatic project color choices in selection order.
func ProjectAutoColors() []string { return catalog.ProjectAutoColors() }

// ProjectColorOptions returns all editable enum options for noun:project's color property.
func ProjectColorOptions() []string { return catalog.ProjectColorOptions() }

// PickProjectColor returns an unused automatic color, or the least-used color once all
// automatic choices are taken, breaking ties in palette order.
func PickProjectColor(used map[string]int) string {
	choices := catalog.ProjectAutoColors()
	best := choices[0]
	bestCount := -1
	for _, name := range choices {
		n := used[strings.ToLower(name)]
		if n == 0 {
			return name
		}
		if bestCount < 0 || n < bestCount {
			best = name
			bestCount = n
		}
	}
	return best
}
