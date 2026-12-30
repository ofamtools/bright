package sections

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// DocRow is one clickable row in the inline badge section or Documents & Links section.
type DocRow struct {
	id, glyph, tone, title, meta string
	action                       string
	actionArgs                   map[string]any
	rec                          domain.Record
	at                           time.Time
}

func (d DocRow) ID() string                 { return cmp.Or(d.id, d.rec.Ref().String()) }
func (d DocRow) Record() domain.Record      { return d.rec }
func (d DocRow) Glyph() string              { return d.glyph }
func (d DocRow) Tone() string               { return d.tone }
func (d DocRow) Title() string              { return d.title }
func (d DocRow) Meta() string               { return d.meta }
func (d DocRow) At() time.Time              { return d.at }
func (d DocRow) Action() string             { return d.action }
func (d DocRow) ActionArgs() map[string]any { return d.actionArgs }

// DocIDs extracts the stable row keys for a slice of DocRow items.
func DocIDs(rows []DocRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID()
	}
	return out
}

// DocGlyph returns the display glyph and semantic tone for a record kind.
func DocGlyph(kind string) (glyph, tone string) {
	switch kind {
	case "link":
		return "↗", "cyan"
	case "page":
		return "◫", "violet"
	case "document", domain.CodeFileKind, "file":
		return "▤", "emerald"
	case "question", "decision":
		return "?", "orange"
	case "pr":
		return "⎇", "emerald"
	case "service":
		return "●", "emerald"
	case "snippet":
		return "≡", "sky"
	case "attachment", "image", "video":
		return "◪", "amber"
	case "command":
		return "›", "cyan"
	case "message", "slack_message":
		return "✉", "cyan"
	case "queue_entry":
		return "▸", "amber"
	case "release_part":
		return "○", "violet"
	case "summary_report":
		return "▤", "gold"
	case "checklist", "checklist_item":
		return "☐", "teal"
	case "turn":
		return "●", "cyan"
	case "comment":
		return "❞", "cyan"
	default:
		return "·", "dim"
	}
}

// RowsForBadge projects a selected badge's records into clickable inline rows (the same items
// that OpenBadge previously showed in a picker modal), newest first.
func RowsForBadge(b Badge, paneID string) []DocRow {
	recs := b.Records()
	if len(recs) == 0 {
		return nil
	}
	if b.Kind() == "messages" {
		pane := recs[0]
		at := pane.UpdatedAt
		if at.IsZero() {
			at = pane.CreatedAt
		}
		return []DocRow{{
			id:         "messages:" + paneID,
			rec:        pane,
			glyph:      "✉",
			tone:       "orange",
			title:      "Review " + b.Label(),
			meta:       pane.Title(),
			action:     "ui.message.review",
			actionArgs: map[string]any{"paneId": paneID},
			at:         at,
		}}
	}
	if b.Kind() == "files" {
		wt := recs[0]
		at := wt.UpdatedAt
		if at.IsZero() {
			at = wt.CreatedAt
		}
		title := cmp.Or(strings.TrimSpace(wt.StringProp("branch")), domain.ShortCwd(strings.TrimSpace(wt.StringProp("path"))), wt.Title())
		return []DocRow{{
			rec:   wt,
			glyph: "±",
			tone:  "amber",
			title: title,
			meta:  cmp.Or(domain.ShortCwd(strings.TrimSpace(wt.StringProp("path"))), "changed files"),
			at:    at,
		}}
	}
	out := make([]DocRow, 0, len(recs))
	for _, rec := range recs {
		glyph, tone := DocGlyph(rec.Kind)
		meta := cmp.Or(HostOrPath(rec), rec.StringProp("status"), rec.StringProp("state"), rec.StringProp("branch"))
		if b.Kind() == "questions" || rec.Kind == "question" || rec.Kind == "decision" {
			if grp := strings.TrimSpace(cmp.Or(rec.StringProp("batchTitle"), rec.StringProp("groupTitle"))); grp != "" {
				meta = grp
			}
		}
		if rec.Kind == "comment" {
			meta = cmp.Or(strings.TrimSpace(rec.StringProp("author")), meta)
		}
		title := rowTitle(rec, meta)
		if b.Kind() == UnreadBadgeKind {
			meta = unreadMeta(rec, meta)
		}
		at := rec.UpdatedAt
		if at.IsZero() {
			at = rec.CreatedAt
		}
		out = append(out, DocRow{rec: rec, glyph: glyph, tone: tone, title: title, meta: meta, at: at})
	}
	slices.SortStableFunc(out, func(a, b DocRow) int {
		return cmp.Or(b.At().Compare(a.At()), cmp.Compare(a.Record().Kind, b.Record().Kind), cmp.Compare(a.Record().ID, b.Record().ID))
	})
	return out
}

func rowTitle(rec domain.Record, meta string) string {
	switch rec.Kind {
	case "turn":
		return OneLine(cmp.Or(strings.TrimSpace(rec.StringProp("title")), domain.TurnAnswer(rec), strings.TrimSpace(rec.StringProp("prompt")), rec.ID))
	case "comment":
		return OneLine(cmp.Or(strings.TrimSpace(rec.StringProp("title")), strings.TrimSpace(rec.StringProp("body")), rec.ID))
	}
	title := OneLine(rec.Title())
	if title == "" || title == rec.ID {
		title = OneLine(cmp.Or(strings.TrimSpace(rec.StringProp("slug")), meta, rec.ID))
	}
	return title
}

func unreadMeta(rec domain.Record, detail string) string {
	kind := kindWord(rec.Kind)
	detail = OneLine(detail)
	if rec.Kind == "turn" {
		detail = OneLine(rec.StringProp("harness"))
	}
	if detail == "" || strings.EqualFold(detail, kind) {
		return kind
	}
	return kind + " · " + detail
}

// HostOrPath returns the clean host/domain for a link URL or shortened path for a file/document.
func HostOrPath(rec domain.Record) string {
	if raw := strings.TrimSpace(rec.StringProp("url")); raw != "" {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			return strings.TrimPrefix(u.Hostname(), "www.")
		}
		return raw
	}
	if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
		return domain.ShortCwd(p)
	}
	if slug := strings.TrimSpace(rec.StringProp("slug")); slug != "" {
		return "/" + strings.TrimPrefix(slug, "/")
	}
	return ""
}

// CollectDocs gathers deduplicated document, link, and page rows for one pane, newest first.
func CollectDocs(s page.Snapshot, in PaneInput) []DocRow {
	seen := map[domain.Ref]bool{}
	var out []DocRow
	add := func(rec domain.Record) {
		if rec.Kind == "" || rec.ID == "" || rec.BoolProp("archived") || seen[rec.Ref()] {
			return
		}
		if rec.Kind == "document" && !in.IncludeCode && domain.ShouldFileAsCodeFile(rec) ||
			rec.Kind == domain.CodeFileKind && !in.IncludeCode ||
			rec.Kind != "document" && rec.Kind != domain.CodeFileKind && rec.Kind != "link" && rec.Kind != "page" {
			return
		}
		seen[rec.Ref()] = true
		glyph, tone := DocGlyph(rec.Kind)
		meta := HostOrPath(rec)
		title := strings.TrimSpace(rec.Title())
		if title == rec.ID { // Title falls back to the ID: a slug, path or host says more
			title = cmp.Or(strings.TrimSpace(rec.StringProp("slug")), meta, rec.ID)
		}
		at := rec.UpdatedAt
		if at.IsZero() {
			at = rec.CreatedAt
		}
		out = append(out, DocRow{rec: rec, glyph: glyph, tone: tone, title: title, meta: meta, at: at})
	}
	for _, rec := range in.Documents {
		add(rec)
	}
	for _, kind := range []string{"link", "page"} {
		for _, rec := range in.ExtraByPane[kind][in.Pane.ID] {
			add(rec)
		}
		if in.TaskID != "" {
			for _, rec := range in.ExtraByTask[kind][in.TaskID] {
				add(rec)
			}
		}
	}
	for _, rec := range relatedRecords(s, in) {
		add(rec)
	}
	slices.SortStableFunc(out, func(a, b DocRow) int {
		return cmp.Or(b.At().Compare(a.At()), cmp.Compare(a.Record().Kind, b.Record().Kind), cmp.Compare(a.Record().ID, b.Record().ID))
	})
	return out
}
