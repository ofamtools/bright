package view

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// releaseShort is @release: in which release the work for a record went out, or how it goes on.
func (b *binder) releaseShort(rec domain.Record) string {
	if src, ok := underlying(b.src).(page.Releases); ok {
		return src.OutInShort(rec.Ref())
	}
	return ""
}

// releases says it in full, one group for each part with a title.
func (b *binder) releases(rec domain.Record) []group {
	src, ok := underlying(b.src).(page.Releases)
	if !ok {
		return nil
	}
	var out []group
	for _, part := range src.OutIn(rec.Ref()).Parts {
		g := group{vars: map[string]string{"title": part.Title}}
		for _, row := range part.Rows {
			vars := map[string]string{"sign": row.Sign, "tone": row.Tone, "name": row.Name, "says": row.Says, "when": row.When}
			if row.Main {
				vars["main"] = "true"
			}
			g.items = append(g.items, item{rec: rec, home: row.Open, vars: vars})
		}
		out = append(out, g)
	}
	return out
}
