package whatsnew

import (
	"cmp"
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const updateAction = "app.upgrade"

// window is the version that this window runs and the key that updates it. Bright's daemon
// updates first and makes the entries, so the list can hold releases this window does not have
// yet. Without a version (a development build, or the setting is off) nothing counts as newer.
type window struct{ version, key string }

func windowOf(s page.Snapshot) window {
	w, ok := s.(page.RunningWindow)
	if !ok || !s.Flag(domain.WhatsNewHereSetting, true) {
		return window{}
	}
	return window{version: w.RunningVersion(), key: w.KeyFor(updateAction)}
}

func (w window) known() bool              { return w.version != "" }
func (w window) runs(version string) bool { return w.known() && w.version == version }

// newer is true for a release that this window gets only with its next update.
func (w window) newer(version string) bool {
	a, b := versionParts(version), versionParts(w.version)
	return w.known() && slices.Compare(a[:], b[:]) > 0
}

// newerReleases is how many releases of recs this window does not have.
func (w window) newerReleases(recs []domain.Record) int {
	seen := map[string]bool{}
	for _, rec := range recs {
		if v := rec.StringProp("version"); w.newer(v) {
			seen[v] = true
		}
	}
	return len(seen)
}

// border is the first row that this window has, below the newer ones; len(recs) when it has
// none of them, and -1 when nothing listed is newer.
func (w window) border(recs []domain.Record) int {
	if len(recs) == 0 || !w.newer(recs[0].StringProp("version")) {
		return -1
	}
	if i := slices.IndexFunc(recs, func(r domain.Record) bool { return !w.newer(r.StringProp("version")) }); i >= 0 {
		return i
	}
	return len(recs)
}

// updateFirst says that version is not in this window yet, and offers to get it.
func (w window) updateFirst(version string) []page.Effect {
	return []page.Effect{page.Pick{
		Title: version + " is not in this window yet",
		Hint:  "This window runs " + w.version + ". Updating keeps your panes running.",
		Choices: []page.Choice{
			{ID: "update", Label: "Update this window now", Badge: cmp.Or(w.key, "update"), Detail: "Then this is there to try", Color: "emerald"},
			{ID: "stay", Label: "Stay on " + w.version, Badge: "later", Detail: "Nothing changes", Color: "slate"},
		},
		Arg: "update",
	}}
}

func (w window) updateHint() string {
	return "This window runs " + w.version + ": enter or t updates it"
}

// sign is the version for the top line of the page.
func (w window) sign(newer int) string {
	if newer == 0 {
		return "this window: " + w.version
	}
	return fmt.Sprintf("this window: %s · %d newer", w.version, newer)
}

// drawBorder is the line between what this window has and what comes with its next update.
func (w window) drawBorder(c page.Canvas, y, newer int) {
	r, pal := c.Area, c.Palette
	for x := range r.W {
		c.Screen.SetCell(r.X+x, y, vt.Cell{Rune: '━', FG: pal.Amber, BG: pal.Bg, Width: 1})
	}
	releases := "releases"
	if newer == 1 {
		releases = "release"
	}
	text := " You are on " + w.version + " "
	long := fmt.Sprintf("%s· %d newer %s above ", text, newer, releases)
	if w.key != "" {
		long += "· " + w.key + " to update "
	}
	if len([]rune(long)) <= r.W-8 {
		text = long
	}
	c.Screen.DrawTruncated(r.X+4, y, r.W-5, text, pal.Amber, pal.Bg, vt.AttrBold)
}

// drawHere marks the heading of the release that this window runs.
func drawHere(c page.Canvas, x, y, right int) int {
	return c.Screen.DrawBadge(x, y, right, "you are here", c.Palette.Bg, c.Palette.Amber, true) + 1
}

// afterUpdate is the look of an entry that nobody here has tried or marked, because this
// window does not have it.
func (w window) afterUpdate(rec domain.Record) bool {
	st := stateOf(rec)
	return w.newer(rec.StringProp("version")) && (st == domain.ChangeNew || st == domain.ChangeSeen)
}

func (w window) look(rec domain.Record, pal render.Palette) (rune, string, vt.Color) {
	if w.afterUpdate(rec) {
		return '○', "after update", pal.Muted
	}
	return stateLook(stateOf(rec), pal)
}
