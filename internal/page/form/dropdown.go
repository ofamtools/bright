package form

import (
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// DropdownAsk configures a single- or multi-select dropdown modal.
type DropdownAsk struct {
	FieldIdx     int
	Title        string
	MultiSelect  bool
	AllowCreate  bool
	CreatePrefix string
	CreateBadge  string
	CreateColor  string
	CreateKinds  []string
	RefFormat    bool
	Items        []picker.Item
	Selected     map[string]bool
	StartIdx     int
	// Everything is the item that stands for all the others: checking it unchecks them, and
	// it is checked whenever no other is. Then enter also takes the item a filter found.
	Everything string
	// CanDrill enables tree-walking on rows whose ID starts with "__drill__:".
	CanDrill bool
	Trail    []string
	// NormalStart opens the dropdown in normal mode instead of filter/insert mode.
	NormalStart        bool
	Notice, NoticeTone string
}

// Results emitted by Dropdown via page.Result.
type (
	DropdownConfirmed struct {
		FieldIdx int
		Multi    bool
		Single   string
		Chosen   []string
	}
	DropdownCancelled struct{}
	DropdownCreate    struct {
		FieldIdx  int
		Query     string
		Kinds     []string
		Multi     bool
		RefFormat bool
	}
	DropdownDrill struct {
		FieldIdx int
		Target   string
	}
)

// Typed commands delivered to Dropdown via page.Update.
type (
	DropdownPush struct {
		Title string
		Crumb string
		Items []picker.Item
	}
	DropdownAdd struct {
		Item       picker.Item
		AutoSelect bool
	}
)

// PushDropdownLevel drills into a child level of an open tree-walking Dropdown while
// preserving all selections made across earlier levels.
func PushDropdownLevel(title, crumb string, items []picker.Item) page.Update {
	return page.Update{Value: DropdownPush{Title: title, Crumb: crumb, Items: items}}
}

type dropdownLevel struct {
	title string
	items []picker.Item
	rows  list.List
	query string
}

// AddDropdownItem appends a newly created item to an open dropdown, optionally selecting it
// and returning the dropdown to filter/insert mode.
func AddDropdownItem(it picker.Item, autoSelect bool) page.Update {
	return page.Update{Value: DropdownAdd{Item: it, AutoSelect: autoSelect}}
}

type Dropdown struct {
	fieldIdx           int
	title              string
	multiSelect        bool
	allowCreate        bool
	createPrefix       string
	createBadge        string
	createColor        string
	createKinds        []string
	createRefFormat    bool
	items              []picker.Item
	selected           map[string]bool
	buf                *textedit.Buffer
	rows               list.List
	lastH              int
	insertMode         bool
	everything         string
	toggled            bool
	canDrill           bool
	trail              []string
	stack              []dropdownLevel
	selectedOrder      []string
	notice, noticeTone string
}

func DropdownSpec(ask DropdownAsk) page.Spec {
	return page.Spec{
		New: func() page.Page {
			sel := maps.Clone(ask.Selected)
			if sel == nil {
				sel = map[string]bool{}
			}
			items := slices.Clone(ask.Items)
			var order []string
			for _, it := range items {
				if sel[it.ID] {
					order = append(order, it.ID)
				}
			}
			var rows list.List
			rows.Select(ask.StartIdx, len(items))
			return &Dropdown{
				fieldIdx: ask.FieldIdx, title: ask.Title, multiSelect: ask.MultiSelect, allowCreate: ask.AllowCreate,
				createPrefix: ask.CreatePrefix, createBadge: ask.CreateBadge, createColor: ask.CreateColor,
				createKinds: picker.SanitizeCreateKinds(ask.CreateKinds), createRefFormat: ask.RefFormat,
				items: items, selected: sel, selectedOrder: order, buf: textedit.New(""), rows: rows,
				insertMode: !ask.NormalStart, everything: ask.Everything, canDrill: ask.CanDrill, trail: slices.Clone(ask.Trail),
				notice: ask.Notice, noticeTone: ask.NoticeTone,
			}
		},
		Keys: dropdownKeys(),
	}
}

func dropdownKeys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("normal")},
		{Name: "esc", Mode: "normal", Intent: cmd("cancel")},
		{Name: "q", Mode: "normal", Intent: cmd("cancel")},
		{Name: "n", Mode: "normal", When: "canCreate", Intent: cmd("create")},
		{Name: "space", Mode: "normal", When: "multi", Intent: cmd("toggle")},
		{Name: "l", Mode: "normal", When: "canDrill", Intent: cmd("drill")},
		{Name: "right", Mode: "normal", When: "canDrill", Intent: cmd("drill")},
		{Name: "h", Mode: "normal", When: "hasParent", Intent: cmd("back")},
		{Name: "left", Mode: "normal", When: "hasParent", Intent: cmd("back")},
		{Name: "backspace", Mode: "normal", When: "hasParent", Intent: cmd("back")},
	}
	for _, mode := range []string{"insert", "normal"} {
		rows = append(rows,
			page.Key{Name: "ctrl+s", Mode: mode, When: "canCreate", Intent: cmd("create")},
			page.Key{Name: "alt+n", Mode: mode, When: "canCreate", Intent: cmd("create")},
			page.Key{Name: "tab", Mode: mode, When: "multi", Intent: cmd("toggle")},
		)
	}
	for _, name := range []string{"i", "a", "/"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: cmd("insert")})
	}
	return rows
}

func (d *Dropdown) Title() string                          { return d.title }
func (d *Dropdown) MultiSelect() bool                      { return d.multiSelect }
func (d *Dropdown) IsSelected(id string) bool              { return d.selected[id] }
func (d *Dropdown) Filtered(s page.Snapshot) []picker.Item { return d.filtered(s) }

func (d *Dropdown) filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

// Found are the rows that match, for n and N.
func (d *Dropdown) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	return picker.Found(d.filtered(s), match), true
}

func (d *Dropdown) visibleRows(boxH, n int) int {
	if boxH <= 0 {
		return max(1, n)
	}
	previewH := 0
	if boxH >= 15 && n > 0 {
		previewH = 3
	}
	return max(1, boxH-6-previewH-notice.Height(d.notice))
}

func (d *Dropdown) settleViewport(n int) {
	if d.lastH > 0 {
		d.rows.Settle(n, d.visibleRows(d.lastH, n))
	} else {
		d.rows.Select(d.rows.At(n), n)
	}
}

func readlineWrap(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_wrap", true)
}

func (d *Dropdown) Facts(s page.Snapshot) page.Facts {
	items := d.filtered(s)
	extra := map[string]string{"dropdown": "true"}
	if d.multiSelect {
		extra["multi"] = "true"
	}
	if len(d.createKinds) > 0 {
		extra["canCreate"] = "true"
	}
	if d.canDrill {
		extra["canDrill"] = "true"
	}
	if len(d.stack) > 0 {
		extra["hasParent"] = "true"
	}
	vt, vb := d.rows.ViewRange(len(items))
	return page.Facts{
		Editing:  d.insertMode,
		ModeFor:  "*",
		Caret:    d.buf.Cursor(),
		TextLen:  d.buf.Len(),
		EditText: d.buf.String(),
		Cursor: page.Cursor{
			At:          d.rows.At(len(items)),
			Size:        len(items),
			Chrome:      9,
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
		},
		Guards: map[string]string{"dialog": "dropdown"},
		Extra:  extra,
	}
}

func (d *Dropdown) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		if !searchbox.TypeRune(d.buf, in.Rune) {
			return nil
		}
		d.rows.Reset()
		d.settleViewport(len(d.filtered(s)))
	case page.ReplaceText:
		d.buf.ReplaceBeforeCaret(in.Back, in.Text)
		d.rows.Reset()
		d.settleViewport(len(d.filtered(s)))
	case page.Edit:
		n := len(d.filtered(s))
		switch in.Op {
		case "previous":
			if readlineWrap(s) {
				d.rows.WrapMove(-1, n)
			} else {
				d.rows.Move(-1, n)
			}
			d.settleViewport(n)
		case "next":
			if readlineWrap(s) {
				d.rows.WrapMove(1, n)
			} else {
				d.rows.Move(1, n)
			}
			d.settleViewport(n)
		case "newline":
			return nil
		default:
			if d.buf.ApplyReadline(in.Op) {
				d.rows.Reset()
				d.settleViewport(len(d.filtered(s)))
			}
		}
	case page.Select:
		n := len(d.filtered(s))
		d.rows.Select(in.Index, n)
		d.settleViewport(n)
	case page.Wheel:
		n := len(d.filtered(s))
		d.rows.ScrollPast(in.Delta, n)
		d.settleViewport(n)
	case page.Click:
		if in.Kind == "option" {
			n := len(d.filtered(s))
			if in.Index >= 0 && in.Index < n {
				d.rows.Select(in.Index, n)
				d.settleViewport(n)
			}
		}
	case page.Settle:
		d.lastH = in.H
		d.rows.SetScrolloff(in.Scrolloff)
		d.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		d.settleViewport(len(d.filtered(s)))
	case page.Column:
		if !d.insertMode {
			if in.Step > 0 && d.canDrill {
				return d.command("drill", s)
			}
			if in.Step < 0 && len(d.stack) > 0 {
				return d.command("back", s)
			}
		}
	case page.Update:
		switch cmd := in.Value.(type) {
		case DropdownAdd:
			d.items = append(d.items, cmd.Item)
			if cmd.AutoSelect {
				d.check(cmd.Item.ID, true)
			}
			d.buf.Clear()
			d.rows.Reset()
			d.settleViewport(len(d.filtered(s)))
			d.insertMode = true
		case DropdownPush:
			d.stack = append(d.stack, dropdownLevel{
				title: d.title,
				items: d.items,
				rows:  d.rows,
				query: d.buf.String(),
			})
			if cmd.Title != "" {
				d.title = cmd.Title
			}
			d.items = slices.Clone(cmd.Items)
			if crumb := strings.TrimSpace(cmd.Crumb); crumb != "" {
				d.trail = append(d.trail, crumb)
			}
			d.buf.Clear()
			d.rows.Reset()
			d.settleViewport(len(d.filtered(s)))
		}
	case page.Command:
		return d.command(in.Name, s)
	}
	return nil
}

func (d *Dropdown) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "normal":
		d.insertMode = false
	case "insert":
		d.buf.ApplyReadline("end")
		d.insertMode = true
	case "reset":
		d.rows.Reset()
		d.settleViewport(len(d.filtered(s)))
	case "cancel":
		return []page.Effect{page.Close{}, page.Result{Value: DropdownCancelled{}}}
	case "create":
		if len(d.createKinds) > 0 {
			return []page.Effect{page.Result{Value: DropdownCreate{
				FieldIdx:  d.fieldIdx,
				Query:     strings.TrimSpace(d.buf.String()),
				Kinds:     slices.Clone(d.createKinds),
				Multi:     d.multiSelect,
				RefFormat: d.createRefFormat,
			}}}
		}
	case "drill":
		if !d.canDrill {
			return nil
		}
		if id, ok := d.currentID(s); ok {
			if target, isDrill := strings.CutPrefix(id, "__drill__:"); isDrill && target != "" {
				return []page.Effect{page.Result{Value: DropdownDrill{FieldIdx: d.fieldIdx, Target: target}}}
			}
		}
	case "back":
		if len(d.stack) == 0 {
			return nil
		}
		prev := d.stack[len(d.stack)-1]
		d.stack = d.stack[:len(d.stack)-1]
		d.title = prev.title
		d.items = prev.items
		d.rows = prev.rows
		d.buf = textedit.New(prev.query)
		if len(d.trail) > 1 {
			d.trail = d.trail[:len(d.trail)-1]
		}
		d.settleViewport(len(d.filtered(s)))
	case "toggle":
		if !d.multiSelect {
			return nil
		}
		if id, ok := d.currentID(s); ok {
			if d.canDrill {
				if target, isDrill := strings.CutPrefix(id, "__drill__:"); isDrill && target != "" {
					return []page.Effect{page.Result{Value: DropdownDrill{FieldIdx: d.fieldIdx, Target: target}}}
				}
			}
			if !d.createTag(id) {
				d.check(id, !d.selected[id])
				d.toggled = true
			}
		}
	case "confirm":
		id, found := d.currentID(s)
		if !d.multiSelect {
			if !found {
				return nil
			}
			return []page.Effect{page.Close{}, page.Result{Value: DropdownConfirmed{FieldIdx: d.fieldIdx, Single: id}}}
		}
		if found && d.createTag(id) {
			return nil
		}
		if found && d.canDrill {
			if target, isDrill := strings.CutPrefix(id, "__drill__:"); isDrill && target != "" && len(d.selectedIDs()) == 0 {
				return []page.Effect{page.Result{Value: DropdownDrill{FieldIdx: d.fieldIdx, Target: target}}}
			}
		}
		if found && d.everything != "" && !d.toggled && strings.TrimSpace(d.buf.String()) != "" {
			d.check(id, true)
		}
		return []page.Effect{page.Close{}, page.Result{Value: DropdownConfirmed{FieldIdx: d.fieldIdx, Multi: true, Chosen: d.selectedIDs()}}}
	}
	return nil
}

// check sets one item, and keeps the item that stands for everything in step.
func (d *Dropdown) check(id string, on bool) {
	d.selected[id] = on
	if on && !slices.Contains(d.selectedOrder, id) {
		d.selectedOrder = append(d.selectedOrder, id)
	}
	if d.everything == "" {
		return
	}
	if id == d.everything {
		clear(d.selected)
		d.selectedOrder = nil
	}
	others := false
	for other, set := range d.selected {
		others = others || set && other != d.everything
	}
	d.selected[d.everything] = !others
	if d.selected[d.everything] && !slices.Contains(d.selectedOrder, d.everything) {
		d.selectedOrder = append(d.selectedOrder, d.everything)
	}
}

func (d *Dropdown) currentID(s page.Snapshot) (string, bool) {
	items := d.filtered(s)
	if len(items) == 0 {
		return "", false
	}
	return items[d.rows.At(len(items))].ID, true
}

func (d *Dropdown) selectedIDs() []string {
	var chosen []string
	seen := map[string]bool{}
	if !d.canDrill {
		for _, it := range d.items {
			if d.selected[it.ID] && !seen[it.ID] {
				seen[it.ID] = true
				chosen = append(chosen, it.ID)
			}
		}
		return chosen
	}
	for _, id := range d.selectedOrder {
		if d.selected[id] && !seen[id] {
			seen[id] = true
			chosen = append(chosen, id)
		}
	}
	for _, it := range d.items {
		if d.selected[it.ID] && !seen[it.ID] {
			seen[it.ID] = true
			chosen = append(chosen, it.ID)
		}
	}
	return chosen
}

func (d *Dropdown) createMeta() (prefix, badge, color string) {
	prefix, badge, color = d.createPrefix, d.createBadge, d.createColor
	if prefix == "" {
		prefix = "#"
	}
	if badge == "" {
		badge = "tag"
	}
	if color == "" {
		color = "pink"
	}
	return prefix, badge, color
}

func (d *Dropdown) createTag(id string) bool {
	val, ok := strings.CutPrefix(id, "__create__:")
	if !d.allowCreate || !ok || val == "" {
		return false
	}
	prefix, badge, color := d.createMeta()
	d.items = append(d.items, picker.Item{ID: val, Label: prefix + val, Badge: badge, Color: color})
	d.selected[val] = true
	d.buf.Clear()
	d.rows.Reset()
	d.settleViewport(len(d.items))
	return true
}

func (d *Dropdown) filtered(s page.Snapshot) []picker.Item {
	q := strings.TrimSpace(d.buf.String())
	if q == "" {
		return d.items
	}
	out := picker.FilterItems(d.items, d.filterMode(s), q)
	if d.allowCreate {
		prefix, badge, _ := d.createMeta()
		raw := strings.TrimSpace(strings.TrimLeft(d.buf.String(), prefix))
		if prefix == "#" {
			raw = domain.NormalizeTagName(d.buf.String())
		}
		if raw != "" {
			exists := false
			for _, it := range d.items {
				if strings.EqualFold(it.ID, raw) || strings.EqualFold(strings.TrimLeft(it.Label, prefix+" "), raw) {
					exists = true
					break
				}
			}
			if !exists {
				out = append(out, picker.Item{
					ID:     "__create__:" + raw,
					Label:  "+ Create " + prefix + raw,
					Detail: "Create new " + badge + " & attach",
					Color:  "emerald",
				})
			}
		}
	}
	return out
}

func (d *Dropdown) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, box.W-4, box.Y+1

	title := d.title
	if d.canDrill && len(d.trail) > 0 {
		title += " · " + strings.Join(d.trail, " › ")
	}
	if d.multiSelect {
		if n := len(d.selectedIDs()); d.canDrill && n > 0 {
			title += " (" + string(rune('0'+min(n, 9))) + " selected)"
			if n >= 10 {
				title = d.title + " (" + strings.Join(d.trail, " › ") + ")"
			}
		} else {
			title += " (multi-select)"
		}
	}
	sc.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
	y = notice.Draw(sc, x, y+1, iw, d.notice, d.noticeTone, pal)
	items := d.filtered(s)
	picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", d.insertMode, d.buf, d.filterMode(s), len(items), len(d.items), s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, d.insertMode), pal)
	y += 2

	footerY := box.Y + box.H - 2
	previewH := 0
	if box.H >= 15 && len(items) > 0 {
		previewH = 3
	}
	avail := max(1, footerY-y-previewH)
	view := d.rows
	view.Settle(len(items), avail)
	cur := view.At(len(items))
	start := view.Top()

	match, marked := domain.CompileFilterMode(d.filterMode(s), d.buf.String()), searchbox.Highlights(s)
	rendered := 0
	if len(items) == 0 {
		msg := "No matching options."
		if len(d.createKinds) > 0 {
			msg = picker.CreateEmptyHint(msg, d.createKinds, d.buf.String())
		}
		sc.DrawTruncated(x, y, iw, msg, pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		for i := start; i < len(items) && i < start+avail; i++ {
			it := items[i]
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
			}
			sc.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1}, ' ', pal.Text, bg, 0)
			if i == cur {
				sc.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			sc.AddHit(render.HitZone{
				Rect:  render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1},
				Scope: "modal",
				Kind:  "option",
				ID:    it.ID,
				Index: i,
			})
			cx := x + 1
			if d.canDrill && strings.HasPrefix(it.ID, "__drill__:") {
				cx = sc.DrawText(cx, y, 4, "  › ", pal.Cyan, bg, vt.AttrBold)
			} else if d.multiSelect {
				if d.selected[it.ID] {
					cx = sc.DrawText(cx, y, 4, "[✓] ", pal.Emerald, bg, vt.AttrBold)
				} else {
					cx = sc.DrawText(cx, y, 4, "[ ] ", pal.Muted, bg, 0)
				}
			} else if d.selected[it.ID] {
				cx = sc.DrawText(cx, y, 3, "● ", pal.Emerald, bg, vt.AttrBold)
			} else {
				cx = sc.DrawText(cx, y, 3, "○ ", pal.Muted, bg, 0)
			}
			lblW := min(44, max(24, iw/2))
			cx = searchbox.DrawHighlighted(sc, cx, y, lblW, it.Label, pal.Text, bg, vt.AttrBold, match.Spans(it.Label), pal, marked) + 1
			if it.Detail != "" && cx < x+iw-4 {
				searchbox.DrawHighlighted(sc, cx, y, x+iw-cx, it.Detail, pal.Muted, bg, 0, match.LiteralSpans(it.Detail), pal, marked)
			}
			y++
		}
	}
	sc.DrawScrollBadge(x+iw, box.Y+1, start, rendered, len(items), pal, pal.Surface)
	if previewH > 0 {
		it := items[cur]
		var plines []string
		plines = append(plines, render.Wrap(it.Label, iw)...)
		if it.Detail != "" {
			plines = append(plines, render.Wrap(it.Detail, iw)...)
		}
		sc.DrawModalPreview(x, footerY-previewH, iw, previewH, "OPTION", plines, pal)
	}

	foot := page.FormatKeyHint(s, " · ",
		page.KeyHint{Label: "type filter"},
		page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode"},
		page.KeyHint{Key: "↑/↓", Label: "move"},
		page.KeyHint{Key: "enter/esc", Label: "normal, then enter select"},
	)
	if d.canDrill {
		foot = page.FormatKeyHint(s, " · ",
			page.KeyHint{Label: "type filter"},
			page.KeyHint{Key: "tab", Label: "toggle/walk rel"},
			page.KeyHint{Key: "enter/esc", Label: "normal, then enter add"},
		)
		if !d.insertMode {
			foot = page.FormatKeyHint(s, " · ",
				page.KeyHint{Label: "NORMAL"},
				page.KeyHint{Key: "j/k", Label: "move"},
				page.KeyHint{Key: "space", Label: "toggle/walk"},
				page.KeyHint{Key: "l/→", Label: "rel"},
				page.KeyHint{Key: "h/←", Label: "back"},
				page.KeyHint{Key: "enter", Label: "add"},
				page.KeyHint{Key: "esc", Label: "cancel"},
			)
		}
	} else if d.multiSelect {
		foot = page.FormatKeyHint(s, " · ",
			page.KeyHint{Label: "type filter"},
			page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode"},
			page.KeyHint{Key: "tab", Label: "toggle"},
			page.KeyHint{Key: "enter/esc", Label: "normal, then enter save"},
		)
		if !d.insertMode {
			foot = page.FormatKeyHint(s, " · ",
				page.KeyHint{Label: "NORMAL"},
				page.KeyHint{Key: "j/k", Label: "move"},
				page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "picker", Label: "mode"},
				page.KeyHint{Key: "space", Label: "toggle"},
				page.KeyHint{Key: "enter", Label: "confirm"},
				page.KeyHint{Key: "i", Label: "filter"},
				page.KeyHint{Key: "esc", Label: "back"},
			)
		}
	} else if !d.insertMode {
		foot = page.FormatKeyHint(s, " · ",
			page.KeyHint{Label: "NORMAL"},
			page.KeyHint{Key: "j/k", Label: "move"},
			page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "picker", Label: "mode"},
			page.KeyHint{Key: "space", Label: "toggle"},
			page.KeyHint{Key: "enter", Label: "confirm"},
			page.KeyHint{Key: "i", Label: "filter"},
			page.KeyHint{Key: "esc", Label: "back"},
		)
	}
	foot += picker.CreateFooterSuffix(d.createKinds, d.insertMode)
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}
