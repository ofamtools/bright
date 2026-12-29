package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

var pageOrderRef = domain.Ref{Kind: "setting", ID: domain.PageOrderSetting}

const byTheOwner = "you"

// ErrNothingToTakeBack is the answer when you have changed nothing in the list.
var ErrNothingToTakeBack = errors.New("you have changed nothing in the list of pages that can be taken back")

func (d *Dispatcher) pageOrderView(ctx context.Context) domain.PageOrderView {
	chosen := func(id string) []string {
		rec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		return domain.ClosedGroups(domain.SettingChosen(rec))
	}
	return domain.PageOrderView{
		Own: d.settingText(ctx, domain.PageOwnOrderSetting) != "false", Text: d.settingText(ctx, domain.PageOrderSetting),
		Numbers: d.settingText(ctx, domain.PageNumbersSetting),
		Closed:  chosen(domain.PageGroupsClosedSetting), Opened: chosen(domain.PagesOpenedSetting),
	}
}

// orderEdit is what one change of the order did. did follows the name of who did it, moved are
// the rows whose place it changed.
type orderEdit struct {
	did   string
	moved []string
	say   func(domain.PageLayout) string
}

// pinEdit is a pin that a change of the order puts on a page or takes off.
type pinEdit struct {
	token string
	on    bool
}

// changeOrder makes one change on the newest order and keeps in it what was done and by whom.
func (d *Dispatcher) changeOrder(ctx context.Context, pin *pinEdit, change func(*domain.PageOrder, domain.PageLayout) (orderEdit, error)) (Result, error) {
	view := d.pageOrderView(ctx)
	if !view.Own {
		return Result{}, errors.New("the pages have their fixed order: the setting “Your Own Order of the Pages” is off")
	}
	rows, err := d.pageRows(ctx)
	if err != nil {
		return Result{}, err
	}
	was := view.Order()
	was.Fill(was.Lay(rows))
	props := map[string]any{"pin": nil}
	if pin != nil {
		seq, err := d.setPin(ctx, *pin)
		if err != nil {
			return Result{}, err
		}
		props["pin"] = fmt.Sprintf("%t %d %s", !pin.on, seq, pin.token)
		if rows, err = d.pageRows(ctx); err != nil {
			return Result{}, err
		}
	}
	now := view.Order()
	now.Fill(now.Lay(rows))
	edit, err := change(now, now.Lay(rows))
	if err != nil {
		return Result{}, err
	}
	view.Text = now.Text()
	message := edit.did
	if edit.say != nil {
		message = edit.say(view.Layout(rows))
	}
	if pin == nil && now.Text() == was.Text() {
		return Result{Message: message}, nil
	}
	if pin != nil && now.Text() == was.Text() && d.settingText(ctx, domain.PageOrderSetting) == "" {
		view.Text = "" // a pin alone is no order of your own
	}
	props["value"], props["was"], props["did"], props["by"] = view.Text, was.Text(), edit.did, d.whoOrders(ctx)
	props["moved"], props["at"] = strings.Join(edit.moved, "\n"), time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := d.store.Patch(ctx, pageOrderRef, props); err != nil {
		return Result{}, err
	}
	return Result{Message: message, Done: view.Text}, nil
}

// whoOrders names who changes the order: you with your keys, or the agent of a pane.
func (d *Dispatcher) whoOrders(ctx context.Context) string {
	if d.ownersHand(ctx) {
		return byTheOwner
	}
	pane := d.paneRecord(ctx, domain.Env("PANE_ID"))
	return cmp.Or(domain.Origin(ctx), pane.StringProp("harness"), pane.Title(), "the command line")
}

// setPin pins a page or takes its pin off, and gives the change in the history that did it.
func (d *Dispatcher) setPin(ctx context.Context, pin pinEdit) (int64, error) {
	ref, prop, value := pinned(pin, d.settingText(ctx, "ui.pinned_pages"))
	if _, err := d.store.SetProperty(ctx, ref, prop, value); err != nil {
		return 0, err
	}
	if ref.Kind == "page" && !pin.on {
		if err := d.store.NoteOnPage(ctx, ref.ID, domain.PageTabClosed(time.Now())); err != nil {
			return 0, err
		}
	}
	all, err := d.store.ChangesOf(ctx, ref, 5)
	for _, c := range all {
		if domain.FormatValue(c.Before.Props[prop]) != domain.FormatValue(c.After.Props[prop]) {
			return c.Seq, nil
		}
	}
	return 0, err
}

// pinned is the property that holds a pin, and what it becomes.
func pinned(pin pinEdit, tokens string) (ref domain.Ref, prop string, value any) {
	if id, ok := strings.CutPrefix(pin.token, "page:"); ok {
		return domain.Ref{Kind: "page", ID: id}, "pinned", pin.on
	}
	all := slices.DeleteFunc(domain.PinTokens(tokens), func(t string) bool { return t == pin.token })
	if pin.on {
		all = append(all, pin.token)
	}
	return domain.Ref{Kind: "setting", ID: "ui.pinned_pages"}, "value", strings.Join(all, ",")
}

// takeBackOrder takes back your own last change of the list. ok is false when there is none.
func (d *Dispatcher) takeBackOrder(ctx context.Context) (res Result, ok bool, err error) {
	changes, err := d.store.ChangesOf(ctx, pageOrderRef, 200)
	if err != nil {
		return Result{}, false, err
	}
	at := slices.IndexFunc(changes, func(c store.Change) bool {
		return c.After.StringProp("by") == byTheOwner && c.After.StringProp("at") != c.Before.StringProp("at")
	})
	view := d.pageOrderView(ctx)
	if at < 0 || !view.Own {
		return Result{}, false, nil
	}
	c := changes[at]
	text := c.Before.StringProp("value")
	if now := view.Text; now != c.After.StringProp("value") {
		o := domain.ParsePageOrder(now)
		o.PutBack(domain.ParsePageOrder(c.After.StringProp("was")), strings.Split(c.After.StringProp("moved"), "\n"))
		text = o.Text()
	}
	props := map[string]any{"value": text}
	for _, name := range []string{"was", "did", "by", "moved", "at", "pin"} {
		props[name] = c.Before.Props[name]
	}
	if err := d.store.TakeBack(ctx, pageOrderRef, c.Seq, props); err != nil {
		return Result{}, true, err
	}
	// The pin was set before the order was: newest first, so that a redo does both again.
	if back, seqText, token, ok := cutPin(c.After.StringProp("pin")); ok {
		ref, prop, value := pinned(pinEdit{token: token, on: back}, d.settingText(ctx, "ui.pinned_pages"))
		seq, _ := strconv.ParseInt(seqText, 10, 64)
		if _, err := d.store.Get(ctx, ref); err == nil {
			if err := d.store.TakeBack(ctx, ref, seq, map[string]any{prop: value}); err != nil {
				return Result{}, true, err
			}
		}
	}
	rows, err := d.pageRows(ctx)
	if err != nil {
		return Result{}, true, err
	}
	view.Text = text
	return Result{Message: takenBack(c.After, view.Layout(rows)), Done: c.After.StringProp("moved")}, true, nil
}

func cutPin(text string) (back bool, seq, token string, ok bool) {
	parts := strings.SplitN(text, " ", 3)
	if len(parts) < 3 {
		return false, "", "", false
	}
	return parts[0] == "true", parts[1], parts[2], true
}

// takenBack says where the page is again, or which change is gone.
func takenBack(change domain.Record, l domain.PageLayout) string {
	name, _, more := strings.Cut(change.StringProp("moved"), "\n")
	_, group := domain.GroupKey(name)
	if where := l.Where(name); name != "" && (!more || group) && where != "hidden" {
		return l.Title(name) + " is back " + where
	}
	return "Taken back: you " + change.StringProp("did")
}

// orderName finds the one page or group that somebody means.
func orderName(l domain.PageLayout, what string) (string, error) {
	switch found := l.Find(what); len(found) {
	case 1:
		return found[0], nil
	case 0:
		var titles []string
		for _, p := range append(l.Rows(), l.Hidden...) {
			if p.Kind != "task" {
				titles = append(titles, p.Title)
			}
		}
		return "", fmt.Errorf("no page or group of the list is called %q. The list has: %s", what, strings.Join(titles, ", "))
	default:
		return "", fmt.Errorf("%q can be more than one: %s", what, strings.Join(found, ", "))
	}
}

func placed(name string) func(domain.PageLayout) string {
	return func(l domain.PageLayout) string {
		text := l.Title(name) + " is " + l.Where(name)
		if row, ok := l.Row(name); ok && row.Key != "" {
			text += ", now g " + row.Key
		}
		return text
	}
}

func (d *Dispatcher) dispatchPageOrder(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	done := func(res Result, err error) (Result, bool, error) {
		res.ActionID = actionID
		return res, true, err
	}
	what := strArg(args, "page")
	switch actionID {
	case "page.move":
		return done(d.movePage(ctx, what, args))
	case "page.hide":
		return done(d.hidePage(ctx, what))
	case "page.unhide":
		return done(d.unhidePage(ctx, what, strArg(args, "after")))
	case "page.group":
		return done(d.groupPages(ctx, args))
	case "page.ungroup":
		return done(d.changeOrder(ctx, nil, func(o *domain.PageOrder, l domain.PageLayout) (orderEdit, error) {
			name, err := orderName(l, strArg(args, "group"))
			if _, head := domain.GroupKey(name); err == nil && !head {
				err = fmt.Errorf("%s is a page, not a group", l.Title(name))
			}
			if err != nil {
				return orderEdit{}, err
			}
			o.Hide(name, true)
			return orderEdit{did: "took the head of " + l.Title(name) + " away", moved: []string{name}, say: said("The head of " + l.Title(name) + " is gone")}, nil
		}))
	case "page.order":
		return done(d.wholeOrder(ctx, args))
	case "page.take_back":
		res, ok, err := d.takeBackOrder(ctx)
		if err == nil && !ok {
			err = ErrNothingToTakeBack
		}
		return done(res, err)
	}
	return Result{}, false, nil
}

func said(text string) func(domain.PageLayout) string {
	return func(domain.PageLayout) string { return text }
}

func (d *Dispatcher) movePage(ctx context.Context, what string, args map[string]any) (Result, error) {
	var pin *pinEdit
	place := func(o *domain.PageOrder, l domain.PageLayout) (name, after string, err error) {
		if name, err = orderName(l, what); err != nil {
			return "", "", err
		}
		find := func(arg string) string {
			found := strArg(args, arg)
			if err == nil && !slices.Contains(o.Names(), found) { // else a line of the order, also of a page that is not here now
				found, err = orderName(l, strArg(args, arg))
			}
			return found
		}
		switch {
		case strArg(args, "after") != "":
			after = find("after")
		case strArg(args, "before") != "":
			if after = o.Before(find("before")); after == name {
				after = o.Before(name)
			}
		case strArg(args, "group") != "":
			head := find("group")
			if _, ok := domain.GroupKey(head); err == nil && !ok {
				err = fmt.Errorf("%s is a page, not a group", l.Title(head))
			}
			if after = o.LastOf(head); after == name {
				after = o.Before(name)
			}
		case boolArg(args, "bottom", false):
			names := o.Names()
			if after = names[len(names)-1]; after == name {
				after = o.Before(name)
			}
		case !boolArg(args, "top", false):
			err = errors.New("say where: --after, --before or --group with a name, or --top or --bottom")
		}
		return name, after, err
	}
	// A new page of an agent that leaves its group stays in the list: it is pinned with the move.
	rows, err := d.pageRows(ctx)
	if err != nil {
		return Result{}, err
	}
	o := d.pageOrderView(ctx).Order()
	o.Fill(o.Lay(rows))
	l := o.Lay(rows)
	name, after, err := place(o, l)
	if err != nil {
		return Result{}, err
	}
	if _, err := o.Move(name, after); err != nil {
		return Result{}, err
	}
	if row, ok := l.Row(name); ok && row.From == domain.PagesNew && o.GroupHolding(name) != domain.PagesNew {
		pin = &pinEdit{token: name, on: true}
	}
	return d.changeOrder(ctx, pin, func(o *domain.PageOrder, l domain.PageLayout) (orderEdit, error) {
		name, after, err := place(o, l)
		if err != nil {
			return orderEdit{}, err
		}
		o.Hide(name, false)
		moved, err := o.Move(name, after)
		if err != nil {
			return orderEdit{}, err
		}
		where := o.Lay(append(l.Rows(), l.Hidden...)).Where(name)
		return orderEdit{did: "put " + l.Title(name) + " " + where, moved: moved, say: placed(name)}, nil
	})
}

func (d *Dispatcher) hidePage(ctx context.Context, what string) (Result, error) {
	rows, err := d.pageRows(ctx)
	if err != nil {
		return Result{}, err
	}
	l := d.pageOrderView(ctx).Layout(rows)
	name, err := orderName(l, what)
	if err != nil {
		return Result{}, err
	}
	title := l.Title(name)
	if row, ok := l.Row(name); ok {
		switch row.From {
		case domain.PagesNew:
			if err := d.store.NoteOnPage(ctx, row.ID, domain.PageTabClosed(time.Now())); err != nil {
				return Result{}, err
			}
			return Result{Message: "Closed the tab of " + title + ". The page is still in g v"}, nil
		case domain.PagesPinned:
			return d.pinPage(ctx, name, title, false, "")
		}
	}
	return d.changeOrder(ctx, nil, func(o *domain.PageOrder, _ domain.PageLayout) (orderEdit, error) {
		if !o.Hide(name, true) {
			return orderEdit{say: said(title + " is hidden already")}, nil
		}
		if key, head := domain.GroupKey(name); head && strings.HasPrefix(key, "=") {
			return orderEdit{did: "took the head of " + title + " away", moved: []string{name}, say: said("The head of " + title + " is gone. Its pages stay")}, nil
		}
		return orderEdit{did: "hid " + title, moved: []string{name}, say: said(title + " is hidden. + shows what is hidden")}, nil
	})
}

// pinPage puts a pin on a page or takes it off, as one change of the list.
func (d *Dispatcher) pinPage(ctx context.Context, name, title string, on bool, after string) (Result, error) {
	return d.changeOrder(ctx, &pinEdit{token: name, on: on}, func(o *domain.PageOrder, l domain.PageLayout) (orderEdit, error) {
		if !on {
			// A page that Bright shows without a pin too goes back to where Bright puts it.
			if row, ok := l.Row(name); ok && row.From == domain.PagesMain && o.GroupHolding(name) == domain.PagesPinned {
				o.Forget(name)
				o.Fill(o.Lay(append(l.Rows(), l.Hidden...)))
			}
			return orderEdit{did: "took the pin of " + title + " off", moved: []string{name}, say: said("The pin of " + title + " is off")}, nil
		}
		o.Hide(name, false)
		if o.GroupHolding(name) == domain.PagesNew {
			o.Forget(name) // it goes to the pinned pages
			o.Fill(o.Lay(append(l.Rows(), l.Hidden...)))
		}
		if after != "" && l.Place(name) >= 0 {
			if _, err := o.Move(name, after); err != nil {
				return orderEdit{}, err
			}
		}
		return orderEdit{did: "pinned " + title, moved: []string{name}, say: placed(name)}, nil
	})
}

func (d *Dispatcher) unhidePage(ctx context.Context, what, after string) (Result, error) {
	rows, err := d.pageRows(ctx)
	if err != nil {
		return Result{}, err
	}
	o := d.pageOrderView(ctx).Order()
	l := o.Lay(rows)
	name, err := orderName(l, what)
	if err != nil {
		token, title, ok := d.unpinnedPage(ctx, what)
		if !ok {
			return Result{}, err
		}
		if slices.Contains(o.Names(), token) {
			after = "" // it goes back to its old place
		}
		return d.pinPage(ctx, token, title, true, after)
	}
	if row, ok := l.Row(name); ok && row.From == domain.PagesNew && !o.IsHidden(name) {
		return d.pinPage(ctx, name, row.Title, true, "")
	}
	return d.changeOrder(ctx, nil, func(o *domain.PageOrder, _ domain.PageLayout) (orderEdit, error) {
		o.Hide(name, false)
		return orderEdit{did: "brought " + l.Title(name) + " back", moved: []string{name}, say: placed(name)}, nil
	})
}

// unpinnedPage finds a page that is not in the list because it has no pin.
func (d *Dispatcher) unpinnedPage(ctx context.Context, what string) (token, title string, ok bool) {
	for _, p := range domain.MorePages() {
		if (p.Token == what || strings.EqualFold(p.Title, what)) && (p.Setting == "" || d.settingText(ctx, p.Setting) != "false") {
			return p.Token, p.Title, true
		}
	}
	pages, _ := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
	for _, rec := range pages {
		if rec.ID == strings.TrimPrefix(what, "page:") || strings.EqualFold(rec.Title(), what) {
			return "page:" + rec.ID, cmp.Or(rec.Title(), rec.ID), true
		}
	}
	return "", "", false
}

func (d *Dispatcher) groupPages(ctx context.Context, args map[string]any) (Result, error) {
	title, rename, above := strArg(args, "name"), strArg(args, "rename"), strArg(args, "above")
	if title == "-" {
		title = "" // a line
	}
	return d.changeOrder(ctx, nil, func(o *domain.PageOrder, l domain.PageLayout) (orderEdit, error) {
		if rename != "" {
			name, err := orderName(l, rename)
			if err != nil {
				return orderEdit{}, err
			}
			was := l.Title(name)
			now, err := o.Rename(name, title)
			if err != nil {
				return orderEdit{}, err
			}
			d.renameClosed(ctx, name, now)
			return orderEdit{did: "called " + was + " " + cmp.Or(title, "a line"), moved: slices.Compact([]string{now, name}), say: said(was + " is now " + cmp.Or(title, "a line"))}, nil
		}
		did := "made the group " + title
		if title == "" {
			did = "made a line"
		}
		if above != "" {
			row, err := orderName(l, above)
			if err != nil {
				return orderEdit{}, err
			}
			name, err := o.Group(title, row)
			return orderEdit{did: did, moved: []string{name}, say: placed(name)}, err
		}
		var pages []string
		for _, what := range parseStringListArg(args["pages"]) {
			name, err := orderName(l, what)
			if _, head := domain.GroupKey(name); err == nil && head {
				err = fmt.Errorf("%s is a group: a group has no group inside", l.Title(name))
			}
			if err != nil {
				return orderEdit{}, err
			}
			pages = append(pages, name)
		}
		moved, err := o.GroupOf(title, pages)
		if err != nil {
			return orderEdit{}, err
		}
		return orderEdit{did: did, moved: moved, say: placed(moved[0])}, nil
	})
}

// renameClosed keeps a group closed when it gets another name.
func (d *Dispatcher) renameClosed(ctx context.Context, from, to string) {
	closed := d.pageOrderView(ctx).Closed
	was, _ := domain.GroupKey(from)
	now, _ := domain.GroupKey(to)
	if i := slices.Index(closed, was); i >= 0 {
		closed[i] = now
		_ = d.store.KeepChosen(ctx, domain.PageGroupsClosedSetting, strings.Join(closed, "\n"))
	}
}

func (d *Dispatcher) wholeOrder(ctx context.Context, args map[string]any) (Result, error) {
	text, write := args["set"]
	reset := boolArg(args, "reset", false)
	if !write && !reset {
		text := d.settingText(ctx, domain.PageOrderSetting)
		if text == "" {
			return Result{Message: "Bright's own order: nothing was moved", Data: ""}, nil
		}
		return Result{Message: text, Data: text}, nil
	}
	if reset && d.settingText(ctx, domain.PageOrderSetting) == "" {
		return Result{Message: "The pages are in Bright's own order already"}, nil
	}
	return d.changeOrder(ctx, nil, func(o *domain.PageOrder, l domain.PageLayout) (orderEdit, error) {
		edit := orderEdit{did: "went back to Bright's own order", moved: o.Names(), say: said("The pages are in Bright's own order")}
		next := domain.ParsePageOrder("")
		if !reset {
			next = domain.ParsePageOrder(domain.FormatValue(text))
			edit.did, edit.say = "wrote the order of the pages", said("The order is written")
			var strange []string
			for _, name := range next.Unknown(func(name string) bool { return len(l.Find(name)) > 0 }) {
				if _, _, ok := d.unpinnedPage(ctx, name); !ok {
					strange = append(strange, name)
				}
			}
			if len(strange) > 0 {
				edit.say = said("The order is written. Bright does not know: " + strings.Join(strange, ", "))
			}
			edit.moved = append(edit.moved, next.Names()...)
		}
		*o = *next
		return edit, nil
	})
}
