package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/extpage"
	"ofam.dev/mabuchii/internal/page/picker"
)

func (l *library) customPagesList() []domain.Record {
	if l.store == nil {
		return nil
	}
	recs, err := l.store.List(context.Background(), domain.Query{Kind: "page", Limit: 500})
	if err != nil {
		return nil
	}
	showArchived := l.ui.settingBool("ui.show_archived", false)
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
	from := a.currentPageToken()
	rec, err := a.stored(context.Background(), domain.Ref{Kind: "page", ID: pageIDStr})
	if err != nil {
		a.ui.setStatus("Custom page not found: "+pageIDStr, true)
		return
	}
	if rec.BoolProp("unread") {
		a.pageTabs.opened(rec.ID)
		a.sawPage(rec.ID)
	}
	target := a.ui.pageFor(rec)
	if !a.ui.onPage(target) || a.openPageID() != rec.ID {
		a.pushNavHistory()
	}
	a.ui.standOn(target)
	a.tellShown(page.Show{Record: rec})
	a.recordPageSwitch(from, a.currentPageToken())
}

// pageFor is the page of Mabuchii that shows a page record: the host of its tool, or the reader.
func (u *uiState) pageFor(rec domain.Record) pageID {
	if extpage.HandlesKind(rec.StringProp("pageKind")) && u.settingBool(extpage.SettingEnabled, true) {
		return pageExtension
	}
	return pageCustom
}

func (a *App) leaveTool() { a.tell(pageExtension, page.Leave{}) }

// endTools ends the programs of all extension pages, also those that are kept warm.
func (a *App) endTools() {
	a.tell(pageExtension, page.Update{Value: extpage.EndTools{}}) // first: it waits until they are gone
	a.leaveTool()
}

func (a *App) openCustomPagesPicker() {
	pages := a.lib.customPagesList()
	slices.SortStableFunc(pages, func(x, y domain.Record) int { // what you have not opened first
		return cmp.Compare(domain.FormatValue(y.BoolProp("unread")), domain.FormatValue(x.BoolProp("unread")))
	})
	unread := 0
	items := make([]picker.Item, 0, len(pages)+1)
	for _, p := range pages {
		badge := cmp.Or(p.StringProp("pageKind"), "markdown")
		if p.BoolProp("pinned") {
			badge = "📌 " + badge
		}
		color := "violet"
		if p.BoolProp("unread") {
			unread++
			sign := cmp.Or(a.ui.pageSign(p), "unread")
			badge, color = pageTabIcon(a.ui.pageSign(p), false)+sign, "gold"
			if a.ui.pageSign(p) == "" {
				badge = "● " + sign
			}
		}
		detail := strings.TrimSpace(p.StringProp("summary"))
		if detail == "" {
			if tid := p.StringProp("taskId"); tid != "" {
				detail = "◆ " + a.ui.taskTitleByID(tid)
			} else {
				detail = p.ID
			}
		}
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  "▤ " + p.Title(),
			Badge:  badge,
			Detail: truncateTitle(detail, 48),
			Color:  color,
		})
	}
	items = append(items, picker.Item{
		ID:     "__new_page__",
		Label:  "+ Create new custom page…",
		Badge:  "new",
		Detail: "Create a Markdown or JSON blocks page",
		Color:  "emerald",
	})
	hint := "Choose a custom page (" + page.JoinHints(
		page.Hint("open", "Enter"),
		page.Hint("quick create", defaultPickerCreateKey, defaultPickerCreateAltKey),
	) + ")"
	title := "Custom Pages (g v)"
	if unread > 0 {
		title += fmt.Sprintf(" · %d not opened yet", unread)
	}
	if len(pages) == 0 {
		hint = "No custom pages yet · Enter to create one, or let agents publish via `mabu page create`"
	}
	a.openPicker(title, hint, items, func(it picker.Item) {
		if it.ID == "__new_page__" {
			a.createForm("page")
			return
		}
		a.openCustomPage(it.ID)
	})
	a.enablePickerCreate("page")
}
