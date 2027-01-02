package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/store"
)

// The host side of the page of a release.

func (d pageSnapshot) Release(version string) (domain.Release, bool) {
	return buildinfo.Release(version)
}

func (d pageSnapshot) Default(ref domain.Ref) (domain.Builtin, bool) { return store.Default(ref) }

// Members are the things of one sort that a value can hold: the pages of the page menu, the
// properties that refer to a record, the nouns, or else the records of the noun with that name.
func (d pageSnapshot) Members(word string) []page.Choice {
	switch word {
	case "page":
		return d.lib.pinnablePages()
	case "reference":
		return referenceProps(d.Schemas())
	case domain.OffLimitsWord:
		return d.app.offLimitsChoices()
	case "noun":
		var out []page.Choice
		for _, sc := range d.Schemas() {
			out = append(out, page.Choice{ID: sc.Kind, Label: cmp.Or(sc.Plural, sc.Kind), Detail: sc.Description, Badge: sc.Kind, Color: sc.Color})
		}
		return out
	}
	if !slices.ContainsFunc(d.Schemas(), func(sc domain.NounSchema) bool { return sc.Kind == word }) {
		return nil
	}
	var out []page.Choice
	for _, rec := range d.Latest(word, 200) {
		out = append(out, page.Choice{ID: rec.ID, Label: d.Label(rec.Ref()), Detail: rec.StringProp("description"), Badge: word})
	}
	slices.SortFunc(out, func(a, b page.Choice) int { return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	return out
}

func (l *library) pinnablePages() []page.Choice {
	var out []page.Choice
	for _, p := range pinnableAuxPages {
		out = append(out, page.Choice{ID: p.token, Label: p.icon + " " + p.label, Detail: p.hint, Badge: "page", Color: p.color})
	}
	for _, rec := range l.latestRecords("page", 200) {
		out = append(out, page.Choice{ID: "page:" + rec.ID, Label: rec.Title(), Badge: "own page"})
	}
	return out
}

func referenceProps(schemas []domain.NounSchema) []page.Choice {
	var out []page.Choice
	for _, sc := range schemas {
		for _, p := range sc.Properties {
			if p.Type == domain.PropRef && !slices.ContainsFunc(out, func(c page.Choice) bool { return c.ID == p.Name }) {
				out = append(out, page.Choice{ID: p.Name, Label: cmp.Or(p.Label, p.Name), Detail: "refers to a " + cmp.Or(p.TargetKind, "record"), Badge: p.Name})
			}
		}
	}
	return out
}

// openRelease opens the page of a release: the one asked for, or that of this window.
func (a *App) openRelease(version string) (dispatch.Result, error) {
	if !a.ui.settingBool(domain.WhatsNewReleaseSetting, true) {
		return dispatch.Result{}, fmt.Errorf("release pages are off: %s turns them on", domain.WhatsNewReleaseSetting)
	}
	if version != "" {
		if !strings.HasPrefix(version, "v") {
			version = "v" + version
		}
		if !slices.ContainsFunc(a.changeRecords(""), func(r domain.Record) bool { return r.StringProp("version") == version }) && !whatsnew.StillReading(newPageSnapshot(a)) {
			return dispatch.Result{}, fmt.Errorf("What's new has no release %s", version)
		}
	}
	a.openWhatsNew()
	a.tell(pageWhatsNew, page.Command{Name: "release", Arg: version})
	return dispatch.Result{Message: strings.TrimSpace("Page -> Release " + version)}, nil
}
