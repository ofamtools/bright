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
type window struct {
	version, key string
	highlight    bool // what is newer has a look of its own
}

func windowOf(s page.Snapshot) window {
	w, ok := s.(page.RunningWindow)
	if !ok || !s.Flag(domain.WhatsNewHereSetting, true) {
		return window{}
	}
	return window{version: w.RunningVersion(), key: w.KeyFor(updateAction), highlight: s.Flag(domain.WhatsNewIncomingSetting, true)}
}

func (w window) updatedBy(key string) window {
	w.key = key
	return w
}

func (w window) known() bool              { return w.version != "" }
func (w window) runs(version string) bool { return w.known() && w.version == version }

// newer is true for a release that this window gets only with its next update.
func (w window) newer(version string) bool {
	a, b := versionParts(version), versionParts(w.version)
	return w.known() && slices.Compare(a[:], b[:]) > 0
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
// With see, one of the choices shows everything that the update brings.
func (w window) updateFirst(version string, recs []domain.Record, see bool) []page.Effect {
	newer := w.coming(recs)
	choices := []page.Choice{
		{ID: "update", Label: "Update Bright now", Badge: cmp.Or(w.key, "update"), Detail: "Restarts this app, and the daemon if needed. Panes keep running.", Color: "emerald"},
		{ID: "see", Label: "See what you get", Badge: "list", Detail: "All that is new, in About", Color: "sky"},
		{ID: "stay", Label: "Stay on " + w.version, Badge: "later", Detail: "Nothing changes", Color: "slate"},
	}
	if !see {
		choices = slices.Delete(choices, 1, 2)
	}
	return []page.Effect{page.Pick{
		Title:   version + " is not in the app you're running yet",
		Hint:    "You're running " + w.version + ". Updating gives you " + newer.Gives() + ".",
		Choices: choices,
		Arg:     "update",
	}}
}

func (w window) updateHint() string {
	return "You're running " + w.version + ": enter or t updates Bright"
}

// sign is the version for the top line of the page.
func (w window) sign(newer Coming, long bool) string {
	switch {
	case len(newer.Versions) == 0:
		return "you're running " + w.version
	case long:
		return fmt.Sprintf("you're running %s · %d newer, %s", w.version, len(newer.Versions), counted(newer.Changes, "change"))
	}
	return fmt.Sprintf("you're running %s · %d newer", w.version, len(newer.Versions))
}

// drawBorder is the line between what this window has and what comes with its next update.
func (w window) drawBorder(c page.Canvas, y int, newer Coming) {
	r, pal := c.Area, c.Palette
	for x := range r.W {
		c.Screen.SetCell(r.X+x, y, vt.Cell{Rune: '━', FG: pal.Amber, BG: pal.Bg, Width: 1})
	}
	text := " You are on " + w.version + " "
	long := text + "· " + counted(len(newer.Versions), "newer release") + " above, " + counted(newer.Changes, "change") + " "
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

// drawVersion draws the name of a release in a heading, up to right, and gives the next column. One
// that comes only with the next update says so.
func (w window) drawVersion(c page.Canvas, x, y, right int, version string, col vt.Color, attr vt.Attr) int {
	if !w.newer(version) {
		return c.Screen.DrawText(x, y, right-x, version, col, c.Palette.Bg, attr) + 2
	}
	if !w.highlight {
		return c.Screen.DrawText(x, y, right-x, version, c.Palette.TextDim, c.Palette.Bg, 0) + 2
	}
	text := "NEW IN " + version
	if long := text + " · pending update"; right-x >= 70 {
		text = long
	}
	if at := c.Screen.DrawBadge(x, y, right, text, c.Palette.Bg, c.Palette.Incoming, true); at > x {
		return at + 2
	}
	return c.Screen.DrawText(x, y, right-x, version, c.Palette.Incoming, c.Palette.Bg, vt.AttrBold) + 2
}

// drawBar marks a line of a release that comes with the next update, left of its text.
func (w window) drawBar(c page.Canvas, x, y int, version string, bg vt.Color) {
	if w.highlight && w.newer(version) {
		c.Screen.SetCell(x, y, vt.Cell{Rune: '┃', FG: c.Palette.Incoming, BG: bg, Width: 1})
	}
}

// afterUpdate is the look of an entry that nobody here has tried or marked, because this
// window does not have it.
func (w window) afterUpdate(rec domain.Record) bool {
	st := stateOf(rec)
	return w.newer(rec.StringProp("version")) && (st == domain.ChangeNew || st == domain.ChangeSeen)
}

// textColor is the colour for the text of an entry that comes with the next update.
func (w window) textColor(pal render.Palette) vt.Color {
	if w.highlight {
		return pal.Text
	}
	return pal.Muted
}

func (w window) look(rec domain.Record, pal render.Palette) (rune, string, vt.Color) {
	if w.afterUpdate(rec) {
		if w.highlight {
			return '⇡', "after update", pal.Incoming
		}
		return '○', "after update", pal.Muted
	}
	return stateLook(stateOf(rec), pal)
}
