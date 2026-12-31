package app

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/view"
)

// viewAction carries out the actions on a view that need this window.
func (a *App) viewAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	id := domain.FormatValue(args["view"])
	switch actionID {
	case "ui.view.try_on":
		a.openRecordShowWithView(domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])}, id)
		return dispatch.Result{Message: page.JoinHints("Drawn with "+id, page.Hint("goes back", "backspace"))}, true, nil
	case "view.edit":
		return dispatch.Result{}, true, a.editViewInPane(id)
	case "view.open":
		return a.openViewInFront(args)
	}
	slot := cmp.Or(domain.FormatValue(args["slot"]), view.Whole)
	return dispatch.Result{}, true, a.openSlotMenu(id, slot)
}

// openViewInFront opens the page of a view: the one that args name, or else the one that
// draws what is in front.
func (a *App) openViewInFront(args map[string]any) (dispatch.Result, bool, error) {
	if len(args) > 0 {
		id, err := a.dispatcher.ViewFor(a.ctxBG(), args)
		if err != nil {
			return dispatch.Result{}, true, err
		}
		return dispatch.Result{Message: a.openViewPage(id)}, true, nil
	}
	f, inModal := a.modalFacts(a.ui.currentOverlay())
	if !inModal {
		f, _ = a.hostedFacts()
	}
	switch {
	case f.View == "":
		return dispatch.Result{}, true, errors.New("no view draws this. Record pages and the texts of turns have one")
	case f.DetailView != "" && f.DetailView != f.View:
		a.openPicker("Which view?", "Two views draw this", []picker.Item{
			{ID: f.View, Label: f.View, Detail: "the row"},
			{ID: f.DetailView, Label: f.DetailView, Detail: "the detail beside it"},
		}, func(it picker.Item) { a.ui.setStatus(a.openViewPage(it.ID), false) })
		return dispatch.Result{Message: "The row and its detail have a view each"}, true, nil
	}
	if inModal {
		a.tellOpenModal(page.Command{Name: "close"})
	}
	return dispatch.Result{Message: a.openViewPage(f.View)}, true, nil
}

func (a *App) openViewPage(id string) string {
	a.openRecordShow(domain.Ref{Kind: "view", ID: id})
	return page.JoinHints("View "+id, page.Hint("on a slot changes it", "enter"), page.Hint("goes back", "backspace"))
}

// openSlotMenu lists what can be done with one slot of a view.
func (a *App) openSlotMenu(id, slot string) error {
	res, err := a.execute(a.ctxBG(), "view.slots", map[string]any{"view": id, "slot": slot})
	if err != nil {
		return err
	}
	detail, ok := res.Data.(dispatch.SlotDetail)
	if !ok {
		return fmt.Errorf("view %s has no slot %s", id, slot)
	}
	s := detail.Slot
	rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: "view", ID: id})
	if err != nil {
		return err
	}
	l, err := view.ReadLayout(rec.Props["layout"])
	if err != nil {
		return err
	}
	up, down := l.Beside(slot, -1), l.Beside(slot, 1)

	var items []picker.Item
	does := map[string]func(){}
	add := func(id, label, detail string, do func()) {
		items = append(items, picker.Item{ID: id, Label: label, Detail: detail, Color: "violet"})
		does[id] = do
	}
	set := func(k string, v any) error {
		if v == "" {
			return a.runAction("view.set", map[string]any{"view": id, "slot": slot, "clear": k})
		}
		return a.runAction("view.set", map[string]any{"view": id, "slot": slot, k: v})
	}
	typed := func(k, title, hint, now string) {
		a.askSlotText(title+" · "+s.Address, "", hint, now, func(text string) error {
			if text == now {
				return nil
			}
			return set(k, text)
		})
	}
	node := s.Node()
	text, _ := node["text"].(string)
	value := ""
	if node["value"] != nil {
		value = s.Now
	}
	add("value", "Show a property…", value, func() {
		a.openPicker("Show in "+s.Address, "A property, one behind a reference, or an @value", optionItems(detail.Options), func(it picker.Item) { _ = set("value", it.ID) })
	})
	add("text", "Write a text with values in it…", text, func() {
		typed("text", "Text", "{title} is a property, {taskId.title} one behind a reference, {summary|title} the first with a value", text)
	})
	add("first", "Show the first of several that has a value…", "", func() {
		typed("value", "First with a value", "response|summary", value)
	})
	add("use", "Draw another view here…", "", func() {
		a.openPicker("Draw in "+s.Address, "The slot becomes that view", a.referenceItems("view", true), func(it picker.Item) { _ = set("use", it.ID) })
	})
	add("when", "Show it only when…", s.When, func() {
		typed("when", "Only when", "status==blocked && !archived · empty: always", s.When)
	})
	add("style", "Colour and style…", s.Style, func() {
		a.askSlotText("Style · "+s.Address, "", view.StyleHelp()+" · such as color=amber bold width=12", s.Style, func(text string) error {
			style := view.ParseStyle(text)
			for k := range view.ParseStyle(s.Style) {
				if _, stays := style[k]; !stays {
					style[k] = nil
				}
			}
			if len(style) == 0 {
				return nil
			}
			return set("style", style)
		})
	})
	add("name", "Name it…", s.Name, func() { typed("name", "Name", "One word, to find the slot by", s.Name) })
	where := "after"
	if slot == view.Whole || up == "" && down == "" && slices.Contains([]string{"line", "stack", "section"}, s.Show) {
		where = "into"
	}
	add("add", "Add a slot "+where+" this one…", "", func() {
		a.openPicker("Add "+where+" "+s.Address, "What the new slot shows", optionItems(detail.Options), func(it picker.Item) {
			_ = a.runAction("view.add_slot", map[string]any{"view": id, where: slot, "value": it.ID})
		})
	})
	if up != "" {
		add("up", "Move it before "+up, "", func() {
			_ = a.runAction("view.move_slot", map[string]any{"view": id, "slot": slot, "before": up})
		})
	}
	if down != "" {
		add("down", "Move it after "+down, "", func() {
			_ = a.runAction("view.move_slot", map[string]any{"view": id, "slot": slot, "after": down})
		})
	}
	if slot != view.Whole {
		add("remove", "Remove it", "u brings it back", func() {
			_ = a.runAction("view.remove_slot", map[string]any{"view": id, "slot": slot})
		})
	}
	if rec.BoolProp("builtin") {
		add("reset", "Put it back as it came", "", func() {
			_ = a.runAction("view.reset", map[string]any{"view": id, "slot": slot})
		})
	}
	add("edit", "Edit the whole view in your editor", "$VISUAL or $EDITOR, in a new pane", func() {
		_ = a.runAction("view.edit", map[string]any{"view": id})
	})
	a.openPicker(id+" · "+s.Address, cmp.Or(s.Now, s.Show), items, func(it picker.Item) {
		if do := does[it.ID]; do != nil {
			do()
			a.refreshCacheIfNeeded()
		}
	})
	return nil
}

// askSlotText asks for a text, and asks again with what is wrong until save accepts it.
func (a *App) askSlotText(title, wrong, hint, now string, save func(string) error) {
	a.openInputDialogWithContext(title, wrong, hint, now, func(text string) {
		if err := save(text); err != nil {
			a.askSlotText(title, err.Error(), hint, text, save)
			return
		}
		a.refreshCacheIfNeeded()
	})
}

func optionItems(options []view.Option) []picker.Item {
	colours := map[string]string{"property": "cyan", "reference": "violet", "value": "amber"}
	items := make([]picker.Item, len(options))
	for i, o := range options {
		items[i] = picker.Item{ID: o.Path, Label: o.Path, Detail: o.Detail, Badge: cmp.Or(o.Of, o.Group), Color: colours[o.Group]}
	}
	return items
}

// editViewInPane runs view.edit in a terminal of its own, which has room for an editor.
func (a *App) editViewInPane(id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	db := a.store.Path()
	if db == ":memory:" {
		return errors.New("this window has no database file that an editor pane could write to. Use mabu view export and apply")
	}
	res, err := a.execute(a.ctxBG(), "pane.spawn", map[string]any{
		"harness": "shell", "title": "Edit " + id, "_skipLaneWarn": true,
		"command": fmt.Sprintf("%s --db %s view edit %s", dispatch.ShellQuote(exe), dispatch.ShellQuote(db), dispatch.ShellQuote(id)),
	})
	if err != nil {
		return err
	}
	a.refreshCacheIfNeeded()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		a.tell(pageAgents, agents.Jump(rec.ID))
		a.attachLivePane(rec.ID)
	}
	return nil
}
