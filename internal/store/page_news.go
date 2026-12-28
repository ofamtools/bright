package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
)

type agentKey struct{}
type paneScopeKey struct{}
type paneScope struct {
	id      string
	created *[]domain.Record
}

// ByAgent marks writes made with the returned context as those of an agent, or of anything
// else that is not the owner's hand.
func ByAgent(ctx context.Context) context.Context { return context.WithValue(ctx, agentKey{}, true) }

// FromPane marks agent writes in ctx as originating from paneID and records created artifacts.
func FromPane(ctx context.Context, paneID string, created *[]domain.Record) context.Context {
	if paneID = strings.TrimSpace(paneID); paneID == "" {
		return ctx
	}
	return context.WithValue(ctx, paneScopeKey{}, paneScope{id: paneID, created: created})
}

// CallerPane returns the pane ID attached to ctx by FromPane, if any.
func CallerPane(ctx context.Context) string {
	sc, _ := ctx.Value(paneScopeKey{}).(paneScope)
	return sc.id
}

func stampCallerPane(ctx context.Context, kind string, schema domain.NounSchema, props map[string]any) {
	if pid := CallerPane(ctx); pid != "" && domain.AutoPaneRecord(kind, schema) && strings.TrimSpace(domain.FormatValue(props["paneId"])) == "" {
		props["paneId"] = pid
	}
}

func notePaneCreated(ctx context.Context, rec domain.Record, schema domain.NounSchema) {
	if sc, ok := ctx.Value(paneScopeKey{}).(paneScope); ok && sc.created != nil && domain.AutoPaneRecord(rec.Kind, schema) && strings.TrimSpace(rec.StringProp("paneId")) != "" {
		*sc.created = append(*sc.created, rec)
	}
}

// pageContent are the properties of a page that the owner reads.
var pageContent = []string{"title", "summary", "body", "blocks", "pageKind"}

// stampPageNews sets the sign of a page in the same write that changes its content: an agent
// makes it unread, the owner does not. A page that still waits to be read keeps its sign, so
// several updates are one. Without a page before, it is a new one.
func stampPageNews(ctx context.Context, kind string, before, patch, props map[string]any, now time.Time) {
	if kind != "page" {
		return
	}
	stamp := now.Format(time.RFC3339Nano)
	agent := ctx.Value(agentKey{}) != nil
	switch {
	case before == nil && agent:
		props["unread"], props["news"], props["newsAt"] = true, domain.PageNew, stamp
		return
	case before == nil:
		props["unread"] = false
		return
	case !slices.ContainsFunc(pageContent, func(prop string) bool { return contentChanged(before[prop], props[prop]) }):
		return
	}
	if _, said := patch["unread"]; said {
		return
	}
	old := domain.Record{Kind: kind, Props: before}
	unread := old.BoolProp("unread")
	if !agent {
		if unread {
			props["unread"], props["seenAt"] = false, stamp
		}
		return
	}
	if _, waits := domain.PageTabUntil(old, now, 0); waits {
		return
	}
	news := domain.PageUpdated
	if unread && old.StringProp("news") != domain.PageUpdated {
		news = domain.PageNew
	}
	props["unread"], props["news"], props["newsAt"] = true, news, stamp
}

// NoteOnPage keeps what the owner did with a page, such as looking at it. That does not make the
// page newer, and the noun says that the history keeps nothing of it.
func (s *Store) NoteOnPage(ctx context.Context, id string, props map[string]any) error {
	return s.NoteOn(ctx, domain.Ref{Kind: "page", ID: id}, props)
}

// NoteOn does the same for any record, with properties of which the history keeps nothing.
func (s *Store) NoteOn(ctx context.Context, ref domain.Ref, props map[string]any) error {
	rec, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	props["updatedAt"] = rec.UpdatedAt.Format(time.RFC3339Nano)
	_, err = s.Patch(ctx, ref, props)
	return err
}

func contentChanged(before, after any) bool {
	return !(isEmptyPropValue(before) && isEmptyPropValue(after)) && !canonicalEqual(before, after)
}

// pageNewsProps are the properties behind the tabs of pages.
func pageNewsProps() map[string][]map[string]any {
	prop := func(name, about string) map[string]any {
		return map[string]any{"name": name, "type": string(domain.PropString), "description": about, "history": domain.HistoryLatest}
	}
	news := prop("news", "What an agent did to the page that you have not looked at while unread is on.")
	news["type"], news["options"] = string(domain.PropEnum), []string{domain.PageNew, domain.PageUpdated}
	return map[string][]map[string]any{"page": {
		news,
		prop("newsAt", "When an agent made the page or changed its content."),
		prop("seenAt", "When you last looked at the page."),
		prop("tabClosedAt", "When you closed its tab in the top bar. A later change by an agent brings the tab back."),
	}}
}

func pageTabSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.PageTabsSetting: {
			"title": "Tabs for the Pages of Agents", "value": true, "valueType": "bool", "category": "ui",
			"description": "A page that an agent makes or changes gets a tab in the top bar by itself, with ● (new) or ↻ (updated) until you have looked at it. Off: only pinned pages have a tab.",
		},
		domain.PageTabsMaxSetting: {
			"title": "Tabs for the Pages of Agents: How Many", "value": 3, "valueType": "int", "category": "ui",
			"description": "How many of these tabs there are at most. The others are counted as +N new, which opens the list of pages. 0: only the count.",
		},
		domain.PageTabsKeepSetting: {
			"title": "Tabs for the Pages of Agents: Keep (minutes)", "value": 60, "valueType": "int", "category": "ui",
			"description": "How long such a tab stays after you left the page. g b on the page keeps it for good. 0: it goes at once.",
		},
	}
}
