// Package custom is the Custom page: a Markdown or JSON blocks page written by the owner or
// an agent. The owner can tick its checkboxes, switch its tabs, fold its sections, open its
// links and records, and run what it offers. How it looks is in view.json.
package custom

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/navstage"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
)

// KeysSetting turns the keys of a page off. Then it only scrolls, and shows all tabs and
// sections one below the other.
const KeysSetting = "ui.custom_page_keys"

// Page holds which page is open, the line that has the cursor, and which sections and tabs
// are open. Without keys, the cursor of scroll is the first visible line.
type Page struct {
	id      string
	found   domain.Ref // the record that enter went to, when a line of the page names it
	scroll  list.List
	width   int           // of the text, from the last Settle
	height  int           // of the text, from the last Settle
	on      string        // what the cursor is on, so that it stays there when the page changes
	itemIdx int           // focused interactive item index when a line has multiple items
	rail    navstage.Rail // the list of parts, with the template nav
	folded  map[string]bool
	tab     map[string]int
	host    *declarative.Host // it draws what is in sight, as view.json says
	ruler   *render.Screen    // it only tells how wide something gets
	area    *render.Rect      // where it is drawn
}

func newPage() *Page {
	return (&Page{ruler: render.NewScreen(1, 1), area: &render.Rect{}}).withHost()
}

type kept struct {
	ID    string     `json:"id"`
	Found domain.Ref `json:"found"`
	Line  list.Kept  `json:"line"`
}

func (p *Page) Keep(page.Snapshot) any { return kept{p.id, p.found, p.scroll.Keep(0, nil)} }

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if page.ReadKept(raw, &k) {
		p.id, p.found = k.ID, k.Found
		p.scroll.Return(k.Line, 0, nil)
	}
}

// Spec registers the page. The shell sends h and l as page.Column.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Subtab, "takesKeys==true", "next_tab", "previous_tab")),
	}
}

func takesKeys(s page.Snapshot) bool { return s.Flag(KeysSetting, true) }

func (p *Page) lines(rec domain.Record, width int, s page.Snapshot) []line {
	all := pageLines(rec, width, s, folds{closed: p.folded, tab: p.tab, all: !takesKeys(s)})
	if s == nil {
		return all
	}
	query := strings.TrimSpace(s.Search())
	if query == "" {
		return all
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "*"), query)
	if match.IsEmpty() {
		return all
	}
	out := make([]line, 0, len(all))
	for _, l := range all {
		if searchbox.Matches(match, query, wholeText(l), l.after, l.nav) {
			out = append(out, l)
		}
	}
	return out
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	rec, ok := p.open(s)
	if !ok {
		return nil, false
	}
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var found []int
	for i, l := range p.lines(rec, p.width, s) {
		if searchbox.Matches(match, query, wholeText(l), l.after, l.nav) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rec, ok := p.open(s)
	if !ok {
		return page.Facts{ModeFor: "*", NewKind: "page"}
	}
	lines := p.lines(rec, p.width, s)
	n := max(1, len(lines))
	at := p.scroll.At(n)
	f := page.Facts{Focused: rec, HasFocused: true, ModeFor: "*", NewKind: "page", Cursor: page.Cursor{At: at, Size: n, Chrome: 4, RowHeight: 1}, Extra: map[string]string{"page": rec.ID}}
	if takesKeys(s) {
		f.Extra["takesKeys"], f.Guards = "true", map[string]string{"takesKeys": "true"}
		f.Cursor.InHistory, f.Cursor.HasViewport = true, true
		f.Cursor.ViewTop, f.Cursor.ViewBottom = p.scroll.ViewRange(n)
		p.navFacts(&f, lines)
		if !p.rail.Focused() && at >= 0 && at < len(lines) {
			if embedded, ok := p.focusedLineRecord(s, lines[at]); ok {
				f.Focused, f.HasFocused = embedded, true
			}
		}
	}
	if at >= 0 && at < len(lines) && lines[at].act.kind == actTabs {
		f.SetAcross(lines[at].act.tab)
	}
	if p.found.ID != "" {
		f.Extra[p.found.Kind] = p.found.ID
	}
	return f
}

func (p *Page) focusedLineRecord(s page.Snapshot, l line) (domain.Record, bool) {
	if s == nil {
		return domain.Record{}, false
	}
	a := lineActiveAction(l, p.itemIdx)
	if a.kind == actRecord && !a.ref.IsZero() {
		return s.Record(a.ref)
	}
	if a.kind == actLink {
		target := strings.TrimSpace(a.label)
		if kind, id, ok := strings.Cut(target, ":"); ok && kind != "" && id != "" && !strings.Contains(kind, "/") {
			lower := strings.ToLower(kind)
			if lower == "http" || lower == "https" || lower == "file" || lower == "mabuchii" {
				return domain.Record{}, false
			}
			ref := domain.Ref{Kind: kind, ID: id}
			if rec, found := s.Record(ref); found {
				return rec, true
			}
			if kind == "page" {
				for rec := range s.Records("page") {
					if rec.ID == id || strings.EqualFold(rec.StringProp("slug"), id) {
						return rec, true
					}
				}
			}
		}
	}
	return domain.Record{}, false
}

// reveal goes to the first line that names rec, by its title or its id, and opens the tab and
// the sections that it is in.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	p.found = domain.Ref{}
	open, ok := p.open(s)
	if !ok {
		return
	}
	title := strings.TrimSpace(rec.Title())
	names := func(l line) bool {
		text := wholeText(l)
		return l.act.ref == rec.Ref() || strings.Contains(text, rec.ID) || title != "" && strings.Contains(text, title)
	}
	if takesKeys(s) && !slices.ContainsFunc(p.lines(open, p.width, s), names) {
		all := pageLines(open, p.width, s, folds{all: true})
		if at := slices.IndexFunc(all, names); at >= 0 {
			for _, in := range all[at].inside {
				p.show(in)
			}
		}
	}
	lines := p.lines(open, p.width, s)
	if at := slices.IndexFunc(lines, names); at >= 0 {
		p.rail.Enter()
		p.moveTo(at, lines)
		p.found = rec.Ref()
	}
}

func (p *Page) moveTo(at int, lines []line) {
	p.found = domain.Ref{}
	p.itemIdx = 0
	p.scroll.Select(at, len(lines))
	p.on = ""
	if len(lines) > 0 {
		p.on = keyOf(lines[p.scroll.At(len(lines))].act)
	}
}

// follow puts the cursor back on what it was on, when the page changed around it. It is false
// when that is gone.
func (p *Page) follow(lines []line) bool {
	at := p.scroll.At(len(lines))
	if len(lines) == 0 || keyOf(lines[at].act) == p.on {
		return true
	}
	best := -1
	for i, l := range lines {
		if p.on != "" && !l.more && keyOf(l.act) == p.on && (best < 0 || max(i-at, at-i) < max(best-at, at-best)) {
			best = i
		}
	}
	gone := p.on != "" && best < 0
	if best >= 0 {
		p.scroll.Select(best, len(lines))
	}
	p.on = keyOf(lines[p.scroll.At(len(lines))].act)
	return !gone
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Show:
		p.id, p.found, p.on, p.itemIdx = in.Record.ID, domain.Ref{}, "", 0
		p.scroll.Reset()
		p.rail.Reset()
		var keys string
		if takesKeys(s) {
			keys = page.FormatKeyHint(s, " · ",
				page.KeyHint{Key: "J/K", Label: "next place"},
				page.KeyHint{Key: "enter", Label: "opens"},
				page.KeyHint{Key: "space", Label: "ticks"},
				page.KeyHint{Action: "page.open", Mode: "normal", Label: "switch"},
				page.KeyHint{Action: "ui.nav.back", Mode: "normal", Label: "back"},
			)
		} else {
			keys = page.FormatKeyHint(s, " · ",
				page.KeyHint{Key: "j/k", Label: "scroll"},
				page.KeyHint{Action: "record.set", Mode: "normal", Label: "edit"},
				page.KeyHint{Action: "page.open", Mode: "normal", Label: "switch"},
				page.KeyHint{Action: "ui.nav.back", Mode: "normal", Label: "back"},
			)
		}
		return []page.Effect{page.Status{Text: "Custom Page · " + in.Record.Title() + " (" + keys + ")"}}
	case page.Click:
		if in.Kind == "nav" {
			p.rail.Reset()
			p.toPart(in.Index, s)
			return nil
		}
		if in.Kind == "row" {
			return p.clickRow(in, s)
		}
	case page.Select:
		p.found = domain.Ref{}
		if p.rail.Focused() {
			p.toPart(in.Index, s)
			return nil
		}
		if rec, ok := p.open(s); ok && takesKeys(s) {
			p.moveTo(in.Index, p.lines(rec, p.width, s))
		} else {
			p.scroll.Select(in.Index, in.Index+1)
		}
	case page.Wheel:
		if rec, ok := p.open(s); ok && takesKeys(s) && !p.rail.Focused() {
			p.scroll.ScrollPast(in.Delta, len(p.lines(rec, p.width, s)))
		}
	case page.Settle:
		rec, ok := p.open(s)
		if !ok {
			p.width, p.height = textWidth(in.W), textHeight(in.H)
			return nil
		}
		p.fit(render.Rect{W: in.W, H: in.H}, rec, s)
		lines := p.lines(rec, p.width, s)
		if takesKeys(s) {
			p.follow(lines)
			p.scroll.SetScrollPastEnd(page.ScrollsPastEnd(s))
			p.scroll.SettleWithScrolloff(len(lines), p.height, in.Scrolloff)
		} else {
			p.scroll.Move(0, scrollStops(len(lines), p.height))
		}
	case page.Column:
		if in.Step > 0 && p.rail.Enter() || p.rail.Focused() {
			return nil
		}
		return p.act(s, func(rec domain.Record, lines []line, at int) []page.Effect { return p.column(lines, at, in.Step) })
	case page.Command:
		if in.Name == "esc" {
			p.rail.Leave()
			return nil
		}
		if in.Name == "open" && p.rail.Enter() {
			return nil
		}
		return p.act(s, func(rec domain.Record, lines []line, at int) []page.Effect {
			switch in.Name {
			case "open":
				return p.press(rec, lines, at, false, s)
			case "tick":
				return p.press(rec, lines, at, true, s)
			case "next_tab":
				return p.stepTab(lines, at, 1)
			case "previous_tab":
				return p.stepTab(lines, at, -1)
			case "next_place":
				return p.jump(lines, at, max(1, in.N))
			case "previous_place":
				return p.jump(lines, at, -max(1, in.N))
			}
			return nil
		})
	}
	return nil
}

// act does something with the line under the cursor. When that line is gone since the owner saw
// it, nothing happens: another one would get the key.
func (p *Page) act(s page.Snapshot, do func(rec domain.Record, lines []line, at int) []page.Effect) []page.Effect {
	rec, ok := p.open(s)
	if !ok || !takesKeys(s) {
		return nil
	}
	lines := p.lines(rec, p.width, s)
	if len(lines) == 0 {
		return nil
	}
	if !p.follow(lines) {
		return []page.Effect{page.Status{Text: "The page changed just now, and that line is gone", IsErr: true}}
	}
	return do(rec, lines, p.scroll.At(len(lines)))
}

// clickRow handles a direct mouse click on a rendered Markdown/blocks line, focusing it
// and activating a clicked checkbox, link, section, tab, button, or record.
func (p *Page) clickRow(in page.Click, s page.Snapshot) []page.Effect {
	rec, ok := p.open(s)
	if !ok || !takesKeys(s) {
		return nil
	}
	idx, err := strconv.Atoi(in.ID)
	if err != nil {
		idx = in.Index
	}
	lines := p.lines(rec, p.width, s)
	if idx < 0 || idx >= len(lines) {
		return nil
	}
	p.rail.Enter()
	p.moveTo(idx, lines)
	l := lines[idx]
	items := lineInteractiveItems(l)
	if len(items) == 0 {
		return nil
	}
	_, stage := p.rail.Split(*p.area)
	col := in.X - (stage.X + 2 + render.StringWidth(l.lead))
	chosen := -1
	for i, it := range items {
		if it.span.end > it.span.start && col >= it.span.start && col < it.span.end {
			chosen = i
			break
		}
	}
	if chosen < 0 {
		chosen = 0
	}
	p.itemIdx = chosen
	return p.activate(rec, lines, items[chosen], false, s)
}

// press is enter or space on a line. Space also ticks a task or a checkbox on a line that
// also contains links; for the rest they act on the focused interactive item.
func (p *Page) press(rec domain.Record, lines []line, at int, space bool, s page.Snapshot) []page.Effect {
	l := lines[at]
	a := lineActiveAction(l, p.itemIdx)
	if space && a.kind == actLink {
		for _, it := range lineInteractiveItems(l) {
			if it.kind == actTick {
				a = it
				break
			}
		}
	}
	return p.activate(rec, lines, a, space, s)
}

func (p *Page) activate(rec domain.Record, lines []line, a action, space bool, s page.Snapshot) []page.Effect {
	if space && a.foldID != "" && !(a.kind == actRecord && a.ref.Kind == "task") {
		p.fold(action{id: a.foldID}, !a.closed)
		return nil
	}
	switch a.kind {
	case actTick:
		return []page.Effect{tick(rec, a)}
	case actSection:
		p.fold(a, !a.closed)
	case actTabs:
		p.setTab(a, (a.tab+1)%a.tabs)
	case actButton:
		if a.action == "" {
			return []page.Effect{page.Status{Text: a.label + " names no action", IsErr: true}}
		}
		return []page.Effect{page.AskFirst{Action: a.action, Args: a.args, Label: a.label, Fill: a.fill}}
	case actLink:
		return p.openLink(a.label, lines, s)
	case actRecord:
		if space && a.ref.Kind == "task" {
			return tickTask(a.ref, s)
		}
		return []page.Effect{page.Open{Ref: a.ref}}
	}
	return nil
}

// openLink routes a Markdown link target to the appropriate Mabuchii effect:
// in-page heading anchor, external http(s) URL, local file, Mabuchii page/record, or file path.
func (p *Page) openLink(target string, lines []line, s page.Snapshot) []page.Effect {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	if anchor, ok := strings.CutPrefix(target, "#"); ok {
		want := headingSlug(anchor)
		for i, l := range lines {
			if l.nav != "" && headingSlug(l.nav) == want {
				p.moveTo(i, lines)
				p.scroll.SelectTop(i, len(lines))
				return []page.Effect{page.Status{Text: "Jumped to " + l.nav}}
			}
		}
		return []page.Effect{page.Status{Text: "Heading not found: " + target, IsErr: true}}
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return []page.Effect{page.Run{Action: "prs.open_link", Args: map[string]any{"url": target}}}
	}
	if strings.HasPrefix(lower, "file://") {
		path := strings.TrimPrefix(target, "file://")
		if u, err := url.Parse(target); err == nil && u.Path != "" {
			path = u.Path
		}
		return []page.Effect{page.Run{Action: "file.open_mabuchii", Args: map[string]any{"path": path}}}
	}
	if kind, id, ok := strings.Cut(target, ":"); ok && kind != "" && id != "" && !strings.Contains(kind, "/") {
		if kind == "mabuchii" {
			return []page.Effect{page.GoTo{Page: id}}
		}
		ref := domain.Ref{Kind: kind, ID: id}
		if _, found := s.Record(ref); found {
			return []page.Effect{page.Open{Ref: ref}}
		}
		if kind == "page" {
			for rec := range s.Records("page") {
				if rec.ID == id || strings.EqualFold(rec.StringProp("slug"), id) {
					return []page.Effect{page.Open{Ref: rec.Ref()}}
				}
			}
			return []page.Effect{page.GoTo{Page: id}}
		}
		switch kind {
		case "task", "pane", "document", "pr", "pipeline", "run", "lane", "question", "decision", "note", "link", "file":
			return []page.Effect{page.Open{Ref: ref}}
		}
	}
	return []page.Effect{page.Run{Action: "file.open_mabuchii", Args: map[string]any{"path": target}}}
}

func headingSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case (r == ' ' || r == '-' || r == '_') && !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// column is h and l: they go to the tab on that side, and stop at the last one. On a section, h
// folds it and l opens it. On any other line, h goes to the list of parts.
func (p *Page) column(lines []line, at, step int) []page.Effect {
	a := lines[at].act
	if a.foldID != "" {
		if step < 0 {
			if !a.closed {
				p.fold(action{id: a.foldID}, true)
				return nil
			}
			p.rail.Leave()
			return nil
		}
		p.fold(action{id: a.foldID}, false)
		return nil
	}
	switch a.kind {
	case actTabs:
		p.setTab(a, max(0, min(a.tab+step, a.tabs-1)))
	case actSection:
		p.fold(a, step < 0)
	default:
		if step < 0 {
			p.rail.Leave()
		}
	}
	return nil
}

func (p *Page) fold(a action, closed bool) {
	if p.folded == nil {
		p.folded = map[string]bool{}
	}
	p.folded[a.id] = closed
}

func (p *Page) setTab(a action, tab int) {
	if p.tab == nil {
		p.tab = map[string]int{}
	}
	p.tab[a.id] = tab
}

// show opens a section or a tab.
func (p *Page) show(in container) {
	if in.tab < 0 {
		p.fold(action{id: in.id}, false)
	} else {
		p.setTab(action{id: in.id}, in.tab)
	}
}

// stepTab goes to the next tab, around the end, of the tabs that the cursor is on or in, or
// else of the last ones above it, or else of the first ones.
func (p *Page) stepTab(lines []line, at, step int) []page.Effect {
	own := ""
	for _, in := range lines[at].inside {
		if in.tab >= 0 {
			own = in.id
		}
	}
	bar := -1
	for i, l := range lines {
		switch {
		case l.act.kind != actTabs:
		case i == at || l.act.id == own && lines[at].act.kind != actTabs:
			bar = i
		case own == "" && (bar < 0 || i < at):
			bar = i
		}
	}
	if bar < 0 {
		return p.stepInteractive(lines, at, step)
	}
	a := lines[bar].act
	p.setTab(a, ((a.tab+step)%a.tabs+a.tabs)%a.tabs)
	if own == a.id { // what the cursor was on is on the other tab
		p.moveTo(bar, lines)
	}
	return nil
}

// stepInteractive cycles focus forward or backward across all interactive elements
// (links, checkboxes, records, buttons, sections) on pages without subtabs.
func (p *Page) stepInteractive(lines []line, at, step int) []page.Effect {
	type spot struct{ line, item int }
	var spots []spot
	for i, l := range lines {
		if !isPlace(l) {
			continue
		}
		for j, it := range lineInteractiveItems(l) {
			if l.more && it.kind != actLink {
				continue
			}
			spots = append(spots, spot{line: i, item: j})
		}
	}
	if len(spots) == 0 {
		return []page.Effect{page.Status{Text: "This page has no subtabs"}}
	}
	cur := slices.IndexFunc(spots, func(sp spot) bool { return sp.line == at && sp.item == p.itemIdx })
	var target spot
	switch {
	case cur >= 0:
		target = spots[(cur+step%len(spots)+len(spots))%len(spots)]
	case step >= 0:
		target = spots[0]
		for _, sp := range spots {
			if sp.line > at {
				target = sp
				break
			}
		}
	default:
		target = spots[len(spots)-1]
		for _, sp := range slices.Backward(spots) {
			if sp.line < at {
				target = sp
				break
			}
		}
	}
	p.moveTo(target.line, lines)
	p.itemIdx = target.item
	return nil
}

// jump goes to the next line that a key works on, and stops at the last one.
func (p *Page) jump(lines []line, at, delta int) []page.Effect {
	to := list.JumpRootIndex(at, len(lines), delta, func(i int) bool { return isPlace(lines[i]) })
	if to != at {
		p.moveTo(to, lines)
		return nil
	}
	if !slices.ContainsFunc(lines, isPlace) {
		return []page.Effect{page.Status{Text: "Nothing on this page to tick, open or run"}}
	}
	return nil
}

func (p *Page) open(s page.Snapshot) (domain.Record, bool) {
	if p.id == "" {
		return domain.Record{}, false
	}
	return s.Record(domain.Ref{Kind: "page", ID: p.id})
}

func textWidth(w int) int  { return max(16, w-4) }
func textHeight(h int) int { return max(1, h-4) }

// scrollStops counts the lines that can be at the top without leaving blank space below.
func scrollStops(lines, visible int) int { return max(0, lines-visible) + 1 }

// hint names the keys for the line under the cursor.
func hint(l line, itemIdx int) string {
	a := lineActiveAction(l, itemIdx)
	var foldHint *page.KeyHint
	if a.foldID != "" {
		if a.closed {
			foldHint = &page.KeyHint{Key: "l", Label: "unfolds"}
		} else {
			foldHint = &page.KeyHint{Key: "h", Label: "folds"}
		}
	}
	withFold := func(items ...page.KeyHint) string {
		if foldHint != nil {
			items = append(items, *foldHint)
		}
		return page.FormatKeyHint(nil, " · ", items...)
	}
	switch a.kind {
	case actTick:
		if a.done {
			return page.FormatKeyHint(nil, " · ",
				page.KeyHint{Key: "space", Label: "takes the tick away"},
				page.KeyHint{Key: "u", Label: "undoes"},
			)
		}
		return page.FormatKeyHint(nil, " · ",
			page.KeyHint{Key: "space", Label: "ticks it"},
			page.KeyHint{Key: "u", Label: "undoes"},
		)
	case actRecord:
		if a.ref.Kind == "task" {
			return withFold(
				page.KeyHint{Key: "enter", Label: "opens it"},
				page.KeyHint{Key: "space", Label: "marks it done"},
			)
		}
		return withFold(page.KeyHint{Key: "enter", Label: "opens it"})
	case actLink:
		return withFold(page.KeyHint{Key: "enter", Label: "opens it in the browser"})
	case actButton:
		return withFold(page.KeyHint{Key: "enter", Label: "shows what it runs, and asks"})
	case actSection:
		if a.closed {
			return "l or enter opens it"
		}
		return "h or enter folds it"
	case actTabs:
		return "h/l or tab goes to another tab"
	}
	return "j/k move"
}
