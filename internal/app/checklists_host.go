package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

func (a *App) createRecordForPage(p page.Page, e page.Create) {
	if strings.TrimSpace(e.Kind) == "" {
		return
	}
	ctx := context.Background()
	a.refreshCacheIfNeeded()

	props := maps.Clone(e.Props)
	if props == nil {
		props = map[string]any{}
	}
	var inheritProj string
	if e.Kind == "checklist" && strings.TrimSpace(domain.FormatValue(props["projectId"])) == "" {
		if activeProj := a.activeProjectID(); activeProj != "" {
			props["projectId"] = activeProj
			inheritProj = activeProj
		}
	}

	existing := slices.Collect(a.cachedRecords(e.Kind))
	slices.SortStableFunc(existing, func(x, y domain.Record) int {
		if c := cmp.Compare(x.IntProp("order"), y.IntProp("order")); c != 0 {
			return c
		}
		if !x.CreatedAt.Equal(y.CreatedAt) {
			if x.CreatedAt.Before(y.CreatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.ID, y.ID)
	})

	newRec, err := a.store.Create(ctx, e.Kind, "", props)
	if err != nil {
		a.setStatus("Create "+e.Kind+" failed: "+err.Error(), true)
		return
	}

	if inheritProj != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: inheritProj}, nil)
	}
	if e.Kind == "checklist_item" {
		if cid := strings.TrimSpace(newRec.StringProp("checklistId")); cid != "" {
			_, _ = a.store.Relate(ctx, newRec.Ref(), "in_checklist", domain.Ref{Kind: "checklist", ID: cid}, nil)
		}
		if pid := strings.TrimSpace(newRec.StringProp("parentId")); pid != "" {
			_, _ = a.store.Relate(ctx, newRec.Ref(), "child_of", domain.Ref{Kind: "checklist_item", ID: pid}, nil)
		}
	}

	groupVal := ""
	if e.GroupProp != "" {
		groupVal = strings.TrimSpace(newRec.StringProp(e.GroupProp))
	}
	var siblings []domain.Record
	inserted := false
	for _, rec := range existing {
		if e.GroupProp != "" && strings.TrimSpace(rec.StringProp(e.GroupProp)) != groupVal {
			continue
		}
		if e.Kind == "checklist_item" && strings.TrimSpace(rec.StringProp("parentId")) != e.ParentID {
			continue
		}
		if e.AnchorID != "" && rec.ID == e.AnchorID && e.Above {
			siblings = append(siblings, newRec)
			inserted = true
		}
		siblings = append(siblings, rec)
		if e.AnchorID != "" && rec.ID == e.AnchorID && !e.Above {
			siblings = append(siblings, newRec)
			inserted = true
		}
	}
	if !inserted {
		siblings = append(siblings, newRec)
	}
	for i, sib := range siblings {
		want := (i + 1) * 10
		if sib.ID == newRec.ID || sib.IntProp("order") != want {
			_, _ = a.store.SetProperty(ctx, sib.Ref(), "order", want)
		}
	}

	a.refreshCacheIfNeeded()
	if fresh, err := a.store.Get(ctx, newRec.Ref()); err == nil {
		newRec = fresh
	}
	a.do(p, page.Created{Record: newRec})
}
