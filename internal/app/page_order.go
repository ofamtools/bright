package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	moveSettles  = 600 * time.Millisecond // without another press a move is saved
	hiddenTarget = "hidden"               // the last line of the list, which counts what is hidden
	ownOrderRow  = "own order"            // the row of the hidden pages that goes back to Bright's order
)

// pageMoves is the row that you are moving now. All presses in a row are one change, which is
// saved when they end. It also holds the numbers still between g and the next key.
type pageMoves struct {
	name  string // of the row that moves, or empty
	text  string // the order with the move
	from  int    // its place before
	due   time.Time
	held  *domain.PageLayout
	seen  string // the last change of the order that this window knows
	knows bool
}

func (m *pageMoves) moving() string { return m.name }
func (m *pageMoves) drop()          { m.name, m.text, m.due = "", "", time.Time{} }

func (m *pageMoves) move(name, text string, from int, due time.Time) {
	if m.name != name {
		m.from = from
	}
	m.name, m.text, m.due = name, text, due
}

func (m *pageMoves) order() (text string, from int) { return m.text, m.from }

// over is whether the last press was long enough ago.
func (m *pageMoves) over(now time.Time) bool {
	return m.name != "" && !m.due.IsZero() && now.After(m.due)
}

func (m *pageMoves) hold(l *domain.PageLayout)   { m.held = l }
func (m *pageMoves) holding() *domain.PageLayout { return m.held }

// news is whether the order changed since this window last looked.
func (m *pageMoves) news(stamp string) bool {
	fresh := m.knows && stamp != m.seen
	m.seen, m.knows = stamp, true
	return fresh
}

// ownPageOrder is whether you can order the pages yourself.
func (u *uiState) ownPageOrder() bool { return u.settingBool(domain.PageOwnOrderSetting, true) }

// pageOrderView is how the list is shown, with a move that is not saved yet.
func (a *App) pageOrderView() domain.PageOrderView {
	lines := func(id string) []string {
		rec, _ := a.ui.setting(id)
		return domain.ClosedGroups(domain.SettingChosen(rec))
	}
	v := domain.PageOrderView{
		Own: a.ui.ownPageOrder(), Text: a.ui.settingString(domain.PageOrderSetting, ""),
		Numbers: a.pageNumbers(),
		Closed:  lines(domain.PageGroupsClosedSetting), Opened: lines(domain.PagesOpenedSetting),
	}
	if a.moves.moving() != "" {
		v.Text, _ = a.moves.order()
	}
	return v
}

// pageLayout is the list of pages in your order. Between g and the next key it stays as it was,
// so that a number means what you saw.
func (a *App) pageLayout() domain.PageLayout {
	if l := a.moves.holding(); l != nil {
		return *l
	}
	return a.pageOrderView().Layout(a.listedPages())
}

func (a *App) groupOpen(key string) bool {
	if key == domain.PagesTask {
		return a.sideTabs.IsOpen(key)
	}
	return a.pageOrderView().Open(key)
}

// holdPageNumbers runs after every key.
func (a *App) holdPageNumbers() {
	if a.keymap.Pending() == "" {
		a.moves.hold(nil)
	} else if a.moves.holding() == nil {
		l := a.pageLayout()
		a.moves.hold(&l)
	}
}

// tickPageOrder saves a move that has ended, and says what somebody else did to the order.
func (a *App) tickPageOrder(now time.Time) bool {
	if a.moves.over(now) {
		a.saveMove()
		return true
	}
	rec, ok := a.ui.setting(domain.PageOrderSetting)
	if !ok || !a.moves.news(rec.StringProp("at")) || rec.StringProp("by") == "you" || rec.StringProp("by") == "" {
		return false
	}
	a.ui.setStatus(rec.StringProp("by")+" "+rec.StringProp("did"), false)
	return true
}

// changePages runs an action on the list of pages and reads the list again.
func (a *App) changePages(action string, args map[string]any) (dispatch.Result, error) {
	res, err := a.dispatcher.Execute(context.Background(), action, args)
	a.refreshCacheIfNeeded()
	return res, err
}

// saveMove makes one change of all the presses that moved a row.
func (a *App) saveMove() {
	name := a.moves.moving()
	if name == "" {
		return
	}
	text, _ := a.moves.order()
	order := domain.ParsePageOrder(text)
	a.moves.drop()
	args := map[string]any{"page": name, "top": true}
	if after := order.Before(name); after != "" {
		args = map[string]any{"page": name, "after": after}
	}
	if _, err := a.changePages("page.move", args); err != nil {
		a.ui.setStatus(err.Error(), true)
	}
}

// sideRowOf is the line of a target, or that of the keys.
func (a *App) sideRowOf(target string) (sideRow, bool) {
	rows := a.sideRows()
	i := slices.IndexFunc(rows, func(row sideRow) bool { return row.target == target })
	if i < 0 {
		return sideRow{}, false
	}
	return rows[i], true
}

// goToPage puts the keys on the line of a page or a group, by its name in the order.
func (a *App) goToPage(name string) {
	for _, row := range a.sideRows() {
		if orderedName(row) == name {
			a.sideTabs.GoTo(row.target)
		}
	}
}

// orderedName is what the order calls the line. A task has none.
func orderedName(r sideRow) string {
	switch {
	case r.head:
		return domain.HeadName(r.page.Group)
	case r.page.Kind == "task" || r.target == hiddenTarget:
		return ""
	}
	return domain.RowName(r.page)
}

const fixedOrder = "The pages have their fixed order. The setting “Your Own Order of the Pages” changes that"

// moveSideTab moves a row by some lines. It is saved when you stop.
func (a *App) moveSideTab(row sideRow, delta int) string {
	name := orderedName(row)
	if name == "" {
		return "A task stands under Agents and moves with it"
	}
	if a.moves.moving() != name {
		a.saveMove()
	}
	view, listed := a.pageOrderView(), a.listedPages()
	order := view.Order()
	order.Fill(order.Lay(listed))
	from, moved := order.Lay(listed).Place(name), false
	for range max(delta, -delta) {
		if !order.Step(order.Lay(listed), name, delta > 0, view.Open) {
			break
		}
		moved = true
	}
	if !moved {
		title := order.Lay(listed).Title(name)
		if delta > 0 {
			return title + " is the last one"
		}
		return title + " is the first one"
	}
	a.moves.move(name, order.Text(), from, time.Now().Add(moveSettles))
	a.sideTabs.GoTo(row.target)
	return a.whereItIs(name)
}

// whereItIs says where a row stands that you are moving.
func (a *App) whereItIs(name string) string {
	l := a.pageLayout()
	_, from := a.moves.order()
	text := l.Title(name) + " is " + l.Where(name)
	if n := from - l.Place(name); n > 0 {
		text += fmt.Sprintf(", %d places up", n)
	} else if n < 0 {
		text += fmt.Sprintf(", %d places down", -n)
	}
	text = strings.Replace(text, ", 1 places", ", 1 place", 1)
	if row, _ := l.Row(name); row.Key != "" {
		text += ", now g " + row.Key
	}
	return text
}

// takeBackPages takes back your own last change of the list. When there is none, u does what
// it does everywhere.
func (a *App) takeBackPages() string {
	res, err := a.changePages("page.take_back", nil)
	if errors.Is(err, dispatch.ErrNothingToTakeBack) {
		_ = a.runAction("record.undo", nil)
		return ""
	}
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return ""
	}
	name, _, _ := strings.Cut(domain.FormatValue(res.Data), "\n")
	a.goToPage(name)
	return res.Message
}

// askGroupName asks for the name of a group and hands it on.
func (a *App) askGroupName(title, was string, then func(name string) (string, error)) {
	a.openInputDialog(title, "Without a name it is a line.", was, func(name string) {
		msg, err := then(strings.TrimSpace(name))
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.ui.setStatus(msg, false)
	})
}

// newPageGroup starts a group above a row.
func (a *App) newPageGroup(row sideRow) string {
	name := orderedName(row)
	if name == "" {
		return "A task stands under Agents: a group starts above a page"
	}
	a.askGroupName("Name of the Group", "", func(title string) (string, error) {
		res, err := a.changePages("page.group", map[string]any{"name": cmp.Or(title, "-"), "above": name})
		rows := a.sideRows()
		if i := slices.IndexFunc(rows, func(row sideRow) bool { return orderedName(row) == name }); err == nil && i > 0 {
			a.sideTabs.GoTo(rows[i-1].target)
		}
		return res.Message, err
	})
	return ""
}

func (a *App) renamePageGroup(row sideRow) string {
	if !row.head {
		return "Only a group has a name to change here"
	}
	a.askGroupName("New Name of the Group", row.page.Title, func(title string) (string, error) {
		res, err := a.changePages("page.group", map[string]any{"name": cmp.Or(title, "-"), "rename": orderedName(row)})
		return res.Message, err // the keys stay at their place, on the group
	})
	return ""
}

func (a *App) hideSideTab(row sideRow) string {
	if orderedName(row) == "" {
		return "A task is in the list as long as it has a pane"
	}
	res, err := a.changePages("page.hide", map[string]any{"page": orderedName(row)})
	if err != nil {
		a.ui.setStatus(err.Error(), true)
	}
	return res.Message
}

// pinOwnTab is p in the list. u takes it back like a move.
func (a *App) pinOwnTab(row sideRow) string {
	var res dispatch.Result
	var err error
	switch row.page.From {
	case domain.PagesNew:
		res, err = a.changePages("page.unhide", map[string]any{"page": orderedName(row)})
		a.goToPage(orderedName(row))
	case domain.PagesPinned:
		res, err = a.changePages("page.hide", map[string]any{"page": orderedName(row)})
	default:
		return "Only new and pinned pages can be pinned here. - hides any page"
	}
	if err != nil {
		a.ui.setStatus(err.Error(), true)
	}
	return res.Message
}

// outOfSight are the pages and groups that are not in the list.
func (a *App) outOfSight() []picker.Item {
	l := a.pageLayout()
	var items []picker.Item
	add := func(id, badge, icon, title, detail, color string) {
		items = append(items, picker.Item{ID: id, Badge: badge, Label: strings.TrimSpace(icon + " " + title), Detail: detail, Color: color})
	}
	for _, p := range l.Hidden {
		detail, color := "", "cyan"
		if p.Waiting > 0 {
			detail, color = strconv.Itoa(p.Waiting)+" waits for you", "amber"
		}
		add(domain.RowName(p), "hidden", cmp.Or(p.Icon, "·"), p.Title, detail, color)
	}
	for _, g := range l.Groups {
		if g.Hidden {
			add(domain.HeadName(g.Key), "hidden", "≡", g.Title, fmt.Sprintf("group, pages: %d", len(g.Rows)), "cyan")
		}
	}
	for _, aux := range pinnableAuxPages {
		aux, shown := a.ui.workEntry(aux)
		if _, listed := l.Row(aux.token); shown && !listed && !a.lib.isPageTokenPinned(aux.token) {
			add(aux.token, "no pin", aux.icon, aux.label, aux.hint, aux.color)
		}
	}
	for _, rec := range a.lib.customPagesList() {
		if _, listed := l.Row("page:" + rec.ID); !listed {
			add("page:"+rec.ID, "no pin", "▤", cmp.Or(rec.Title(), rec.ID), strings.TrimSpace(rec.StringProp("summary")), "violet")
		}
	}
	add(ownOrderRow, "order", "↺", "Back to Mabuchii's own order", "takes your moves, groups and hidden pages away; pins stay; u brings them back", "emerald")
	return items
}

// openHiddenPages is the list behind +. Enter brings one back.
func (a *App) openHiddenPages(after string) {
	a.openPicker("Not in the list of pages", "enter brings it back: to its old place, or below the row you were on", a.outOfSight(), func(it picker.Item) {
		action, args := "page.unhide", map[string]any{"page": it.ID}
		if it.ID == ownOrderRow {
			action, args = "page.order", map[string]any{"reset": true}
		} else if after != "" {
			args["after"] = after
		}
		res, err := a.changePages(action, args)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.goToPage(it.ID)
		a.ui.setStatus(res.Message, false)
	})
}

// hiddenRow is the last line of the list while something is hidden.
func hiddenRow(l domain.PageLayout) (sideRow, bool) {
	row := sideRow{target: hiddenTarget, rows: len(l.Hidden)}
	for _, p := range l.Hidden {
		row.page.Waiting += p.Waiting
	}
	for _, g := range l.Groups {
		if !g.Hidden {
			continue
		}
		row.rows++
		for _, p := range g.Rows {
			row.page.Waiting += p.Waiting
			if p.Sign != "" {
				row.page.Sign = p.Sign
			}
		}
	}
	return row, row.rows > 0
}

// pageOrderAction are the keys that change the list.
func (a *App) pageOrderAction(actionID string, row sideRow, args map[string]any) dispatch.Result {
	if !a.ui.ownPageOrder() {
		return dispatch.Result{Message: fixedOrder}
	}
	if actionID != "ui.tabs.move" {
		a.saveMove()
	}
	var msg string
	switch actionID {
	case "ui.tabs.move":
		how := domain.Record{Props: args}
		delta := how.IntProp("delta")
		if delta == 0 {
			delta = 1
		}
		msg = a.moveSideTab(row, delta*max(1, min(how.IntProp("count"), maxCount)))
	case "ui.tabs.new_group":
		msg = a.newPageGroup(row)
	case "ui.tabs.rename":
		msg = a.renamePageGroup(row)
	case "ui.tabs.hide":
		msg = a.hideSideTab(row)
	case "ui.tabs.hidden":
		a.openHiddenPages(orderedName(row))
	case "ui.tabs.take_back":
		msg = a.takeBackPages()
	}
	return dispatch.Result{Message: msg}
}

// openPagePlace opens the page that shows a number now.
func (a *App) openPagePlace(n string) (dispatch.Result, error) {
	if a.ui.sideTabsOn() || a.ui.ownPageOrder() {
		l := a.pageLayout()
		for _, p := range append(l.Rows(), l.Hidden...) {
			if p.Key != n || p.Kind == "task" {
				continue
			}
			a.openSideTab(sideTarget(p))
			label := p.Title
			if p.Kind == "builtin" && !a.ui.onPage(pageID(p.ID)) {
				label += " › " + pageName(a.ui.currentPage())
			}
			return dispatch.Result{Message: "Page -> " + label}, nil
		}
	}
	return dispatch.Result{}, fmt.Errorf("no page has the number %s", n)
}

// openNamedPage opens a page by its title, or one that was made in Bright by its ID.
func (a *App) openNamedPage(what string) bool {
	if id, ok := strings.CutPrefix(what, "page:"); ok {
		if _, ok := a.search.pageByID(id); ok {
			a.openCustomPage(id)
			return true
		}
	}
	l := a.pageOrderView().Layout(a.listedPages())
	if found := l.Find(what); len(found) == 1 {
		if row, ok := l.Row(found[0]); ok {
			a.openSideTab(sideTarget(row))
			return true
		}
	}
	for _, aux := range pinnableAuxPages {
		if strings.EqualFold(aux.label, what) {
			a.switchPage(aux.id)
			return true
		}
	}
	for _, rec := range a.lib.customPagesList() {
		if strings.EqualFold(rec.Title(), what) {
			a.openCustomPage(rec.ID)
			return true
		}
	}
	return false
}

// wayToPage are the keys that open a page of Bright now: its number, its own key, or the
// search with its name.
func (a *App) wayToPage(id pageID) string {
	l := a.pageLayout()
	taken := a.takenNumbers()
	for _, p := range l.Rows() {
		if p.Kind == "builtin" && p.ID == string(id) && p.Key != "" && !taken[p.Key] {
			return "g " + p.Key
		}
	}
	for _, b := range a.keymap.AllBindings() {
		if b.Mode == "normal" && b.When == "" && (b.Action == "ui.page."+string(id) || b.Action == "ui.page.goto" && domain.FormatValue(b.Args["page"]) == string(id)) {
			return b.Key
		}
	}
	return "g j " + a.ui.mainLabel(id, pageName(id))
}

// bindingLabel says what a key does. For the key of a number that is the page there now.
func (a *App) bindingLabel(b keymap.Binding) string {
	number := a.numberOf(b)
	if number == "" {
		return b.Label
	}
	for _, p := range a.pageRows() {
		if p.Key == number {
			return p.Title
		}
	}
	return b.Label
}

// numberOf is the number in the list of pages that a key goes to, or empty. The keys that a
// daemon from before v0.3.119 saved name it as the page.
func (a *App) numberOf(b keymap.Binding) string {
	switch {
	case b.Action == "ui.page.place":
		return domain.FormatValue(b.Args["place"])
	case b.Action == "ui.page.goto" && a.about.savedKeys().fixedPages():
		if page := domain.FormatValue(b.Args["page"]); len(page) == 1 && page >= "1" && page <= "9" {
			return page
		}
	}
	return ""
}

// takenNumbers are the numbers whose key g 1 to g 9 you gave to something else.
func (a *App) takenNumbers() map[string]bool {
	taken := map[string]bool{}
	for n := 1; n <= 9; n++ {
		taken[strconv.Itoa(n)] = true
	}
	for _, b := range a.keymap.AllBindings() {
		if n, ok := strings.CutPrefix(b.Key, "g "); ok && a.numberOf(b) == n {
			delete(taken, n)
		}
	}
	return taken
}

// noteLaterPage keeps that you have opened a page that came with a later release.
func (a *App) noteLaterPage() {
	view := a.pageOrderView()
	if view.Text == "" || !view.Own {
		return
	}
	for _, p := range a.pageLayout().Rows() {
		if p.Later && p.Kind == "builtin" && a.ui.onPage(pageID(p.ID)) && !slices.Contains(view.Opened, domain.RowName(p)) {
			text := strings.Join(append(view.Opened, domain.RowName(p)), "\n")
			if err := a.store.KeepChosen(context.Background(), domain.PagesOpenedSetting, text); err != nil {
				a.ui.setStatus(err.Error(), true)
			}
		}
	}
}
