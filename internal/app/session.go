package app

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/appstate"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-tui/value"
)

func (a *App) sessionFrame() appstate.Frame {
	w, h := a.screen.Size()
	return appstate.Frame{Now: a.frameTime(), Viewport: value.Size{W: w, H: h}, Page: string(a.ui.currentPage())}
}

// shareFocus tells the session what has the focus: the page, what is over it, and the record.
func (a *App) shareFocus(rec domain.Record) {
	path := appstate.FocusPath{value.NodeID(a.ui.currentPage())}
	if a.ui.hasOverlay() {
		path = append(path, value.NodeID(a.ui.currentOverlay()))
	} else if a.sideTabsFocused() {
		path = append(path, sideTabsPage)
	}
	var scope value.ScopeRef
	if rec.Kind != "" && rec.ID != "" {
		scope.Ref = value.Ref{Kind: rec.Kind, ID: rec.ID}
		path = append(path, value.NodeID(rec.Ref().String()))
	}
	a.ui.focusOn(path, scope)
}

func (u *uiState) focusOn(path appstate.FocusPath, scope value.ScopeRef) {
	// Both are refused only when they name a node or a record by half.
	_ = u.session.SetFocus(path)
	_ = u.session.SetScope(scope)
}

func (u *uiState) commit(ctx context.Context, summary string, ops ...value.Op) error {
	_, err := u.session.Mutate(ctx, appstate.CommitCommand{Actor: "owner", Summary: summary, Ops: ops})
	return err
}

// placeBeside puts a new record above or below the anchor, or last without one.
func placeBeside(siblings []domain.Record, rec domain.Record, anchor string, above bool) []domain.Record {
	at := slices.IndexFunc(siblings, func(r domain.Record) bool { return r.ID == anchor })
	switch {
	case at < 0:
		at = len(siblings)
	case !above:
		at++
	}
	return slices.Insert(siblings, at, rec)
}

// renumber saves the order of siblings. Those that have their number already are not written.
func (u *uiState) renumber(ctx context.Context, siblings []domain.Record) {
	ops := make([]value.Op, len(siblings))
	for i, rec := range siblings {
		ops[i] = value.OpPatch{Ref: value.Ref(rec.Ref()), Set: []value.Field{{Name: "order", Value: value.IntOf((i + 1) * 10)}}}
	}
	if err := u.commit(ctx, "Order", ops...); err != nil {
		u.setStatus(err.Error(), true)
	}
}

// showOverlays makes this what is open over the page, the top one last.
func (u *uiState) showOverlays(kinds ...overlayKind) {
	ctx, open := context.Background(), u.session.Snapshot().Overlays
	same := 0
	for same < min(len(open), len(kinds)) && open[same].View == string(kinds[same]) {
		same++
	}
	for range open[same:] {
		_, _ = u.session.Mutate(ctx, appstate.OverlayCommand{})
	}
	u.overlay = overlayNone
	for i, kind := range kinds {
		if u.overlay = kind; i >= same {
			_, _ = u.session.Mutate(ctx, appstate.OverlayCommand{Push: &appstate.OverlayEntry{View: string(kind), Scope: u.session.Scope()}})
		}
	}
}

// overlayUnder is the modal that a command list covers.
func (u *uiState) overlayUnder() overlayKind {
	if open := u.session.Snapshot().Overlays; len(open) > 1 {
		return overlayKind(open[len(open)-2].View)
	}
	return overlayNone
}

func (u *uiState) setOverlay(kind overlayKind) {
	under := u.overlayUnder()
	switch {
	case kind == overlayNone:
		u.showOverlays()
	case under == overlayNone || under == kind:
		u.showOverlays(kind)
	default:
		u.showOverlays(under, kind)
	}
}

// overlayRegion is the list of the palette, the actions or the help, whichever is open.
func (u *uiState) overlayRegion() value.RegionID { return value.RegionID("overlay." + u.overlay) }

func (u *uiState) overlayTop() int { return u.session.RegionState(u.overlayRegion()).Top }

func (u *uiState) scrollOverlay(top int) {
	_, _ = u.session.Mutate(context.Background(), appstate.RegionCommand{Region: u.overlayRegion(), Next: value.RegionState{Top: top}})
}
