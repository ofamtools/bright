package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/signals"
)

// addToProjectLabel formats the contextual "Add <Noun> to Project" action label.
func addToProjectLabel(kind string) string {
	k := strings.TrimSpace(strings.ReplaceAll(kind, "_", " "))
	if k == "" {
		return "Add to Project"
	}
	return "Add " + strings.ToUpper(k[:1]) + k[1:] + " to Project"
}

func (a *App) projectCaptureAsk(rec domain.Record) (form.DropdownAsk, domain.Ref, bool) {
	if rec.Kind == "project" {
		return form.DropdownAsk{}, domain.Ref{}, false
	}
	if fresh, err := a.stored(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	return form.DropdownAsk{
		FieldIdx:    -1,
		Title:       addToProjectLabel(rec.Kind),
		MultiSelect: true,
		CanDrill:    true,
		Trail:       []string{rec.Kind + ":" + truncateTitle(rec.Title(), 20)},
		Items:       a.captureItemsForRecord(rec),
		Selected:    map[string]bool{},
	}, rec.Ref(), true
}

// openAddToProjectModal opens the tree-walking multi-select modal (`g C` / `project.capture`)
// over rec's content properties and 1-hop relations. Users can toggle properties (or `id` to
// attach a record ref itself) and walk into any relation to inspect and select its `id` or
// content properties before saving everything to the target project.
func (a *App) openAddToProjectModal(rec domain.Record) {
	ask, rootRef, ok := a.projectCaptureAsk(rec)
	if !ok {
		a.openProjectAssignPicker(rec)
		return
	}

	a.openTreeDropdownDialog(ask, false, func(chosen []string) {
		if len(chosen) == 0 {
			a.ui.setStatus("No properties or refs selected", false)
			return
		}
		a.commitProjectCapture(rootRef, chosen)
	}, nil, nil, func(target string) {
		k, id, ok := strings.Cut(target, ":")
		if !ok || k == "" || id == "" {
			return
		}
		nextRef := domain.Ref{Kind: k, ID: id}
		nextRec, found := a.recordFor(nextRef)
		if !found {
			if fetched, err := a.stored(context.Background(), nextRef); err == nil {
				nextRec = fetched
				found = true
			}
		}
		if !found {
			a.ui.setStatus("Record "+target+" not found", true)
			return
		}
		nextItems := a.captureItemsForRecord(nextRec)
		nextCrumb := nextRec.Kind + ":" + truncateTitle(nextRec.Title(), 20)
		a.tellOpenModal(form.PushDropdownLevel(addToProjectLabel(nextRec.Kind), nextCrumb, nextItems))
	})
}

func (a *App) commitProjectCapture(rootRef domain.Ref, chosen []string) {
	runInto := func(projID string) {
		a.runAction("project.capture", map[string]any{
			"kind":       rootRef.Kind,
			"id":         rootRef.ID,
			"projectId":  projID,
			"selections": chosen,
		})
	}
	if active := a.ui.activeProjectID(); active != "" {
		runInto(active)
		return
	}
	projs := a.ui.cachedProjects()
	if len(projs) == 1 {
		runInto(projs[0].ID)
		return
	}
	items := make([]picker.Item, 0, len(projs))
	for _, proj := range projs {
		icon, _, colName := a.projectVisual(proj, render.DefaultPalette())
		items = append(items, picker.Item{
			ID:     proj.ID,
			Label:  icon + " " + proj.Title(),
			Badge:  cmp.Or(proj.StringProp("status"), "active"),
			Detail: truncateTitle(cmp.Or(proj.StringProp("cwd"), proj.StringProp("description")), 46),
			Color:  colName,
		})
	}
	a.openPicker(
		fmt.Sprintf("Choose Project for %d Selected Item(s)", len(chosen)),
		"Pick target project (or press "+page.JoinKeys(" / ", defaultPickerCreateKey, a.actionKey("record.create", "n"))+" to create a new project)",
		items,
		func(it picker.Item) {
			runInto(it.ID)
		},
	)
	a.enablePickerCreate("project")
}

// captureItemsForRecord builds the multiselect rows for one node in the tree:
//  1. `id` row (selecting it attaches a reference to this node itself)
//  2. All populated content properties of the node
//  3. All 1-hop related records (drillable via Tab / Space / l / → to walk the graph)
func (a *App) captureItemsForRecord(rec domain.Record) []picker.Item {
	var items []picker.Item

	// 1. Node reference (`id`) — always selectable to add the record ref itself.
	items = append(items, picker.Item{
		ID:     "prop:" + rec.Kind + ":" + rec.ID + ":id",
		Label:  "id · " + rec.Kind + ":" + truncateTitle(rec.Title(), 32),
		Badge:  "REF",
		Detail: "Attach this " + rec.Kind + " reference itself to the project",
		Color:  a.ui.nounColorName(rec.Kind),
	})

	// 2. Content properties (schema order first, then extra props sorted alphabetically).
	sc := a.ui.schemaFor(rec.Kind)
	refPropNames := map[string]bool{}
	var propOrder []string
	seenProp := map[string]bool{"id": true, "kind": true}
	for _, ps := range sc.Properties {
		if ps.Type == domain.PropRef {
			refPropNames[ps.Name] = true
		}
		if !seenProp[ps.Name] {
			seenProp[ps.Name] = true
			propOrder = append(propOrder, ps.Name)
		}
	}
	var extraKeys []string
	for k := range rec.Props {
		if !seenProp[k] {
			seenProp[k] = true
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	propOrder = append(propOrder, extraKeys...)

	for _, name := range propOrder {
		if refPropNames[name] {
			continue // refs appear below as walkable relations!
		}
		val, ok := rec.Prop(name)
		if !ok || val == nil {
			continue
		}
		valStr := strings.TrimSpace(domain.FormatValue(val))
		if valStr == "" || valStr == "false" || valStr == "0" {
			continue
		}
		if name == "lastOutput" || name == "response" {
			if cleaned := signals.CleanTerminalCapture(valStr, 6); cleaned != "" {
				valStr = cleaned
			} else {
				valStr = strings.TrimSpace(signals.StripANSI(valStr))
			}
			if valStr == "" {
				continue
			}
		}
		badge, col := "PROP", "cyan"
		switch name {
		case "cwd", "worktreePath":
			badge, col = "DIR", "amber"
		case "path", "artifactsDir", "manifestPath", "location":
			badge, col = "PATH", "emerald"
			if rec.Kind == "dir" && name == "path" {
				badge, col = "DIR", "amber"
			}
		case "touchedFiles":
			badge, col = "FILES", "emerald"
		case "url", "remote":
			badge, col = "URL", "blue"
		case "code":
			badge, col = "CODE", "violet"
		case "command", "commandResults":
			badge, col = "CMD", "emerald"
		case "summary":
			badge, col = "SUM", "cyan"
		case "captureSource", "source":
			badge, col = "SRC", "violet"
		case "direction":
			badge, col = "DIR", "amber"
		}
		items = append(items, picker.Item{
			ID:     "prop:" + rec.Kind + ":" + rec.ID + ":" + name,
			Label:  name + " · " + truncateTitle(strings.Join(strings.Fields(valStr), " "), 38),
			Badge:  badge,
			Detail: truncateTitle(valStr, 60),
			Color:  col,
		})
	}

	// 3. 1-hop Relations (walkable nodes — selecting opens that node's props & relations).
	g := a.showGraphFor(rec.Ref(), 1)
	seenRel := map[domain.Ref]bool{rec.Ref(): true}
	for _, nb := range g.Direct {
		if seenRel[nb.Record.Ref()] {
			continue
		}
		if nb.Record.Kind == "noun" || nb.Record.Kind == "mode" || nb.Record.Kind == "binding" {
			continue
		}
		seenRel[nb.Record.Ref()] = true
		icon, _, colName := a.ui.nounStyle(nb.Record.Kind, render.DefaultPalette())
		items = append(items, picker.Item{
			ID:     "__drill__:" + nb.Record.Ref().String(),
			Label:  icon + " " + nb.Record.Title() + " (" + nb.Record.Kind + ")",
			Badge:  "REL · " + nb.Edge,
			Detail: "Walk into " + nb.Record.Kind + " props & relations (select id for ref)",
			Color:  colName,
		})
	}
	return items
}
