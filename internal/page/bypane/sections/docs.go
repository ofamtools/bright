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

// DocRow is one clickable row in the broken-out Documents & Links section.
type DocRow struct {
	rec                      domain.Record
	glyph, tone, title, meta string
	at                       time.Time
}

func (d DocRow) ID() string            { return d.rec.Ref().String() }
func (d DocRow) Record() domain.Record { return d.rec }
func (d DocRow) Glyph() string         { return d.glyph }
func (d DocRow) Tone() string          { return d.tone }
func (d DocRow) Title() string         { return d.title }
func (d DocRow) Meta() string          { return d.meta }
func (d DocRow) At() time.Time         { return d.at }

// DocIDs extracts the stable row keys for a slice of DocRow items.
func DocIDs(rows []DocRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID()
	}
	return out
}

// DocGlyph returns the display glyph and semantic tone for a document, link, or page.
func DocGlyph(kind string) (glyph, tone string) {
	switch kind {
	case "link":
		return "↗", "cyan"
	case "page":
		return "◫", "violet"
	default:
		return "▤", "emerald"
	}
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
