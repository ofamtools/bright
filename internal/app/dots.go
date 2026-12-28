package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/page/agents"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

// dotViewCache keeps bound dot strips per record until the store epoch or live panes change.
type dotViewCache struct {
	epoch  int64
	panes  string
	loaded bool
	views  view.Cache
	byRef  map[domain.Ref][]domain.DotSpec
}

func (c *dotViewCache) sync(epoch int64, panes string) {
	if c.loaded && c.epoch == epoch && c.panes == panes {
		return
	}
	c.epoch, c.panes, c.loaded = epoch, panes, true
	c.byRef = map[domain.Ref][]domain.DotSpec{}
}

func (c *dotViewCache) dots(epoch int64, panes string, src view.Source, rec domain.Record, ownerSchema domain.NounSchema, propNames []string, order domain.DotOrder) []domain.DotSpec {
	c.sync(epoch, panes)
	ref := rec.Ref()
	if got, ok := c.byRef[ref]; ok {
		return got
	}
	b := c.views.For(epoch, src, rec, "dots", "", domain.Facts{})
	got := slices.Clone(b.Dots())
	pinned := domain.CountLeadingPropertyDots(rec, ownerSchema, propNames, got)
	domain.OrderDotSpecs(got, pinned, order)
	got = domain.CoalesceDotKinds(got)
	c.byRef[ref] = got
	return got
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
		return fmt.Sprintf("DOTS (%d) · enter browse · esc leave", len(d.items))
	}
	return ""
}

func (u *uiState) dotSetting(id string) string {
	for _, s := range u.listOf(settingsKey) {
		if s.ID == id {
			return s.StringProp("value")
		}
	}
	return ""
}
func (u *uiState) dotStyle() domain.DotStyle {
	return domain.ParseDotStyle(u.dotSetting("ui.dot_style"))
}
func (u *uiState) dotLayout() domain.DotLayout {
	return domain.ParseDotLayout(u.dotSetting("ui.dot_layout"))
}
func (u *uiState) dotOrder() domain.DotOrder {
	return domain.ParseDotOrder(u.dotSetting("ui.dot_order"))
}
func (u *uiState) dotProps() []string { return domain.ParseDotProps(u.dotSetting("ui.dot_props")) }
func (u *uiState) dotMax() int        { return min(24, max(1, u.settingInt("ui.dot_max", 8))) }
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

func (a *App) lookupDot(ref domain.Ref) (domain.Record, bool) {
	if a.mux != nil && ref.Kind == "pane" {
		if p, ok := a.mux.Get(ref.ID); ok && p.Alive {
			return a.mail.livePaneRecord(p), true
		}
	}
	rec, ok := a.ui.loaded(ref)
	return rec, ok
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
	rels := slices.Clip(a.ui.relations(""))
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
		if a.mux != nil && sp.Kind == "pane" {
			if p, ok := a.mux.Get(sp.Ref.ID); ok && p.Alive {
				live = true
			}
		}
		sp = applyDotNounGlyphStyle(sp, target, nounGlyphs)
		out = append(out, view.Link{Spec: sp, Record: target, Live: live})
	}
	return out
}

func (a *App) dotsForRecord(rec domain.Record) []domain.DotSpec {
	if rec.Kind == "" || rec.ID == "" {
		return nil
	}
	var ownerSchema domain.NounSchema
	for _, sc := range a.ui.cachedSchemas() {
		if sc.Kind == rec.Kind {
			ownerSchema = sc
			break
		}
	}
	return a.dotCache.dots(a.lib.dataVersion(), a.livePanesSig(), newPageSnapshot(a), rec, ownerSchema, a.ui.dotProps(), a.ui.dotOrder())
}

func (a *App) syncFocusedDots() {
	rec, ok := a.focusedRecord()
	a.shareFocus(rec)
	switch {
	case a.ui.loadError() != "":
		a.dots.SetError(rec.Ref(), a.ui.loadError())
	case ok:
		a.dots.Sync(rec.Ref(), a.dotsForRecord(rec))
	default:
		a.dots.Sync(domain.Ref{}, nil)
	}
	if a.ui.dotStyle() == domain.DotStyleOff {
		a.dots.ClearFocus()
	}
}

func (a *App) openDotTarget(ref domain.Ref) error {
	a.dots.ClearFocus()
	if a.mux != nil && ref.Kind == "pane" {
		if p, ok := a.mux.Get(ref.ID); ok && p.Alive {
			if a.agentsFacts().Extra["workspace"] != p.TaskID {
				a.tell(pageAgents, agents.Workspace(""))
			}
			if slices.ContainsFunc(a.visibleWorkspacePanes(), func(p mux.PaneInfo) bool { return p.ID == ref.ID }) {
				a.openHostedPage(pageAgents, agents.Jump(ref.ID))
				a.ui.setStatus("Opened pane "+p.Title, false)
				return nil
			}
		}
	}
	rec, err := a.store.Get(context.Background(), ref)
	if err != nil {
		return fmt.Errorf("target %s no longer exists: %w", ref, err)
	}
	a.openShowPage(rec)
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
		Layout:     a.ui.dotLayout(),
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
	opts.FocusIdx = strip.FocusIndex()
	opts.Loading = strip.IsLoading()
	opts.ErrMsg = strip.Error()
	return strip.Items(), opts, strip.ContainerFocused()
}

func (a *App) drawRecordDotStripBlock(x, y, maxW, maxRows int, rec domain.Record, isSelected bool, rowBG vt.Color, pal render.Palette, emptyHint string) int {
	dots, opts, containerFocused := a.dotStripWithContainer(rec, isSelected)
	opts.RowBG, opts.EmptyHint = rowBG, emptyHint
	rows := render.DotStripRows(dots, opts)
	if opts.ErrMsg != "" || opts.Loading || (len(dots) == 0 && emptyHint != "") {
		rows = 1
	}
	rows = min(maxRows, rows)
	if rows <= 0 {
		return 0
	}
	if containerFocused {
		opts.RowBG = pal.FocusBg
		for dy := range rows {
			a.screen.FillRect(render.Rect{X: x, Y: y + dy, W: maxW, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
			if x > 0 {
				a.screen.SetCell(x-1, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
			}
		}
	}
	if opts.Layout == domain.DotLayoutByType && rows > 1 {
		drawn := render.DrawDotStripLines(a.screen, x, y, maxW, rows, dots, pal, opts)
		if containerFocused {
			const hint = "enter browse · esc leave"
			if maxW > len(hint)+14 {
				a.screen.DrawTruncated(x+maxW-len(hint), y, len(hint), hint, pal.Focus, pal.FocusBg, vt.AttrBold)
			}
		}
		return drawn
	}
	endX := render.DrawDotStrip(a.screen, x, y, maxW, dots, pal, opts)
	if containerFocused && endX+2 < x+maxW {
		a.screen.DrawTruncated(endX+2, y, x+maxW-(endX+2), "enter browse · esc leave", pal.Focus, pal.FocusBg, vt.AttrBold)
	}
	return 1
}

func (a *App) drawRecordDotStrip(x, y, maxW int, rec domain.Record, isSelected bool, rowBG vt.Color, pal render.Palette, emptyHint string) int {
	dots, opts, containerFocused := a.dotStripWithContainer(rec, isSelected)
	opts.RowBG, opts.EmptyHint = rowBG, emptyHint
	opts.Layout = domain.DotLayoutLine
	if containerFocused {
		opts.RowBG = pal.FocusBg
		a.screen.FillRect(render.Rect{X: x, Y: y, W: maxW, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		if x > 0 {
			a.screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
		}
	}
	endX := render.DrawDotStrip(a.screen, x, y, maxW, dots, pal, opts)
	if containerFocused && endX+2 < x+maxW {
		endX = a.screen.DrawTruncated(endX+2, y, x+maxW-(endX+2), "enter browse · esc leave", pal.Focus, pal.FocusBg, vt.AttrBold)
	}
	return endX
}

func (a *App) focusedDot() (domain.DotSpec, bool) { return a.dots.Focused() }

func (a *App) drawDotDetail(x, y, maxW int, rowBG vt.Color, pal render.Palette) int {
	dot, ok := a.focusedDot()
	if !ok {
		return x
	}
	return render.DrawDotDetail(a.screen, x, y, maxW, dot, pal, rowBG)
}

// stepDots moves the dot focus. A zero delta clears it.
func (a *App) stepDots(delta int) {
	if delta == 0 {
		a.dots.ClearFocus()
		return
	}
	a.dots.Step(delta)
}
