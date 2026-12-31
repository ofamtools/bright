package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The settings of your own order of the pages.
const (
	PageOrderSetting        = "ui.page_order"         // the order as text, one line for each row
	PageOwnOrderSetting     = "ui.page_own_order"     // off: the fixed order and numbers of Mabuchii
	PageNumbersSetting      = "ui.page_numbers"       // whose number g 4 is
	PageGroupsClosedSetting = "ui.page_groups_closed" // the groups that are closed
	PagesOpenedSetting      = "ui.pages_opened"       // pages of later releases that you have opened

	NumberOfPlace = "place"
	NumberOfPage  = "page"
)

// ordered are the pages of Mabuchii that existed before you could order them, up to v0.3.117. Any other one came
// with a later release: it takes no number by itself.
var ordered = strings.Fields("focus feed agents tasks pipelines data config questions prototypes " +
	"replay activity prompts files today checklists schedules coordination whatsnew by_pane nouns system helpers topics prs noise my_questions branches")

// PageGroup is a head with the rows below it. The first one, of the main pages, has no head.
type PageGroup struct {
	Key, Title string
	Hidden     bool
	Rows       []PageRow
}

// IsLine is a group of yours without a name: a line.
func (g PageGroup) IsLine() bool { return g.Mine() && g.Title == "" }

// Mine is whether you made the group.
func (g PageGroup) Mine() bool { return strings.HasPrefix(g.Key, ownGroup) }

// Shown is whether the group has a head in the list. Those of Mabuchii only have one with pages.
func (g PageGroup) Shown() bool { return !g.Hidden && (g.Mine() || len(g.Rows) > 0) }

// PageLayout is the list of pages in your order. Hidden are the pages that you have hidden.
type PageLayout struct {
	Groups []PageGroup
	Hidden []PageRow
}

const ownGroup = "=" // the key of a group of yours starts with it

// GroupTitle is the name of a group of Mabuchii.
func GroupTitle(key string) string {
	return map[string]string{PagesNew: "New from agents", PagesPinned: "Custom pages"}[key]
}

// RowName is how the order names a page.
func RowName(p PageRow) string {
	if p.Kind == "page" {
		return "page:" + p.ID
	}
	return cmp.Or(p.Token, p.ID)
}

// orderLine is one line of the order. The name of a head is "group:" and its key.
type orderLine struct {
	name, title  string
	head, hidden bool
}

const groupName = "group:"

func lineKey(l orderLine) string { return strings.TrimPrefix(l.name, groupName) }

func lineText(l orderLine) string {
	out := l.name
	if l.head {
		out = strings.TrimSpace("= " + l.title)
		if key := lineKey(l); !strings.HasPrefix(key, ownGroup) {
			out = strings.TrimSpace("= " + key + " " + l.title)
		}
	}
	if l.hidden {
		out = "- " + out
	}
	return out
}

// PageOrder is the order of the pages, to read it and to change it. The zero order is Mabuchii's own.
type PageOrder struct{ lines []orderLine }

// ParsePageOrder reads the text of the setting. A name that stands twice counts once.
func ParsePageOrder(text string) *PageOrder {
	o := &PageOrder{}
	seen := map[string]bool{}
	for _, raw := range strings.Split(text, "\n") {
		l := orderLine{name: strings.TrimSpace(raw)}
		if rest, ok := strings.CutPrefix(l.name, "-"); ok {
			l.name, l.hidden = strings.TrimSpace(rest), true
		}
		if l.name == "" {
			continue
		}
		if title, ok := strings.CutPrefix(l.name, "="); ok {
			l.head, l.title = true, strings.TrimSpace(title)
			key := ""
			word, rest, _ := strings.Cut(l.title, " ")
			if word == PagesNew || word == PagesPinned {
				key, l.title = word, strings.TrimSpace(rest)
			}
			l.name = groupName + cmp.Or(key, o.freeKey(l.title))
		}
		if !seen[l.name] {
			seen[l.name] = true
			o.lines = append(o.lines, l)
		}
	}
	return o
}

// freeKey is the key of one more group of yours. Two of the same name are told apart.
func (o *PageOrder) freeKey(title string) string {
	for n := 1; ; n++ {
		key := ownGroup + title
		if n > 1 {
			key += "#" + strconv.Itoa(n)
		}
		if o.at(groupName+key) < 0 {
			return key
		}
	}
}

func (o *PageOrder) Text() string {
	lines := make([]string, len(o.lines))
	for i, l := range o.lines {
		lines[i] = lineText(l)
	}
	return strings.Join(lines, "\n")
}

// IsOwn is whether nothing was moved: Mabuchii's own order.
func (o *PageOrder) IsOwn() bool { return len(o.lines) == 0 }

func (o *PageOrder) at(name string) int {
	return slices.IndexFunc(o.lines, func(l orderLine) bool { return l.name == name })
}

// Lay puts the rows of the list into the groups of the order.
func (o *PageOrder) Lay(rows []PageRow) PageLayout {
	tasks := map[bool][]PageRow{}
	var away []PageRow
	for _, p := range rows {
		if p.Group == pagesAway {
			away = append(away, p)
			continue
		}
		tasks[p.Group == PagesTask] = append(tasks[p.Group == PagesTask], p)
	}
	rows = tasks[false]
	for i := range rows { // they may come from a layout
		rows[i].Group = cmp.Or(rows[i].From, rows[i].Group)
	}
	var out PageLayout
	if o.IsOwn() {
		for _, key := range []string{PagesMain, PagesNew, PagesPinned} {
			g := PageGroup{Key: key, Title: GroupTitle(key)}
			for _, p := range rows {
				if p.Group == key {
					g.Rows = append(g.Rows, p)
				}
			}
			out.Groups = append(out.Groups, g)
		}
	} else {
		out = o.lay(rows)
	}
	out.Hidden = append(out.Hidden, away...)
	for i, g := range out.Groups {
		for j := range g.Rows {
			g.Rows[j].From, g.Rows[j].Group = g.Rows[j].Group, g.Key
		}
		if at := slices.IndexFunc(g.Rows, func(p PageRow) bool { return p.Kind == "builtin" && p.ID == "agents" }); at >= 0 {
			out.Groups[i].Rows = slices.Insert(g.Rows, at+1, tasks[true]...)
		}
	}
	return out
}

func (o *PageOrder) lay(rows []PageRow) PageLayout {
	var out PageLayout
	out.Groups = []PageGroup{{Key: PagesMain}}
	taken := map[string]bool{}
	for _, l := range o.lines {
		if l.head {
			title := l.title
			if lineKey(l) == PagesPinned && strings.EqualFold(title, "Pinned") {
				title = ""
			}
			if !strings.HasPrefix(lineKey(l), ownGroup) {
				title = cmp.Or(title, GroupTitle(lineKey(l)))
			}
			out.Groups = append(out.Groups, PageGroup{Key: lineKey(l), Title: title, Hidden: l.hidden})
			continue
		}
		at := slices.IndexFunc(rows, func(p PageRow) bool { return RowName(p) == l.name })
		if at < 0 {
			continue // deleted, switched off, not pinned, or a name that Mabuchii does not know
		}
		taken[l.name] = true
		if l.hidden {
			out.Hidden = append(out.Hidden, rows[at])
			continue
		}
		last := &out.Groups[len(out.Groups)-1]
		// Saved orders can predate the custom section. Re-evaluate dynamic
		// membership and recency instead of freezing it when Fill saved a move.
		if (rows[at].Group == PagesPinned && !last.Mine()) || (rows[at].Group == PagesNew && last.Key == PagesPinned) {
			delete(taken, l.name)
			continue
		}
		if last.Key == PagesPinned && rows[at].Kind == "builtin" {
			last = &out.Groups[0]
		}
		last.Rows = append(last.Rows, rows[at])
	}
	for _, key := range []string{PagesNew, PagesPinned} {
		if out.group(key) < 0 {
			out.Groups = append(out.Groups, PageGroup{Key: key, Title: GroupTitle(key)})
		}
	}
	// What is new stands above what you have put into that group, the other pins below it.
	var fresh []PageRow
	before := ""
	for _, p := range rows {
		name := RowName(p)
		if !taken[name] {
			switch p.Group {
			case PagesNew:
				fresh = append(fresh, p)
			case PagesPinned:
				g := &out.Groups[out.group(PagesPinned)]
				g.Rows = append(g.Rows, p)
			default:
				p.Later = !slices.Contains(ordered, name)
				out.addMain(p, before)
			}
		}
		if p.Group == PagesMain {
			before = name
		}
	}
	g := &out.Groups[out.group(PagesNew)]
	g.Rows = append(fresh, g.Rows...)
	return out
}

func (l PageLayout) group(key string) int {
	return slices.IndexFunc(l.Groups, func(g PageGroup) bool { return g.Key == key })
}

// addMain gives a main page that the order does not name a place: below the page that stands
// before it in Mabuchii's own order, or at the end of the rows above the first group. Where that
// would move one of the numbers 1 to 9 it goes to the end of the list.
func (l *PageLayout) addMain(p PageRow, before string) {
	main := &l.Groups[0]
	at := slices.IndexFunc(main.Rows, func(q PageRow) bool { return RowName(q) == before }) + 1
	if at == 0 {
		at = len(main.Rows)
	}
	if at >= 9 {
		main.Rows = slices.Insert(main.Rows, at, p)
		return
	}
	last := main
	for i := range l.Groups {
		if l.Groups[i].Shown() && l.Groups[i].Mine() {
			last = &l.Groups[i]
		}
	}
	last.Rows = append(last.Rows, p)
}

// Number gives the first nine pages that are in sight their numbers. A page that a later
// release brought gets none until you move something.
func (l PageLayout) Number(open func(group string) bool) {
	n := 0
	for i, g := range l.Groups {
		for j := range g.Rows {
			p := &g.Rows[j]
			p.Key = ""
			if g.Hidden || i > 0 && !open(g.Key) || p.Group == PagesTask || p.Kind == "task" || p.Later {
				continue
			}
			if n++; n <= 9 {
				p.Key = strconv.Itoa(n)
			}
		}
	}
	for i := range l.Hidden {
		l.Hidden[i].Key = ""
	}
}

// Rows are the pages of the list from top to bottom, also those in a closed group.
func (l PageLayout) Rows() []PageRow {
	var out []PageRow
	for _, g := range l.Groups {
		if !g.Hidden {
			out = append(out, g.Rows...)
		}
	}
	return out
}

// Fill writes every row of the layout into the order, where it stands now. A tab of an agent's
// page that is over leaves the order.
func (o *PageOrder) Fill(l PageLayout) {
	prev := ""
	for _, g := range l.Groups {
		if g.Key != PagesMain {
			prev = groupName + g.Key
			if o.at(prev) < 0 {
				o.lines = append(o.lines, orderLine{name: prev, head: true})
			}
		}
		for _, p := range g.Rows {
			if p.Kind == "task" {
				continue
			}
			if name := RowName(p); o.at(name) < 0 {
				o.lines = slices.Insert(o.lines, o.at(prev)+1, orderLine{name: name})
			}
			prev = RowName(p)
		}
	}
	section := ""
	o.lines = slices.DeleteFunc(o.lines, func(l2 orderLine) bool {
		if l2.head {
			section = lineKey(l2)
			return false
		}
		return section == PagesNew && strings.HasPrefix(l2.name, "page:") && !l.has(l2.name)
	})
}

func (l PageLayout) has(name string) bool {
	return slices.ContainsFunc(l.Rows(), func(p PageRow) bool { return RowName(p) == name })
}

// block is a page, or a head with all lines up to the next one.
func (o *PageOrder) block(at int) int {
	end := at + 1
	for o.lines[at].head && end < len(o.lines) && !o.lines[end].head {
		end++
	}
	return end
}

// Move puts a page or a whole group behind another one. Without after it goes to the top. The
// result names what was moved.
func (o *PageOrder) Move(name, after string) ([]string, error) {
	at, to := o.at(name), o.at(after)
	if at < 0 || after != "" && to < 0 {
		return nil, fmt.Errorf("%q is not in the list of pages", cmp.Or(map[bool]string{true: name}[at < 0], after))
	}
	end := o.block(at)
	if to >= at && to < end {
		return nil, nil
	}
	moved := slices.Clone(o.lines[at:end])
	rest := slices.Delete(slices.Clone(o.lines), at, end)
	to = slices.IndexFunc(rest, func(l orderLine) bool { return l.name == after })
	if moved[0].head { // a group goes behind a whole group, and never into one
		for to+1 < len(rest) && !rest[to+1].head {
			to++
		}
	}
	o.lines = slices.Insert(rest, to+1, moved...)
	var names []string
	for _, l := range moved {
		names = append(names, l.name)
	}
	return names, nil
}

// Hide takes a page or a group of Mabuchii out of the list and keeps its place. The head of a
// group of yours goes for good; its pages stay.
func (o *PageOrder) Hide(name string, hidden bool) bool {
	at := o.at(name)
	if at < 0 || o.lines[at].hidden == hidden {
		return false
	}
	if hidden && o.lines[at].head && strings.HasPrefix(lineKey(o.lines[at]), ownGroup) {
		o.lines = slices.Delete(o.lines, at, at+1)
		return true
	}
	o.lines[at].hidden = hidden
	return true
}

func (o *PageOrder) IsHidden(name string) bool {
	at := o.at(name)
	return at >= 0 && o.lines[at].hidden
}

// customPagesAway indexes legacy visibility before the rail cap is applied.
func (o *PageOrder) customPagesAway() map[string]bool {
	var ids map[string]bool
	for _, line := range o.lines {
		if id, ok := strings.CutPrefix(line.name, "page:"); ok && line.hidden {
			if ids == nil {
				ids = make(map[string]bool)
			}
			ids[id] = true
		}
	}
	return ids
}

// cleanTitle is a name that the text of the order can hold.
func cleanTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if word, _, _ := strings.Cut(title, " "); word == PagesNew || word == PagesPinned {
		title = strings.ToUpper(title[:1]) + title[1:]
	}
	return title
}

// Group starts a group above a row. The rows below it, up to the next head, are in it.
func (o *PageOrder) Group(title, above string) (name string, err error) {
	at := o.at(above)
	if at < 0 {
		return "", fmt.Errorf("%q is not in the list of pages", above)
	}
	title = cleanTitle(title)
	name = groupName + o.freeKey(title)
	o.lines = slices.Insert(o.lines, at, orderLine{name: name, title: title, head: true})
	return name, nil
}

// GroupOf starts a group with these pages, below the rows among which the first of them
// stands. Without pages it is empty and stands at the end.
func (o *PageOrder) GroupOf(title string, pages []string) (moved []string, err error) {
	if len(pages) == 0 {
		title = cleanTitle(title)
		name := groupName + o.freeKey(title)
		o.lines = append(o.lines, orderLine{name: name, title: title, head: true})
		return []string{name}, nil
	}
	at := o.at(pages[0])
	if at < 0 {
		return nil, fmt.Errorf("%q is not in the list of pages", pages[0])
	}
	for at < len(o.lines) && !o.lines[at].head {
		at++
	}
	title = cleanTitle(title)
	name := groupName + o.freeKey(title)
	o.lines = slices.Insert(o.lines, at, orderLine{name: name, title: title, head: true})
	moved = []string{name}
	for i, p := range pages {
		if _, err := o.Move(p, moved[i]); err != nil {
			return nil, err
		}
		moved = append(moved, p)
	}
	return moved, nil
}

// Rename gives a group another name. The result is what the order calls it now.
func (o *PageOrder) Rename(name, title string) (string, error) {
	at := o.at(name)
	if at < 0 || !o.lines[at].head {
		return "", fmt.Errorf("there is no such group")
	}
	l := &o.lines[at]
	title = cleanTitle(title)
	if title == l.title {
		return name, nil
	}
	l.title = title
	if strings.HasPrefix(lineKey(*l), ownGroup) {
		l.name = ""
		o.lines[at].name = groupName + o.freeKey(title)
	}
	return o.lines[at].name, nil
}

// Forget takes the line of a page out, so that it stands where Mabuchii puts it.
func (o *PageOrder) Forget(name string) {
	o.lines = slices.DeleteFunc(o.lines, func(l orderLine) bool { return l.name == name })
}

// GroupHolding is the key of the group in whose lines a page stands.
func (o *PageOrder) GroupHolding(name string) string {
	section := PagesMain
	for _, l := range o.lines {
		if l.head {
			section = lineKey(l)
		} else if l.name == name {
			return section
		}
	}
	return ""
}

// Before is the line above a row, or empty at the top.
func (o *PageOrder) Before(name string) string {
	if at := o.at(name); at > 0 {
		return o.lines[at-1].name
	}
	return ""
}

// PutBack gives the named rows the places that they had in was. All other rows stay as they are.
func (o *PageOrder) PutBack(was *PageOrder, names []string) {
	o.lines = slices.DeleteFunc(o.lines, func(l orderLine) bool { return slices.Contains(names, l.name) })
	for i, l := range was.lines {
		if !slices.Contains(names, l.name) || o.at(l.name) >= 0 {
			continue
		}
		at := 0
		for j := i - 1; j >= 0; j-- {
			if near := o.at(was.lines[j].name); near >= 0 {
				at = near + 1
				break
			}
		}
		// A whole group stands behind a group again, and takes no page of it.
		whole := l.head && !slices.ContainsFunc(was.lines[i:was.block(i)], func(l orderLine) bool { return !slices.Contains(names, l.name) })
		for whole && at < len(o.lines) && !o.lines[at].head {
			at++
		}
		o.lines = slices.Insert(o.lines, at, l)
	}
}

// Names are all lines, the way the order calls them.
func (o *PageOrder) Names() []string {
	var out []string
	for _, l := range o.lines {
		out = append(out, l.name)
	}
	return out
}

// Unknown are the lines that name no page and no group.
func (o *PageOrder) Unknown(known func(name string) bool) []string {
	var out []string
	for _, l := range o.lines {
		if !l.head && !known(l.name) {
			out = append(out, l.name)
		}
	}
	return out
}

// stop is a line of the list that the keys can be on: a page or the head of a group.
type stop struct {
	name, title        string
	head, closed, line bool
}

func (l PageLayout) stops(open func(group string) bool) []stop {
	var out []stop
	for i, g := range l.Groups {
		if i > 0 {
			if !g.Shown() {
				continue
			}
			out = append(out, stop{name: groupName + g.Key, title: g.Title, head: true, closed: !open(g.Key), line: g.IsLine()})
			if !open(g.Key) {
				continue
			}
		}
		for _, p := range g.Rows {
			if p.Kind != "task" {
				out = append(out, stop{name: RowName(p), title: p.Title})
			}
		}
	}
	return out
}

// Step moves a page by one line of the list, or a group past the next one. A page goes past a
// closed group in one step. It reports false at the end of the list.
func (o *PageOrder) Step(l PageLayout, name string, down bool, open func(group string) bool) bool {
	stops := l.stops(open)
	at := slices.IndexFunc(stops, func(s stop) bool { return s.name == name })
	if at < 0 {
		return false
	}
	step := -1
	if down {
		step = 1
	}
	next := at + step
	if stops[at].head {
		for next >= 0 && next < len(stops) && !stops[next].head {
			next += step
		}
		if next < 0 || next >= len(stops) {
			return false
		}
		after := stops[next].name
		if !down {
			after = o.Before(after)
		}
		_, err := o.Move(name, after)
		return err == nil
	}
	if next < 0 || next >= len(stops) {
		return false
	}
	if down || stops[next].head { // into the next group that is open
		if !down {
			next--
		}
		for next >= 0 && next < len(stops) && stops[next].closed {
			next += step
		}
	} else {
		next--
	}
	if next >= len(stops) {
		return false
	}
	after := ""
	if next >= 0 {
		after = stops[next].name
	}
	_, err := o.Move(name, after)
	return err == nil
}

// Title is the name of a page or a group of the list.
func (l PageLayout) Title(name string) string {
	if key, ok := strings.CutPrefix(name, groupName); ok {
		if i := l.group(key); i >= 0 && l.Groups[i].Title != "" {
			return l.Groups[i].Title
		}
		return "the line"
	}
	for _, p := range append(l.Rows(), l.Hidden...) {
		if RowName(p) == name {
			return p.Title
		}
	}
	return name
}

// Where says in words where a page or a group stands.
func (l PageLayout) Where(name string) string {
	stops := l.stops(func(string) bool { return true })
	at := slices.IndexFunc(stops, func(s stop) bool { return s.name == name })
	switch {
	case at < 0:
		return "hidden"
	case at == 0:
		return "at the top"
	case stops[at-1].line:
		return "under a line"
	case stops[at-1].head && !stops[at].head:
		return "first in " + stops[at-1].title
	}
	return "under " + stops[at-1].title
}

// Place is how many stops of the list stand above a page or a group.
func (l PageLayout) Place(name string) int {
	return slices.IndexFunc(l.stops(func(string) bool { return true }), func(s stop) bool { return s.name == name })
}

// Find gives the pages and groups that somebody means with an ID, a name of the order or a title.
func (l PageLayout) Find(what string) []string {
	what = strings.TrimSpace(what)
	var same []string
	for _, g := range l.Groups {
		if key := groupName + g.Key; g.Key != PagesMain {
			if key == what || g.Key == what {
				return []string{key}
			}
			if g.Title != "" && strings.EqualFold(g.Title, what) {
				same = append(same, key)
			}
		}
		for _, p := range g.Rows {
			if p.Kind == "task" {
				continue
			}
			if RowName(p) == what || p.ID == what {
				return []string{RowName(p)}
			}
			if strings.EqualFold(p.Title, what) {
				same = append(same, RowName(p))
			}
		}
	}
	for _, p := range l.Hidden {
		if RowName(p) == what || p.ID == what {
			return []string{RowName(p)}
		}
		if strings.EqualFold(p.Title, what) {
			same = append(same, RowName(p))
		}
	}
	return same
}

// PageOrderView is how the settings say that the list is shown.
type PageOrderView struct {
	Own     bool   // your own order is switched on
	Text    string // the order
	Numbers string // whose number it is: that of the place or of the page
	Closed  []string
	Opened  []string // pages of later releases that you have opened
}

// ClosedGroups reads the setting with the groups that are closed.
func ClosedGroups(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if key := strings.TrimSpace(line); key != "" && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

// Open is whether a group shows its pages. A line has nothing to close.
func (v PageOrderView) Open(group string) bool { return !slices.Contains(v.Closed, group) }

func (v PageOrderView) Order() *PageOrder {
	if !v.Own {
		return &PageOrder{}
	}
	return ParsePageOrder(v.Text)
}

// Layout is the list as it is shown, with its numbers.
func (v PageOrderView) Layout(rows []PageRow) PageLayout {
	l := v.Order().Lay(rows)
	if v.Own && v.Numbers != NumberOfPage {
		l.Number(v.Open)
	}
	for _, g := range l.Groups {
		for i := range g.Rows {
			if p := &g.Rows[i]; p.Later && p.Sign == "" && !slices.Contains(v.Opened, RowName(*p)) {
				p.Sign = PageNew
			}
		}
	}
	return l
}

// SortAsPinned puts the pinned pages of Mabuchii in the order in which they were pinned, as the
// tabs at the top have them.
func SortAsPinned(pinned []BuiltinPage, pins []string) {
	slices.SortStableFunc(pinned, func(x, y BuiltinPage) int {
		return cmp.Compare(slices.Index(pins, x.Token), slices.Index(pins, y.Token))
	})
}

// HeadName is how the order names the head of a group.
func HeadName(key string) string { return groupName + key }

// GroupKey is the key of the group whose head has this name.
func GroupKey(name string) (string, bool) { return strings.CutPrefix(name, groupName) }

// LastOf is the last line of a group, or its head.
func (o *PageOrder) LastOf(head string) string {
	at := o.at(head)
	if at < 0 {
		return head
	}
	return o.lines[o.block(at)-1].name
}

// Row is a page of the list by its name, also a hidden one.
func (l PageLayout) Row(name string) (PageRow, bool) {
	for _, g := range l.Groups {
		for _, p := range g.Rows {
			if p.Kind != "task" && RowName(p) == name {
				return p, true
			}
		}
	}
	for _, p := range l.Hidden {
		if RowName(p) == name {
			return p, true
		}
	}
	return PageRow{}, false
}
