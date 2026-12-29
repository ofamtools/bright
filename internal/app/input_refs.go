package app

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
)

const (
	refPillsSetting     = "ui.ref_pills"
	refLinkKindsSetting = "ui.ref_link_kinds"
	mentionsEdge        = "mentions"
)

// FindRef finds the record that a reference in a text names. See refpill.Finder.
func (d pageSnapshot) FindRef(kind, id string) (refpill.Target, bool) {
	if !d.ui.settingBool(refPillsSetting, true) {
		return refpill.Target{}, false
	}
	rec, ok := d.app.findRef(kind, id)
	if !ok {
		return refpill.Target{}, false
	}
	icon, _, _ := d.ui.nounStyle(rec.Kind, render.Palette{})
	return refpill.Target{Ref: rec.Ref(), Label: icon + " " + refLabel(rec)}, true
}

func refLabel(rec domain.Record) string {
	title := rec.Title()
	if title == "" || title == rec.ID {
		title = rec.DerivedLabel()
	}
	return cmp.Or(title, rec.ID)
}

// findRef looks among the loaded records only, because pages ask for it while they draw.
// Without a kind it is the noun whose IDs begin like this one.
func (a *App) findRef(kind, id string) (domain.Record, bool) {
	if kind != "" {
		return a.lookupDot(domain.Ref{Kind: kind, ID: id})
	}
	for _, sc := range a.ui.nounSchemas() {
		if !domain.IDMayBeOf(id, sc.Kind) {
			continue
		}
		if rec, ok := a.lookupDot(domain.Ref{Kind: sc.Kind, ID: id}); ok {
			return rec, true
		}
	}
	return domain.Record{}, false
}

// mentions are links to the records that the text of rec names, so that they are among its
// dots: . and , move the focus over them and enter opens one. ui.ref_link_kinds says for which
// nouns.
func (a *App) mentions(rec domain.Record) []domain.Relation {
	if !a.ui.settingBool(refPillsSetting, true) || !slices.Contains(refLinkKinds(a.ui.settingString(refLinkKindsSetting, "task, checklist_item, document")), rec.Kind) {
		return nil
	}
	var out []domain.Relation
	for _, prop := range []string{"title", "body"} {
		for _, tok := range domain.RefTokens(rec.StringProp(prop)) {
			if to, ok := a.findRef(tok.Kind, tok.ID); ok {
				out = append(out, domain.Relation{From: rec.Ref(), Edge: mentionsEdge, To: to.Ref()})
			}
		}
	}
	return out
}

func refLinkKinds(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

// clickRefPill opens the record of a clicked pill. It is false when none of the zones is one.
func (a *App) clickRefPill(hits []render.HitZone) bool {
	at := slices.IndexFunc(hits, func(z render.HitZone) bool { return z.Kind == refpill.HitKind })
	if at < 0 || a.pageEditing() {
		return false
	}
	kind, id, _ := strings.Cut(hits[at].ID, ":")
	if err := a.openDotTarget(domain.Ref{Kind: kind, ID: id}); err != nil {
		a.ui.setStatus(err.Error(), true)
	}
	return true
}

// withRefPicker adds /ref to the commands: first when it is typed in full, and otherwise second,
// so that the best match stays selected.
func withRefPicker(query string, items []prefixItem) []prefixItem {
	if !strings.HasPrefix("ref", strings.ToLower(query)) {
		return items
	}
	at := min(1, len(items))
	if len(query) == len("ref") {
		at = 0
	}
	return slices.Insert(items, at, prefixItem{
		label: "/ref", badge: "picker", detail: "Choose a noun and a record, and insert a reference to it", color: "cyan", picksRef: true,
	})
}

// openRefPicker asks for a noun, unless kind is one, and then for one of its records. It puts a
// reference to it at the caret in place of the last back runes.
func (a *App) openRefPicker(back int, kind string) {
	target, ok := a.activeTextTarget(true)
	if !ok {
		a.ui.setStatus("Focus a textbox or modal input first", true)
		return
	}
	insert := func(kind string) func(picker.Item) {
		return func(it picker.Item) {
			target.replaceToken(back, domain.Ref{Kind: kind, ID: it.ID}.Written()+" ", false)
			a.ui.setStatus("Inserted a reference to "+it.Label, false)
		}
	}
	nest := a.ui.hasOverlay()
	if kind != "" {
		a.openPickerWith(picker.Ask{
			Title: "Insert a reference: " + kind, Hint: "Choose a record", Items: a.referenceItems(kind, true), Insert: true,
		}, nest, false, insert(kind))
		a.enablePickerCreate(kind)
		return
	}
	a.openPickerWith(picker.Ask{
		Title: "Insert a reference (/ref)", Hint: "Choose a noun (enter opens its records)",
		Items: a.referenceItems("noun", true), CanDrill: true, Insert: true,
	}, nest, false, func(noun picker.Item) {
		a.pushPicker("Insert a reference: "+noun.Label, "Choose a record (h back to nouns)", a.referenceItems(noun.ID, true), false, true, insert(noun.ID))
		a.enablePickerCreate(noun.ID)
	})
}

// refPrefixCandidates complete a reference that is being typed: first the noun, then the
// record. A reference that already names a record has none, so enter keeps its usual meaning.
func (a *App) refPrefixCandidates(query string) []prefixItem {
	written := strings.TrimPrefix(domain.RefTokenPrefix, "/") + query
	if toks := domain.RefTokens("/" + written); len(toks) == 1 {
		if _, ok := a.findRef(toks[0].Kind, toks[0].ID); ok {
			return nil
		}
	}
	kind, search, picked := strings.Cut(query, ":")
	if !picked {
		var out []prefixItem
		for _, it := range a.referenceItems("noun", true) {
			if containsFold(it.ID, query) || containsFold(it.Label, query) {
				out = append(out, prefixItem{label: it.Label, next: domain.RefTokenPrefix + it.ID + ":", badge: "noun", detail: it.Detail, color: a.ui.nounColorName(it.ID)})
			}
		}
		return append(out, a.lib.recordCandidates(query, 20, func(rec domain.Record) bool { return containsFold(rec.ID, query) })...)
	}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), search)
	return a.lib.recordsOfKind(kind, 60, func(rec domain.Record) bool {
		if matcher.IsEmpty() {
			return true
		}
		_, ok := matcher.MatchFields(refLabel(rec), refLabel(rec), rec.ID)
		return ok
	})
}

// recordCandidates offers the records of any noun whose ID begins like the typed one.
func (l *library) recordCandidates(id string, limit int, match func(domain.Record) bool) []prefixItem {
	var out []prefixItem
	for _, sc := range l.ui.nounSchemas() {
		if len(out) < limit && domain.IDMayBeOf(id, sc.Kind) {
			out = append(out, l.recordsOfKind(sc.Kind, limit-len(out), match)...)
		}
	}
	return out
}

func (l *library) recordsOfKind(kind string, limit int, match func(domain.Record) bool) []prefixItem {
	var out []prefixItem
	for _, rec := range l.latestRecords(kind, 500) {
		if len(out) == limit {
			break
		}
		if match(rec) {
			out = append(out, prefixItem{
				label: refLabel(rec), insert: rec.Ref().Written(), badge: kind, detail: rec.ID, color: l.ui.nounColorName(kind),
			})
		}
	}
	return out
}

func containsFold(text, part string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(part))
}
