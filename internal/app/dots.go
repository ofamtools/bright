package app

import (
	"context"
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/page/agents"
	"bright/internal/render"
	"bright/internal/vt"
)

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

func (a *App) dotsForRecord(rec domain.Record) []domain.DotSpec {
	rels := slices.Clip(a.ui.cache.dotRels)
	// A newly spawned pane may not have been persisted yet.
	if a.mux != nil && rec.Kind == "task" {
		for _, p := range a.mux.List() {
			if p.Alive && p.TaskID == rec.ID {
				rels = append(rels, domain.Relation{From: rec.Ref(), Edge: "taskId", To: domain.Ref{Kind: "pane", ID: p.ID}})
			}
		}
	}
	return domain.BuildDotSpecs(rec, a.dotProps(), rels, a.lookupDot, func(kind string) (domain.NounSchema, bool) {
		for _, sc := range a.ui.cache.schemas {
			if sc.Kind == kind {
				return sc, true
			}
		}
		return domain.NounSchema{}, false
	})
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
