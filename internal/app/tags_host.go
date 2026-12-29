package app

import (
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageTags pageID = "tags"

func (a *App) openTags() dispatch.Result {
	a.switchPage(pageTags)
	return dispatch.Result{Message: "Page -> Tags"}
}

// tagsInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) tagsInNavigation() bool { return u.settingBool(domain.TagsPageSetting, true) }

func (u *uiState) tagsPickerItems() []picker.Item {
	if !u.tagsInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageTags), Label: "# Tags (What Each Tag Does)", Badge: "page",
		Detail: "What a tag fills in, which agent it starts, and what it makes", Color: "pink",
	}}
}

// tagUses remembers how many records have each tag. Counting reads every record, so the number
// may be a minute old.
type tagUses struct {
	counts map[string]int
	at     time.Time
}

func (t *tagUses) get(now time.Time, count func() map[string]int) map[string]int {
	if t.counts == nil || now.Sub(t.at) > time.Minute {
		t.counts, t.at = count(), now
	}
	return t.counts
}

func (a *App) tagsInUse(now time.Time) map[string]int {
	return a.tagUses.get(now, a.activeTagCounts)
}

// TagsInUse is how many records have each tag, by its name in lower case.
func (d pageSnapshot) TagsInUse() map[string]int {
	return d.app.tagsInUse(d.Now())
}

// tagForm asks for the values of one part of a tag, with the fields of the noun that the part is
// about. It is false when the arguments do not say which tag, or say the value already.
func (a *App) tagForm(args map[string]any) bool {
	text := func(name string) string { return strings.TrimSpace(domain.FormatValue(args[name])) }
	name, part, noun := domain.NormalizeTagName(text("tag")), text("part"), text("noun")
	if name == "" || text("value") != "" || args["values"] != nil {
		return false
	}
	if part == "" {
		part = domain.TagItself
	}
	if noun == "" {
		noun = domain.TagEveryNoun
	}
	var tag domain.Record
	for _, rec := range a.ui.cachedTags() {
		if strings.EqualFold(domain.NormalizeTagName(rec.StringProp("name")), name) {
			tag = rec
		}
	}
	if part == domain.TagMade {
		noun = tag.StringProp(domain.TagMakes)
	}
	schema, ok := domain.TagPartSchema(a.ui.cachedSchemas(), part, noun)
	if !ok {
		return false
	}
	values, start := tag.TagPart(part, noun), 0
	if part == domain.TagItself && tag.ID == "" {
		values = map[string]any{"name": name}
	}
	fields := make([]form.Field, 0, len(schema.Properties))
	for i, spec := range schema.Properties {
		if spec.Name == text("prop") {
			start = i
		}
		f := form.Field{Name: spec.Name, Label: spec.Label, Type: effectiveFieldType(spec, values[spec.Name]), Options: spec.Options, TargetKind: spec.TargetKind, Value: values[spec.Name]}
		if f.Label == "" {
			f.Label = domain.HumanName(spec.Name)
		}
		fields = append(fields, f)
	}
	a.beginDraftOn(domain.Record{Kind: schema.Kind}, start, fields, nil, nil, func(next map[string]any) {
		changed := map[string]any{}
		for key, value := range next {
			if now := domain.FormatValue(value); now == domain.FormatValue(values[key]) {
				continue
			} else if now == "" {
				value = nil
			}
			changed[key] = value
		}
		if len(changed) == 0 {
			return
		}
		out := maps.Clone(args)
		delete(out, "prop")
		out["values"] = changed
		_ = a.runAction("tag.customize", out)
		a.refreshCacheIfNeeded()
	})
	return true
}

func (a *App) openPagePicker(p page.Page, e page.Pick) {
	items := make([]picker.Item, len(e.Choices))
	for i, c := range e.Choices {
		items[i] = picker.Item{ID: c.ID, Label: c.Label, Detail: c.Detail, Badge: c.Badge, Color: c.Color}
	}
	choose := func(id string) {
		if e.Action == "" {
			a.do(p, page.Command{Name: e.Arg, Arg: id})
			return
		}
		args := make(map[string]any, len(e.Args)+1)
		for k, v := range e.Args {
			args[k] = v
		}
		args[e.Arg] = id
		a.runAction(e.Action, args)
	}
	if e.Many {
		selected := map[string]bool{}
		for _, id := range e.Selected {
			selected[id] = true
		}
		ask := form.DropdownAsk{FieldIdx: -1, Title: e.Title, MultiSelect: true, Items: items, Selected: selected, Everything: e.Everything, Notice: e.Notice, NoticeTone: e.NoticeTone}
		a.openDropdownDialog(ask, false, func(ids []string) { choose(strings.Join(ids, ",")) }, nil, nil)
		return
	}
	a.openPickerWith(picker.Ask{Title: e.Title, Hint: e.Hint, Notice: e.Notice, NoticeTone: e.NoticeTone, Items: items, Insert: true}, false, false, func(item picker.Item) { choose(item.ID) })
	a.enablePickerCreate(e.Create)
}
