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
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
)

// Ask configures a picker modal.
type Ask struct {
	Title, Hint         string
	Notice, NoticeTone  string
	Items               []Item
	CanDrill            bool
	HasParent           bool
	Insert              bool
	CreateKinds         []string
	RefFormat           bool
	RowKeys             []RowKey
	EnterLabel          string        // what enter does, in the footer of a list with row keys
	Reload              func() []Item // the current rows, for Refresh
	KeepOpen            bool          // shell leaves the picker open when an item is picked
	PickerID, StartMode string        // its picker record, and how that one starts
	TargetKind          string        // the noun whose records are picked
	AllowCreate         bool          // n and a badge open the form of a new one
	AllowEdit           bool          // e and a badge open the form of the focused one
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
	title, hint         string
	notice, noticeTone  string
	items               []Item
	canDrill            bool
	hasParent           bool
	createKinds         []string
	refFormat           bool
	buf                 *textedit.Buffer
	rows                list.List
	lastW               int
	lastH               int
	insert              bool
	rowKeys             []RowKey
	enterLabel          string
	reload              func() []Item
	pickerID, startMode string
	targetKind          string
	crud                crud.Options
	host                *declarative.Host
	area                render.Rect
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

func (p *Page) filtered(s page.Snapshot) []Item {
	return FilterItems(p.items, p.filterMode(s), p.buf.String())
}

func (p *Page) visibleRows(boxW, boxH, n int) int {
	if boxH <= 0 {
		return max(1, n)
	}
	iw := boxW - 4
	titleH := min(len(render.Wrap(fmt.Sprintf("%s  (%d / %d)", p.title, n, len(p.items)), max(iw-14, 16))), 2)
	previewH := 0
	if boxH >= 15 && n > 0 {
		previewH = 4
	}
	return max(1, boxH-5-titleH-previewH-notice.Height(p.notice))
}

func (p *Page) settleViewport(n int) {
	if p.lastH > 0 {
		p.rows.Settle(n, p.visibleRows(p.lastW, p.lastH, n))
	} else {
		p.rows.Select(p.rows.At(n), n)
	}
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
	return page.Facts{
		Editing:  p.insert,
		ModeFor:  p.filterTargetKind(),
		Caret:    p.buf.Cursor(),
		TextLen:  p.buf.Len(),
		EditText: p.buf.String(),
		Cursor: page.Cursor{
			At:          p.rows.At(len(items)),
			Size:        len(items),
			Chrome:      10,
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
		},
		Extra: extra,
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		if !searchbox.TypeRune(p.buf, in.Rune) {
			return nil
		}
		p.rows.Reset()
		p.settleViewport(len(p.filtered(s)))
	case page.ReplaceText:
		p.buf.ReplaceBeforeCaret(in.Back, in.Text)
		p.rows.Reset()
		p.settleViewport(len(p.filtered(s)))
	case page.Edit:
		n := len(p.filtered(s))
		switch in.Op {
		case "previous":
			if readlineWrap(s) {
				p.rows.WrapMove(-1, n)
			} else {
				p.rows.Move(-1, n)
			}
			p.settleViewport(n)
		case "next":
			if readlineWrap(s) {
				p.rows.WrapMove(1, n)
			} else {
				p.rows.Move(1, n)
			}
			p.settleViewport(n)
		case "newline":
			return nil
		default:
			if p.buf.ApplyReadline(in.Op) {
				p.rows.Reset()
				p.settleViewport(len(p.filtered(s)))
			}
		}
	case page.Select:
		n := len(p.filtered(s))
		p.rows.Select(in.Index, n)
		p.settleViewport(n)
	case page.Wheel:
		n := len(p.filtered(s))
		p.rows.ScrollPast(in.Delta, n)
		p.settleViewport(n)
	case page.Click:
		if in.Kind == crud.NewZone || in.Kind == crud.EditZone {
			return p.command(in.Kind, s)
		}
		if in.Kind == "create_missing" {
			if q, ok := p.missingCreateQuery(s); ok {
				return []page.Effect{page.Result{Value: Create{
					Query:     q,
					Kinds:     slices.Clone(p.createKinds),
					RefFormat: p.refFormat,
					Insert:    p.insert,
					AskFirst:  true,
				}}}
			}
			return nil
		}
		if in.Kind == "item" {
			n := len(p.filtered(s))
			if in.Index >= 0 && in.Index < n {
				p.rows.Select(in.Index, n)
				p.settleViewport(n)
				if in.Double {
					return p.command("confirm", s)
				}
			}
		}
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.rows.SetScrolloff(in.Scrolloff)
		p.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		p.settleViewport(len(p.filtered(s)))
	case page.Column:
		if !p.insert {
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
	slices.SortStableFunc(next, func(a, b Item) int { return place(a) - place(b) })
	p.items = next

	items := p.filtered(s)
	if i := slices.IndexFunc(items, func(it Item) bool { return it.ID == cur.ID }); i >= 0 {
		p.rows.Select(i, len(items))
	}
	p.settleViewport(len(items))
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	default:
		return p.crud.Do(name, p.createKinds, p.buf.String(), p.currentID(s))
	case "normal":
		p.insert = false
		p.settleViewport(len(p.filtered(s)))
	case "insert":
		p.buf.ApplyReadline("end")
		p.insert = true
	case "reset":
		p.rows.Reset()
		p.settleViewport(len(p.filtered(s)))
	case "refresh":
		p.refresh(s)
	case "close":
		return []page.Effect{page.Result{Value: Closed{}}}
	case "create":
		if len(p.createKinds) > 0 {
			return []page.Effect{page.Result{Value: Create{
				Query:     strings.TrimSpace(p.buf.String()),
				Kinds:     slices.Clone(p.createKinds),
				RefFormat: p.refFormat,
				Insert:    p.insert,
			}}}
		}
	case "confirm":
		chosen, ok := p.current(s)
		if !ok {
			if q, can := p.missingCreateQuery(s); can {
				return []page.Effect{page.Result{Value: Create{
					Query:     q,
					Kinds:     slices.Clone(p.createKinds),
					RefFormat: p.refFormat,
					Insert:    p.insert,
					AskFirst:  true,
				}}}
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
