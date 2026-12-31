// Package picker is the filterable selection modal, with optional drill-down and quick create.
package picker

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker/cards"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/page/picker/grouped"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
)

// Subline is an optional 1-row contextual bar drawn under the filter input.
type Subline = grouped.Subline

// Ask configures a picker modal.
type Ask struct {
	Title, Hint            string
	Subtitle, SubtitleTone string
	Subline                func(Item) Subline
	FooterPrefix           string
	Notice, NoticeTone     string
	Items                  []Item
	CanDrill               bool
	HasParent              bool
	Insert                 bool
	CreateKinds            []string
	RefFormat              bool
	RowKeys                []RowKey
	EnterLabel             string        // what enter does, in the footer of a list with row keys
	Reload                 func() []Item // the current rows, for Refresh
	KeepOpen               bool          // shell leaves the picker open when an item is picked
	PickerID, StartMode    string        // its picker record, and how that one starts
	TargetKind             string        // the noun whose records are picked
	AllowCreate            bool          // n and a badge open the form of a new one
	AllowEdit              bool          // e and a badge open the form of the focused one
	Grouped                bool          // group items under sectionhead headers when Item.Group is set
}

// RowKey is an extra NORMAL mode key of one list. It answers with RowKeyed and leaves the
// list open. Set Empty to allow firing even when the list has zero items (e.g. `n` to add).
type RowKey struct {
	Key, Label, Name string
	Empty            bool
}

// Results emitted via page.Result.
type (
	Picked  struct{ Item Item }
	Drilled struct {
		Item   Item
		Insert bool
	}
	RowKeyed struct {
		Item Item
		Name string
	}
	// CreateRecord and EditRecord ask the shell for a record form on top of the list.
	CreateRecord = crud.Create
	EditRecord   = crud.Edit

	Back   struct{}
	Closed struct{}
	Create struct {
		Query     string
		Kinds     []string
		RefFormat bool
		Insert    bool
		AskFirst  bool
	}
)

// AllowCreate enables create-and-assign on an open picker.
func AllowCreate(kinds []string, refFormat bool) page.Command {
	n := 0
	if refFormat {
		n = 1
	}
	return page.Command{Name: "allow_create:" + strings.Join(SanitizeCreateKinds(kinds), ","), N: n}
}

// Refresh reads the rows again with Ask.Reload. Rows keep their order, and the cursor and the
// filter stay.
func Refresh() page.Command { return page.Command{Name: "refresh"} }

type Page struct {
	title, hint            string
	subtitle, subtitleTone string
	subline                func(Item) Subline
	footerPrefix           string
	notice, noticeTone     string
	items                  []Item
	canDrill               bool
	hasParent              bool
	createKinds            []string
	refFormat              bool
	buf                    *textedit.Buffer
	rows                   list.List
	lastW                  int
	lastH                  int
	insert                 bool
	rowKeys                []RowKey
	enterLabel             string
	reload                 func() []Item
	pickerID, startMode    string
	targetKind             string
	crud                   crud.Options
	host                   *declarative.Host
	area                   render.Rect
	facetIdx               int
	cardTop, cardCols      int
	grouped                bool
	groupTop, scrolloff    int
}

func rowKeyNames(rowKeys []RowKey) (names []string) {
	for _, k := range rowKeys {
		names = append(names, k.Key)
	}
	return names
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			return (&Page{
				title: ask.Title, hint: ask.Hint, notice: ask.Notice, noticeTone: ask.NoticeTone,
				subtitle: ask.Subtitle, subtitleTone: ask.SubtitleTone, subline: ask.Subline, footerPrefix: ask.FooterPrefix,
				items:       slices.Clone(ask.Items),
				canDrill:    ask.CanDrill,
				hasParent:   ask.HasParent,
				createKinds: SanitizeCreateKinds(ask.CreateKinds),
				refFormat:   ask.RefFormat,
				buf:         textedit.New(""),
				insert:      ask.Insert,
				rowKeys:     slices.Clone(ask.RowKeys),
				enterLabel:  ask.EnterLabel,
				reload:      ask.Reload,
				pickerID:    ask.PickerID, startMode: ask.StartMode,
				targetKind: strings.TrimSpace(ask.TargetKind),
				crud:       crud.For(ask.TargetKind, ask.AllowCreate, ask.AllowEdit, rowKeyNames(ask.RowKeys)),
				grouped:    ask.Grouped,
			}).withHost()
		},
		Keys: keys(ask.RowKeys),
	}
}

func keys(rowKeys []RowKey) []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := append(crud.Keys(), []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "insert", Intent: cmd("normal")}, // it never picks while the filter is typed
		{Name: "enter", Mode: "normal", Intent: cmd("confirm")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
		{Name: "n", Mode: "normal", When: "canCreate", Intent: cmd("create")},
	}...)
	for _, mode := range []string{"insert", "normal"} {
		rows = append(rows,
			page.Key{Name: "ctrl+s", Mode: mode, When: "canCreate", Intent: cmd("create")},
			page.Key{Name: "alt+n", Mode: mode, When: "canCreate", Intent: cmd("create")},
		)
	}
	for _, name := range []string{"i", "a", "A", "/"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: cmd("insert")})
	}
	for _, k := range rowKeys {
		rows = append(rows, page.Key{Name: k.Key, Mode: "normal", Intent: page.Command{Name: "row_key", Arg: k.Name}})
	}
	return rows
}

func (p *Page) Title() string                   { return p.title }
func (p *Page) PickerID() string                { return p.pickerID }
func (p *Page) Items() []Item                   { return p.items }
func (p *Page) Filtered(s page.Snapshot) []Item { return p.filtered(s) }

func (p *Page) filterTargetKind() string { return cmp.Or(p.targetKind, "*") }

func (p *Page) filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode(p.filterTargetKind())
}

func (p *Page) cardGridEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.RefPickerCardGridSetting, true)
}

func (p *Page) cardGridActive(s page.Snapshot) bool {
	return p.targetKind != "" && !p.canDrill && len(p.rowKeys) == 0 && p.cardGridEnabled(s)
}

func (p *Page) groupedActive(s page.Snapshot, items []Item) bool {
	return p.grouped && !p.cardGridActive(s) && grouped.HasGroups(len(items), func(i int) string { return items[i].Group })
}

func toGroupEntries(items []Item) []grouped.Entry {
	out := make([]grouped.Entry, len(items))
	for i, it := range items {
		out[i] = grouped.Entry{ID: it.ID, Label: it.Label, Detail: it.Detail, Badge: it.Badge, Color: it.Color, Link: it.Link, KeyCap: it.KeyCap, KeyCapTone: it.KeyCapTone, Group: it.Group, GroupSubtitle: it.GroupSubtitle, GroupTone: it.GroupTone, GroupRing: it.GroupRing, Dim: it.Dim}
	}
	return out
}

func (p *Page) resolveSubline(items []Item, cur int) (Subline, bool) {
	if p.subline != nil && len(items) > 0 && cur >= 0 && cur < len(items) {
		if sub := p.subline(items[cur]); !sub.Empty() {
			return sub, true
		}
	}
	if p.subtitle != "" {
		return Subline{Text: p.subtitle, Tone: cmp.Or(p.subtitleTone, "muted")}, true
	}
	return Subline{}, false
}

func toCardEntries(items []Item) []cards.Entry {
	out := make([]cards.Entry, len(items))
	for i, it := range items {
		out[i] = cards.Entry{ID: it.ID, Label: it.Label, Detail: it.Detail, Badge: it.Badge, Color: it.Color, Link: it.Link, Dim: it.Dim}
	}
	return out
}

func (p *Page) buildGroupLayout(s page.Snapshot, items []Item, cur int, pal render.Palette) grouped.Layout {
	_, hasSub := p.resolveSubline(items, cur)
	return grouped.BuildWith(toGroupEntries(items), cur, grouped.Variant(s), pal, !hasSub)
}

func (p *Page) clearItem() (Item, bool) {
	for _, it := range p.items {
		if it.ID == "" {
			return it, true
		}
	}
	return Item{}, false
}

func (p *Page) filtered(s page.Snapshot) []Item {
	base := p.items
	if p.cardGridActive(s) {
		facets, keys := cards.DeriveFacets(s, p.targetKind, toCardEntries(p.items))
		if len(facets) > 0 && p.facetIdx > 0 && p.facetIdx < len(facets) {
			want := facets[p.facetIdx].Key
			narrowed := make([]Item, 0, len(p.items))
			for i, it := range p.items {
				if it.ID != "" && keys[i] == want {
					narrowed = append(narrowed, it)
				}
			}
			base = narrowed
		}
	}
	if p.grouped && !p.cardGridActive(s) && grouped.HasGroups(len(base), func(i int) string { return base[i].Group }) {
		matcher := p.matcher(s)
		groupAt := func(i int) string { return base[i].Group }
		order := grouped.CoalesceOrder(len(base), groupAt)
		if !matcher.IsEmpty() {
			order = grouped.FilterOrder(len(base), groupAt,
				func(i int) string { return base[i].SubGroup },
				func(i int) (int, bool) { return matcher.MatchFields(base[i].Label, base[i].ID, haystack(base[i])) })
		}
		if order == nil {
			return base
		}
		out := make([]Item, len(order))
		for i, idx := range order {
			out[i] = base[idx]
		}
		return out
	}
	return FilterItems(base, p.filterMode(s), p.buf.String())
}

func (p *Page) layoutHeights(s page.Snapshot, boxW, boxH, n int) (titleH, noticeH, barH, facetH, previewH, bodyH int) {
	iw := max(1, boxW-4)
	titleH = min(len(render.Wrap(fmt.Sprintf("%s  (%d / %d)", p.title, n, len(p.items)), max(iw-14, 16))), 2)
	noticeH = notice.Height(p.notice)
	if !p.cardGridActive(s) {
		barH, facetH = 1, 1
		if boxH >= 15 && n > 0 {
			previewH = 4
		}
		if boxH <= 0 {
			return titleH, noticeH, barH, facetH, previewH, max(1, n)
		}
		return titleH, noticeH, barH, facetH, previewH, max(1, boxH-3-titleH-noticeH-barH-facetH-previewH)
	}
	facets, _ := cards.DeriveFacets(s, p.targetKind, toCardEntries(p.items))
	barH, facetH, previewH, bodyH = cards.Heights(boxW, boxH, titleH, noticeH, facets)
	return
}

func (p *Page) settleViewportFor(s page.Snapshot, n int) {
	if !p.cardGridActive(s) {
		if p.grouped {
			items := p.filtered(s)
			if p.groupedActive(s, items) {
				if len(items) == 0 {
					p.rows.Reset()
					p.groupTop = 0
					return
				}
				p.rows.Select(p.rows.At(len(items)), len(items))
				if p.lastH > 0 {
					_, _, _, _, _, bodyH := p.layoutHeights(s, p.lastW, p.lastH, len(items))
					lay := p.buildGroupLayout(s, items, p.rows.At(len(items)), render.Palette{})
					p.groupTop = grouped.SettleTop(lay, p.groupTop, bodyH, p.scrolloff, page.ScrollsPastEnd(s))
				}
				return
			}
		}
		if p.lastH > 0 {
			_, _, _, _, _, bodyH := p.layoutHeights(s, p.lastW, p.lastH, n)
			p.rows.Settle(n, bodyH)
		} else {
			p.rows.Select(p.rows.At(n), n)
		}
		return
	}
	cols := 2
	if p.lastW > 0 {
		cols = cards.Cols(max(1, p.lastW-4))
	}
	p.cardCols = cols
	if n <= 0 {
		p.rows.Reset()
		p.cardTop = 0
		return
	}
	p.rows.Select(p.rows.At(n), n)
	_, _, _, _, _, bodyH := p.layoutHeights(s, p.lastW, p.lastH, n)
	p.cardTop = cards.SettleTop(p.rows.At(n), p.cardTop, n, cols, max(1, bodyH/cards.CardHeight))
}

func readlineWrap(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_wrap", true)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	items := p.filtered(s)
	extra := map[string]string{}
	if p.canDrill {
		extra["canDrill"] = "true"
	}
	if p.hasParent {
		extra["hasParent"] = "true"
	}
	if len(p.createKinds) > 0 {
		extra["canCreate"] = "true"
	}
	p.crud.Facts(extra, p.createKinds, p.currentID(s))
	vt, vb := p.rows.ViewRange(len(items))
	f := page.Facts{
		Editing:  p.insert,
		ModeFor:  p.filterTargetKind(),
		Caret:    p.buf.Cursor(),
		TextLen:  p.buf.Len(),
		EditText: p.buf.String(),
		Cursor:   page.Cursor{At: p.rows.At(len(items)), Size: len(items), Chrome: 10, RowHeight: 1, ViewTop: vt, ViewBottom: vb, HasViewport: true},
		Extra:    extra,
	}
	if len(p.rowKeys) > 0 {
		f.Guards = make(map[string]string, len(p.rowKeys))
		for _, rk := range p.rowKeys {
			if rk.Key != "" {
				f.Guards["rowKey."+rk.Key] = "true"
			}
		}
	}
	if p.cardGridActive(s) {
		cols := max(1, p.cardCols)
		if p.lastW > 0 {
			cols = cards.Cols(max(1, p.lastW-4))
		}
		facets, _ := cards.DeriveFacets(s, p.targetKind, toCardEntries(p.items))
		if f.Guards == nil {
			f.Guards = map[string]string{}
		}
		f.Guards["filterField"] = "true"
		f.MinorModes = []string{"minor.trait.filter_bar"}
		if len(facets) >= 2 {
			f.Guards["hasFacets"], extra["hasFacets"] = "true", "true"
		}
		titleH, noticeH, barH, facetH, previewH, bodyH := p.layoutHeights(s, p.lastW, p.lastH, len(items))
		visRows := max(1, bodyH/cards.CardHeight)
		f.Cursor.Columns, f.Cursor.Chrome, f.Cursor.RowHeight = cols, 3+titleH+noticeH+barH+facetH+previewH, cards.CardHeight
		if len(items) > 0 {
			f.Cursor.ViewTop, f.Cursor.ViewBottom = min(len(items)-1, p.cardTop*cols), min(len(items)-1, (p.cardTop+visRows)*cols-1)
		} else {
			f.Cursor.ViewTop, f.Cursor.ViewBottom = 0, 0
		}
	}
	if p.groupedActive(s, items) && p.lastH > 0 {
		titleH, noticeH, barH, facetH, previewH, bodyH := p.layoutHeights(s, p.lastW, p.lastH, len(items))
		lay := p.buildGroupLayout(s, items, p.rows.At(len(items)), render.Palette{})
		top := grouped.SettleTop(lay, p.groupTop, bodyH, p.scrolloff, page.ScrollsPastEnd(s))
		f.Cursor.Chrome = 3 + titleH + noticeH + barH + facetH + previewH
		f.Cursor.ViewTop, f.Cursor.ViewBottom = grouped.ViewRange(lay, top, bodyH)
	}
	return f
}

func (p *Page) resetCursor(s page.Snapshot) {
	p.rows.Reset()
	p.groupTop = 0
	p.settleViewportFor(s, len(p.filtered(s)))
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		if !searchbox.TypeRune(p.buf, in.Rune) {
			return nil
		}
		p.resetCursor(s)
	case page.ReplaceText:
		p.buf.ReplaceBeforeCaret(in.Back, in.Text)
		p.resetCursor(s)
	case page.Edit:
		n := len(p.filtered(s))
		switch in.Op {
		case "previous", "next":
			step := 1
			if in.Op == "previous" {
				step = -1
			}
			if readlineWrap(s) {
				p.rows.WrapMove(step, n)
			} else {
				p.rows.Move(step, n)
			}
			p.settleViewportFor(s, n)
		case "newline":
			return nil
		default:
			if p.buf.ApplyReadline(in.Op) {
				p.resetCursor(s)
			}
		}
	case page.Select:
		n := len(p.filtered(s))
		p.rows.Select(in.Index, n)
		p.settleViewportFor(s, n)
	case page.Wheel:
		items := p.filtered(s)
		n := len(items)
		if p.cardGridActive(s) {
			p.rows.Select(p.rows.At(n)+in.Delta*max(1, p.cardCols), n)
			p.settleViewportFor(s, n)
		} else if p.groupedActive(s, items) && p.lastH > 0 {
			_, _, _, _, _, bodyH := p.layoutHeights(s, p.lastW, p.lastH, n)
			cur := p.rows.At(n)
			lay := p.buildGroupLayout(s, items, cur, render.Palette{})
			p.groupTop, cur = grouped.WheelTop(lay, p.groupTop, cur, in.Delta, bodyH, p.scrolloff, page.ScrollsPastEnd(s))
			p.rows.Select(cur, n)
		} else {
			p.rows.ScrollPast(in.Delta, n)
			p.settleViewportFor(s, n)
		}
	case page.Click:
		switch in.Kind {
		case crud.NewZone, crud.EditZone:
			return p.command(in.Kind, s)
		case "create_action":
			return p.command("create", s)
		case "action_ok":
			return p.command("confirm", s)
		case "action_clear":
			if it, ok := p.clearItem(); ok {
				return []page.Effect{page.Result{Value: Picked{Item: it}}}
			}
		case "search":
			p.buf.ApplyReadline("end")
			p.insert = true
		case "search_clear":
			p.buf.Clear()
			p.insert = true
			p.resetCursor(s)
		case "bg":
			p.insert = false
		case "facet":
			p.insert, p.facetIdx = false, max(0, in.Index)
			p.resetCursor(s)
		case "create_missing":
			if q, ok := p.missingCreateQuery(s); ok {
				return []page.Effect{page.Result{Value: Create{Query: q, Kinds: slices.Clone(p.createKinds), RefFormat: p.refFormat, Insert: p.insert, AskFirst: true}}}
			}
		case "item":
			if p.cardGridActive(s) {
				p.insert = false
			}
			if n := len(p.filtered(s)); in.Index >= 0 && in.Index < n {
				p.rows.Select(in.Index, n)
				p.settleViewportFor(s, n)
				if in.Double {
					return p.command("confirm", s)
				}
			}
		}
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
		p.rows.SetScrolloff(in.Scrolloff)
		p.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		p.settleViewportFor(s, len(p.filtered(s)))
	case page.Column:
		if !p.insert {
			if p.cardGridActive(s) {
				n := len(p.filtered(s))
				if n > 0 {
					cols := max(1, p.cardCols)
					cur := p.rows.At(n)
					rowStart := (cur / cols) * cols
					rowEnd := min(n-1, rowStart+cols-1)
					p.rows.Select(max(rowStart, min(rowEnd, cur+in.Step)), n)
					p.settleViewportFor(s, n)
				}
				return nil
			}
			if in.Step > 0 && p.canDrill {
				items := p.filtered(s)
				if len(items) > 0 {
					return []page.Effect{page.Result{Value: Drilled{Item: items[p.rows.At(len(items))], Insert: false}}}
				}
			} else if in.Step < 0 && p.hasParent {
				return []page.Effect{page.Close{}, page.Result{Value: Back{}}}
			}
		}
	case page.Command:
		if raw, ok := strings.CutPrefix(in.Name, "allow_create:"); ok {
			p.createKinds = SanitizeCreateKinds(strings.Split(raw, ","))
			p.refFormat = in.N != 0
			return nil
		}
		if in.Name == "start_mode" {
			p.startMode = in.Arg
			return nil
		}
		if in.Name == "row_key" {
			if it, ok := p.current(s); ok {
				return []page.Effect{page.Result{Value: RowKeyed{Item: it, Name: in.Arg}}}
			}
			for _, rk := range p.rowKeys {
				if rk.Name == in.Arg && rk.Empty {
					return []page.Effect{page.Result{Value: RowKeyed{Name: in.Arg}}}
				}
			}
			return nil
		}
		return p.command(in.Name, s)
	}
	return nil
}

// Found are the rows that match, for n and N.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	return Found(p.filtered(s), match), true
}

// matcher marks what the filter found.
func (p *Page) matcher(s page.Snapshot) domain.FilterMatcher {
	return domain.CompileFilterMode(p.filterMode(s), p.buf.String())
}

// current is the row under the cursor.
func (p *Page) current(s page.Snapshot) (Item, bool) {
	items := p.filtered(s)
	if len(items) == 0 {
		return Item{}, false
	}
	return items[p.rows.At(len(items))], true
}

// missingCreateQuery reports the trimmed query when zero items match and the
// picker supports creating a new record from the filter text.
func (p *Page) missingCreateQuery(s page.Snapshot) (string, bool) {
	if len(p.createKinds) == 0 || len(p.filtered(s)) > 0 {
		return "", false
	}
	q := strings.TrimSpace(p.buf.String())
	if q == "" {
		return "", false
	}
	return q, true
}

func (p *Page) currentID(s page.Snapshot) string {
	it, _ := p.current(s)
	return it.ID
}

func (p *Page) refresh(s page.Snapshot) {
	if p.reload == nil {
		return
	}
	cur, _ := p.current(s)
	order := make(map[string]int, len(p.items))
	for i, it := range p.items {
		order[it.ID] = i
	}
	place := func(it Item) int {
		if i, ok := order[it.ID]; ok {
			return i
		}
		return len(order)
	}
	next := slices.Clone(p.reload())
	wasGrouped := grouped.HasGroups(len(p.items), func(i int) string { return p.items[i].Group })
	nowGrouped := grouped.HasGroups(len(next), func(i int) string { return next[i].Group })
	if wasGrouped != nowGrouped {
		p.items = next
		p.resetCursor(s)
		return
	}
	slices.SortStableFunc(next, func(a, b Item) int { return place(a) - place(b) })
	p.items = next

	items := p.filtered(s)
	if i := slices.IndexFunc(items, func(it Item) bool { return it.ID == cur.ID }); i >= 0 {
		p.rows.Select(i, len(items))
	}
	p.settleViewportFor(s, len(items))
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	default:
		return p.crud.Do(name, p.createKinds, p.buf.String(), p.currentID(s))
	case "normal":
		p.insert = false
		p.settleViewportFor(s, len(p.filtered(s)))
	case "insert", "filter":
		p.buf.ApplyReadline("end")
		p.insert = true
	case "next_facet", "prev_facet":
		facets, _ := cards.DeriveFacets(s, p.targetKind, toCardEntries(p.items))
		if len(facets) >= 2 {
			step := 1
			if name == "prev_facet" {
				step = -1
			}
			p.facetIdx = (p.facetIdx + step + len(facets)) % len(facets)
			p.resetCursor(s)
		}
	case "reset":
		p.resetCursor(s)
	case "refresh":
		p.refresh(s)
	case "close":
		return []page.Effect{page.Result{Value: Closed{}}}
	case "create":
		if len(p.createKinds) > 0 {
			return []page.Effect{page.Result{Value: Create{Query: strings.TrimSpace(p.buf.String()), Kinds: slices.Clone(p.createKinds), RefFormat: p.refFormat, Insert: p.insert}}}
		}
	case "confirm":
		chosen, ok := p.current(s)
		if !ok {
			if q, can := p.missingCreateQuery(s); can {
				return []page.Effect{page.Result{Value: Create{Query: q, Kinds: slices.Clone(p.createKinds), RefFormat: p.refFormat, Insert: p.insert, AskFirst: true}}}
			}
			return nil
		}
		if p.canDrill {
			return []page.Effect{page.Result{Value: Drilled{Item: chosen, Insert: p.insert}}}
		}
		return []page.Effect{page.Result{Value: Picked{Item: chosen}}}
	}
	return nil
}
