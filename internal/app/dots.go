package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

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

func (c *dotViewCache) dots(epoch int64, panes string, src view.Source, rec domain.Record) []domain.DotSpec {
	c.sync(epoch, panes)
	ref := rec.Ref()
	if got, ok := c.byRef[ref]; ok {
		return got
	}
	b := c.views.For(epoch, src, rec, "dots", "", domain.Facts{})
	got := b.Dots()
	c.byRef[ref] = got
	return got
}

// DotStrip owns a snapshot of one record's links and its local focus.
type DotStrip struct {
	owner    domain.Ref
	items    []domain.DotSpec
	focusIdx int
	loading  bool
	errMsg   string
}

func NewDotStrip() *DotStrip { return &DotStrip{focusIdx: -1} }

func (d *DotStrip) Sync(owner domain.Ref, items []domain.DotSpec) {
	if owner != d.owner {
		d.ClearFocus()
	}
	d.owner = owner
	d.items = append(d.items[:0], items...)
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

func (d *DotStrip) ClearFocus() { d.focusIdx = -1 }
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
	dot, ok := d.Focused()
	if !ok {
		return ""
	}
	return fmt.Sprintf("DOT %d/%d · %s · %s", d.focusIdx+1, len(d.items), dot.Kind, dot.Label)
}

func (a *App) dotSetting(id string) string {
	for _, s := range a.ui.cache.settings {
		if s.ID == id {
			return s.StringProp("value")
		}
	}
	return ""
}
func (a *App) dotStyle() domain.DotStyle { return domain.ParseDotStyle(a.dotSetting("ui.dot_style")) }
func (a *App) dotProps() []string        { return domain.ParseDotProps(a.dotSetting("ui.dot_props")) }
func (a *App) dotMax() int               { return min(24, max(1, a.settingInt("ui.dot_max", 8))) }

func (a *App) lookupDot(ref domain.Ref) (domain.Record, bool) {
	if a.mux != nil && ref.Kind == "pane" {
		if p, ok := a.mux.Get(ref.ID); ok && p.Alive {
			return a.livePaneRecord(p), true
		}
	}
	rec, ok := a.ui.cache.dotRecords[ref]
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
	rels := slices.Clip(a.ui.cache.dotRels)
	// A newly spawned pane may not have been persisted yet.
	if a.mux != nil && rec.Kind == "task" {
		for _, p := range a.mux.List() {
			if p.Alive && p.TaskID == rec.ID {
				rels = append(rels, domain.Relation{From: rec.Ref(), Edge: "taskId", To: domain.Ref{Kind: "pane", ID: p.ID}})
			}
		}
	}
	specs := domain.BuildDotSpecs(rec, a.dotProps(), rels, a.lookupDot, func(kind string) (domain.NounSchema, bool) {
		for _, sc := range a.ui.cache.schemas {
			if sc.Kind == kind {
				return sc, true
			}
		}
		return domain.NounSchema{}, false
	})
	out := make([]view.Link, 0, len(specs))
	for _, sp := range specs {
		target, _ := a.lookupDot(sp.Ref)
		live := false
		if a.mux != nil && sp.Kind == "pane" {
			if p, ok := a.mux.Get(sp.Ref.ID); ok && p.Alive {
				live = true
			}
		}
		out = append(out, view.Link{Spec: sp, Record: target, Live: live})
	}
	return out
}

func (a *App) dotsForRecord(rec domain.Record) []domain.DotSpec {
	if rec.Kind == "" || rec.ID == "" {
		return nil
	}
	return a.dotCache.dots(a.dataVersion(), a.livePanesSig(), newPageSnapshot(a), rec)
}

func (a *App) syncFocusedDots() {
	rec, ok := a.focusedRecord()
	switch {
	case a.ui.cache.dotLoadErr != "":
		a.ui.dots.SetError(rec.Ref(), a.ui.cache.dotLoadErr)
	case ok:
		a.ui.dots.Sync(rec.Ref(), a.dotsForRecord(rec))
	default:
		a.ui.dots.Sync(domain.Ref{}, nil)
	}
	if a.dotStyle() == domain.DotStyleOff {
		a.ui.dots.ClearFocus()
	}
}

func (a *App) openDotTarget(ref domain.Ref) error {
	a.ui.dots.ClearFocus()
	if a.mux != nil && ref.Kind == "pane" {
		if p, ok := a.mux.Get(ref.ID); ok && p.Alive {
			if a.agentsFacts().Extra["workspace"] != p.TaskID {
				a.tell(pageAgents, agents.Workspace(""))
			}
			if slices.ContainsFunc(a.visibleWorkspacePanes(), func(p mux.PaneInfo) bool { return p.ID == ref.ID }) {
				a.openHostedPage(pageAgents, agents.Jump(ref.ID))
				a.setStatus("Opened pane "+p.Title, false)
				return nil
			}
		}
	}
	rec, err := a.store.Get(context.Background(), ref)
	if err != nil {
		return fmt.Errorf("target %s no longer exists: %w", ref, err)
	}
	if ref.Kind == "question" {
		a.openQuestionsPageFor(rec)
	} else {
		a.openRecordShow(ref)
	}
	return nil
}

func (a *App) dotActionTarget() (domain.Record, bool) {
	dot, ok := a.ui.dots.Focused()
	if !ok {
		return domain.Record{}, false
	}
	return a.lookupDot(dot.Ref)
}

// dotStrip is a record's dots and how to draw them. Only the selected record's strip can hold
// the dot focus.
func (a *App) dotStrip(rec domain.Record, isSelected bool) ([]domain.DotSpec, render.DotRenderOptions) {
	opts := render.DotRenderOptions{Style: a.dotStyle(), MaxDots: a.dotMax(), FocusIdx: -1, ErrMsg: a.ui.cache.dotLoadErr}
	strip := a.ui.dots
	if !isSelected || strip.Owner() != rec.Ref() {
		opts.ErrMsg = a.ui.cache.dotLoadErr
		return a.dotsForRecord(rec), opts
	}
	opts.FocusIdx = strip.FocusIndex()
	opts.Loading = strip.IsLoading()
	opts.ErrMsg = strip.Error()
	return strip.Items(), opts
}

func (a *App) drawRecordDotStrip(x, y, maxW int, rec domain.Record, isSelected bool, rowBG vt.Color, pal render.Palette, emptyHint string) int {
	dots, opts := a.dotStrip(rec, isSelected)
	opts.RowBG, opts.EmptyHint = rowBG, emptyHint
	return render.DrawDotStrip(a.screen, x, y, maxW, dots, pal, opts)
}

func (a *App) focusedDot() (domain.DotSpec, bool) { return a.ui.dots.Focused() }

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
		a.ui.dots.ClearFocus()
		return
	}
	a.ui.dots.Step(delta)
}

// inlineDotRows reserves space only for visible neighborhoods. The focused
// record already has a synchronized strip, shared with the inspector.
func (a *App) inlineDotRows(rec domain.Record) int {
	if a.dotStyle() == domain.DotStyleOff || a.ui.cache.dotLoadErr != "" {
		return 0
	}
	if rec.Ref() == a.ui.dots.Owner() {
		if a.ui.dots.HasFocus() {
			return 2
		}
		if a.ui.dots.Count() == 0 && !a.ui.dots.IsLoading() {
			return 0
		}
	} else if len(a.dotsForRecord(rec)) == 0 {
		return 0
	}
	return 1
}

func (a *App) drawInlineDots(x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette) {
	if rows == 0 {
		return
	}
	a.drawRecordDotStrip(x, y, w, rec, rec.Ref() == a.ui.dots.Owner(), bg, pal, "")
	if rows == 2 {
		a.drawDotDetail(x, y+1, w, bg, pal)
	}
}
