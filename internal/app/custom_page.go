package app

import (
	"cmp"
	"context"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

func (a *App) customPagesList() []domain.Record {
	if a.store == nil {
		return nil
	}
	recs, err := a.store.List(context.Background(), domain.Query{Kind: "page", Limit: 500})
	if err != nil {
		return nil
	}
	showArchived := a.settingBool("ui.show_archived", false)
	out := make([]domain.Record, 0, len(recs))
	for _, r := range recs {
		if !showArchived && r.BoolProp("archived") {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := out[i].BoolProp("pinned"), out[j].BoolProp("pinned")
		if pi != pj {
			return pi
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func (a *App) openCustomPage(pageIDStr string) {
	if a.store == nil || strings.TrimSpace(pageIDStr) == "" {
		a.openCustomPagesPicker()
		return
	}
	rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: pageIDStr})
	if err != nil {
		a.setStatus("Custom page not found: "+pageIDStr, true)
		return
	}
	if rec.BoolProp("unread") {
		_, _ = a.store.SetProperty(context.Background(), rec.Ref(), "unread", false)
	}
	if shown, _ := a.hostedFacts(); a.ui.page != pageCustom || shown.Focused.ID != rec.ID {
		a.pushNavHistory()
	}
	a.ui.page = pageCustom
	a.tellShown(page.Show{Record: rec})
}

func (a *App) openCustomPagesPicker() {
	pages := a.customPagesList()
	items := make([]pickerItem, 0, len(pages)+1)
	for _, p := range pages {
		badge := cmp.Or(p.StringProp("pageKind"), "markdown")
		if p.BoolProp("pinned") {
			badge = "📌 " + badge
		} else if p.BoolProp("unread") {
			badge = "● " + badge
		}
		detail := strings.TrimSpace(p.StringProp("summary"))
		if detail == "" {
			if tid := p.StringProp("taskId"); tid != "" {
				detail = "◆ " + a.taskTitleByID(tid)
			} else {
				detail = p.ID
			}
		}
		items = append(items, pickerItem{
			id:     p.ID,
			label:  "▤ " + p.Title(),
			badge:  badge,
			detail: truncateTitle(detail, 48),
			color:  "violet",
		})
	}
	items = append(items, pickerItem{
		id:     "__new_page__",
		label:  "+ Create new custom page…",
		badge:  "new",
		detail: "Create a Markdown or JSON blocks page",
		color:  "emerald",
	})
	hint := "Choose a custom page (Enter open · ctrl+s/alt+n quick create)"
	if len(pages) == 0 {
		hint = "No custom pages yet · Enter to create one, or let agents publish via `bright page create`"
	}
	a.openPicker("Custom Pages (g v)", hint, items, func(it pickerItem) {
		if it.id == "__new_page__" {
			a.createForm("page")
			return
		}
		a.openCustomPage(it.id)
	})
	a.enablePickerCreate("page")
}
