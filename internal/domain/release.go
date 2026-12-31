package domain

import (
	"cmp"
	"slices"
	"strings"
)

// What a release did to something that comes with Mabuchii.
const (
	ReleaseNew     = "new"
	ReleaseChanged = "changed"
	ReleaseRemoved = "removed"
)

// Builtin is one key, setting, action, page or noun that comes with a build, as plain data.
// Value is the default of a setting.
type Builtin struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Action string `json:"action,omitempty"`
	Key    string `json:"key,omitempty"`
	Mode   string `json:"mode,omitempty"`
	When   string `json:"when,omitempty"`
	Value  any    `json:"value,omitempty"`
}

// Builtins is everything that comes with the build of Version.
type Builtins struct {
	Version  string    `json:"version"`
	Keys     []Builtin `json:"keys"`
	Settings []Builtin `json:"settings"`
	Actions  []Builtin `json:"actions"`
	Pages    []Builtin `json:"pages"`
	Nouns    []Builtin `json:"nouns"`
}

// ReleaseItem is one difference to the release before. Was is what a change replaced.
type ReleaseItem struct {
	What string   `json:"what"`
	Now  Builtin  `json:"now"`
	Was  *Builtin `json:"was,omitempty"`
}

// Release is what Version added, changed and removed since the release Since.
type Release struct {
	Version  string        `json:"version"`
	Since    string        `json:"since"`
	Keys     []ReleaseItem `json:"keys,omitempty"`
	Settings []ReleaseItem `json:"settings,omitempty"`
	Actions  []ReleaseItem `json:"actions,omitempty"`
	Pages    []ReleaseItem `json:"pages,omitempty"`
	Nouns    []ReleaseItem `json:"nouns,omitempty"`
}

// CompareBuiltins finds what after has that before had not, or had differently. Of actions,
// pages and nouns only new and removed ones count: a better title is no news.
func CompareBuiltins(before, after Builtins) Release {
	same := func(a, b Builtin) bool { return true }
	return Release{
		Version: after.Version, Since: before.Version,
		Keys: compareBuiltin(before.Keys, after.Keys, func(a, b Builtin) bool {
			return a.Key == b.Key && a.Mode == b.Mode && a.When == b.When && a.Action == b.Action
		}),
		Settings: compareBuiltin(before.Settings, after.Settings, func(a, b Builtin) bool { return SameValue(a.Value, b.Value) }),
		Actions:  compareBuiltin(before.Actions, after.Actions, same),
		Pages:    compareBuiltin(before.Pages, after.Pages, same),
		Nouns:    compareBuiltin(before.Nouns, after.Nouns, same),
	}
}

// Size is the number of differences.
func (r Release) Size() int {
	return len(r.Keys) + len(r.Settings) + len(r.Actions) + len(r.Pages) + len(r.Nouns)
}

// SameValue compares two values of a property as people read them, so that a number from code
// is the same as that number read from JSON.
func SameValue(a, b any) bool {
	return strings.TrimSpace(FormatValue(a)) == strings.TrimSpace(FormatValue(b))
}

func compareBuiltin(before, after []Builtin, same func(a, b Builtin) bool) []ReleaseItem {
	old := map[string]Builtin{}
	for _, b := range before {
		old[b.ID] = b
	}
	var out []ReleaseItem
	for _, now := range after {
		was, had := old[now.ID]
		delete(old, now.ID)
		switch {
		case !had:
			out = append(out, ReleaseItem{What: ReleaseNew, Now: now})
		case !same(was, now):
			out = append(out, ReleaseItem{What: ReleaseChanged, Now: now, Was: &was})
		}
	}
	for _, gone := range old {
		out = append(out, ReleaseItem{What: ReleaseRemoved, Now: gone})
	}
	order := []string{ReleaseNew, ReleaseChanged, ReleaseRemoved}
	slices.SortFunc(out, func(a, b ReleaseItem) int {
		return cmp.Or(cmp.Compare(slices.Index(order, a.What), slices.Index(order, b.What)), cmp.Compare(a.Now.ID, b.Now.ID))
	})
	return out
}
