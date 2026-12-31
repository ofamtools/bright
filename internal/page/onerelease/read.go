package onerelease

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/page/whatsnew"
)

// reading makes the sections of a release out of its records.
type reading struct {
	s      page.Snapshot
	book   *releasebook.Book
	rel    releasebook.Release
	search domain.FilterMatcher
}

func (r reading) hides(x row) bool {
	if !r.searching() {
		return false
	}
	at := x.looks
	name := cmp.Or(at.Title, x.thing.Name())
	_, ok := r.search.MatchFields(name, "", strings.Join([]string{name, at.Label, at.Value, at.Detail}, " "))
	return !ok
}

func head(title string, n int, note string) heading {
	return heading{Title: title, Count: fmt.Sprint(n), Note: note}
}

// steps are those that count of the run that is at work.
func (r reading) steps(far releasebook.Progress) (heading, bool, []row) {
	const title = "STEPS"
	var run domain.Record
	if tries := r.book.Attempts(r.s, r.rel); len(tries) > 0 {
		run, _ = tries[len(tries)-1].Run()
	}
	var out []row
	waits := true // the first one that has not begun says so
	for i, st := range far.Steps() {
		x := look{Sign: "✓", SignIn: "emerald", Title: releasebook.StepName(st.Name), ValueIn: "dim", EndIn: "muted", End: releasebook.Took(ran(st))}
		about := ""
		switch st.Status {
		case "passed":
			x.Value = releasebook.Came(st, st.Kind == "shell")
			about = x.Value
		case "pending":
			x.Sign, x.SignIn, x.TitleIn = "○", "muted", "dim"
			if waits {
				x.End, waits = "next", false
			}
		case "running":
			x.Sign, x.SignIn, x.Value, x.ValueIn = "●", "amber", "at work", "amber"
		case "needs_input":
			x.Sign, x.SignIn, x.Value, x.ValueIn = "?", "orange", "waits for you", "orange"
		default:
			x.Sign, x.SignIn, x.Value, x.ValueIn = "✗", "crimson", strings.ReplaceAll(st.Status, "_", " "), "crimson"
		}
		out = append(out, saying(opens(row{is: onStep, in: title, name: fmt.Sprint(i, st.ID), looks: x, step: st}, run, run.ID != "", ""), about))
	}
	h := head(title, len(out), "")
	h.Value, h.End = "WHAT CAME OUT", "TOOK"
	return h, false, out
}

// goes are the branches that went out with it, or that are in it now.
func (r reading) goes(title string, parts []releasebook.Part) (heading, bool, []row) {
	var out []row
	for _, p := range parts {
		x := look{Sign: "✓", SignIn: "emerald", Title: p.Title(), Value: "went out", ValueIn: "emerald"}
		if title == "WENT OUT" {
			x.Value = ""
		}
		if r.rel.Tries() > 1 {
			x.Value = strings.TrimSpace(x.Value + " with the " + releasebook.Nth(p.Try()) + " try")
		}
		if p.Outcome() == domain.PartTaken {
			x.Sign, x.SignIn, x.Value = "●", "amber", ""
		}
		about := upper(x.Value)
		if before, of, ok := r.book.Earlier(p); ok {
			was := "was in the " + releasebook.Nth(before.Try()) + " try of " + of.Version()
			about = join(about, "it "+was+" before")
			if x.Value == "" {
				x.Value, x.ValueIn = was, "dim"
			} else {
				x.Detail = was
			}
		}
		out = append(out, r.branch(title, p, x, upper(about)))
	}
	note := ""
	if title == "BRANCHES" {
		note = "all that was taken went out"
		if len(parts) == 0 {
			note = ""
			text := "not known: it was made before the queue"
			if r.rel.Record().StringProp("madeBy") == "by_hand" {
				text = "not known: it was made by hand"
			}
			out = append(out, row{is: onText, in: title, name: "none", looks: look{Title: text, TitleIn: "muted"}})
			return heading{Title: title}, false, out
		}
	}
	return head(title, len(parts), note), false, out
}

// branch is a row that opens the entry of the queue as it stands now, or else what became of the branch here.
func (r reading) branch(section string, p releasebook.Part, x look, about string) row {
	rec, ok := r.book.EntryOf(p)
	if !ok {
		rec, ok = p.Record(), true
	}
	return saying(opens(row{is: onBranch, in: section, name: p.Record().ID, looks: x, part: p}, rec, ok, ""), p.Title()+"\n"+about)
}

// leftOut are the branches that a try had, and that did not go along: where each is now, and why.
func (r reading) leftOut(parts []releasebook.Part) (heading, bool, []row) {
	title := "DID NOT GO OUT"
	if r.rel.State() == domain.ReleaseAtWork {
		title = "DID NOT GO ALONG"
	}
	reason, blameless := "", len(parts) > 0
	for i, p := range parts {
		if why := r.book.Why(p); i == 0 {
			reason = why
		} else if why != reason {
			blameless = false
		}
		blameless = blameless && r.book.NoBlame(p)
	}
	var out []row
	for _, p := range parts {
		now, nth := r.book.Now(p), releasebook.Nth(p.Try())+" try"
		why := r.book.Why(p)
		x := look{Sign: "✗", SignIn: "crimson", Title: p.Title(), Value: now.Text(), ValueIn: now.Tone(), Detail: nth}
		if x.Value == "" {
			x.Value, x.ValueIn = "nothing is known of it since", "muted"
		}
		if !blameless && why != "" {
			x.Detail = releasebook.TryWith(p.Try(), why)
		}
		about := "It was in the " + nth
		if why != "" {
			about += ": " + why
		}
		if text := now.Text(); text != "" {
			about += ". Now it " + since(now)
		}
		out = append(out, r.branch(title, p, x, about))
	}
	note := ""
	if blameless {
		if note = "none of them is to blame: " + reason; len(parts) == 1 {
			note = "it is not to blame: " + reason
		}
	}
	return head(title, len(parts), note), false, out
}

// since is where a branch is now, behind "it".
func since(now releasebook.Where) string {
	switch now.Way() {
	case releasebook.IsOut, releasebook.InRepair, releasebook.GivenUp:
		return "is " + now.Text()
	case releasebook.IsInWork:
		return strings.Replace(now.Text(), "at work", "is at work", 1)
	}
	return now.Text()
}

// staysOut are the branches that were handed in and are not in the release at work.
func (r reading) staysOut() (heading, bool, []row) {
	const title = "STAYS OUT THIS TIME"
	var out []row
	for _, h := range r.book.NotOut() {
		rec := h.Record()
		left := slices.ContainsFunc(r.rel.LeftOut(), func(p releasebook.Part) bool {
			e, ok := r.book.EntryOf(p)
			return ok && e.ID == rec.ID
		})
		if left || r.book.RepoOf(rec) != r.rel.RepoID() {
			continue
		}
		x := look{Sign: "◷", SignIn: h.Where().Tone(), Title: h.Title(), Value: h.Where().Text(), ValueIn: h.Where().Tone(), Detail: h.Why()}
		if h.Where().Way() == releasebook.WaitsForYou {
			x.Sign = "?"
		}
		out = append(out, saying(opens(row{is: onBranch, in: title, name: rec.ID, looks: x}, rec, true, ""), h.Title()+"\n"+upper(join(x.Value, x.Detail))))
	}
	return head(title, len(out), ""), false, out
}

// sources are the tasks, lanes, agents and worktrees that its branches come from.
func (r reading) sources() (heading, bool, []row) {
	const title = "COMES FROM"
	parts := r.rel.In()
	if len(parts) == 0 {
		parts = r.rel.LeftOut()
	}
	var out []row
	for _, sort := range []struct{ kind, label, prop string }{
		{"task", "Task", "taskId"}, {"lane", "Lane", "laneId"}, {"pane", "Agent", "paneId"}, {"worktree", "Worktree", "worktreeId"},
	} {
		for _, p := range parts {
			rec, ok := r.s.Record(domain.Ref{Kind: sort.kind, ID: p.Record().StringProp(sort.prop)})
			if !ok || slices.ContainsFunc(out, func(x row) bool { return x.name == rec.ID }) {
				continue
			}
			x := look{Label: sort.label, Title: releasebook.FirstLine(rec.Title()), TitleIn: "cyan", Value: r.state(rec), ValueIn: "dim"}
			if len(parts) > 1 {
				x.Detail = p.Title()
			}
			out = append(out, saying(opens(row{is: onSource, in: title, name: rec.ID, looks: x}, rec, true, ""), x.Title+"\n"+sort.label+" of "+p.Title()))
		}
	}
	return head(title, len(out), ""), false, out
}

// state is how a source is now, in a word or two.
func (r reading) state(rec domain.Record) string {
	words := func(prop string) string { return strings.ReplaceAll(rec.StringProp(prop), "_", " ") }
	switch rec.Kind {
	case "task":
		return words("status")
	case "lane":
		return words("laneStatus")
	case "pane":
		if r.s.PaneAlive(rec.ID) {
			return "is open"
		}
		return "is shut down"
	}
	if words("status") == "removed" {
		return "removed"
	}
	return "is still there"
}

func (r reading) tries() (heading, bool, []row) {
	const title = "TRIES"
	all := r.book.Attempts(r.s, r.rel)
	if r.rel.State() == domain.ReleaseAtWork && len(all) < 2 {
		return heading{}, false, nil // its steps are above
	}
	var out []row
	for i, a := range all {
		x := look{Label: releasebook.Nth(a.N()), Title: a.Began().Local().Format("15:04") + "  " + releasebook.Took(a.Took()), TitleIn: "dim", EndIn: "muted"}
		went, back, n := a.With(domain.PartWentOut), a.With(domain.PartWentBack), len(a.Parts())
		many := plural(n, "branch", "branches")
		switch {
		case len(went) > 0:
			x.Sign, x.SignIn, x.Value, x.ValueIn, x.End = "✓", "emerald", many+" went out", "emerald", "out"
			if n == 1 {
				x.Value = "1 branch went out"
			}
			if len(went) < n {
				x.Value = fmt.Sprintf("%d of %d went out", len(went), n)
			}
		case r.rel.Out() && i == len(all)-1:
			x.Sign, x.SignIn, x.End = "✓", "emerald", "out"
		case r.rel.State() == domain.ReleaseAtWork && i == len(all)-1:
			x.Sign, x.SignIn, x.Value, x.ValueIn, x.End = "●", "amber", many, "amber", "at work"
		default:
			x.Sign, x.SignIn, x.Value, x.ValueIn, x.End = "✗", "crimson", many, "crimson", "stopped"
			about := a.Parts()
			if len(back) > 0 {
				x.End = "went back"
				names := back[0].Title()
				if len(back) > 1 {
					names = fmt.Sprintf("%s +%d", back[0].Title(), len(back)-1)
				}
				x.Value = names
				if why := r.book.Why(back[0]); why != "" {
					x.Value += ": " + why
				}
			} else if len(about) > 0 {
				if why := r.book.Why(about[0]); why != "" {
					x.Value += ": " + why
				} else if why := a.Why(); why != "" {
					x.Value += ": " + why
				}
			} else if why := a.Why(); why != "" {
				x.Value = why
			}
		}
		run, ok := a.Run()
		out = append(out, saying(opens(row{is: onTry, in: title, name: fmt.Sprint(a.N()), looks: x}, run, ok, "The run of this try is not kept any more"), upper(join(releasebook.Nth(a.N())+" try, "+a.Began().Local().Format("2 January 15:04"), x.Value))))
	}
	return head(title, len(all), "enter opens the run"), false, out
}

// changes are its lines of news. Until they are records of What's new they are plain text.
func (r reading) changes(title string) (heading, bool, []row) {
	var out []row
	for _, rec := range whatsnew.ChangesFrom(r.s, r.rel.ID()) {
		about, _ := whatsnew.AboutChange(r.s, rec)
		out = append(out, saying(opens(row{is: onChange, in: title, name: rec.ID, looks: look{Title: releasebook.FirstLine(rec.Title())}}, rec, true, ""), about))
	}
	if len(out) > 0 {
		return head(title, len(out), ""), false, out
	}
	for i, line := range strings.Split(r.rel.Record().StringProp("news"), "\n") {
		if line = releasebook.FirstLine(strings.TrimLeft(line, "-* ")); line != "" {
			out = append(out, saying(row{is: onText, in: title, name: fmt.Sprint(i), looks: look{Sign: "·", SignIn: "muted", Title: line, TitleIn: "dim"}, absent: "It is not on What's new"}, line))
		}
	}
	note := ""
	if !r.rel.Out() {
		note = "not on this machine yet, so these are texts and no links"
	}
	return head(title, len(out), note), false, out
}

type section struct {
	head heading
	rows []row
}

// things are the settings, keys, actions, pages and nouns that it brought, and what it brought none of.
func (r reading) things() ([]section, string) {
	version, brings := strings.TrimSpace(r.rel.Record().StringProp("version")), r.rel.Record().StringProp("brings")
	if strings.TrimSpace(brings) == "" {
		return nil, ""
	}
	diff := domain.ReadReleaseThings(version, brings)
	if h, ok := r.s.(page.ReleaseHistory); ok {
		if known, ok := h.Release(version); ok { // it knows more of each than a line can say
			diff = known
		}
	}
	of := map[string][]row{}
	for _, t := range whatsnew.Things(r.s, diff) {
		rec, ok := t.Record()
		title := strings.ToUpper(t.Section())
		of[title] = append(of[title], opens(row{is: onThing, in: title, name: t.ID(), thing: t}, rec, ok, ""))
	}
	var out []section
	var none []string
	for _, title := range []string{"SETTINGS", "KEYS", "ACTIONS", "PAGES", "NOUNS"} {
		if len(of[title]) == 0 {
			none = append(none, strings.ToLower(title))
			continue
		}
		counts := map[string]int{}
		for _, x := range of[title] {
			counts[x.thing.What()]++
		}
		var parts []string
		for _, what := range [][2]string{{domain.ReleaseNew, "new"}, {domain.ReleaseChanged, "changed"}, {domain.ReleaseRemoved, "gone"}} {
			if n := counts[what[0]]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, what[1]))
			}
		}
		note := strings.Join(parts, ", ")
		if len(parts) == 1 {
			note = ""
		}
		out = append(out, section{head(title, len(of[title]), note), of[title]})
	}
	if len(none) == 0 {
		return out, ""
	}
	text := none[len(none)-1]
	if len(none) > 1 {
		text = strings.Join(none[:len(none)-1], ", ") + " or " + text
	}
	return out, "No new " + text
}

func (r reading) searching() bool { return !r.search.IsEmpty() }
