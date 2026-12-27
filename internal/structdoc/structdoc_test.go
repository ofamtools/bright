package structdoc

import (
	"errors"
	"strings"
	"testing"
)

var splice = Apply

func parse(t *testing.T, text string, lines bool) *JSON {
	t.Helper()
	doc, err := ParseJSON(text, lines)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func one(t *testing.T, doc *JSON, path string) *Node {
	t.Helper()
	found, err := doc.Query(path)
	if err != nil || len(found) != 1 {
		t.Fatalf("%s found %d: %v", path, len(found), err)
	}
	return found[0]
}

const orders = `{
  "big": 12345678901234567890.10,
  "orders": [
    {"id": 1, "state": "open"},
    {"id": 2, "state": "done"}
  ],
  "odd key": {}
}
`

func TestJSONChangesOnlyWhatIsMeant(t *testing.T) {
	type edit func(d *JSON, n *Node) ([]Splice, error)
	for _, c := range []struct {
		name, at, old, fresh string
		edit                 edit
	}{
		{"set", "orders[0].state", `"id": 1, "state": "open"`, `"id": 1, "state": "shut"`, func(d *JSON, n *Node) ([]Splice, error) { return d.Set(n, `"shut"`) }},
		{"rename", "big", `"big"`, `"large"`, func(d *JSON, n *Node) ([]Splice, error) { return d.Rename(n, "large") }},
		{"remove first", "big", "\"big\": 12345678901234567890.10,\n  ", "", func(d *JSON, n *Node) ([]Splice, error) { return d.Remove(n, n) }},
		{"remove last", `["odd key"]`, ",\n  \"odd key\": {}", "", func(d *JSON, n *Node) ([]Splice, error) { return d.Remove(n, n) }},
		{"insert in empty", `["odd key"]`, `{}`, "{\n    \"a\": 1\n  }", func(d *JSON, n *Node) ([]Splice, error) { return d.Insert(n, 0, "a", "1") }},
		{"insert after", "$", "\n  \"orders\"", "\n  \"new\": true,\n  \"orders\"", func(d *JSON, n *Node) ([]Splice, error) { return d.Insert(n, 1, "new", "true") }},
		{"insert before", "$", `"big"`, "\"new\": true,\n  \"big\"", func(d *JSON, n *Node) ([]Splice, error) { return d.Insert(n, 0, "new", "true") }},
		{"insert in a line", "orders[0]", `"state": "open"`, `"state": "open", "x": null`, func(d *JSON, n *Node) ([]Splice, error) { return d.Insert(n, 2, "x", "null") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := parse(t, orders, false)
			s, err := c.edit(d, one(t, d, c.at))
			if err != nil {
				t.Fatal(err)
			}
			got, want := splice(orders, s), strings.Replace(orders, c.old, c.fresh, 1)
			if got != want || want == orders {
				t.Fatalf("got\n%s\nwant\n%s", got, want)
			}
			parse(t, got, false)
		})
	}
	d := parse(t, orders, false)
	if _, err := d.Rename(one(t, d, "big"), "orders"); err == nil {
		t.Error("two keys got the same name")
	}
	if _, err := d.Set(one(t, d, "big"), "{"); err == nil {
		t.Error("broken JSON went in")
	}
	first := one(t, d, "orders[0]")
	moved, to := d.Move(first, 1)
	if got := splice(orders, moved); to != 1 || parse(t, got, false).Value(one(t, parse(t, got, false), "orders[1].id")) != "1" {
		t.Errorf("move gave\n%s", got)
	}
}

func TestJSONPathsAndQueries(t *testing.T) {
	d := parse(t, orders, false)
	for query, want := range map[string]string{
		"$": "$", "orders[].id": "orders[0].id orders[1].id", "orders[-1].id": "orders[1].id",
		"..id": "orders[0].id orders[1].id", "orders[state=open]": "orders[0]", "orders[id>1].state": "orders[1].state",
		`$["odd key"]`: `["odd key"]`, "nothing": "", "*": `big orders ["odd key"]`,
	} {
		found, err := d.Query(query)
		var paths []string
		for _, n := range found {
			paths = append(paths, n.Path())
		}
		if got := strings.Join(paths, " "); err != nil || got != want {
			t.Errorf("%s: got %q, want %q (%v)", query, got, want, err)
		}
	}
	if n := d.At(strings.Index(orders, `"done"`)); n.Path() != "orders[1].state" {
		t.Errorf("at done: %s", n.Path())
	}
}

func TestJSONLinesAndFormat(t *testing.T) {
	const text = "{\"a\":1}\n{\"a\":2}\n"
	d := parse(t, text, true)
	s, err := d.Insert(d.Root(), 2, "", "{\n\"a\": 3}")
	if got := splice(text, s); err != nil || got != text+"{\"a\":3}\n" {
		t.Fatalf("%q %v", got, err)
	}
	s, _ = d.Remove(d.Root().Children()[1], d.Root().Children()[1])
	if got := splice(text, s); got != "{\"a\":1}\n" {
		t.Fatalf("%q", got)
	}
	d = parse(t, orders, false)
	small := splice(orders, d.Reformat(""))
	if !strings.Contains(small, `12345678901234567890.10,"orders":[{"id":1,`) {
		t.Fatal(small)
	}
	if big := splice(small, parse(t, small, false).Reformat("  ")); !strings.Contains(big, "\n      \"id\": 1,\n") {
		t.Fatal(big)
	}
}

func TestBrokenJSONSaysWhere(t *testing.T) {
	for text, at := range map[string]int{`{"a": }`: 6, `{"a" 1}`: 5, `[1 2]`: 3, `{"a": "b`: 6, "": 0, `{"a":1} x`: 8, `[01]`: 1, `[1,]`: 3} {
		_, err := ParseJSON(text, false)
		var bad *SyntaxError
		if !errors.As(err, &bad) || bad.Offset != at {
			t.Errorf("%q: %+v, want offset %d", text, err, at)
		}
	}
	if _, err := ParseJSON(strings.Repeat("[", 100000), false); err == nil {
		t.Error("no end to the levels")
	}
}

const people = "name,age,note\r\nAnn,30,\"a, \"\"b\"\"\"\r\nBob,4\r\n"

func TestTable(t *testing.T) {
	table := func(text string) *Table {
		tab, err := ParseTable(text, Separator("x.csv", text))
		if err != nil {
			t.Fatal(err)
		}
		return tab
	}
	tab := table(people)
	if tab.Rows() != 3 || tab.Columns() != 3 || tab.Cell(1, 2) != `a, "b"` || tab.Cell(2, 2) != "" {
		t.Fatalf("%+v", tab)
	}
	move, _ := tab.MoveColumn(0, 1)
	down, _ := tab.MoveRow(1, 1, 1)
	for name, c := range map[string]struct {
		s    []Splice
		want string
	}{
		"set":            {tab.Set(1, 0, "A,n"), strings.Replace(people, "Ann", `"A,n"`, 1)},
		"set in quotes":  {tab.Set(1, 2, "c"), strings.Replace(people, `"a, ""b"""`, `"c"`, 1)},
		"set past end":   {tab.Set(2, 2, "x"), strings.Replace(people, "Bob,4", "Bob,4,x", 1)},
		"add row":        {tab.InsertRow(3, []string{"Cy"}), people + "Cy,,\r\n"},
		"remove row":     {tab.RemoveRows(1, 1), "name,age,note\r\nBob,4\r\n"},
		"sort by number": {tab.SortRows(1, 1, false), "name,age,note\r\nBob,4\r\nAnn,30,\"a, \"\"b\"\"\"\r\n"},
		"move row":       {down, "name,age,note\r\nBob,4\r\nAnn,30,\"a, \"\"b\"\"\"\r\n"},
		"add column":     {tab.InsertColumn(1, "id"), "name,id,age,note\r\nAnn,,30,\"a, \"\"b\"\"\"\r\nBob,,4\r\n"},
		"remove column":  {tab.RemoveColumn(2), "name,age\r\nAnn,30\r\nBob,4\r\n"},
		"move column":    {move, "age,name,note\r\n30,Ann,\"a, \"\"b\"\"\"\r\n4,Bob,\r\n"},
	} {
		if got := splice(people, c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	if row, col := tab.At(strings.Index(people, "30")); row != 1 || col != 1 {
		t.Errorf("at 30: %d %d", row, col)
	}
	if got := splice("a\nb", table("a\nb").InsertRow(2, []string{"c"})); got != "a\nb\nc" {
		t.Errorf("no line end: %q", got)
	}
	if Separator("x.csv", "a;\"b,c,d\";e\n") != ';' {
		t.Error("the separator is a semicolon")
	}
	if _, err := ParseTable("a,\"b\n", ','); err == nil {
		t.Error("a quote without an end")
	}
}

func TestOutline(t *testing.T) {
	const text = "# A\n\n## B\nb\n```\n# no\n```\n### C\n## D ##\nd\n# E"
	o := ParseOutline(text)
	var titles []string
	for _, s := range o.Sections() {
		titles = append(titles, s.Title())
	}
	if strings.Join(titles, " ") != "A B C D E" {
		t.Fatal(titles)
	}
	s, to := o.Move(1, 1)
	if got := splice(text, s); to != 2 || got != "# A\n\n## D ##\nd\n## B\nb\n```\n# no\n```\n### C\n# E" {
		t.Errorf("%d %q", to, got)
	}
	s, to = o.Move(4, -1)
	if got := splice(text, s); to != 0 || !strings.HasPrefix(got, "# E\n# A\n") || !strings.HasSuffix(got, "\nd") {
		t.Errorf("%d %q", to, got)
	}
	s, _ = o.Shift(1, 1)
	if got := splice(text, s); !strings.Contains(got, "### B") || !strings.Contains(got, "#### C") {
		t.Errorf("%q", got)
	}
	if got := splice("- [ ] a\n", ToggleBox("- [ ] a\n", 0)); got != "- [x] a\n" {
		t.Errorf("%q", got)
	}
}
