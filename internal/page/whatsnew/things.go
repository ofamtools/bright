package whatsnew

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/keybind"
	"bright/internal/page/value"
)

// ownText is the choice of a picker that asks for a text instead.
const ownText = "(own text)"

// Thing is one line of a release: a change, or something that the release added, changed
// or removed, together with its record as it is now.
type Thing struct {
	section string
	item    domain.ReleaseItem // empty for a change
	rec     domain.Record      // the change, setting, noun or binding (that of an action, too)
	has     bool
	differs bool // the user has something else than Bright comes with
	action  page.Action
	spec    domain.PropertySpec // of a setting's value
	view    domain.ValueView
}

// Section is the heading that a thing stands under, and ID tells it from the others there.
func (t Thing) Section() string { return t.section }
func (t Thing) ID() string      { return cmp.Or(t.item.Now.ID, t.rec.ID) }

// Record is the thing as it is stored here now. What is not here has none, and an action or a page of
// Bright neither.
func (t Thing) Record() (domain.Record, bool) { return t.rec, t.has }

// ChangesFrom are the lines of news that belong to the release with this ID, in their order.
func ChangesFrom(s page.Snapshot, releaseID string) []domain.Record {
	recs := slices.DeleteFunc(slices.Clone(changesIn(s, "")), func(r domain.Record) bool { return r.StringProp("releaseId") != releaseID })
	slices.SortFunc(recs, func(a, b domain.Record) int { return cmp.Compare(place(a), place(b)) })
	return recs
}

// Things are the keys, settings, actions, pages and nouns that a release added, changed or removed.
func Things(s page.Snapshot, rel domain.Release) []Thing {
	var out []Thing
	h, _ := s.(page.ReleaseHistory)
	for _, it := range rel.Keys {
		row := Thing{section: secKeys, item: it}
		row.rec, row.has = s.Record(domain.Ref{Kind: "binding", ID: it.Now.ID})
		if def, ok := defaultOf(h, it.Now.ID); ok && row.has {
			row.differs = row.rec.StringProp("key") != def.Key || !keybind.On(row.rec)
		}
		out = append(out, row)
	}
	for _, it := range rel.Settings {
		out = append(out, settingRow(s, it))
	}
	if len(rel.Actions) > 0 {
		out = append(out, actionRows(s, rel.Actions)...)
	}
	for _, it := range rel.Pages {
		out = append(out, Thing{section: secPages, item: it})
	}
	for _, it := range rel.Nouns {
		row := Thing{section: secNouns, item: it}
		row.rec, row.has = s.Record(domain.Ref{Kind: "noun", ID: it.Now.ID})
		out = append(out, row)
	}
	return out
}

func defaultOf(h page.ReleaseHistory, binding string) (domain.Builtin, bool) {
	if h == nil {
		return domain.Builtin{}, false
	}
	return h.Default(domain.Ref{Kind: "binding", ID: binding})
}

func settingRow(s page.Snapshot, it domain.ReleaseItem) Thing {
	row := Thing{section: secSettings, item: it}
	row.rec, row.has = s.Record(domain.Ref{Kind: "setting", ID: it.Now.ID})
	if !row.has {
		return row
	}
	row.spec, row.view = value.OfSetting(s, row.rec)
	row.differs = row.view.Changed()
	return row
}

// actionRows finds each action in the catalog and its binding, an enabled one before others.
func actionRows(s page.Snapshot, items []domain.ReleaseItem) []Thing {
	specs, bound := map[string]page.Action{}, map[string]domain.Record{}
	if cat, ok := s.(page.ActionCatalog); ok {
		for _, a := range cat.Actions() {
			specs[a.ID] = a
		}
	}
	for b := range s.Records("binding") {
		id := b.StringProp("action")
		if had, ok := bound[id]; !ok || !keybind.On(had) && keybind.On(b) {
			bound[id] = b
		}
	}
	out := make([]Thing, len(items))
	for i, it := range items {
		out[i] = Thing{section: secActions, item: it, action: specs[it.Now.ID]}
		out[i].rec, out[i].has = bound[it.Now.ID]
	}
	return out
}

// gone is true for what this build has no more, whichever release took it out.
func gone(row Thing) bool {
	switch row.section {
	case secSettings, secKeys, secNouns:
		return row.item.What == domain.ReleaseRemoved || !row.has
	case secActions:
		return row.item.What == domain.ReleaseRemoved || row.action.ID == ""
	}
	return row.item.What == domain.ReleaseRemoved
}

// Shelf is what is done with the things of a release in the row where they stand. Every page that lists
// them has one.
type Shelf struct {
	marked int    // the choice that h and l are on, or -1
	said   string // what to say when the change that was asked for is made
	coming string // the version that brings the things, while this window does not have it
	plain  bool   // without the IDs of settings and actions
}

func NewShelf() Shelf { return Shelf{marked: -1} }

// Of says which release the things came with. Such a shelf shows no IDs. out is false while the release is
// not out.
func (v *Shelf) Of(s page.Snapshot, version string, out bool) {
	v.plain, v.coming = true, ""
	if version != "" && (!out || windowOf(s).newer(version)) {
		v.coming = version
	}
}

// Unmark is for a cursor that went on to another row.
func (v *Shelf) Unmark() { v.marked = -1 }

// Finish says what was changed, or why it was not.
func (v *Shelf) Finish(err error) []page.Effect {
	said := v.said
	v.said = ""
	switch {
	case err != nil:
		return []page.Effect{page.Status{Text: err.Error(), IsErr: true}}
	case said != "":
		return []page.Effect{page.Status{Text: said}}
	}
	return nil
}

// inPlace is true when all choices of a setting are on the row.
func inPlace(row Thing, cols Columns) bool {
	return row.section == secSettings && !gone(row) && value.Fits(row.view, cols.ValueW)
}

// Mark puts the cursor on the next or the previous choice of a setting.
func (v *Shelf) Mark(step int, row Thing, cols Columns) {
	if !inPlace(row, cols) {
		return
	}
	at := v.marked
	if at < 0 {
		at = row.view.At()
	}
	v.marked = max(0, min(at+step, len(row.view.Choices)-1))
}

// Command does something with a thing: open, setting, toggle, run, or broken, which is the key b that gives
// a key. apply_key and apply_value come back from the dialogs that these open.
func (v *Shelf) Command(name, arg string, row Thing, cols Columns, s page.Snapshot) []page.Effect {
	tell := func(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }
	if gone(row) {
		return tell(v.missing(row))
	}
	switch name {
	case "open":
		return v.enter(row, cols, s)
	case "setting":
		if row.section == secSettings {
			return []page.Effect{page.Open{Ref: row.rec.Ref()}}
		}
	case "toggle":
		switch {
		case row.section == secSettings && inPlace(row, cols):
			next := v.marked
			if next < 0 {
				next = (row.view.At() + 1) % len(row.view.Choices)
			}
			return v.set(row, row.view.Choices[next])
		case row.section == secSettings:
			return v.enter(row, cols, s)
		case row.has && (row.section == secKeys || row.section == secActions):
			return v.saying(keybind.Toggle(row.rec))
		}
	case "run":
		switch {
		case row.section == secActions:
			return []page.Effect{page.Ask{Action: row.action.ID}}
		case row.section == secKeys:
			return []page.Effect{page.Ask{Action: row.rec.StringProp("action")}}
		}
	case "broken": // the key b, which gives a key on the Nouns page too
		if row.section == secKeys || row.section == secActions {
			return askForKey(row)
		}
	case "apply_key":
		bindings := slices.Collect(s.Records("binding"))
		if row.has {
			return v.saying(keybind.Rebind(bindings, row.rec, arg))
		}
		return v.saying(keybind.Bind(bindings, row.action, arg))
	case "apply_value":
		if arg == ownText {
			return askForText(row)
		}
		return v.set(row, arg)
	}
	return nil
}

func askForKey(row Thing) []page.Effect {
	id, title, mode, key := row.action.ID, row.action.Title, row.action.Mode, ""
	if row.has {
		id, mode, key = row.rec.StringProp("action"), row.rec.StringProp("mode"), row.rec.StringProp("key")
		title = cmp.Or(title, row.rec.StringProp("label"))
	}
	return []page.Effect{page.Prompt{
		Title:   "Key for " + cmp.Or(title, id) + " (" + id + ")",
		Hint:    "Mode: " + cmp.Or(mode, "normal") + " · e.g. s, g t, ctrl+r · empty disables · Enter saves",
		Initial: key,
		Arg:     "apply_key",
	}}
}

func askForText(row Thing) []page.Effect {
	_, rest := value.Text(row.view)
	if row.view.Kind == domain.ValueSeveral {
		rest = "list of " + row.view.Word + "s, separated by commas"
	}
	return []page.Effect{page.Prompt{
		Title: row.rec.Title(), Body: row.rec.StringProp("description"), Hint: rest + " · Enter saves",
		Initial: row.rec.StringProp("value"), Arg: "apply_value",
	}}
}

func (v *Shelf) saying(said string, out []page.Effect) []page.Effect {
	v.said = said
	return out
}

// enter goes to where a row is worked on, or changes a setting that has no room for its
// choices.
func (v *Shelf) enter(row Thing, cols Columns, s page.Snapshot) []page.Effect {
	switch row.section {
	case secSettings:
		if !inPlace(row, cols) {
			return pickValue(row, s)
		}
		if v.marked >= 0 && v.marked != row.view.At() {
			return v.set(row, row.view.Choices[v.marked])
		}
	case secActions:
		if !row.has {
			return []page.Effect{page.Open{Ref: domain.Ref{Kind: "noun", ID: row.action.Noun}}}
		}
	case secPages:
		return []page.Effect{page.Run{Action: "ui.page.goto", Args: map[string]any{"page": row.item.Now.ID}}}
	}
	return []page.Effect{page.Open{Ref: row.rec.Ref()}}
}

func pickValue(row Thing, s page.Snapshot) []page.Effect {
	view := row.view
	var choices []page.Choice
	if h, ok := s.(page.ReleaseHistory); ok && (view.Kind == domain.ValueRecord || view.Kind == domain.ValueSeveral) {
		choices = h.Members(view.Word)
	}
	if len(choices) == 0 {
		for _, c := range view.Choices {
			choices = append(choices, page.Choice{ID: c, Label: c})
		}
	}
	if len(choices) == 0 || view.Kind == domain.ValueFree {
		return askForText(row)
	}
	pick := page.Pick{Title: row.rec.Title(), Hint: row.rec.StringProp("description"), Arg: "apply_value"}
	if view.Kind == domain.ValueSeveral {
		pick.Many, pick.Selected = true, view.Picked
		for _, id := range view.Picked { // never lose one that Bright does not know
			if !slices.ContainsFunc(choices, func(c page.Choice) bool { return c.ID == id }) {
				choices = append(choices, page.Choice{ID: id, Label: id})
			}
		}
	}
	for i, c := range choices {
		switch {
		case !pick.Many && c.ID == view.Now:
			choices[i].Badge = "now"
		case !pick.Many && view.HasDefault && c.ID == view.Default:
			choices[i].Badge = "default"
		}
	}
	if view.Kind == domain.ValueKnown {
		choices = append(choices, page.Choice{ID: ownText, Label: "Another " + view.Word + "…", Detail: "Type its name"})
	}
	pick.Choices = choices
	return []page.Effect{pick}
}

// set stores a value in the form that the setting has always had.
func (v *Shelf) set(row Thing, text string) []page.Effect {
	var val any = strings.TrimSpace(text)
	switch {
	case row.spec.Type == domain.PropBool:
		val = text == "on"
	case row.spec.Type == domain.PropInt:
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			return []page.Effect{page.Status{Text: strconv.Quote(text) + " is not a number", IsErr: true}}
		}
		val = n
	case row.view.Kind == domain.ValueSeveral:
		val = strings.Join(domain.MergeList(row.view.Picked, domain.Strings(text)), ",")
	}
	v.marked = -1
	v.said = row.rec.Title() + " -> " + cmp.Or(domain.FormatValue(val), "empty")
	if row.spec.Type == domain.PropBool {
		v.said = row.rec.Title() + " -> " + text
	}
	return []page.Effect{page.Run{Action: "record.set", Args: map[string]any{"kind": "setting", "id": row.rec.ID, "key": "value", "value": val}}}
}

// Name is its title, and What says whether it is new, changed or removed.
func (t Thing) Name() string { return cmp.Or(t.item.Now.Title, t.item.Now.ID) }
func (t Thing) What() string { return t.item.What }
