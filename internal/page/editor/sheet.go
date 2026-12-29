package editor

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/o-edit/structdoc"
)

// sheet is something that can be shown as a table: a CSV file, or an array of objects in a JSON
// file. Rows count from 0 and do not include the names of the columns.
type sheet interface {
	columns() []string
	size() int
	cell(row, col int) string
	set(row, col int, text string) ([]structdoc.Splice, error)
	copyOf(row int) rowCopy
	insert(row int, like rowCopy) ([]structdoc.Splice, error) // an empty one without like
	remove(first, last int) ([]structdoc.Splice, error)
	move(row, step int) ([]structdoc.Splice, int)
	sort(col int, down bool) []structdoc.Splice
	addColumn(col int, name string) ([]structdoc.Splice, error)
	renameColumn(col int, name string) ([]structdoc.Splice, error)
	removeColumn(col int) ([]structdoc.Splice, error)
	moveColumn(col, step int) ([]structdoc.Splice, int, error)
	offset(row, col int) int
}

// rowCopy is a row to put in again: its cells, and for JSON the text of its value.
type rowCopy struct {
	cells []string
	raw   string
}

func (r rowCopy) values() []string { return r.cells }
func (r rowCopy) source() string   { return r.raw }

// sheetLens shows a CSV file, or a list of objects in a JSON file, as a table.
type sheetLens struct {
	file   *file
	at     string // the path of the JSON array
	rows   list.List
	shown  []int // the rows that match the search
	col    int
	first  int // the first column in view
	body   int
	scope  string
	wide   map[string]bool
	widths map[string]int
	sorted string
	down   bool
	clip   rowCopy
	goal   int // the row that the cursor goes to when the rows are known, or -1

	// what the rows were made from, so that they are not made again for each picture
	now    sheet
	table  *structdoc.Table
	json   *structdoc.JSON
	madeAt string
	search string

	// what the open question is about
	askRow, askCol, askRev int
	askName                string
}

func newSheetLens(f *file) *sheetLens {
	return &sheetLens{file: f, scope: grid.Cell, goal: -1, body: grid.MinWidth, wide: map[string]bool{}, widths: map[string]int{}}
}

func (t *sheetLens) view() view { return viewTable }

func (t *sheetLens) open(at int) string {
	if doc := t.file.jsonNow(); doc != nil {
		n := doc.At(at)
		if !t.find(doc, n) {
			return "There is no list of objects here to show as a table"
		}
		t.settle(domain.FilterMatcher{})
		t.goToNode(n)
		return ""
	}
	if t.file.tableNow() == nil {
		return "There is nothing yet that could be a table"
	}
	t.settle(domain.FilterMatcher{})
	row, col := t.file.tableNow().At(at)
	t.goTo(max(0, row-1))
	t.col = col
	return ""
}

// goToNode goes to the cell that a JSON value is in.
func (t *sheetLens) goToNode(n *structdoc.Node) {
	in := t.node()
	for ; n != nil && n != in; n = n.Parent() {
		if n.Parent() == in {
			t.goTo(n.Index())
		} else if n.Parent() != nil && n.Parent().Parent() == in && n.Keyed() {
			t.col = max(0, slices.Index(t.sheet().columns(), n.Key()))
		}
	}
}

func (t *sheetLens) place() int {
	if s, row := t.sheet(), t.row(); s != nil && row >= 0 {
		return s.offset(row, t.col)
	}
	return 0
}

func (t *sheetLens) sheet() sheet { return t.now }

// read makes the table that the text holds now.
func (t *sheetLens) read() sheet {
	if table := t.file.tableNow(); table != nil {
		return csvSheet{table}
	}
	if n := t.node(); n != nil {
		return newJSONSheet(t.file.jsonNow(), n)
	}
	return nil
}

// node is the array that the table shows.
func (t *sheetLens) node() *structdoc.Node {
	if t.file.jsonNow() == nil {
		return nil
	}
	found, _ := t.file.jsonNow().Query(t.at)
	if len(found) == 1 && isSheet(found[0]) {
		return found[0]
	}
	return nil
}

func isSheet(n *structdoc.Node) bool {
	return n.Kind() == structdoc.Array && (len(n.Children()) == 0 || slices.ContainsFunc(n.Children(), func(c *structdoc.Node) bool { return c.Kind() == structdoc.Object }))
}

// find takes the array that n is in, or the first one of the file.
func (t *sheetLens) find(doc *structdoc.JSON, n *structdoc.Node) bool {
	for up := n; up != nil; up = up.Parent() {
		if isSheet(up) {
			t.at = up.Path()
			return true
		}
	}
	queue := []*structdoc.Node{doc.Root()}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if isSheet(next) && len(next.Children()) > 0 {
			t.at = next.Path()
			return true
		}
		if next.Kind() == structdoc.Object {
			queue = append(queue, next.Children()...)
		}
	}
	return false
}

func (t *sheetLens) settle(matcher domain.FilterMatcher) {
	key := matcher.Spec().ID + "\x00" + matcher.Query()
	if table, json := t.file.tableNow(), t.file.jsonNow(); table != t.table || json != t.json || t.at != t.madeAt || key != t.search {
		t.table, t.json, t.madeAt, t.search = table, json, t.at, key
		t.now = t.read()
		t.list(matcher)
	}
	if i := slices.Index(t.shown, t.goal); i >= 0 {
		t.choose(i)
	}
	t.goal = -1
	if s := t.sheet(); s != nil {
		t.col = grid.Clamp(t.col, 0, max(0, len(s.columns())-1))
		t.first = grid.Offset(t.widthsOf(s), t.body, t.col, t.first)
	}
}

func (t *sheetLens) list(matcher domain.FilterMatcher) {
	s := t.sheet()
	t.shown = nil
	if s == nil {
		return
	}
	cols := indexes(len(s.columns()))
	for row := range s.size() {
		if matcher.IsEmpty() || slices.ContainsFunc(cols, func(c int) bool {
			_, ok := matcher.MatchText(s.cell(row, c))
			return ok
		}) {
			t.shown = append(t.shown, row)
		}
	}
}

func (t *sheetLens) size(w, h, scrolloff int, pastEnd bool) {
	t.rows.SetScrollPastEnd(pastEnd)
	t.body = max(grid.MinWidth, w-grid.Gutter)
	t.rows.SettleWithScrolloff(len(t.shown), max(1, h-1), scrolloff)
}

func (t *sheetLens) choose(row int) { t.rows.Select(row, len(t.shown)) }
func (t *sheetLens) wheel(delta int) {
	t.rows.ScrollPast(delta, len(t.shown))
	t.choose(t.rows.At(len(t.shown)) + delta)
}
func (t *sheetLens) column(step int) {
	if s := t.sheet(); s != nil {
		t.col = grid.Clamp(t.col+step, 0, max(0, len(s.columns())-1))
	}
}

func (t *sheetLens) click(in page.Click) {
	t.choose(in.Index)
	if in.Kind == "cell" && in.Sub >= 0 {
		t.col = in.Sub
	}
}

func (t *sheetLens) facts(out *page.Facts) {
	top, bottom := t.rows.ViewRange(len(t.shown))
	out.Extra["scope"] = t.scope
	out.SetAcross(t.col)
	out.Cursor = cursorOf(t.rows.At(len(t.shown)), len(t.shown), top, bottom, chrome+1)
}

func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// row is the focused row of the sheet, or -1.
func (t *sheetLens) row() int {
	if len(t.shown) == 0 {
		return -1
	}
	return t.shown[t.rows.At(len(t.shown))]
}

func (t *sheetLens) goTo(row int) { t.goal = row }

func (t *sheetLens) widthsOf(s sheet) []int {
	cols := s.columns()
	content := func(c int) int {
		w := runewidth.StringWidth(cols[c]) + 3
		for row := range min(s.size(), 200) {
			w = max(w, runewidth.StringWidth(grid.OneLine(s.cell(row, c)))+2)
		}
		return w
	}
	return grid.Fit{
		Body:    t.body,
		Plain:   func(c int) int { return min(content(c), 32) },
		Chosen:  func(c int) int { return t.widths[cols[c]] },
		Wide:    func(c int) bool { return t.wide[cols[c]] },
		Content: content,
	}.Widths(len(cols))
}

func (t *sheetLens) command(c page.Command) []page.Effect {
	s := t.sheet()
	if s == nil {
		return problem("There is no table here")
	}
	cols, row := s.columns(), t.row()
	n := max(1, c.N)
	name := ""
	if len(cols) > 0 {
		name = cols[t.col]
	}
	if row < 0 && slices.Contains([]string{"open", "edit", "remove", "duplicate", "up", "down", "copy", "copy_row"}, c.Name) {
		return problem("There is no row here. o makes one")
	}
	if name == "" && len(cols) == 0 && c.Name != "add_column" && c.Name != "add" {
		return problem("There is no column yet. A makes one")
	}
	switch c.Name {
	case "open", "edit":
		return t.ask("set_cell", name+" · row "+fmt.Sprint(row+1), s.cell(row, t.col))
	case "scope":
		t.scope = grid.NextScope(t.scope)
	case "wide":
		t.wide[name] = !t.wide[name]
	case "wider", "narrower":
		by := grid.Step
		if c.Name == "narrower" {
			by = -by
		}
		t.widths[name] = max(grid.MinWidth, t.widthsOf(s)[t.col]+by)
		delete(t.wide, name)
	case "plain_width":
		delete(t.widths, name)
		delete(t.wide, name)
	case "sort":
		t.down = t.sorted == name && !t.down
		t.sorted = name
		t.file.change(s.sort(t.col, t.down))
		return status("Sorted the rows of the file by %s · u undoes it", name)
	case "add", "add_above":
		at := row + 1
		if c.Name == "add_above" {
			at = max(0, row)
		}
		return t.newRow(s, at, rowCopy{})
	case "duplicate":
		return t.newRow(s, row+1, s.copyOf(row))
	case "put":
		if t.clip.values() == nil {
			return problem("No row was copied or taken out")
		}
		return t.newRow(s, row+1, t.clip)
	case "remove":
		if t.scope == grid.Column {
			return done(t.file.apply(s.removeColumn(t.col)), "Took out the column %s · u undoes it", name)
		}
		t.clip = s.copyOf(row)
		last := row
		if i := t.rows.At(len(t.shown)); n > 1 && len(t.shown) == s.size() {
			last = t.shown[min(i+n, len(t.shown))-1]
		}
		return done(t.file.apply(s.remove(row, last)), "Took out row %d · p puts it back in, u undoes it", row+1)
	case "up", "down":
		if c.Name == "up" {
			n = -n
		}
		splices, to := s.move(row, n)
		t.file.change(splices)
		t.goTo(to)
	case "add_column":
		return t.ask("add_column", "Name of the new column", "")
	case "rename":
		return t.ask("rename_column", "Name of the column "+name, name)
	case "left", "right":
		if c.Name == "left" {
			n = -n
		}
		splices, to, err := s.moveColumn(t.col, n)
		if err != nil {
			return problem(err.Error())
		}
		t.file.change(splices)
		t.col = to
	case "copy":
		if t.scope == grid.Row {
			return t.command(page.Command{Name: "copy_row"})
		}
		if t.scope == grid.Column {
			var all []string
			for _, r := range t.shown {
				all = append(all, s.cell(r, t.col))
			}
			return []page.Effect{page.Copy{Text: strings.Join(all, "\n"), What: fmt.Sprintf("%d cells of %s", len(all), name)}}
		}
		return []page.Effect{page.Copy{Text: s.cell(row, t.col), What: "the cell " + name}}
	case "copy_row":
		t.clip = s.copyOf(row)
		return []page.Effect{page.Copy{Text: strings.Join(t.clip.values(), "\t"), What: fmt.Sprintf("row %d", row+1)}}
	}
	return nil
}

func (t *sheetLens) ask(name, title, initial string) []page.Effect {
	t.askRow, t.askCol, t.askRev, t.askName = t.row(), t.col, t.file.editor().Revision(), initial
	return ask(t.file, name, title, initial)
}

func valuesOf(s sheet, row int) []string {
	out := make([]string, len(s.columns()))
	for i := range out {
		out[i] = s.cell(row, i)
	}
	return out
}

func (t *sheetLens) newRow(s sheet, at int, like rowCopy) []page.Effect {
	out := t.file.apply(s.insert(at, like))
	t.goTo(at)
	return out
}

func (t *sheetLens) answer(name, text string) []page.Effect {
	s := t.sheet()
	if s == nil || t.askRev != t.file.editor().Revision() {
		return problem("The text has changed in the meantime. Nothing was done")
	}
	row, col := t.askRow, t.askCol
	switch name {
	case "set_cell":
		return t.file.apply(s.set(row, col, text))
	case "add_column", "rename_column":
		if slices.Contains(s.columns(), text) && text != t.askName {
			return problem(fmt.Sprintf("There is a column %q already", text))
		}
		if name == "rename_column" {
			return t.file.apply(s.renameColumn(col, text))
		}
		at := min(col+1, len(s.columns()))
		out := t.file.apply(s.addColumn(at, text))
		if out == nil {
			t.col = at
		}
		return out
	}
	return nil
}

// csvSheet takes the first line of the file as the names of the columns.
type csvSheet struct{ table *structdoc.Table }

func (s csvSheet) columns() []string {
	out := make([]string, s.table.Columns())
	for i := range out {
		if out[i] = s.table.Cell(0, i); out[i] == "" || slices.Contains(out[:i], out[i]) {
			out[i] = strings.TrimSpace(fmt.Sprintf("%s (%d)", out[i], i+1))
		}
	}
	return out
}

func (s csvSheet) size() int                { return max(0, s.table.Rows()-1) }
func (s csvSheet) cell(row, col int) string { return s.table.Cell(row+1, col) }
func (s csvSheet) offset(row, col int) int  { return s.table.Offset(row+1, col) }
func (s csvSheet) set(row, col int, text string) ([]structdoc.Splice, error) {
	return s.table.Set(row+1, col, text), nil
}

func (s csvSheet) copyOf(row int) rowCopy { return rowCopy{cells: valuesOf(s, row)} }

func (s csvSheet) insert(row int, like rowCopy) ([]structdoc.Splice, error) {
	if s.table.Columns() == 0 {
		return nil, errors.New("there is no column yet. A makes one")
	}
	return s.table.InsertRow(row+1, like.values()), nil
}

func (s csvSheet) remove(first, last int) ([]structdoc.Splice, error) {
	return s.table.RemoveRows(first+1, last+1), nil
}

func (s csvSheet) move(row, step int) ([]structdoc.Splice, int) {
	splices, to := s.table.MoveRow(row+1, step, 1)
	return splices, to - 1
}

func (s csvSheet) sort(col int, down bool) []structdoc.Splice { return s.table.SortRows(1, col, down) }

func (s csvSheet) addColumn(col int, name string) ([]structdoc.Splice, error) {
	if s.table.Rows() == 0 {
		return s.table.InsertRow(0, []string{name}), nil
	}
	return s.table.InsertColumn(col, name), nil
}

func (s csvSheet) renameColumn(col int, name string) ([]structdoc.Splice, error) {
	return s.table.Set(0, col, name), nil
}

func (s csvSheet) removeColumn(col int) ([]structdoc.Splice, error) {
	return s.table.RemoveColumn(col), nil
}

func (s csvSheet) moveColumn(col, step int) ([]structdoc.Splice, int, error) {
	splices, to := s.table.MoveColumn(col, step)
	return splices, to, nil
}

// jsonSheet has a row for each value of an array, and a column for each key in any of them.
type jsonSheet struct {
	doc  *structdoc.JSON
	at   *structdoc.Node
	keys []string
}

func newJSONSheet(doc *structdoc.JSON, at *structdoc.Node) jsonSheet {
	s := jsonSheet{doc: doc, at: at}
	seen := map[string]bool{}
	for _, row := range at.Children() {
		for _, c := range row.Children() {
			if c.Keyed() && !seen[c.Key()] {
				seen[c.Key()] = true
				s.keys = append(s.keys, c.Key())
			}
		}
	}
	return s
}

func (s jsonSheet) columns() []string { return s.keys }
func (s jsonSheet) size() int         { return len(s.at.Children()) }

func (s jsonSheet) node(row, col int) *structdoc.Node {
	return s.at.Children()[row].Child(s.keys[col])
}

func (s jsonSheet) cell(row, col int) string {
	if n := s.node(row, col); n != nil {
		return s.doc.Value(n)
	}
	return ""
}

func (s jsonSheet) offset(row, col int) int {
	if row >= s.size() {
		return s.at.Span().Start
	}
	if col < len(s.keys) {
		if n := s.node(row, col); n != nil {
			return n.Span().Start
		}
	}
	return s.at.Children()[row].Span().Start
}

func (s jsonSheet) set(row, col int, text string) ([]structdoc.Splice, error) {
	n := s.node(row, col)
	switch {
	case n == nil:
		return s.doc.Insert(s.at.Children()[row], len(s.at.Children()[row].Children()), s.keys[col], structdoc.Literal(text))
	case n.Kind() == structdoc.String:
		return s.doc.Set(n, structdoc.Quote(text))
	}
	return s.doc.Set(n, structdoc.Literal(text))
}

func (s jsonSheet) copyOf(row int) rowCopy {
	return rowCopy{cells: valuesOf(s, row), raw: s.doc.Raw(s.at.Children()[row])}
}

// insert makes a row with the keys of the one before, each with an empty value of its kind.
func (s jsonSheet) insert(row int, like rowCopy) ([]structdoc.Splice, error) {
	if like.source() != "" {
		return s.doc.Insert(s.at, row, "", like.source())
	}
	var parts []string
	if s.size() > 0 {
		for _, n := range s.at.Children()[grid.Clamp(row-1, 0, s.size()-1)].Children() {
			if !n.Keyed() {
				continue
			}
			value := "null"
			if n.Kind() == structdoc.String {
				value = `""`
			}
			parts = append(parts, structdoc.Quote(n.Key())+": "+value)
		}
	}
	return s.doc.Insert(s.at, row, "", "{"+strings.Join(parts, ", ")+"}")
}

func (s jsonSheet) remove(first, last int) ([]structdoc.Splice, error) {
	return s.doc.Remove(s.at.Children()[first], s.at.Children()[last])
}

func (s jsonSheet) move(row, step int) ([]structdoc.Splice, int) {
	return s.doc.Move(s.at.Children()[row], step)
}

func (s jsonSheet) sort(col int, down bool) []structdoc.Splice {
	return s.doc.Sort(s.at, s.keys[col], down)
}

func (s jsonSheet) addColumn(_ int, name string) ([]structdoc.Splice, error) {
	var out []structdoc.Splice
	for _, row := range s.at.Children() {
		if row.Kind() != structdoc.Object {
			continue
		}
		splices, err := s.doc.Insert(row, len(row.Children()), name, "null")
		if err != nil {
			return nil, err
		}
		out = append(out, splices...)
	}
	return out, nil
}

// each changes the value of a column in every row that has it.
func (s jsonSheet) each(col int, change func(n *structdoc.Node) ([]structdoc.Splice, error)) ([]structdoc.Splice, error) {
	var out []structdoc.Splice
	for row := range s.size() {
		if n := s.node(row, col); n != nil {
			splices, err := change(n)
			if err != nil {
				return nil, err
			}
			out = append(out, splices...)
		}
	}
	return out, nil
}

func (s jsonSheet) renameColumn(col int, name string) ([]structdoc.Splice, error) {
	return s.each(col, func(n *structdoc.Node) ([]structdoc.Splice, error) { return s.doc.Rename(n, name) })
}

func (s jsonSheet) removeColumn(col int) ([]structdoc.Splice, error) {
	return s.each(col, func(n *structdoc.Node) ([]structdoc.Splice, error) { return s.doc.Remove(n, n) })
}

func (s jsonSheet) moveColumn(col, step int) ([]structdoc.Splice, int, error) {
	to := grid.Clamp(col+step, 0, len(s.keys)-1)
	var out []structdoc.Splice
	for _, row := range s.at.Children() {
		n, other := row.Child(s.keys[col]), row.Child(s.keys[to])
		if n == nil || other == nil {
			continue
		}
		splices, _ := s.doc.Move(n, other.Index()-n.Index())
		out = append(out, splices...)
	}
	return out, to, nil
}
