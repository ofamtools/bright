package form

import (
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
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
)

// AddDropdownItem appends a newly created item to an open dropdown, optionally selecting it
// and returning the dropdown to filter/insert mode.
func AddDropdownItem(it picker.Item, autoSelect bool) page.Show {
	return page.Show{Record: domain.Record{
		Kind: "__dropdown_add__",
		ID:   it.ID,
		Props: map[string]any{
			"label":  it.Label,
			"badge":  it.Badge,
			"detail": it.Detail,
			"color":  it.Color,
			"select": autoSelect,
		},
	}}
}

type Dropdown struct {
	fieldIdx        int
	title           string
	multiSelect     bool
	allowCreate     bool
	createPrefix    string
	createBadge     string
	createColor     string
	createKinds     []string
	createRefFormat bool
	items           []picker.Item
	selected        map[string]bool
	buf             *textedit.Buffer
	idx             int
	insertMode      bool
	everything      string
	toggled         bool
}

func DropdownSpec(ask DropdownAsk) page.Spec {
	return page.Spec{
		New: func() page.Page {
			sel := maps.Clone(ask.Selected)
			if sel == nil {
				sel = map[string]bool{}
			}
			items := slices.Clone(ask.Items)
			return &Dropdown{
				fieldIdx:        ask.FieldIdx,
				title:           ask.Title,
				multiSelect:     ask.MultiSelect,
				allowCreate:     ask.AllowCreate,
				createPrefix:    ask.CreatePrefix,
				createBadge:     ask.CreateBadge,
				createColor:     ask.CreateColor,
				createKinds:     picker.SanitizeCreateKinds(ask.CreateKinds),
				createRefFormat: ask.RefFormat,
				items:           items,
				selected:        sel,
				buf:             textedit.New(""),
				idx:             clamp(ask.StartIdx, len(items)),
				insertMode:      true,
				everything:      ask.Everything,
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
	}
	for _, mode := range []string{"insert", "normal"} {
		rows = append(rows,
			page.Key{Name: "ctrl+s", Mode: mode, When: "canCreate", Intent: cmd("create")},
			page.Key{Name: "alt+n", Mode: mode, When: "canCreate", Intent: cmd("create")},
			page.Key{Name: "enter", Mode: mode, Intent: cmd("confirm")},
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

func (d *Dropdown) filterMode(s page.Snapshot) string {
	if s == nil {
		return "fuzzy"
	}
	return s.FilterMode()
}

func (d *Dropdown) Facts(s page.Snapshot) page.Facts {
	items := d.filtered(s)
	extra := map[string]string{"filterable": "true", "dropdown": "true"}
	if d.multiSelect {
		extra["multi"] = "true"
	}
	if len(d.createKinds) > 0 {
		extra["canCreate"] = "true"
	}
	return page.Facts{
		Editing: d.insertMode,
		Caret:   d.buf.Cursor(),
		TextLen: d.buf.Len(),
		Cursor:  page.Cursor{At: clamp(d.idx, len(items)), Size: len(items), Chrome: 9, RowHeight: 1},
		Extra:   extra,
	}
}

func (d *Dropdown) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		d.buf.TypeRune(in.Rune)
		d.idx = 0
	case page.Edit:
		switch in.Op {
		case "previous":
			d.idx = clamp(d.idx-1, len(d.filtered(s)))
		case "next":
			d.idx = clamp(d.idx+1, len(d.filtered(s)))
		default:
			if d.buf.ApplyReadline(in.Op) {
				d.idx = 0
			}
		}
	case page.Select:
		d.idx = clamp(in.Index, len(d.filtered(s)))
	case page.Settle:
		d.idx = clamp(d.idx, len(d.filtered(s)))
	case page.Show:
		if in.Record.Kind == "__dropdown_add__" {
			it := picker.Item{
				ID:     in.Record.ID,
				Label:  in.Record.StringProp("label"),
				Badge:  in.Record.StringProp("badge"),
				Detail: in.Record.StringProp("detail"),
				Color:  in.Record.StringProp("color"),
			}
			d.items = append(d.items, it)
			if in.Record.BoolProp("select") {
				d.selected[it.ID] = true
			}
			d.buf.Clear()
			d.idx = 0
			d.insertMode = true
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
		d.buf.ClampNormal()
	case "insert":
		d.insertMode = true
	case "reset":
		d.idx = 0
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
	case "toggle":
		if !d.multiSelect {
			return nil
		}
		if id, ok := d.currentID(s); ok {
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
	if d.everything == "" {
		return
	}
	if id == d.everything {
		clear(d.selected)
	}
	others := false
	for other, set := range d.selected {
		others = others || set && other != d.everything
	}
	d.selected[d.everything] = !others
}

func (d *Dropdown) currentID(s page.Snapshot) (string, bool) {
	items := d.filtered(s)
	if len(items) == 0 {
		return "", false
	}
	return items[clamp(d.idx, len(items))].ID, true
}

func (d *Dropdown) selectedIDs() []string {
	var chosen []string
	for _, it := range d.items {
		if d.selected[it.ID] {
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
	d.idx = 0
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
	if d.multiSelect {
		title += " (multi-select)"
	}
	sc.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
	y++

	picker.DrawFilterBar(sc, x, y, iw, "FILTER", d.insertMode, d.buf, d.filterMode(s), pal)
	y += 2

	items := d.filtered(s)
	cur := clamp(d.idx, len(items))
	footerY := box.Y + box.H - 2
	previewH := 0
	if box.H >= 15 && len(items) > 0 {
		previewH = 3
	}
	avail := max(1, footerY-y-previewH)
	start := 0
	if cur >= avail && avail > 0 {
		start = cur - avail + 1
	}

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
			cx := x + 1
			if d.multiSelect {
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
			cx = sc.DrawTruncated(cx, y, lblW, it.Label, pal.Text, bg, vt.AttrBold) + 1
			if it.Detail != "" && cx < x+iw-4 {
				sc.DrawTruncated(cx, y, x+iw-cx, it.Detail, pal.Muted, bg, 0)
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

	foot := "type filter · ctrl+r mode · ↑/↓ move · enter select · esc normal"
	if d.multiSelect {
		foot = "type filter · ctrl+r mode · space/tab toggle · enter save · esc normal"
	}
	if !d.insertMode {
		foot = "NORMAL · j/k move · m/ctrl+r mode · space toggle · enter confirm · i filter · esc back"
	}
	foot += picker.CreateFooterSuffix(d.createKinds, d.insertMode)
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}
