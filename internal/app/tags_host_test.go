package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestTagsPageFillsInTheFieldsOfANoun(t *testing.T) {
	u := newHub(t, 160, 42)
	for _, on := range []bool{false, true} {
		u.set("setting", domain.TagsPageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		if pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "tags" }); pins != on {
			t.Errorf("setting %v: in the pins %v", on, pins)
		}
	}
	tag := func() domain.Record {
		t.Helper()
		rec, err := u.st.Get(t.Context(), domain.Ref{Kind: "tag", ID: "tag-ask"})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	if err := u.a.runAction("ui.page.tags", nil); err != nil {
		t.Fatal(err)
	}
	u.a.tell(pageTags, page.Show{Record: tag()})
	u.press("enter")
	screen := u.screen()
	for _, want := range []string{"#ask", "The tag itself", "Every noun", "Tasks", "Makes My Questions", "Leaves the Text", "Agent Profile", "3 entries"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("no %q on the page:\n%s", want, screen)
		}
	}
	// The inspector next to the page lists every property, also the id.
	lines, inspector := strings.Split(screen, "\n"), 0
	for _, line := range lines {
		if before, _, ok := strings.Cut(line, "INSPECTOR"); ok {
			inspector = len([]rune(before))
		}
	}
	if inspector == 0 {
		t.Fatalf("no inspector:\n%s", screen)
	}
	var own strings.Builder
	for _, line := range lines {
		cells := []rune(line)
		own.WriteString(string(cells[:min(inspector, len(cells))]) + "\n")
	}
	if strings.Contains(own.String(), "{") || strings.Contains(own.String(), "tag-ask") {
		t.Errorf("raw data on the page:\n%s", screen)
	}

	at := func(part, name string) {
		t.Helper()
		for range 12 {
			if f, _ := u.a.factsOf(pageTags); f.Extra["part"] == part {
				break
			}
			u.press("tab")
		}
		size := 0
		if f, _ := u.a.factsOf(pageTags); f.Extra["part"] != part {
			t.Fatalf("part %q, want %q", f.Extra["part"], part)
		} else {
			size = f.Cursor.Size
		}
		schema := u.a.ui.schemaFor("tag")
		if part != domain.TagItself {
			schema = u.a.ui.schemaFor(strings.TrimPrefix(part, domain.TagFills+":"))
		}
		i := slices.IndexFunc(schema.Properties, func(p domain.PropertySpec) bool { return p.Name == name })
		if i < 0 || i >= size {
			t.Fatalf("%s is not among the %d fields", name, size)
		}
		u.a.tell(pageTags, page.Select{Index: i})
	}
	at(domain.TagItself, domain.TagStrip)
	u.press("space")
	if !tag().BoolProp(domain.TagStrip) {
		t.Error("space did not turn the switch on")
	}
	at("fills_in:task", "priority")
	u.press("enter")
	if form := u.screen(); !strings.Contains(form, "▌ Priority") || !strings.Contains(form, "ctrl+s submit") {
		t.Fatalf("no form at the priority:\n%s", form)
	}
	u.press("G") // the last row, below what fits
	if form := u.screen(); !strings.Contains(form, "[ Create ]") {
		t.Fatalf("no way to submit the form:\n%s", form)
	}
	u.press("esc")
	if err := u.a.runAction("tag.customize", map[string]any{"tag": "ask", "part": "fills_in", "noun": "task", "values": map[string]any{"priority": "p1"}}); err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	u.screen() // what is filled in moves to the top, and the cursor stays on its field
	u.a.tell(pageTags, page.Select{Index: 0})
	if got := tag().TagPart(domain.TagFills, "task")["priority"]; got != "p1" {
		t.Fatalf("priority %v", got)
	}
	u.press("x")
	if left := tag().TagPart(domain.TagFills, "task"); len(left) != 0 {
		t.Errorf("x left %v", left)
	}
}
