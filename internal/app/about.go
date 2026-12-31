package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// About says which Mabuchii runs and which is installed. Below that stands the What's new list,
// with what an update brings on top.

const (
	aboutListRows         = 13 // lines the list keeps before more than the versions line stands above it
	aboutStoreSizeSetting = "ui.about_store_size"
)

func (a *App) openAboutModal() {
	a.ui.setOverlay(overlayAbout)
	a.ui.setOverlayInsert(false)
	a.about.notes().Restart()
	a.refreshVersionStatusAsync()
	a.ui.setStatus(page.JoinHints(
		"About mabuchii",
		page.Hint("opens an entry", "enter"),
		page.Hint("updates", "u"),
		page.Hint("checks again", "r"),
		page.Hint("closes", "esc"),
	), false)
}

// leaveAbout closes About when something that was chosen there opens a page.
func (u *uiState) leaveAbout() {
	if u.currentOverlay() == overlayAbout {
		u.clearOverlay()
	}
}

// readComing asks the installed program for its changes when the database does not have them
// yet: the records are made only when a daemon or a window of that version starts. It runs in
// the background, after a check of the versions.
func (a *App) readComing(st buildinfo.VersionStatus) {
	running, installed := st.Running.BaseRelease(), st.Installed.BaseRelease()
	if a.store == nil || running == "" || !buildinfo.Newer(installed, running) {
		return
	}
	if _, of, why := a.about.comingChanges(); of == installed && why == "" {
		return
	}
	ctx := context.Background()
	if _, err := a.stored(ctx, domain.Ref{Kind: "change", ID: domain.ChangeID(installed, 0)}); err == nil {
		return
	}
	entries, err := buildinfo.InstalledChanges(ctx, st.InstalledPath, running)
	a.about.setComing(a.store.ChangeRecords(ctx, entries), installed, err)
	a.markDirty()
}

func (a *App) changeRecords(search string) []domain.Record {
	var extra []domain.Record
	if a.store != nil {
		extra = a.store.UnsavedChanges(context.Background(), a.savedBy(context.Background()), a.ui.settingInt(domain.WhatsNewVersionsSetting, 3))
	}
	if coming, _, _ := a.about.comingChanges(); len(coming) > 0 {
		extra = append(extra, coming...)
	}
	return store.MergeChanges(a.search.findRecords("change", search), a.search.findRecords("change", ""), extra, domain.CompileFilterMode(a.search.filterModeFor("change"), search))
}

func (d pageSnapshot) Changes(search string) []domain.Record { return d.app.changeRecords(search) }

// aboutUpdate says in a sentence what an update gives, or that there is none.
func (a *App) aboutUpdate(st buildinfo.VersionStatus) string {
	run := cmp.Or(st.Running.Version, st.Running.Commit)
	installed := cmp.Or(st.Installed.Version, st.Installed.Commit)
	if release := st.Running.BaseRelease(); release != "" && (st.ClientOutdated || st.CheckErr != "" || st.CheckedAt.IsZero()) {
		if coming := whatsnew.After(a.changeRecords(""), release, st.Installed.BaseRelease()); coming.Changes > 0 {
			return fmt.Sprintf("You run %s. Updating gives you %s", run, coming.Gives())
		}
	}
	_, of, why := a.about.comingChanges()
	switch {
	case st.ClientOutdated && buildinfo.Newer(st.Installed.BaseRelease(), st.Running.BaseRelease()) && of != st.Installed.BaseRelease():
		return fmt.Sprintf("You run %s. %s is installed: reading what is new in it…", run, installed)
	case st.ClientOutdated && why != "":
		return fmt.Sprintf("You run %s. %s is installed; what is new in it could not be read (r tries again)", run, installed)
	case st.ClientOutdated && run == installed:
		return fmt.Sprintf("You run %s. Another build of it is installed: u updates", run)
	case st.ClientOutdated:
		return fmt.Sprintf("You run %s. %s is installed: u updates", run, installed)
	case st.DataNotReady != "":
		return fmt.Sprintf("You run %s. u has the daemon try its data again", run)
	case st.DaemonOutdated && st.Later != "":
		return fmt.Sprintf("You run %s, the version that is installed. %s", run, st.Later)
	case st.DaemonOutdated:
		return fmt.Sprintf("You run %s, the version that is installed. The daemon still runs %s: u updates it", run, cmp.Or(st.DaemonVersion, st.DaemonCommit))
	case st.CheckErr != "":
		return fmt.Sprintf("You run %s. The installed version could not be read (r tries again)", run)
	case st.CheckedAt.IsZero():
		return fmt.Sprintf("You run %s. Looking for a newer version…", run)
	}
	return fmt.Sprintf("You run %s. Nothing newer is installed", run)
}

// aboutFact is one line about this Mabuchii. A line without a label is a heading, or blank.
type aboutFact struct {
	label, value string
	col          vt.Color
	harnesses    bool
}

type aboutFacts struct {
	client, built, installed, path, daemon, store, storeSize, inventory aboutFact
}

func (g *actionGuide) aboutFacts(st buildinfo.VersionStatus, disk store.DiskStats, pal render.Palette) aboutFacts {
	run := st.Running
	f := aboutFacts{
		client:    aboutFact{label: "Client", value: fmt.Sprintf("%s (%s)", run.Version, run.Commit), col: pal.Text},
		built:     aboutFact{label: "Built / Go", value: fmt.Sprintf("%s · %s · %s", run.BuildDate, run.Platform, run.GoVersion), col: pal.TextDim},
		installed: aboutFact{label: "Installed", value: "checking…", col: pal.Muted},
		path:      aboutFact{label: "Binary Path", value: cmp.Or(st.InstalledPath, "(unresolved)"), col: pal.TextDim},
		daemon:    aboutFact{label: "Daemon", value: "local / not running", col: pal.Muted},
	}
	if st.ClientOutdated {
		f.client.col = pal.Amber
	}
	if st.CheckErr != "" {
		f.installed.value, f.installed.col = "probe error: "+st.CheckErr, pal.Amber
	} else if st.Installed.Version != "" || st.Installed.Commit != "" {
		f.installed.value, f.installed.col = fmt.Sprintf("%s (%s)", cmp.Or(st.Installed.Version, "unknown"), cmp.Or(st.Installed.Commit, "none")), pal.Emerald
		if st.ClientOutdated || st.DaemonOutdated {
			f.installed.col = pal.Rose
		}
	}
	if st.DaemonRunning {
		f.daemon.value, f.daemon.col = fmt.Sprintf("running · %s (%s) · pid=%d · uptime=%s",
			cmp.Or(st.DaemonVersion, "unknown"), cmp.Or(st.DaemonCommit, "none"), st.DaemonPID, formatUptime(st.DaemonUptime)), pal.Emerald
		if st.Later != "" {
			f.daemon.value = st.Later
		}
		if st.NotUpgraded != "" {
			f.daemon.value = st.NotUpgraded
		}
		if st.DataNotReady != "" {
			f.daemon.value = st.DataNotReady
		}
		if st.DaemonOutdated || st.NotUpgraded != "" || st.DataNotReady != "" {
			f.daemon.col = pal.Rose
		}
	}
	db := ":memory:"
	if g.store != nil && g.store.Path() != "" {
		db = g.store.Path()
	}
	actions, records := 0, 0
	if g.catalog != nil {
		actions = len(g.catalog.All())
	}
	for _, n := range g.ui.recordCounts() {
		records += n
	}
	f.store = aboutFact{label: "SQLite DB", value: db, col: pal.TextDim}
	if g.ui.settingBool(aboutStoreSizeSetting, true) {
		if sz := formatStoreSize(disk); sz != "" {
			col := pal.Text
			warnMB := g.ui.settingInt(store.VacuumFreelistMBSetting, 64)
			if warnMB > 0 && disk.ReclaimableBytes() >= int64(warnMB)*1024*1024 {
				col = pal.Amber
			}
			f.storeSize = aboutFact{label: "Store Size", value: sz, col: col}
		}
	}
	f.inventory = aboutFact{label: "Inventory", value: fmt.Sprintf("%d actions · %d nouns · %d records", actions, len(g.ui.recordCounts()), records), col: pal.Text}
	return f
}

func formatStoreSize(ds store.DiskStats) string {
	if !ds.Measured {
		return ""
	}
	total := formatByteSize(ds.TotalBytes())
	var parts []string
	if ds.ReclaimableBytes() >= 1024*1024 {
		parts = append(parts, formatByteSize(ds.LiveBytes())+" live", formatByteSize(ds.ReclaimableBytes())+" free")
	}
	if ds.WALBytes >= 1024*1024 {
		parts = append(parts, "WAL "+formatByteSize(ds.WALBytes))
	}
	if ds.AutoVacuum == 0 && ds.ReclaimableBytes() >= 1024*1024 {
		parts = append(parts, "auto_vacuum off")
	}
	if len(parts) == 0 {
		return total
	}
	out := total + " (" + parts[0]
	for _, p := range parts[1:] {
		out += " · " + p
	}
	return out + ")"
}

func formatByteSize(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	case n >= mb:
		if n >= 100*mb {
			return fmt.Sprintf("%.0f MB", float64(n)/float64(mb))
		}
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// shortFacts are at most n lines about the versions: what matters least goes first.
func shortFacts(f aboutFacts, n int, pal render.Palette) []aboutFact {
	f.client.value += " · " + f.built.value
	f.installed.value += " · " + f.path.value
	storeVal := f.store.value
	if f.storeSize.value != "" {
		storeVal += " · " + f.storeSize.value
	}
	f.store.label, f.store.value = "Store", storeVal+" · "+f.inventory.value
	all := []aboutFact{f.client, f.installed, f.daemon, f.store, {label: "Harnesses", col: pal.Muted, harnesses: true}}
	switch {
	case n >= len(all):
		return all
	case n == 2:
		return []aboutFact{f.installed, f.daemon}
	case n == 1:
		return []aboutFact{f.daemon}
	}
	return all[:max(0, n)]
}

// longFacts are the versions in sections, for About without the list.
func longFacts(f aboutFacts) []aboutFact {
	f.client.label, f.daemon.label = "Version", "Status"
	head := func(name string) aboutFact { return aboutFact{value: name} }
	out := []aboutFact{
		head("RUNNING CLIENT"), f.client, f.built, {},
		head("INSTALLED BINARY"), f.installed, f.path, {},
		head("DAEMON"), f.daemon, {},
		head("STORE & CATALOG"), f.store,
	}
	if f.storeSize.value != "" {
		out = append(out, f.storeSize)
	}
	out = append(out, f.inventory, aboutFact{}, head("AGENT HARNESSES"), aboutFact{harnesses: true})
	return out
}

func (a *App) drawAboutModal(r render.Rect, pal render.Palette) {
	box := a.cardModalBox(r)
	a.ui.setOverlayRect(box)
	st, harnesses := a.versionStatusSnapshot()
	if st.Running.Name == "" {
		st.Running = buildinfo.Current()
	}
	outdated := st.ClientOutdated || st.DaemonOutdated
	border := pal.Focus
	if outdated {
		border = pal.Rose
	}
	a.screen.DrawBox(box, border, pal.Surface, true)
	if outdated { // a stripe that nobody overlooks
		for y := box.Y + 1; y < box.Y+box.H-1; y++ {
			a.screen.SetCell(box.X+1, y, vt.Cell{Rune: '▌', FG: pal.Rose, BG: pal.Surface, Width: 1})
		}
	}
	x, w, right := box.X+3, max(16, box.W-5), box.X+box.W-2
	y, foot := box.Y+1, box.Y+box.H-2

	at := a.screen.DrawText(x, y, max(12, w-24), "About "+cmp.Or(st.Running.Name, "mabuchii"), pal.Text, pal.Surface, vt.AttrBold) + 2
	badge, col := "✓ UP TO DATE", pal.Emerald
	switch {
	case outdated:
		badge, col = "⚠ UPDATE AVAILABLE", pal.Rose
	case st.CheckedAt.IsZero():
		badge, col = "◌ CHECKING…", pal.Cyan
	case st.CheckErr != "":
		badge, col = "⚠ CHECK FAILED", pal.Amber
	}
	a.screen.DrawBadge(at, y, right, badge, pal.Bg, col, true)
	y++

	list := a.ui.settingBool("ui.about_changelog", true)
	for i, line := range render.Wrap(a.aboutUpdate(st), w-2) {
		if y >= foot || i > 1 {
			break
		}
		if outdated {
			a.screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Bg, pal.Amber, vt.AttrBold)
			a.screen.DrawTruncated(x+1, y, w-2, line, pal.Bg, pal.Amber, vt.AttrBold)
		} else {
			a.screen.DrawTruncated(x, y, w, line, pal.Text, pal.Surface, 0)
		}
		y++
	}
	rule := func() {
		if y < foot {
			a.screen.DrawHLine(x, y, w, pal.Border, pal.Surface)
			y++
		}
	}

	f := a.guide.aboutFacts(st, a.about.diskStats(), pal)
	facts := longFacts(f)
	keys := page.JoinHints(
		page.Hint("updates", "u"),
		page.Hint("checks again", "r"),
		page.HintWith(" ", "close", "esc", "q"),
	)
	if list = list && foot-y >= whatsnew.LeastRows; list {
		facts = shortFacts(f, foot-y-1-aboutListRows, pal)
		keys = page.JoinHints(
			page.Hint("updates", "u"),
			page.Hint("checks again", "r"),
			page.HintWith(" ", "first and last", "g", "G"),
			page.HintWith(" ", "close", "esc", "q"),
		)
	}
	if !list || len(facts) > 0 {
		rule()
	}
	for _, fact := range facts {
		if y >= foot {
			break
		}
		a.chrome.drawAboutFact(x, y, w, fact, harnesses, pal)
		y++
	}
	if list {
		area := render.Rect{X: box.X + 2, Y: y, W: box.W - 3, H: foot - y}
		rule()
		a.drawAboutList(area, pal)
	}
	a.screen.DrawTruncated(x, foot, w, keys, pal.Muted, pal.Surface, 0)
}

func (c *chrome) drawAboutFact(x, y, w int, f aboutFact, harnesses []mux.HarnessSpec, pal render.Palette) {
	const labelW = 14
	at := x
	if f.label != "" {
		c.screen.DrawTruncated(x, y, labelW, f.label, pal.Muted, pal.Surface, 0)
		at = x + labelW + 1
	}
	switch {
	case f.harnesses:
		c.drawAboutHarnesses(at, y, x+w, harnesses, pal)
	case f.label == "":
		c.screen.DrawText(x, y, w, f.value, pal.Cyan, pal.Surface, vt.AttrBold)
	default:
		c.screen.DrawTruncated(at, y, max(8, x+w-at), f.value, f.col, pal.Surface, 0)
	}
}

// drawAboutList draws the What's new list on the colours of a modal. Its first line is blank,
// so the rule above it stands there.
func (a *App) drawAboutList(area render.Rect, pal render.Palette) {
	notes := a.about.notes()
	pal.Bg, pal.Surface = pal.Surface, pal.SurfaceHi
	a.do(notes, page.Settle{W: area.W, H: area.H, Scrolloff: a.ui.scrolloff()})
	notes.Draw(page.Canvas{Screen: a.screen, Area: area, Palette: pal, Live: true}, newPageSnapshot(a))
}

// aboutHasList is true when About shows the What's new list.
func (u *uiState) aboutHasList() bool { return u.settingBool("ui.about_changelog", true) }

func (a *App) handleAboutModalKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		if a.ui.aboutHasList() && a.aboutNotesFacts().Extra["drawer"] == "open" {
			a.do(a.about.notes(), page.Command{Name: "esc"}) // the open entry first
			return
		}
		a.ui.leaveAbout()
	case "q", "space":
		a.ui.leaveAbout()
	case "r":
		a.refreshVersionStatusAsync()
		a.ui.setStatus("Re-checking installed Mabuchii version…", false)
	case "u":
		msg, err := a.triggerLocalUpgrade()
		if err != nil {
			a.ui.setStatus("Upgrade failed: "+err.Error(), true)
			return
		}
		a.ui.setStatus(msg, false)
	default:
		if a.ui.aboutHasList() {
			a.aboutListKey(k.Name)
		}
	}
}

func (a *App) aboutNotesFacts() page.Facts { return a.about.notes().Facts(newPageSnapshot(a)) }

// aboutListFacts builds the keymap facts for the What's new list embedded in About,
// so bindings in minor.page.whatsnew and applicable minor.trait.* modes apply to it
// just like on the What's new page.
func (a *App) aboutListFacts(f page.Facts) domain.Facts {
	facts := domain.Facts{
		Page:             string(pageWhatsNew),
		MajorMode:        "normal",
		FocusedKind:      f.Focused.Kind,
		FocusedID:        f.Focused.ID,
		FocusedProps:     nonEmptyProps(f.Focused, f.HasFocused),
		FocusedPropTypes: a.ui.nonEmptyPropTypes(f.Focused, f.HasFocused),
		HasFocus:         f.HasFocused,
		Extra:            maps.Clone(f.Guards),
	}
	if f.HasFocused {
		if facts.Extra == nil {
			facts.Extra = map[string]string{}
		}
		facts.Extra["hasFocused"] = "true"
	}
	facts.Extra = a.withCycleFactsFor(pageWhatsNew, facts.Extra, f)
	if a.ui.settingBool(store.PageMinorModesSetting, true) {
		if modeID := "minor.page." + facts.Page; a.ui.isPageMinorModeDisabled(modeID) {
			if facts.Extra == nil {
				facts.Extra = map[string]string{}
			}
			facts.Extra["pageModeOff"] = modeID
		} else {
			facts.MinorModes = []string{modeID}
		}
	}
	for _, mm := range a.ui.minorModesForFacts(facts) {
		if owner, ok := keymap.PageMinorModeOwner(mm); ok && owner == facts.Page {
			facts.AddMinorModes(mm)
		} else if keymap.IsTraitMinorMode(mm) {
			facts.AddMinorModes(mm)
		}
	}
	return facts
}

// aboutListKey passes a key to the list. About's own keys never get here.
func (a *App) aboutListKey(name string) {
	notes, f := a.about.notes(), a.aboutNotesFacts()
	cur := f.Cursor
	rows := max(1, cur.ViewBottom-cur.ViewTop+1)
	to := func(i int) { a.do(notes, page.Select{Index: clampIdx(i, cur.Size)}) }
	switch name {
	case "j", "down", "ctrl+n":
		to(cur.At + 1)
	case "k", "up", "ctrl+p":
		to(cur.At - 1)
	case "ctrl+d", "pgdn":
		to(cur.At + max(1, rows/2))
	case "ctrl+u", "pgup":
		to(cur.At - max(1, rows/2))
	case "ctrl+f":
		to(cur.At + rows)
	case "ctrl+b":
		to(cur.At - rows)
	case "g", "home":
		to(0)
	case "G", "end":
		to(cur.Size - 1)
	case "l", "right":
		a.openAboutRelease(f.Focused.StringProp("version"))
	default:
		facts := a.aboutListFacts(f)
		if in, ok := a.pageMinorIntent(pageWhatsNew, name, f, facts); ok {
			a.do(notes, in)
			return
		}
		if k, ok := a.hosted.key(pageWhatsNew, name, "normal", f.Extra); ok {
			if a.pageMinorOverride(pageWhatsNew, name, func() domain.Facts { return facts }) != pageMinorDisabled {
				a.do(notes, k.Intent)
			}
		}
	}
}

// openAboutRelease goes to the page of a release, which needs more room than About has.
func (a *App) openAboutRelease(version string) {
	res, err := a.openRelease(version)
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return
	}
	a.ui.setStatus(res.Message, false)
}

func (a *App) clickAbout(z render.HitZone, double bool) {
	if z.Kind == "version" {
		a.openAboutRelease(z.ID)
		return
	}
	a.do(a.about.notes(), page.Click{Kind: z.Kind, ID: z.ID, Index: z.Index, Double: double})
}

// wheelAbout moves through the list, or through the text of the open entry.
func (a *App) wheelAbout(delta int) {
	if !a.ui.aboutHasList() {
		return
	}
	f := a.aboutNotesFacts()
	if f.Extra["drawer"] == "open" {
		a.do(a.about.notes(), page.Wheel{Delta: delta})
		return
	}
	a.do(a.about.notes(), page.Select{Index: clampIdx(f.Cursor.At+delta, f.Cursor.Size)})
}

func (c *chrome) drawAboutHarnesses(x, y, maxX int, harnesses []mux.HarnessSpec, pal render.Palette) {
	hx := x
	if len(harnesses) > 0 {
		for _, h := range harnesses {
			if hx >= maxX-4 {
				break
			}
			lbl := "✗ " + h.ID
			fg, bg := pal.Muted, pal.SurfaceHi
			if h.Installed {
				lbl = "✓ " + h.ID
				fg, bg = pal.Bg, pal.Emerald
			}
			hx = c.screen.DrawBadge(hx, y, maxX, lbl, fg, bg, h.Installed) + 1
		}
	} else if len(c.ui.listOf("harness")) > 0 {
		for _, h := range c.ui.listOf("harness") {
			if hx >= maxX-4 {
				break
			}
			hx = c.screen.DrawBadge(hx, y, maxX, h.ID, pal.TextDim, pal.SurfaceHi, false) + 1
		}
	} else {
		c.screen.DrawTruncated(x, y, max(8, maxX-x), "probing installed agent harnesses…", pal.Muted, pal.Surface, vt.AttrItalic)
	}
}

func formatUptime(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%dm", sec/3600, (sec%3600)/60)
}
