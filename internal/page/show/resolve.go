package show

import (
	"encoding/json"
	"iter"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/view"
)

// SettingNounDefaultShowView controls whether opening a record applies its noun schema's
// default Show view (and noun-stored per-origin overrides). Turning it off falls back to
// the universal generic Show view (`record.show`) unless an explicit active-view override
// was supplied.
const SettingNounDefaultShowView = "ui.noun_default_show_view"

const (
	sourceOverride     = "override"
	sourceViewOverride = "view_override"
	sourceNoun         = "noun"
	sourceFallback     = "fallback"
)

// SetOriginView records the active origin view token (for example "data:tree", "tasks",
// or "page:release-dash") used to check per-view Show overrides before opening a record.
func SetOriginView(origin string) page.Command {
	return page.Command{Name: "set_origin_view", Arg: origin}
}

// SetViewOverride applies (or clears when empty) an explicit active-view Show override
// for the currently opened record.
func SetViewOverride(viewID string) page.Command {
	return page.Command{Name: "set_view_override", Arg: viewID}
}

// SetOriginOverrides supplies a per-noun map of Show view overrides from the active origin
// view (for example a custom page's `showViews` map, with "*" as an optional wildcard).
func SetOriginOverrides(overrides map[string]string) page.Command {
	if len(overrides) == 0 {
		return page.Command{Name: "set_origin_overrides"}
	}
	raw, _ := json.Marshal(overrides)
	return page.Command{Name: "set_origin_overrides", Arg: string(raw)}
}

// SetNounShowView supplies a noun record's direct `showView` property value so Show
// resolves both `noun.showView` and `noun.views["show"]` through one path.
func SetNounShowView(kind, viewID string) page.Command {
	return page.Command{Name: "set_noun_show_view", Arg: kind + "=" + viewID}
}

// PickOriginView opens a view picker that writes a per-origin Show override
// (`views["show:<origin>"]`) for the current noun and active origin view.
func PickOriginView() page.Command {
	return page.Command{Name: "pick_origin_view"}
}

// ResolveView chooses the Show view ID for a record of kind using strict precedence:
//  1. Active view override (explicit override, then origin override map[kind] / map["*"])
//  2. Per-origin view override on the noun schema (`views["show:<origin>"]`) when enabled
//  3. Noun schema default (`showView`, then `views["show"]`) when enabled
//  4. Universal generic Show page fallback (`record.show`)
//
// Zero per-noun Go switches exist here: built-in and user-defined nouns share one path.
func ResolveView(
	kind string,
	sc domain.NounSchema,
	nounShowView string,
	origins []string,
	explicitOverride string,
	originOverrides map[string]string,
	nounDefaultEnabled bool,
) (viewID, source string) {
	if v := strings.TrimSpace(explicitOverride); v != "" {
		return v, sourceOverride
	}
	if len(originOverrides) > 0 {
		if v := strings.TrimSpace(originOverrides[kind]); v != "" {
			return v, sourceOverride
		}
		if v := strings.TrimSpace(originOverrides["*"]); v != "" {
			return v, sourceOverride
		}
	}
	if nounDefaultEnabled {
		for _, orig := range origins {
			if v := strings.TrimSpace(sc.Views["show:"+orig]); v != "" {
				return v, sourceViewOverride
			}
			if v := strings.TrimSpace(sc.Views["show@"+orig]); v != "" {
				return v, sourceViewOverride
			}
		}
		if v := strings.TrimSpace(nounShowView); v != "" {
			return v, sourceNoun
		}
		if v := strings.TrimSpace(sc.Views["show"]); v != "" {
			return v, sourceNoun
		}
	}
	return view.Generic, sourceFallback
}

// originCandidates returns deduplicated active-view origin keys ordered from most specific
// to least specific (e.g. "data:tree" then "data", or "page:release" then "custom_page").
func originCandidates(origin, prevPage string) []string {
	var out []string
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" || tok == "show" {
			return
		}
		for _, have := range out {
			if have == tok {
				return
			}
		}
		out = append(out, tok)
	}
	if o := strings.TrimSpace(origin); o != "" {
		add(o)
		if head, _, ok := strings.Cut(o, ":"); ok && head != "page" {
			add(head)
		}
	}
	add(prevPage)
	return out
}

func originMatchesFrom(origin, from string) bool {
	origin = strings.TrimSpace(origin)
	from = strings.TrimSpace(from)
	if origin == "" || from == "" {
		return false
	}
	if origin == from || strings.HasPrefix(origin, from+":") {
		return true
	}
	return from == "custom_page" && strings.HasPrefix(origin, "page:")
}

func parseOriginOverrides(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return nil
	}
	clean := make(map[string]string, len(m))
	for k, v := range m {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			clean[k] = v
		}
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

// wrapSchemas serves the already-fetched schemas slice to view.Cache so opening a record
// never queries Snapshot.Schemas() twice in the same epoch, while preserving optional
// LinkSource and relation-link capabilities.
func wrapSchemas(s page.Snapshot, schemas []domain.NounSchema) view.Source {
	base := schemaSource{snap: s, schemas: schemas}
	if ls, ok := s.(view.LinkSource); ok {
		return schemaLinkSource{base: base, links: ls}
	}
	return base
}

type schemaSource struct {
	snap    page.Snapshot
	schemas []domain.NounSchema
}

func (s schemaSource) Records(kind string) iter.Seq[domain.Record] { return s.snap.Records(kind) }
func (s schemaSource) Record(ref domain.Ref) (domain.Record, bool) { return s.snap.Record(ref) }
func (s schemaSource) Find(kind, search string) []domain.Record    { return s.snap.Find(kind, search) }
func (s schemaSource) Schemas() []domain.NounSchema                { return s.schemas }
func (s schemaSource) Style(kind string) (string, string)          { return s.snap.Style(kind) }
func (s schemaSource) Label(ref domain.Ref) string                 { return s.snap.Label(ref) }
func (s schemaSource) Projects(ref domain.Ref) []domain.Record     { return s.snap.Projects(ref) }
func (s schemaSource) Graph(ref domain.Ref, depth int) page.Graph  { return s.snap.Graph(ref, depth) }
func (s schemaSource) Flag(setting string, fallback bool) bool     { return s.snap.Flag(setting, fallback) }
func (s schemaSource) Dirty(ref domain.Ref) page.Dirty             { return dirtyIn(s.snap, ref) }
func (s schemaSource) OutIn(ref domain.Ref) page.OutIn             { return outIn(s.snap, ref) }
func (s schemaSource) OutInShort(ref domain.Ref) string            { return outInShort(s.snap, ref) }
func (s schemaSource) TrackedTasks(ref domain.Ref) []string        { return s.snap.TrackedTasks(ref) }
func (s schemaSource) LinkedTasks(ref domain.Ref) []string         { return s.snap.LinkedTasks(ref) }

type schemaLinkSource struct {
	base  schemaSource
	links view.LinkSource
}

func (s schemaLinkSource) Records(kind string) iter.Seq[domain.Record] { return s.base.Records(kind) }
func (s schemaLinkSource) Record(ref domain.Ref) (domain.Record, bool) { return s.base.Record(ref) }
func (s schemaLinkSource) Find(kind, search string) []domain.Record    { return s.base.Find(kind, search) }
func (s schemaLinkSource) Schemas() []domain.NounSchema                { return s.base.Schemas() }
func (s schemaLinkSource) Style(kind string) (string, string)          { return s.base.Style(kind) }
func (s schemaLinkSource) Label(ref domain.Ref) string                 { return s.base.Label(ref) }
func (s schemaLinkSource) Projects(ref domain.Ref) []domain.Record     { return s.base.Projects(ref) }
func (s schemaLinkSource) Graph(ref domain.Ref, d int) page.Graph      { return s.base.Graph(ref, d) }
func (s schemaLinkSource) Flag(set string, fb bool) bool               { return s.base.Flag(set, fb) }
func (s schemaLinkSource) Dirty(ref domain.Ref) page.Dirty             { return s.base.Dirty(ref) }
func (s schemaLinkSource) OutIn(ref domain.Ref) page.OutIn             { return s.base.OutIn(ref) }
func (s schemaLinkSource) OutInShort(ref domain.Ref) string            { return s.base.OutInShort(ref) }
func (s schemaLinkSource) TrackedTasks(ref domain.Ref) []string        { return s.base.TrackedTasks(ref) }
func (s schemaLinkSource) LinkedTasks(ref domain.Ref) []string         { return s.base.LinkedTasks(ref) }
func (s schemaLinkSource) Links(rec domain.Record) []view.Link         { return s.links.Links(rec) }
