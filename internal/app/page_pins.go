package app

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/form"
	"bright/internal/page/picker"
)

// topTab represents one persistent tab in the top bar (either a core page, a pinned
// auxiliary page, or a pinned custom page record).
type topTab struct {
	id       pageID
	customID string
	num      string
	label    string
	pinned   bool
	sign     string // what an agent did that you have not looked at
	color    string
}

// tabTarget is the page that a click on the tab opens, as an ID of its hit zone.
func tabTarget(t topTab) string {
	if t.id == pageCustom && t.customID != "" {
		return "custom:" + t.customID
	}
	return string(t.id)
}

type auxPageMeta struct {
	token string
	id    pageID
	label string
	icon  string
	color string
	hint  string
}

var pinnableAuxPages = []auxPageMeta{
	{token: "replay", id: pageReplay, label: "Replay", icon: "▶", color: "emerald", hint: "Prompt Replay Player & Checklist Editor (g R)"},
	{token: "activity", id: pageActivity, label: "Activity", icon: "≡", color: "cyan", hint: "Unified Chronological Activity & Background History (g x)"},
	{token: "prompts", id: pagePrompts, label: "Prompts", icon: "✦", color: "violet", hint: "Saved Prompts & Summarize Templates (g S)"},
	{token: "files", id: pageFiles, label: "Files", icon: "▤", color: "cyan", hint: "5 Switchable File Picker Prototypes (g f)"},
	{token: "today", id: pageToday, label: "Today", icon: "☀", color: "amber", hint: "Daily Today Mode & Rollovers (g y)"},
	{token: "checklists", id: pageChecklists, label: "Checklists", icon: "☑", color: "emerald", hint: "Custom Named Checklists with Per-List States (g O)"},
	{token: "schedules", id: pageSchedules, label: "Schedules", icon: "⏱", color: "cyan", hint: "Recurring Schedules & Background Monitor (g s)"},
	{token: "coordination", id: pageCoordination, label: "Coordination", icon: "⇄", color: "cyan", hint: "Who works on what in each repo, overlapping files, release turn (g u)"},
	{token: "whatsnew", id: pageWhatsNew, label: "What's new", icon: "✦", color: "sky", hint: "What each release changed, how to get there and which keys to try"},
	{token: "by_pane", id: pageByPane, label: "By pane", icon: "◫", color: "cyan", hint: "What each pane works on, the conversation with it, and what waits there"},
	{token: "nouns", id: pageNouns, label: "Nouns", icon: "◈", color: "cyan", hint: "Every noun on the left; icon, color, opens-on, pages, actions, bindings, mode and missing actions on the right"},
	{token: "system", id: pageSystem, label: "System", icon: "▤", color: "sky", hint: "What uses the processor, the memory and the disk, and what is safe to stop or free"},
	{token: "helpers", id: pageHelpers, label: "Helpers", icon: "●", color: "violet", hint: "Every AI call that Bright makes by itself: what it was asked, what it answered, how many tokens it used"},
	{token: "topics", id: pageTopics, label: "Topics", icon: "◈", color: "teal", hint: "What you said about each thing, across all panes"},
	{token: "my_questions", id: pageMyQuestions, label: "My questions", icon: "?", color: "cyan", hint: "What you asked, in your own words, with the answers (g Q)"},
}

func (a *App) activeCustomPageID() string {
	if !a.ui.onPage(pageCustom) {
		return ""
	}
	if f, ok := a.factsOf(pageCustom); ok && f.HasFocused && f.Focused.Kind == "page" {
		return f.Focused.ID
	}
	return ""
}

func (a *App) currentPinToken() (token, label string) {
	cur := a.ui.currentPage()
	switch cur {
	case pageCustom:
		if cid := a.activeCustomPageID(); cid != "" {
			title := cid
			if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: cid}); ok && rec.Title() != "" {
				title = rec.Title()
			}
			return "page:" + cid, title
		}
		return "", ""
	default:
		for _, aux := range pinnableAuxPages {
			if cur == aux.id {
				return aux.token, aux.label
			}
		}
	}
	return "", ""
}

func (a *App) pinnedPageTokens() []string {
	raw := a.ui.settingString("ui.pinned_pages", "")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

func (a *App) isPageTokenPinned(token string) bool {
	if strings.HasPrefix(token, "page:") {
		id := strings.TrimPrefix(token, "page:")
		if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: id}); ok {
			return rec.BoolProp("pinned")
		}
		return false
	}
	for _, tok := range a.pinnedPageTokens() {
		if tok == token {
			return true
		}
	}
	return false
}

func (a *App) togglePinPage(token string) (bool, string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		tok, _ := a.currentPinToken()
		token = tok
	}
	if token == "" {
		return false, "Core tabs are always pinned (open Replay, Files, Today, Schedules, or a custom page to pin)", nil
	}

	ctx := context.Background()
	if strings.HasPrefix(token, "page:") {
		id := strings.TrimPrefix(token, "page:")
		rec, err := a.store.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if err != nil {
			return false, "", err
		}
		next := !rec.BoolProp("pinned")
		if _, err := a.store.SetProperty(ctx, rec.Ref(), "pinned", next); err != nil {
			return false, "", err
		}
		if !next {
			a.closePageTab(id)
		}
		a.refreshCacheIfNeeded()
		if next {
			return true, "Pinned page " + rec.Title() + " to top bar", nil
		}
		return false, "Unpinned page " + rec.Title() + " from top bar", nil
	}

	// Built-in auxiliary page token stored in setting:ui.pinned_pages.
	tokens := a.pinnedPageTokens()
	next := make([]string, 0, len(tokens)+1)
	removed := false
	for _, t := range tokens {
		if t == token {
			removed = true
			continue
		}
		next = append(next, t)
	}
	pinned := !removed
	if pinned {
		next = append(next, token)
	}
	val := strings.Join(next, ",")
	if _, err := a.store.Upsert(ctx, "setting", "ui.pinned_pages", map[string]any{
		"value":       val,
		"valueType":   "string",
		"category":    "ui",
		"title":       "Pinned Top-Bar Pages",
		"description": "Comma-separated page IDs or page:<id> refs pinned permanently to the top bar",
	}); err != nil {
		return false, "", err
	}
	a.refreshCacheIfNeeded()
	label := token
	if aux, ok := auxPageByToken(token); ok {
		label = aux.label
	}
	if pinned {
		return true, "Pinned " + label + " to top bar", nil
	}
	return false, "Unpinned " + label + " from top bar", nil
}

// topBarTabs returns the ordered list of permanent top-bar tabs: core pages followed by
// pinned auxiliary pages and pinned custom pages so pinned pages never disappear, and then the
// pages of agents that have a tab for now.
func (a *App) topBarTabs() []topTab { return append(a.lastingTabs(), a.agentPageTabs()...) }

// lastingTabs are the tabs that stay: core pages and pins.
func (a *App) lastingTabs() []topTab {
	tabs := make([]topTab, 0, len(pageOrder)+4)
	for _, p := range pageOrder {
		tabs = append(tabs, topTab{
			id:    p.id,
			num:   p.num,
			label: a.mainLabel(p.id, p.label),
			color: "accent",
		})
	}
	seenAux := map[pageID]bool{}
	for _, tok := range a.pinnedPageTokens() {
		for _, aux := range pinnableAuxPages {
			aux, shown := a.workEntry(aux)
			if tok == aux.token && !seenAux[aux.id] && shown {
				seenAux[aux.id] = true
				tabs = append(tabs, topTab{
					id:     aux.id,
					label:  aux.icon + " " + aux.label,
					pinned: true,
					color:  aux.color,
				})
			}
		}
	}
	pages := slices.DeleteFunc(slices.Clone(a.findRecords("page", "")), func(rec domain.Record) bool { return !rec.BoolProp("pinned") })
	// In the order they were made, so that an update does not move them.
	slices.SortFunc(pages, func(x, y domain.Record) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	for _, rec := range pages {
		tabs = append(tabs, a.pageTab(rec, true, 16))
	}
	return tabs
}

func (a *App) isTabActive(tab topTab) bool { return a.tabShows(tab, a.openPageID()) }

// tabShows is isTabActive for somebody who knows which custom page is open.
func (a *App) tabShows(tab topTab, open string) bool {
	if tabs := a.shownWorkTabs(); len(tabs) > 0 && tab.id == tabs[0].id {
		return a.onWorkTab() >= 0
	}
	if tab.id == pagePipelines && a.onPipelineTab() >= 0 {
		return true
	}
	if !a.ui.onPage(tab.id) {
		return false
	}
	if tab.id == pageCustom {
		return tab.customID != "" && tab.customID == open
	}
	return true
}

// openPagePinsEditor lists the pages that can be pinned to the top bar. Enter goes to a page,
// p pins or unpins it and e edits a custom page. The last rows make a new page or edit any
// record by noun.
func (a *App) openPagePinsEditor() {
	items := a.pagePinItems()
	a.openKeyedPicker(picker.Ask{
		Title:      "Page Pins & Tailored Editors (g e)",
		Hint:       "enter open · p pin/unpin · e edit · / filter",
		Items:      items,
		Reload:     a.pagePinItems,
		EnterLabel: "open",
		RowKeys: []picker.RowKey{
			{Key: "p", Label: "pin/unpin", Name: "pin"},
			{Key: "e", Label: "edit", Name: "edit"},
		},
	}, false, false, a.openPagePinRow, a.pagePinRowKey)

	if tok, _ := a.currentPinToken(); tok != "" {
		if i := slices.IndexFunc(items, func(it picker.Item) bool { return it.ID == tok }); i >= 0 {
			a.tellOpenModal(page.Select{Index: i})
		}
	}
}

// pagePinItems are the rows of the page pins list. The ID of a page's row is its pin token.
func (a *App) pagePinItems() []picker.Item {
	items := make([]picker.Item, 0, 16)
	add := func(token, label, detail, color string) {
		badge := "unpinned " // as wide as the other badge
		if a.isPageTokenPinned(token) {
			badge, color = "📌 pinned", "emerald"
		}
		items = append(items, picker.Item{ID: token, Label: label, Badge: badge, Detail: detail, Color: color})
	}
	for _, aux := range pinnableAuxPages {
		aux, shown := a.workEntry(aux)
		if !shown {
			continue
		}
		add(aux.token, aux.icon+" "+aux.label, aux.hint, aux.color)
	}
	for _, cp := range a.customPagesList() {
		detail := "Custom " + cmp.Or(cp.StringProp("pageKind"), "markdown") + " page"
		if sum := strings.TrimSpace(cp.StringProp("summary")); sum != "" {
			detail += " · " + sum
		}
		add("page:"+cp.ID, "▤ "+cmp.Or(cp.Title(), cp.ID), detail, "violet")
	}
	return append(items,
		picker.Item{
			ID:     "__new_page__",
			Label:  "+ Create & pin new custom page…",
			Badge:  "new",
			Detail: "Create a custom page with tailored fields (pinned by default)",
			Color:  "emerald",
		},
		picker.Item{
			ID:     "__edit_noun__",
			Label:  "✎ Tailored editor by noun…",
			Badge:  "nouns",
			Detail: "Edit any record directly with its noun-tailored fields (skips Data & Show)",
			Color:  "cyan",
		},
	)
}

func auxPageByToken(token string) (auxPageMeta, bool) {
	for _, aux := range pinnableAuxPages {
		if aux.token == token {
			return aux, true
		}
	}
	return auxPageMeta{}, false
}

func (a *App) openPagePinRow(it picker.Item) {
	if id, ok := strings.CutPrefix(it.ID, "page:"); ok {
		a.openCustomPage(id)
		return
	}
	switch it.ID {
	case "__new_page__":
		a.createForm("page")
	case "__edit_noun__":
		a.openNounTailoredPicker()
	default:
		if aux, ok := auxPageByToken(it.ID); ok {
			a.switchPage(aux.id)
			a.setStatus("Page -> "+aux.label, false)
		}
	}
}

func (a *App) pagePinRowKey(it picker.Item, key string) {
	id, custom := strings.CutPrefix(it.ID, "page:")
	aux, builtin := auxPageByToken(it.ID)
	switch {
	case !custom && !builtin:
		a.setStatus("This row is not a page: press enter to open it", false)
	case key == "pin":
		_, msg, err := a.togglePinPage(it.ID)
		if err != nil {
			a.setStatus(err.Error(), true)
			return
		}
		a.tellOpenModal(picker.Refresh())
		a.setStatus(msg, false)
	case key == "edit" && builtin:
		a.setStatus(aux.label+" is a built-in page: nothing to edit", false)
	case key == "edit":
		rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: id})
		if err != nil {
			a.setStatus(err.Error(), true)
			return
		}
		a.openTailoredRecordEditor(rec)
	}
}

// openNounTailoredPicker lets the user pick a noun and record to edit directly via
// openTailoredRecordEditor without opening the Data screen or slow Show page.
func (a *App) openNounTailoredPicker() {
	var nounItems []picker.Item
	for _, sc := range a.ui.cachedSchemas() {
		icon := cmp.Or(sc.Icon, "◆")
		nounItems = append(nounItems, picker.Item{
			ID:     sc.Kind,
			Label:  icon + " " + cmp.Or(sc.Plural, sc.Kind),
			Badge:  cmp.Or(sc.Kind, "noun"),
			Detail: sc.Description,
			Color:  cmp.Or(sc.Color, "cyan"),
		})
	}
	a.openDrillPicker("Tailored Noun Editor", "Pick a noun to edit a record directly (skips Data & Show)", nounItems, func(nounIt picker.Item) {
		kind := nounIt.ID
		recs := a.findRecords(kind, "")
		recItems := make([]picker.Item, 0, len(recs))
		for _, r := range recs {
			recItems = append(recItems, picker.Item{
				ID:     r.ID,
				Label:  cmp.Or(r.Title(), r.ID),
				Badge:  showRecordSummary(r),
				Detail: r.ID,
				Color:  a.nounColorName(r.Kind),
			})
		}
		a.pushPicker("Edit "+nounIt.Label, "Enter opens tailored editor · h back to nouns", recItems, false, false, func(recIt picker.Item) {
			if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: kind, ID: recIt.ID}); err == nil {
				a.openTailoredRecordEditor(rec)
			}
		})
	})
}

// openTailoredRecordEditor opens an editor tailored to rec.Kind instead of forcing every
// record through the generic Show page or raw Data table, while preserving every property
// on the record (zero hidden props).
func (a *App) openTailoredRecordEditor(rec domain.Record) {
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	var priority []form.Field
	switch rec.Kind {
	case "page":
		priority = []form.Field{
			{Name: "pinned", Label: "Pinned to Top Bar", Type: domain.PropBool, Value: rec.BoolProp("pinned")},
			{Name: "title", Label: "Title", Type: domain.PropString, Value: rec.StringProp("title")},
			{Name: "summary", Label: "Summary", Type: domain.PropString, Value: rec.StringProp("summary")},
			{Name: "pageKind", Label: "Page Kind", Type: domain.PropEnum, Options: []string{"markdown", "blocks"}, Value: cmp.Or(rec.StringProp("pageKind"), "markdown")},
			{Name: "body", Label: "Markdown Body", Type: domain.PropString, Value: rec.StringProp("body")},
			{Name: "taskId", Label: "Task", Type: domain.PropRef, TargetKind: "task", Value: rec.StringProp("taskId")},
			{Name: "projectId", Label: "Project", Type: domain.PropRef, TargetKind: "project", Value: rec.StringProp("projectId")},
			{Name: "unread", Label: "Unread", Type: domain.PropBool, Value: rec.BoolProp("unread")},
		}
	case "noun":
		priority = []form.Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: rec.StringProp("title")},
			{Name: "plural", Label: "Plural", Type: domain.PropString, Value: rec.StringProp("plural")},
			{Name: "icon", Label: "Icon", Type: domain.PropString, Value: rec.StringProp("icon")},
			{Name: "color", Label: "Color", Type: domain.PropString, Value: rec.StringProp("color")},
			{Name: "description", Label: "Description", Type: domain.PropString, Value: rec.StringProp("description")},
			{Name: "views", Label: "Views", Type: domain.PropJSON, Value: rec.Props["views"]},
			{Name: "properties", Label: "Properties", Type: domain.PropJSON, Value: rec.Props["properties"]},
			{Name: "columns", Label: "Columns", Type: domain.PropJSON, Value: rec.Props["columns"]},
		}
	default:
		a.openRecordForm(rec)
		return
	}

	seen := map[string]bool{}
	fields := make([]form.Field, 0, len(priority)+len(rec.Props)+4)
	for _, f := range priority {
		fields = append(fields, f)
		seen[f.Name] = true
	}
	sc := a.schemaFor(rec.Kind)
	for _, ps := range sc.Properties {
		if seen[ps.Name] {
			continue
		}
		val, _ := rec.Prop(ps.Name)
		if val == nil && ps.Default != nil {
			val = ps.Default
		}
		fields = append(fields, form.Field{
			Name:       ps.Name,
			Label:      cmp.Or(ps.Label, ps.Name),
			Type:       effectiveFieldType(ps, val),
			Options:    ps.Options,
			TargetKind: ps.TargetKind,
			Value:      val,
		})
		seen[ps.Name] = true
	}
	extraKeys := make([]string, 0, len(rec.Props))
	for k := range rec.Props {
		if !seen[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		val := rec.Props[k]
		fields = append(fields, form.Field{
			Name:  k,
			Label: k,
			Type:  effectiveFieldType(domain.PropertySpec{Name: k}, val),
			Value: val,
		})
		seen[k] = true
	}
	for _, coreKey := range []string{"id", "kind"} {
		if !seen[coreKey] {
			val, _ := rec.Prop(coreKey)
			fields = append(fields, form.Field{Name: coreKey, Label: coreKey, Type: domain.PropString, Value: val})
		}
	}
	fields = append(fields, form.Field{Name: "+add", Label: "+ Add custom property", IsAddRow: true})
	a.openFormDialog(form.Ask{Record: rec, Fields: fields, StartIdx: 0}, false, nil)
}
