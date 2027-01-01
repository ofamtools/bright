package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/dotorder"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/subline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
)

const (
	dotsCacheMaxEntriesSetting = "cache.dots_max_entries"
	defaultDotsCacheMaxEntries = 512
)

// dotViewCache keeps the dots of each record until what they are made of is another: the record, the
// records that they stand for, or its links. What all of them depend on is look: the live panes, the
// settings of dots, the views and the nouns.
type dotViewCache struct {
	kept  string // the look that byRef is for
	views view.Cache
	byRef map[domain.Ref]keptDots
	order []domain.Ref
	head  int
}

// look forgets everything when the look is another than before.
func (c *dotViewCache) look(now string) {
	if c.byRef == nil || c.kept != now {
		clear(c.order)
		c.kept, c.byRef, c.order, c.head = now, map[domain.Ref]keptDots{}, c.order[:0], 0
	}
}

func (c *dotViewCache) of(ref domain.Ref) (keptDots, bool) {
	kept, ok := c.byRef[ref]
	return kept, ok
}

func (c *dotViewCache) size() int { return len(c.byRef) }

func (c *dotViewCache) keep(ref domain.Ref, dots keptDots) []domain.DotSpec {
	return c.keepBounded(ref, dots, defaultDotsCacheMaxEntries)
}

func (c *dotViewCache) keepBounded(ref domain.Ref, dots keptDots, maxEntries int) []domain.DotSpec {
	if maxEntries <= 0 {
		maxEntries = defaultDotsCacheMaxEntries
	}
	if c.byRef == nil {
		c.byRef = map[domain.Ref]keptDots{}
	}
	if _, exists := c.byRef[ref]; !exists {
		c.order = append(c.order, ref)
	}
	c.byRef[ref] = dots
	for len(c.byRef) > maxEntries && c.head < len(c.order) {
		old := c.order[c.head]
		c.order[c.head] = domain.Ref{}
		c.head++
		if old == ref {
			continue
		}
		delete(c.byRef, old)
	}
	if c.head > 0 && (c.head >= maxEntries || c.head*2 >= len(c.order)) {
		n := copy(c.order, c.order[c.head:])
		clear(c.order[n:])
		c.order = c.order[:n]
		c.head = 0
	}
	for k := range c.byRef {
		if len(c.byRef) <= maxEntries {
			break
		}
		if k != ref {
			delete(c.byRef, k)
		}
	}
	return dots.shown()
}

// bind gives the dots as the view lists them, and the ID of that view.
func (c *dotViewCache) bind(looks int64, src view.Source, rec domain.Record) ([]domain.DotSpec, string) {
	return slices.Clone(c.views.For(looks, src, rec, "dots", "", domain.Facts{}).Dots()), c.views.Choose(looks, src, rec.Kind, "dots", "", "")
}

type keptDots struct {
	at      int64 // the load for which it is known to be true
	version int64 // of nouns
	nouns   []string
	links   []domain.Relation
	dots    []domain.DotSpec
}

func (k keptDots) shown() []domain.DotSpec { return k.dots }
func (k keptDots) trueAt(load int64) bool  { return k.at == load }
func (k keptDots) stillAt(load int64) keptDots {
	k.at = load
	return k
}

// fits is true when neither the records nor the links are others than when the dots were made.
func (k keptDots) fits(links []domain.Relation, version func(...string) int64) bool {
	return k.version == version(k.nouns...) && slices.EqualFunc(k.links, links, func(a, b domain.Relation) bool {
		return a.From == b.From && a.Edge == b.Edge && a.To == b.To
	})
}

// dotNouns are the nouns of a record, of what it is linked to and of what its text names. None,
// which stands for all, when that cannot be told: a view that the owner made may show more than
// the links, and a text may name a record that does not exist yet.
func (a *App) dotNouns(rec domain.Record, links []domain.Relation, viewID string) []string {
	if viewID != "record.dots" && viewID != "task.dots" {
		return nil
	}
	nouns := []string{rec.Kind}
	add := func(kind string) {
		if !slices.Contains(nouns, kind) {
			nouns = append(nouns, kind)
		}
	}
	for _, l := range links {
		add(l.From.Kind)
		add(l.To.Kind)
	}
	for _, prop := range []string{"title", "body"} {
		for _, tok := range domain.RefTokens(rec.StringProp(prop)) {
			to, ok := a.findRef(tok.Kind, tok.ID)
			if !ok {
				return nil
			}
			add(to.Kind)
		}
	}
	if slices.Contains(nouns, "pane") {
		add("message") // a pane says how many wait for it
	}
	if rec.Kind == "pane" || rec.Kind == "turn" {
		add("pane")
		add("lane")
		add("turn")
	}
	return nouns
}

// DotStrip owns a snapshot of one record's links and its 2-level container/child focus.
type DotStrip struct {
	owner      domain.Ref
	items      []domain.DotSpec
	focusIdx   int
	barFocused bool
	loading    bool
	errMsg     string
}

func NewDotStrip() *DotStrip { return &DotStrip{focusIdx: -1} }

// leave takes the focus off the dots, and is false when it was not there.
func (d *DotStrip) leave() bool {
	had := d.HasFocus()
	d.ClearFocus()
	return had
}

func (d *DotStrip) Sync(owner domain.Ref, items []domain.DotSpec) {
	if owner != d.owner {
		d.ClearFocus()
	}
	d.owner = owner
	d.items = append(d.items[:0], items...)
	if len(items) == 0 {
		d.barFocused = false
	}
	d.focusIdx = min(d.focusIdx, len(items)-1)
	d.loading = false
	d.errMsg = ""
}

func (d *DotStrip) SetLoading(owner domain.Ref) {
	if d.owner != owner {
		d.Sync(owner, nil)
	}
	d.loading = true
	d.errMsg = ""
}

func (d *DotStrip) SetError(owner domain.Ref, msg string) {
	d.Sync(owner, nil)
	d.errMsg = msg
}

// FocusContainer places outer container focus on the dot bar without selecting a child dot yet.
func (d *DotStrip) FocusContainer() bool {
	if d.loading || d.errMsg != "" || len(d.items) == 0 {
		d.ClearFocus()
		return false
	}
	d.barFocused = true
	d.focusIdx = -1
	return true
}

// ContainerFocused reports whether the outer dot bar container holds focus (waiting for Enter or Esc).
func (d *DotStrip) ContainerFocused() bool {
	return d.barFocused && d.focusIdx < 0 && !d.loading && d.errMsg == "" && len(d.items) > 0
}

// HasBarFocus reports whether focus is either on the dot bar container or inside a child dot.
func (d *DotStrip) HasBarFocus() bool {
	return d.ContainerFocused() || d.HasFocus()
}

// Enter moves focus from the outer dot bar container into its first child dot.
// Returns false when already focused on a child (so Enter opens that dot) or when empty/unavailable.
func (d *DotStrip) Enter() bool {
	if d.loading || d.errMsg != "" || len(d.items) == 0 {
		d.ClearFocus()
		return false
	}
	if d.HasFocus() {
		return false
	}
	d.barFocused = true
	d.focusIdx = 0
	return true
}

// Leave steps focus out one level: child dot -> outer container (if entered via container) -> parent.
func (d *DotStrip) Leave() bool {
	if d.HasFocus() {
		d.focusIdx = -1
		return true
	}
	if d.ContainerFocused() {
		d.barFocused = false
		return true
	}
	return false
}

func (d *DotStrip) Step(delta int) bool {
	if d.loading || d.errMsg != "" || len(d.items) == 0 {
		d.ClearFocus()
		return false
	}
	if d.focusIdx < 0 {
		if delta > 0 {
			d.focusIdx = 0
		} else if delta < 0 {
			d.focusIdx = len(d.items) - 1
		}
	} else {
		d.focusIdx += delta
		if !d.HasFocus() {
			d.ClearFocus()
		}
	}
	return true
}

func (d *DotStrip) ClearFocus() {
	d.focusIdx = -1
	d.barFocused = false
}
func (d *DotStrip) HasFocus() bool {
	return d.focusIdx >= 0 && d.focusIdx < len(d.items) && !d.loading && d.errMsg == ""
}
func (d *DotStrip) FocusIndex() int { return d.focusIdx }
func (d *DotStrip) Focused() (domain.DotSpec, bool) {
	if !d.HasFocus() {
		return domain.DotSpec{}, false
	}
	return d.items[d.focusIdx], true
}
func (d *DotStrip) Count() int              { return len(d.items) }
func (d *DotStrip) Items() []domain.DotSpec { return slices.Clone(d.items) }
func (d *DotStrip) Owner() domain.Ref       { return d.owner }
func (d *DotStrip) IsLoading() bool         { return d.loading }
func (d *DotStrip) Error() string           { return d.errMsg }
func (d *DotStrip) Summary() string {
	if dot, ok := d.Focused(); ok {
		return fmt.Sprintf("DOT %d/%d · %s · %s", d.focusIdx+1, len(d.items), dot.Kind, dot.Label)
	}
	if d.ContainerFocused() {
		return page.JoinHints(fmt.Sprintf("DOTS (%d)", len(d.items)), page.Hint("browse", "enter"), page.Hint("leave", "esc"))
	}
	return ""
}

func (u *uiState) dotSetting(id string) string {
	s, _ := u.setting(id)
	return s.StringProp("value")
}
func (u *uiState) dotStyle() domain.DotStyle {
	return domain.ParseDotStyle(u.dotSetting("ui.dot_style"))
}
func (u *uiState) dotLayout() dotorder.Layout {
	return dotorder.ParseLayout(u.dotSetting("ui.dot_layout"))
}
func (u *uiState) dotOrder() dotorder.Order {
	return dotorder.ParseOrder(u.dotSetting("ui.dot_order"))
}
func (u *uiState) dotProps() []string { return domain.ParseDotProps(u.dotSetting("ui.dot_props")) }
func (u *uiState) dotMax() int        { return min(24, max(1, u.settingInt("ui.dot_max", 8))) }
func (u *uiState) dotsCacheMaxEntries() int {
	return max(1, u.settingInt(dotsCacheMaxEntriesSetting, defaultDotsCacheMaxEntries))
}
func (u *uiState) dotNounGlyphsEnabled() bool {
	return u.settingBool("ui.dot_noun_glyphs", true)
}
func (u *uiState) dotPillBlocksEnabled() bool {
	return u.settingBool("ui.dot_pill_blocks", false)
}

func (u *uiState) dotExcludedKinds() map[string]bool {
	return parseDotExcludedKinds(u.dotSetting("ui.dot_excluded_kinds"))
}

// parseDotExcludedKinds splits a comma/whitespace list of excluded noun kinds into a lowercase set.
func parseDotExcludedKinds(raw string) map[string]bool {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(parts) == 0 {
		return nil
	}
	out := make(map[string]bool, len(parts))
	for _, p := range parts {
		if k := strings.ToLower(strings.TrimSpace(p)); k != "" {
			out[k] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toggleDotExcludedKind adds or removes kind in a comma-separated ui.dot_excluded_kinds value.
func toggleDotExcludedKind(raw, kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		return strings.TrimSpace(raw)
	}
	var kept []string
	seen := map[string]bool{}
	removed := false
	for _, p := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		k := strings.ToLower(strings.TrimSpace(p))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if k == kind {
			removed = true
			continue
		}
		kept = append(kept, k)
	}
	if !removed {
		kept = append(kept, kind)
	}
	return strings.Join(kept, ",")
}

// dotActiveStateColor keeps status color overrides only when a linked record conveys
// active, alert, unread, or completion state beyond a plain static link; otherwise the
// dot renders in its noun schema's glyph and color.
func dotActiveStateColor(spec domain.DotSpec, rec domain.Record) string {
	if rec.Kind == "summary_report" && !rec.BoolProp("read") {
		return "needs_input"
	}
	st := strings.ToLower(strings.TrimSpace(spec.Status))
	switch st {
	case "open", "running", "working", "needs_input", "in_progress", "review", "blocked", "failed", "failing", "exited", "queued":
		return spec.Status
	case "done":
		if strings.ToLower(strings.TrimSpace(spec.Kind)) == "task" {
			return spec.Status
		}
	}
	return ""
}

func applyDotNounGlyphStyle(spec domain.DotSpec, rec domain.Record, enabled bool) domain.DotSpec {
	if !enabled {
		return spec
	}
	spec.Status = dotActiveStateColor(spec, rec)
	return spec
}

func (a *App) liveRecord(ref domain.Ref) (domain.Record, bool) {
	if sub, ok := a.liveSubagent(ref); ok {
		return subline.Record(sub), true
	}
	if ref.Kind == "pane" {
		if p, ok := a.livePane(ref.ID); ok && p.Alive {
			return a.mail.livePaneRecord(p), true
		}
	}
	return domain.Record{}, false
}

func (a *App) lookupDot(ref domain.Ref) (domain.Record, bool) {
	if rec, ok := a.liveRecord(ref); ok {
		return rec, true
	}
	return a.ui.loaded(ref)
}

func (a *App) livePanesSig() string {
	if a.mux == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range a.mux.List() {
		if !p.Alive {
			continue
		}
		fmt.Fprintln(&b, p.ID, p.TaskID, p.Title, p.Status)
	}
	return b.String()
}

func (a *App) rawLinks(rec domain.Record) []view.Link {
	rels := slices.Clip(a.reads.links(rec.Ref()))
	// A newly spawned pane may not have been persisted yet.
	if a.mux != nil && rec.Kind == "task" {
		for _, p := range a.mux.List() {
			if p.Alive && p.TaskID == rec.ID {
				rels = append(rels, domain.Relation{From: rec.Ref(), Edge: "taskId", To: domain.Ref{Kind: "pane", ID: p.ID}})
			}
		}
	}
	rels = append(rels, a.mentions(rec)...)
	specs := domain.BuildDotSpecs(rec, a.ui.dotProps(), rels, a.lookupDot, func(kind string) (domain.NounSchema, bool) {
		for _, sc := range a.ui.cachedSchemas() {
			if sc.Kind == kind {
				return sc, true
			}
		}
		return domain.NounSchema{}, false
	})
	excluded := a.ui.dotExcludedKinds()
	nounGlyphs := a.ui.dotNounGlyphsEnabled()
	out := make([]view.Link, 0, len(specs))
	for _, sp := range specs {
		if excluded[strings.ToLower(strings.TrimSpace(sp.Kind))] {
			continue
		}
		target, _ := a.lookupDot(sp.Ref)
		live := false
		if sp.Kind == "pane" {
			if p, ok := a.livePane(sp.Ref.ID); ok && p.Alive {
				live = true
			}
		}
		sp = applyDotNounGlyphStyle(sp, target, nounGlyphs)
		out = append(out, view.Link{Spec: sp, Record: target, Live: live})
	}
	out = append(out, a.subagentLinks(rec, excluded)...)
	return out
}

func (a *App) dotsForRecord(rec domain.Record) []domain.DotSpec {
	if rec.Kind == "" || rec.ID == "" {
		return nil
	}
	now, ref := a.lib.dataVersion(), rec.Ref()
	a.dotCache.look(a.dotLook())
	had, ok := a.dotCache.of(ref)
	if ok && had.trueAt(now) {
		return had.shown()
	}
	maxEntries := a.ui.dotsCacheMaxEntries()
	links := a.reads.links(ref)
	if ok && had.fits(links, a.ui.nounVersion) {
		return a.dotCache.keepBounded(ref, had.stillAt(now), maxEntries)
	}
	got, viewID := a.dotCache.bind(a.ui.nounVersion("view", "noun"), newPageSnapshot(a), rec)
	dotorder.Sort(got, rec, a.ui.schemaFor(rec.Kind), a.ui.dotProps(), a.ui.dotOrder())
	nouns := a.dotNouns(rec, links, viewID)
	return a.dotCache.keepBounded(ref, keptDots{at: now, version: a.ui.nounVersion(nouns...), nouns: nouns, links: links, dots: dotorder.Coalesce(got)}, maxEntries)
}

// dotLook is what the dots of every record depend on.
func (a *App) dotLook() string {
	return fmt.Sprint(a.ui.nounVersion("view", "noun"), " ", a.dotSettings.Stamp(newPageSnapshot(a), "ui.dot_*", subline.SlotSetting, refPillsSetting, refLinkKindsSetting), " ", a.livePanesSig(), " ", a.subagentsByPane().Version())
}

func (a *App) syncFocusedDots() {
	rec, ok := a.focusedRecord()
	a.shareFocus(rec)
	switch {
	case a.ui.loadError() != "":
		a.dots.SetError(rec.Ref(), a.ui.loadError())
	case ok:
		a.dots.Sync(rec.Ref(), a.focusDots(rec))
	default:
		a.dots.Sync(domain.Ref{}, nil)
	}
	if a.ui.dotStyle() == domain.DotStyleOff {
		a.dots.ClearFocus()
	}
}

func (a *App) openDotTarget(ref domain.Ref) error {
	a.dots.ClearFocus()
	if sub, ok := a.liveSubagent(ref); ok {
		return a.activateSubagent(sub)
	}
	rec, err := a.stored(context.Background(), ref)
	if err != nil {
		// A live dot can precede its first save. Never revive a deleted record from the page cache.
		live, ok := a.liveRecord(ref)
		if !errors.Is(err, store.ErrNotFound) || !ok {
			return fmt.Errorf("target %s no longer exists: %w", ref, err)
		}
		rec = live
	}
	a.ui.leaveAbout()
	a.openHome(rec)
	return nil
}

func (a *App) dotActionTarget() (domain.Record, bool) {
	dot, ok := a.dots.Focused()
	if !ok {
		return domain.Record{}, false
	}
	return a.lookupDot(dot.Ref)
}

// dotStrip is a record's dots and how to draw them. Only the selected record's strip can hold
// the dot focus.
func (a *App) dotStrip(rec domain.Record, isSelected bool) ([]domain.DotSpec, render.DotRenderOptions) {
	dots, opts, _ := a.dotStripWithContainer(rec, isSelected)
	return dots, opts
}

func (a *App) dotStripWithContainer(rec domain.Record, isSelected bool) ([]domain.DotSpec, render.DotRenderOptions, bool) {
	opts := render.DotRenderOptions{
		Style:      a.ui.dotStyle(),
		ByType:     a.ui.dotLayout() == dotorder.ByType,
		PillBlocks: a.ui.dotPillBlocksEnabled(),
		MaxDots:    a.ui.dotMax(),
		FocusIdx:   -1,
		ErrMsg:     a.ui.loadError(),
	}
	strip := a.dots
	if !isSelected || strip.Owner() != rec.Ref() {
		opts.ErrMsg = a.ui.loadError()
		return a.dotsForRecord(rec), opts, false
	}
	items := strip.Items()
	// Subagents with a line of their own are the first that the focus steps through, and are
	// not in the strip.
	lead := 0
	if subline.Lined(a.ui.subagentSlot()) {
		for lead < len(items) && items[lead].Kind == "subagent" {
			lead++
		}
	}
	opts.FocusIdx = max(-1, strip.FocusIndex()-lead)
	opts.Loading = strip.IsLoading()
	opts.ErrMsg = strip.Error()
	return items[lead:], opts, strip.ContainerFocused()
}

func (a *App) drawRecordDotStrip(x, y, maxW, maxRows int, rec domain.Record, isSelected bool, rowBG vt.Color, pal render.Palette, emptyHint string) int {
	dots, opts, containerFocused := a.dotStripWithContainer(rec, isSelected)
	opts.RowBG, opts.EmptyHint = rowBG, emptyHint
	if containerFocused {
		return dotstrip.DrawBar(a.screen, x, y, maxW, maxRows, dots, pal, opts)
	}
	return dotstrip.Draw(a.screen, x, y, maxW, maxRows, dots, pal, opts)
}

func (a *App) focusedDot() (domain.DotSpec, bool) { return a.dots.Focused() }

func (a *App) drawDotDetail(x, y, maxW int, rowBG vt.Color, pal render.Palette) int {
	dot, ok := a.focusedDot()
	if !ok {
		return x
	}
	return render.DrawDotDetail(a.screen, x, y, maxW, dot, pal, rowBG)
}
