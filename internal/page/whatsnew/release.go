package whatsnew

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/keybind"
	"bright/internal/page/list"
	"bright/internal/page/value"
)

// The sections of a release, in their order.
const (
	secChanges  = "What changed"
	secKeys     = "Keys"
	secSettings = "Settings"
	secActions  = "Actions"
	secPages    = "Pages"
	secNouns    = "Nouns"
)

// ownText is the choice of a picker that asks for a text instead.
const ownText = "(own text)"

// releaseRow is one line of a release: a change, or something that the release added, changed
// or removed, together with its record as it is now.
type releaseRow struct {
	section string
	item    domain.ReleaseItem // empty for a change
	rec     domain.Record      // the change, setting, noun or binding (that of an action, too)
	has     bool
	differs bool // the user has something else than Bright comes with
	action  page.Action
	spec    domain.PropertySpec // of a setting's value
	view    domain.ValueView
}

// releaseView is the page of one release: everything about it in sections, usable in place.
type releaseView struct {
	version string // "" while the list of all releases is shown
	cursor  list.List
	marked  int    // the choice that h and l are on, or -1
	said    string // what to say when the change that was asked for is made
	w, h    int
}

func releasesOn(s page.Snapshot) (page.ReleaseHistory, bool) {
	h, ok := s.(page.ReleaseHistory)
	return h, ok && s.Flag(domain.WhatsNewReleaseSetting, true)
}

func (v *releaseView) shown() bool  { return v.version != "" }
func (v *releaseView) name() string { return v.version }
func (v *releaseView) close()       { v.version = "" }

func (v *releaseView) show(version string) {
	v.version, v.marked, v.said = version, -1, ""
	v.cursor.Reset()
}

// versions are the releases with an entry, newest first.
func versions(s page.Snapshot) []string {
	var out []string
	for _, rec := range s.Find("change", "") {
		out = append(out, rec.StringProp("version"))
	}
	slices.SortFunc(out, func(a, b string) int {
		va, vb := versionParts(a), versionParts(b)
		return slices.Compare(vb[:], va[:])
	})
	return slices.Compact(out)
}

// beside is the next newer (-1) or older (1) release, or "".
func (v *releaseView) beside(s page.Snapshot, step int) string {
	all := versions(s)
	if at := slices.Index(all, v.version) + step; at >= 0 && at < len(all) && slices.Contains(all, v.version) {
		return all[at]
	}
	return ""
}

func changesOf(s page.Snapshot, version string) []domain.Record {
	recs := slices.DeleteFunc(slices.Clone(s.Find("change", "")), func(r domain.Record) bool { return r.StringProp("version") != version })
	slices.SortFunc(recs, func(a, b domain.Record) int { return cmp.Compare(place(a), place(b)) })
	return recs
}

func (v *releaseView) rows(s page.Snapshot) []releaseRow {
	var out []releaseRow
	for _, rec := range changesOf(s, v.version) {
		out = append(out, releaseRow{section: secChanges, rec: rec, has: true})
	}
	h, ok := releasesOn(s)
	if !ok {
		return out
	}
	rel, ok := h.Release(v.version)
	if !ok {
		return out
	}
	for _, it := range rel.Keys {
		row := releaseRow{section: secKeys, item: it}
		row.rec, row.has = s.Record(domain.Ref{Kind: "binding", ID: it.Now.ID})
		if def, ok := h.Default(domain.Ref{Kind: "binding", ID: it.Now.ID}); ok && row.has {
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
		out = append(out, releaseRow{section: secPages, item: it})
	}
	for _, it := range rel.Nouns {
		row := releaseRow{section: secNouns, item: it}
		row.rec, row.has = s.Record(domain.Ref{Kind: "noun", ID: it.Now.ID})
		out = append(out, row)
	}
	return out
}

func settingRow(s page.Snapshot, it domain.ReleaseItem) releaseRow {
	row := releaseRow{section: secSettings, item: it}
	row.rec, row.has = s.Record(domain.Ref{Kind: "setting", ID: it.Now.ID})
	if !row.has {
		return row
	}
	row.spec, row.view = value.OfSetting(s, row.rec)
	row.differs = row.view.Changed()
	return row
}

// actionRows finds each action in the catalog and its binding, an enabled one before others.
func actionRows(s page.Snapshot, items []domain.ReleaseItem) []releaseRow {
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
	out := make([]releaseRow, len(items))
	for i, it := range items {
		out[i] = releaseRow{section: secActions, item: it, action: specs[it.Now.ID]}
		out[i].rec, out[i].has = bound[it.Now.ID]
	}
	return out
}

// gone is true for what this build has no more, whichever release took it out.
func gone(row releaseRow) bool {
	switch row.section {
	case secSettings, secKeys, secNouns:
		return row.item.What == domain.ReleaseRemoved || !row.has
	case secActions:
		return row.item.What == domain.ReleaseRemoved || row.action.ID == ""
	}
	return row.item.What == domain.ReleaseRemoved
}

func (v *releaseView) focused(s page.Snapshot) (releaseRow, bool) {
	rows := v.rows(s)
	if len(rows) == 0 {
		return releaseRow{}, false
	}
	return rows[v.cursor.At(len(rows))], true
}

// change is the change under the cursor, if one is.
func (v *releaseView) change(s page.Snapshot) (domain.Record, bool) {
	row, ok := v.focused(s)
	return row.rec, ok && row.section == secChanges
}

func (v *releaseView) facts(s page.Snapshot) page.Facts {
	rows := v.rows(s)
	n := len(rows)
	top, bottom := v.cursor.ViewRange(n)
	f := page.Facts{
		Cursor: page.Cursor{
			At: v.cursor.At(n), Size: n, Chrome: relHead + relFoot, RowHeight: 1,
			ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
		},
		Badge: page.Badge{Text: "✦ " + v.version, Color: "sky"},
		Extra: map[string]string{"drawer": "open", "release": "open"},
	}
	if row, ok := v.focused(s); ok && row.has {
		f.Focused, f.HasFocused = row.rec, true
	}
	return f
}

func firstOfSection(rows []releaseRow, i int) bool {
	return i == 0 || i < len(rows) && rows[i].section != rows[i-1].section
}

func sectionHeight(rows []releaseRow, i int, first bool) int {
	switch {
	case first:
		return 2
	case firstOfSection(rows, i):
		return 3
	}
	return 1
}

func (v *releaseView) do(in page.Intent, s page.Snapshot) []page.Effect {
	rows := v.rows(s)
	n, before := len(rows), v.cursor.At(len(rows))
	var out []page.Effect
	switch in := in.(type) {
	case page.Select:
		v.cursor.Select(in.Index, n)
	case page.JumpRoot:
		v.cursor.Select(list.JumpRootIndex(before, n, in.Delta, func(i int) bool { return firstOfSection(rows, i) }), n)
	case page.Column:
		v.markChoice(in.Step, s)
	case page.Click:
		switch in.Kind {
		case "row":
			v.cursor.Select(in.Index, n)
			if in.Double {
				out = v.command("open", "", s)
			}
		case "beside":
			v.show(in.ID)
			return nil
		}
	case page.Settle:
		v.w, v.h = in.W, in.H
		v.cursor.SetScrolloff(in.Scrolloff)
	case page.Finished:
		out = v.finish(in.Err)
	case page.Created:
		out = v.finish(nil)
	case page.Command:
		switch step := map[string]int{"down": 1, "up": -1}[in.Name]; {
		case step == 0:
			out = v.command(in.Name, in.Arg, s)
		case v.beside(s, step) != "":
			v.show(v.beside(s, step))
			return nil
		default:
			return []page.Effect{page.Status{Text: map[int]string{1: "This is the oldest release", -1: "This is the newest release"}[step]}}
		}
	}
	if v.cursor.At(n) != before {
		v.marked = -1
	}
	if fits(v.w, v.h) {
		v.cursor.SettleHeightsWithScrolloff(n, v.h-relHead-relFoot, v.cursor.Scrolloff(), func(i int, first bool) int { return sectionHeight(rows, i, first) })
	}
	return out
}

func (v *releaseView) finish(err error) []page.Effect {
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
func (v *releaseView) inPlace(row releaseRow) bool {
	return row.section == secSettings && !gone(row) && value.Fits(row.view, relColumnsFor(0, v.w).valueW)
}

func (v *releaseView) markChoice(step int, s page.Snapshot) {
	row, ok := v.focused(s)
	if !ok || !v.inPlace(row) {
		return
	}
	at := v.marked
	if at < 0 {
		at = row.view.At()
	}
	v.marked = max(0, min(at+step, len(row.view.Choices)-1))
}

func (v *releaseView) command(name, arg string, s page.Snapshot) []page.Effect {
	row, ok := v.focused(s)
	if !ok {
		return nil
	}
	tell := func(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }
	if row.section == secChanges {
		return nil // the page knows what to do with a change
	}
	if gone(row) {
		return tell(cmp.Or(row.item.Now.Title, row.item.Now.ID) + " is not in Bright any more")
	}
	switch name {
	case "open":
		return v.enter(row, s)
	case "setting":
		if row.section == secSettings {
			return []page.Effect{page.Open{Ref: row.rec.Ref()}}
		}
	case "toggle":
		switch {
		case row.section == secSettings && v.inPlace(row):
			next := v.marked
			if next < 0 {
				next = (row.view.At() + 1) % len(row.view.Choices)
			}
			return v.set(row, row.view.Choices[next])
		case row.section == secSettings:
			return v.enter(row, s)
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

func askForKey(row releaseRow) []page.Effect {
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

func askForText(row releaseRow) []page.Effect {
	_, rest := value.Text(row.view)
	if row.view.Kind == domain.ValueSeveral {
		rest = "list of " + row.view.Word + "s, separated by commas"
	}
	return []page.Effect{page.Prompt{
		Title: row.rec.Title(), Body: row.rec.StringProp("description"), Hint: rest + " · Enter saves",
		Initial: row.rec.StringProp("value"), Arg: "apply_value",
	}}
}

func (v *releaseView) saying(said string, out []page.Effect) []page.Effect {
	v.said = said
	return out
}

// enter goes to where a row is worked on, or changes a setting that has no room for its
// choices.
func (v *releaseView) enter(row releaseRow, s page.Snapshot) []page.Effect {
	switch row.section {
	case secSettings:
		if !v.inPlace(row) {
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

func pickValue(row releaseRow, s page.Snapshot) []page.Effect {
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
func (v *releaseView) set(row releaseRow, text string) []page.Effect {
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
