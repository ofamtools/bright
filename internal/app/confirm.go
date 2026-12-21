package app

import (
	"context"
	"fmt"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"
)

// confirmOrRunAction gates every destructive catalog action behind the single
// reusable modal confirmation dialog unless the user opts out via `ui.confirm_destructive`.
func (a *App) confirmOrRunAction(actionID string, args map[string]any) {
	if sp, ok := a.catalog.Get(actionID); ok && sp.Destructive && a.settingBool("ui.confirm_destructive", true) {
		a.openConfirmForAction(sp, args)
		return
	}
	a.runAction(actionID, args)
}

func (a *App) openConfirmForAction(sp catalog.ActionSpec, args map[string]any) {
	targetKind, targetID := a.confirmTargetRef(sp, args)
	targetLabel, targetMeta, targetIcon, targetColor := a.describeConfirmTarget(targetKind, targetID)

	title := "Confirm " + sp.Title
	badge := "CONFIRM"
	confirmLabel := sp.Title
	if sp.ShortLabel != "" {
		confirmLabel = strings.ToUpper(sp.ShortLabel[:1]) + sp.ShortLabel[1:]
	}
	body := sp.Description
	hardDanger := false

	switch sp.ID {
	case "record.delete":
		permanent := formFieldBool(args["permanent"])
		if permanent {
			title = "Confirm Permanent Delete"
			badge = "DANGER"
			confirmLabel = "Delete Permanently"
			body = "Permanently delete this record and its relations from the store? (Undoable with u until the database is reset.)"
			hardDanger = true
		} else {
			title = "Confirm Archive"
			badge = "ARCHIVE"
			confirmLabel = "Archive"
			if targetKind == "pane" {
				body = "Archive this pane and close its live PTY? The pane record, turns, and relations stay preserved in the archive (press u to undo)."
			} else {
				body = "Archive this record? It will be hidden from active views while preserving all properties and relations. Press u to undo or restore it anytime."
			}
		}
	case "pane.stop":
		title = "Confirm Stop Pane"
		badge = "STOP PANE"
		confirmLabel = "Stop Pane"
		body = "Terminate the running PTY process in this pane? The pane record, turns, and relations stay preserved."
		hardDanger = true
	case "pipeline.cancel":
		title = "Confirm Cancel Pipeline Run"
		badge = "CANCEL RUN"
		confirmLabel = "Cancel Run"
		body = "Stop the active stage pane and cancel this pipeline run?"
		hardDanger = true
	case "worktree.cleanup":
		title = "Confirm Worktree Cleanup"
		badge = "CLEANUP"
		confirmLabel = "Clean Up Worktree"
		body = "Remove this git worktree and its branch from disk?"
		hardDanger = true
	}

	argsCopy := map[string]any{}
	for k, v := range args {
		argsCopy[k] = v
	}

	a.ui.overlay = overlayConfirm
	a.ui.overlayInsert = false
	a.ui.confirm = &confirmDialog{
		title:        title,
		badge:        badge,
		targetLabel:  targetLabel,
		targetMeta:   targetMeta,
		targetIcon:   targetIcon,
		targetColor:  targetColor,
		body:         body,
		confirmLabel: confirmLabel,
		cancelLabel:  "Cancel",
		hardDanger:   hardDanger,
		selected:     0, // Cancel is selected by default so accidental double-Enter is always safe.
		onConfirm: func() {
			a.runAction(sp.ID, argsCopy)
		},
	}
}

func (a *App) confirmTargetRef(sp catalog.ActionSpec, args map[string]any) (string, string) {
	kind := domain.FormatValue(args["kind"])
	id := domain.FormatValue(args["id"])
	if id == "" {
		if runID := domain.FormatValue(args["runId"]); runID != "" {
			kind = "run"
			id = runID
		}
	}
	if kind == "" {
		switch sp.Noun {
		case "pane", "worktree", "pipeline", "task", "step", "run":
			kind = sp.Noun
		}
	}
	if id == "" {
		if rec, ok := a.focusedRecord(); ok {
			if kind == "" {
				kind = rec.Kind
			}
			id = rec.ID
		}
	}
	return kind, id
}

func (a *App) describeConfirmTarget(kind, id string) (label, meta, icon, color string) {
	icon = "◆"
	color = "amber"
	if kind != "" {
		for _, sc := range a.ui.cache.schemas {
			if sc.Kind == kind {
				if sc.Icon != "" {
					icon = sc.Icon
				}
				if sc.Color != "" {
					color = sc.Color
				}
				break
			}
		}
	}
	if kind != "" && id != "" {
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: kind, ID: id}); err == nil {
			prop := a.schemaFor(kind).EffectiveLabelProp()
			label = recordLabel(rec, prop)
			meta = kind
			if st := rec.StringProp("status"); st != "" {
				meta += " · " + st
			} else if st := rec.StringProp("runStatus"); st != "" {
				meta += " · " + st
			}
			return label, meta, icon, color
		}
		if kind == "pane" && a.mux != nil {
			if p, ok := a.mux.Get(id); ok {
				label = p.Title
				if label == "" {
					label = "Live Pane"
				}
				meta = "pane · " + p.Status
				return label, meta, icon, color
			}
		}
	}
	if rec, ok := a.focusedRecord(); ok {
		prop := a.schemaFor(rec.Kind).EffectiveLabelProp()
		label = recordLabel(rec, prop)
		meta = rec.Kind
		if st := rec.StringProp("status"); st != "" {
			meta += " · " + st
		} else if st := rec.StringProp("runStatus"); st != "" {
			meta += " · " + st
		}
		return label, meta, icon, color
	}
	if kind != "" {
		return kind, kind, icon, color
	}
	return "Selected item", "", icon, color
}

func (a *App) openRestorePicker() {
	recs, err := a.store.List(context.Background(), domain.Query{
		IncludeArchived: true,
		Filters:         map[string]string{"archived": "true"},
	})
	if err != nil {
		a.setStatus(err.Error(), true)
		return
	}
	if len(recs) == 0 {
		a.setStatus("No archived records to restore", false)
		return
	}
	items := make([]pickerItem, 0, len(recs))
	for _, rec := range recs {
		prop := a.schemaFor(rec.Kind).EffectiveLabelProp()
		detail := rec.StringProp("archivedAt")
		if detail != "" {
			detail = "archived " + detail
		}
		_, _, col := a.nounStyle(rec.Kind, a.ui.cache.palette)
		items = append(items, pickerItem{
			id:     rec.Kind + "\x00" + rec.ID,
			label:  recordLabel(rec, prop),
			badge:  rec.Kind,
			detail: detail,
			color:  col,
		})
	}
	a.openPicker("Restore Archived Record", "Fuzzy search archived records (Enter to restore)", items, func(chosen pickerItem) {
		kind, id, ok := strings.Cut(chosen.id, "\x00")
		if !ok || kind == "" || id == "" {
			return
		}
		a.runAction("record.restore", map[string]any{"kind": kind, "id": id})
	})
}

func (a *App) drawConfirmOverlay(box render.Rect, pal render.Palette) {
	c := a.ui.confirm
	if c == nil {
		return
	}
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	badgeBG := pal.Amber
	if c.hardDanger {
		badgeBG = pal.Rose
	}
	tx := a.screen.DrawBadge(x, y, x+iw, c.badge, pal.Bg, badgeBG, true) + 2
	a.screen.DrawTruncated(tx, y, max(x+iw-tx, 8), c.title, pal.Text, pal.Surface, vt.AttrBold)
	y += 2

	// Target record strip
	a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 2}, ' ', pal.Text, pal.Bg, 0)
	tCol := pal.SemanticColor(c.targetColor)
	a.screen.DrawText(x+1, y, 2, c.targetIcon, tCol, pal.Bg, vt.AttrBold)
	a.screen.DrawTruncated(x+3, y, max(iw-4, 8), c.targetLabel, pal.Text, pal.Bg, vt.AttrBold)
	if c.targetMeta != "" {
		a.screen.DrawTruncated(x+3, y+1, max(iw-4, 8), c.targetMeta, pal.Muted, pal.Bg, 0)
	}
	y += 3

	// Wrapped explanation
	bodyLines := wrapMultiline(c.body, iw)
	maxBodyH := max(1, footerY-y-4)
	for i := 0; i < len(bodyLines) && i < maxBodyH; i++ {
		a.screen.DrawText(x, y, iw, bodyLines[i], pal.TextDim, pal.Surface, 0)
		y++
	}
	y++

	// Action buttons (Cancel selected by default; Confirm highlighted unmistakably when focused)
	if y < footerY-1 {
		a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y += 2
	}
	btnY := min(y, footerY-2)
	cancelLabel := fmt.Sprintf("  %s (n)  ", c.cancelLabel)
	confirmLabel := fmt.Sprintf("  %s (y)  ", c.confirmLabel)
	bx := x
	if c.selected == 0 {
		bx = a.screen.DrawBadge(bx, btnY, x+iw, "▸"+cancelLabel, pal.Bg, pal.Focus, true) + 3
		a.screen.DrawBadge(bx, btnY, x+iw, confirmLabel, pal.TextDim, pal.SurfaceHi, false)
	} else {
		confirmBG := pal.Amber
		if c.hardDanger {
			confirmBG = pal.Rose
		}
		bx = a.screen.DrawBadge(bx, btnY, x+iw, cancelLabel, pal.TextDim, pal.SurfaceHi, false) + 3
		a.screen.DrawBadge(bx, btnY, x+iw, "▸"+confirmLabel, pal.Bg, confirmBG, true)
	}

	a.screen.DrawTruncated(x, footerY, iw, "y confirm · n/esc cancel · h/l, j/k or tab switch · enter select", pal.Muted, pal.Surface, 0)
}

func (a *App) handleConfirmKey(k keymap.Key) {
	c := a.ui.confirm
	if c == nil {
		a.ui.overlay = overlayNone
		return
	}
	switch k.Name {
	case "y", "Y":
		fn := c.onConfirm
		a.ui.overlay = overlayNone
		a.ui.confirm = nil
		if fn != nil {
			fn()
		}
	case "n", "N", "esc", "q":
		a.ui.overlay = overlayNone
		a.ui.confirm = nil
		a.setStatus("Cancelled", false)
	case "tab", "backtab":
		c.selected = (c.selected + 1) % 2
	case "enter", "space":
		if c.selected == 1 {
			fn := c.onConfirm
			a.ui.overlay = overlayNone
			a.ui.confirm = nil
			if fn != nil {
				fn()
			}
		} else {
			a.ui.overlay = overlayNone
			a.ui.confirm = nil
			a.setStatus("Cancelled", false)
		}
	}
}
