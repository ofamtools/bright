// Package nearest finds the names that are closest to a mistyped one, for error messages.
package nearest

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// sorted orders names by how close they are to one that is not among them.
func sorted(name string, names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	out = slices.Compact(out)
	name = strings.ToLower(name)
	far := make(map[string]int, len(out))
	for _, n := range out {
		low := strings.ToLower(n)
		d := 2 * edits(name, low)
		if name != "" && (strings.Contains(low, name) || strings.Contains(name, low)) {
			d = min(d, 3)
		}
		far[n] = d
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(far[a], far[b]) })
	return out
}

// Possible is the end of an error message: what there is, the closest names first.
func Possible(name string, names []string) string {
	const most = 14
	list := sorted(name, names)
	if len(list) == 0 {
		return "There are none."
	}
	if len(list) > most {
		return fmt.Sprintf("Possible: %s and %d more.", strings.Join(list[:most], ", "), len(list)-most)
	}
	return "Possible: " + strings.Join(list, ", ") + "."
}

// edits is how many letters differ between two words.
func edits(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := range x {
		last := row[0]
		row[0] = i + 1
		for j := range y {
			cost := last
			if x[i] != y[j] {
				cost++
			}
			last = row[j+1]
			row[j+1] = min(cost, row[j+1]+1, row[j]+1)
		}
	}
	return row[len(y)]
}
