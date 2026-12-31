package domain

import (
	"slices"
	"strings"
	"testing"
)

func orderRows() []PageRow {
	var rows []PageRow
	for _, id := range strings.Fields("focus feed agents tasks pipelines data config questions prototypes") {
		rows = append(rows, PageRow{Group: PagesMain, Kind: "builtin", ID: id, Title: strings.ToUpper(id[:1]) + id[1:]})
	}
	return append(rows,
		PageRow{Group: PagesMain, Kind: "builtin", ID: "today", Token: "today", Title: "Today"},
		PageRow{Group: PagesMain, Kind: "builtin", ID: "worktrees", Token: "coordination", Title: "Work"},
		PageRow{Group: PagesMain, Kind: "builtin", ID: "noise", Token: "noise", Title: "うるさい"},
		PageRow{Group: PagesNew, Kind: "page", ID: "audit", Title: "Audit"},
		PageRow{Group: PagesPinned, Kind: "page", ID: "roadmap", Title: "Roadmap"},
	)
}

func shown(l PageLayout) string {
	var out []string
	for i, g := range l.Groups {
		if i > 0 && g.Shown() {
			out = append(out, "["+g.Title+"]")
		}
		if g.Hidden {
			continue
		}
		for _, p := range g.Rows {
			out = append(out, p.ID)
		}
	}
	return strings.Join(out, " ")
}

func allOpen(string) bool { return true }

func TestPageOrderKeepsEveryPage(t *testing.T) {
	rows := orderRows()
	for _, text := range []string{
		"", "tasks", "= Daily\n- focus\ntasks\nnobody\n= new Inbox\n=\nconfig\n= pinned",
		"- = new\n- = pinned\ntasks\ntasks", "=\n=\n= Daily\n= Daily\n\n  feed ",
	} {
		o := ParsePageOrder(text)
		l := o.Lay(rows)
		n := len(l.Hidden)
		for _, g := range l.Groups {
			n += len(g.Rows)
		}
		if n != len(rows) {
			t.Errorf("%q: %d of %d pages are left", text, n, len(rows))
		}
		if again := ParsePageOrder(o.Text()).Text(); again != o.Text() {
			t.Errorf("%q is read again as %q", o.Text(), again)
		}
		o.Fill(l)
		if text != "" && shown(o.Lay(rows)) != shown(l) {
			t.Errorf("%q: writing the order moved something:\n%s\n%s", text, shown(l), shown(o.Lay(rows)))
		}
	}
	if o := ParsePageOrder("nobody\nfeed\npage:gone"); !slices.Contains(o.Names(), "nobody") {
		t.Error("a line that Mabuchii does not know is lost")
	}
}

func TestPageOrderSteps(t *testing.T) {
	rows := orderRows()
	o := &PageOrder{}
	o.Fill(o.Lay(rows))
	step := func(name string, down bool, n int, open func(string) bool) bool {
		moved := false
		for range n {
			moved = o.Step(o.Lay(rows), name, down, open)
		}
		return moved
	}
	want := func(what string) {
		t.Helper()
		if got := shown(o.Lay(rows)); !strings.Contains(got, what) {
			t.Errorf("%q is not in %q", what, got)
		}
	}
	step("coordination", false, 9, allOpen)
	want("focus worktrees feed agents")
	if step("focus", false, 1, allOpen) {
		t.Error("the top page went up")
	}
	daily, _ := o.Group("Daily", "tasks")
	want("agents [Daily] tasks pipelines")
	step("agents", true, 1, allOpen)
	want("feed [Daily] agents tasks")
	step("agents", false, 1, allOpen)
	want("feed agents [Daily] tasks")
	step(daily, true, 1, allOpen)
	want("agents [New from agents] audit [Daily] tasks")
	step("agents", true, 1, func(g string) bool { return g != PagesNew })
	want("feed [New from agents] audit [Daily] agents tasks")
	step("agents", false, 1, func(g string) bool { return g != PagesNew })
	want("feed agents [New from agents]")
	if step("page:roadmap", true, 1, allOpen) {
		t.Error("the last page went down")
	}
	if step(daily, false, 5, allOpen) {
		t.Error("a group went above the pages without one")
	}
	want("agents [Daily] tasks")
	if name, _ := o.Rename(daily, "new things"); name != "group:=New things" {
		t.Errorf("the group is now %q", name)
	}
}

// What an agent moved in between stays where the agent put it.
func TestPageOrderPutBack(t *testing.T) {
	rows := orderRows()
	was := &PageOrder{}
	was.Fill(was.Lay(rows))
	now := ParsePageOrder(was.Text())
	names, _ := now.Move("coordination", "focus")
	_, _ = now.Move("data", "")
	now.PutBack(was, names)
	if got := shown(now.Lay(rows)); !strings.HasPrefix(got, "data focus feed") || !strings.Contains(got, "today worktrees noise") {
		t.Errorf("after taking it back: %s", got)
	}

	// A group goes back behind a group, not between the pages that somebody put there since.
	was = ParsePageOrder("focus\n= A\nfeed\ntasks\n= B\ndata")
	now = ParsePageOrder(was.Text())
	names, _ = now.Move("group:=B", "focus")
	_, _ = now.Move("feed", "tasks")
	now.PutBack(was, names)
	if got := now.Text(); got != "focus\n= A\ntasks\nfeed\n= B\ndata" {
		t.Errorf("the group went back to:\n%s", got)
	}
}

func TestPageOrderNumbers(t *testing.T) {
	keys := func(l PageLayout) string {
		var out []string
		for _, p := range l.Rows() {
			out = append(out, p.ID+p.Key)
		}
		return strings.Join(out, " ")
	}
	rows := orderRows()
	l := (&PageOrder{}).Lay(rows)
	l.Number(allOpen)
	if got := keys(l); !strings.HasPrefix(got, "focus1 feed2 agents3 tasks4 pipelines5 data6 config7 questions8 prototypes9 today worktrees") {
		t.Errorf("Mabuchii's own order: %s", got)
	}
	o := ParsePageOrder("- focus\nfeed\n= Daily\ntasks\ncoordination\n= Code\nagents")
	l = o.Lay(rows)
	l.Number(func(g string) bool { return g != "=Daily" })
	if got := keys(l); !strings.HasPrefix(got, "feed1 tasks worktrees agents2") {
		t.Errorf("with a closed group: %s", got)
	}

	// A page of a later release moves no number and has none, until you move something.
	o = &PageOrder{}
	o.Fill(o.Lay(rows))
	rows = slices.Insert(rows, 1, PageRow{Group: PagesMain, Kind: "builtin", ID: "walker", Token: "walker", Title: "Walker"})
	l = o.Lay(rows)
	l.Number(allOpen)
	if got := keys(l); !strings.HasPrefix(got, "focus1 feed2 agents3") || !strings.HasSuffix(got, "walker audit roadmap") {
		t.Errorf("with a new page of a release: %s", got)
	}
	o = ParsePageOrder("feed")
	l = o.Lay(rows)
	l.Number(allOpen)
	if got := keys(l); strings.Contains(got, "walker1") || !strings.HasSuffix(got, "walker") && !strings.Contains(got, "walker ") {
		t.Errorf("a page of a release took a number: %s", got)
	}
}
