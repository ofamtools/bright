package queues

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/queues/entrydiag"
	"ofam.dev/mabuchii/internal/render"
)

// choice is something that can be done with an entry now.
type choice struct{ command, name, what string }

// choicesFor are the ones that make sense for an entry as it is.
func (v view) choicesFor(e domain.Record) []choice {
	again := choice{"hand_in_again", "Hand it in again", "with the last commit of its branch; everything starts anew"}
	if v.b.group(e) == "" {
		return nil // the newer hand-in has them
	}
	back := choice{"give_back", "Give it back", "its agent gets your words"}
	shut := choice{"close_entry", "Close it", "it leaves the queue, and its branch stays"}
	_, asked := v.decision(e)
	switch groupOf(e) {
	case groupNext:
		if asked {
			return []choice{{"answer", "Answer it", "opens the decision"}, back}
		}
	case groupWaits:
		name, what := entrydiag.WaitRunAction(e, asked)
		out := []choice{{"answer", name, what}, back, {"back", "Leave it for later", "it stays here, and everything else goes on"}}
		at := 0
		if asked {
			at = 1 // the answer stays under the cursor
		}
		if !v.answerFirst(e) {
			out = slices.Insert(out, at, choice{"hand_in_again", "Retry this entry", "puts only this entry back in the queue"})
		}
		return out
	case groupBack, groupStopped: // the first one is under the cursor, so it changes nothing
		if pane, ok := v.agentOn(e); ok {
			return []choice{{"its_agent", "Open the agent that repairs it", "in the pane “" + v.s.PaneTitle(pane) + "”"}, again, shut}
		}
		fresh := choice{"hand_in_again", "Start a fresh agent on it", "hands it in again; the new agent gets why it came back and the last handoff"}
		return []choice{{"output", "See the output", "opens the run that it was in"}, fresh, shut}
	}
	return nil
}

// agentOn is the pane of the agent that works on an entry now: the one that a step of its run has,
// also after it was handed in again, or the one that handed it in while that is still there.
func (v view) agentOn(e domain.Record) (paneID string, ok bool) {
	last := e
	for range v.b.allEntries() {
		next, again := v.b.next(last)
		if !again {
			break
		}
		last = next
	}
	if r, there := v.b.run(last.StringProp("readyRunId")); there && r.live() && r.at() >= 0 {
		if id := r.parts()[r.at()].Pane; v.isAgent(id) {
			return id, true
		}
	}
	id := e.StringProp("paneId")
	return id, v.isAgent(id)
}

// isAgent is false for a pane that is closed, and for a shell.
func (v view) isAgent(paneID string) bool {
	if paneID == "" || !v.s.PaneAlive(paneID) {
		return false
	}
	pane, _ := v.s.Record(domain.Ref{Kind: "pane", ID: paneID})
	return !strings.EqualFold(pane.StringProp("harness"), "shell")
}

// decision is the open decision that an entry waits for: one of the run that makes it ready, or
// of its pane.
func (v view) decision(e domain.Record) (domain.Record, bool) {
	return entrydiag.OpenDecision(e, v.s.Records("decision"))
}

// answerFirst is true while the run that makes an entry ready waits for an answer.
func (v view) answerFirst(e domain.Record) bool {
	r, known := v.b.run(e.StringProp("readyRunId"))
	_, asked := v.decision(e)
	return entrydiag.AnswerFirst(e, known, r.live(), asked)
}

// entryLines is the page of one entry.
func (v view) entryLines(e domain.Record) []line {
	w, now := v.inner(), v.s.Now()
	x, iw := margin+indent, w-indent
	out := append(v.problem(), line{Cells: []cell{{x: margin, w: w, text: e.Title(), bold: true}}})
	how, ink := v.standing(e, now)
	out = append(out, heading(margin, w, how, ink, joined(" · ", e.StringProp("branch"), shortCommit(e), agentOf(e, v.s))))
	if r, ok := v.b.run(e.StringProp("runId")); ok && groupOf(e) == groupBack {
		switch {
		case r.live() && slices.ContainsFunc(v.b.entriesOf(r.id()), func(o domain.Record) bool { return o.StringProp("state") == domain.EntryTaken }):
			out = append(out, text(margin, w, r.name()+" goes on without it.", "dim"))
		case r.state() == "passed":
			out = append(out, text(margin, w, r.name()+" went on without it, "+ago(r.ended(), now)+".", "dim"))
		}
	}
	if say := v.notTold(e); say != "" {
		out = append(out, text(margin, w, say, "amber"))
	}
	section := func(title, ink string, more ...string) {
		out = append(out, line{}, heading(margin, w, title, ink, more...))
	}

	if choices := v.choicesFor(e); len(choices) > 0 {
		section("WHAT NOW", "orange")
		names := make([]string, len(choices))
		for i, c := range choices {
			names[i] = c.name
		}
		nameW := widest(30, names...)
		for _, c := range choices {
			out = append(out, line{Cells: []cell{
				{x: x, w: nameW, text: c.name, bold: true},
				{x: x + nameW + 3, w: iw - nameW - 3, text: c.what, ink: "dim"},
			}}.on(margin-1, w+2, target{onDo, c.command}))
		}
	}
	if tries := triesOf(e); len(tries) > 0 {
		section("HOW MABUCHII FOUND IT", "cyan")
		out = append(out, tryLines(tries, x, iw)...)
	}
	if reason := strings.TrimSpace(e.StringProp("reason")); reason != "" {
		section("WHY", ink)
		out = append(out, wrapped(reason, x, iw, "dim")...)
	}
	if last := v.b.entry(e.StringProp("replacesId")); last.ID != "" && last.StringProp("reason") != "" {
		section("WHY IT CAME BACK BEFORE", "amber", ago(since(last), now))
		for _, l := range wrapped(strings.TrimSpace(last.StringProp("reason")), x, iw, "dim") {
			out = append(out, l.on(margin-1, w+2, target{onEntry, last.ID}))
		}
	}
	if said := strings.TrimSpace(e.StringProp("text")); said != "" {
		section("WHAT IS NEW IN IT", "cyan")
		out = append(out, wrapped(said, x, iw, "dim")...)
	}
	for _, m := range v.b.messages() {
		at := m.CreatedAt
		if t, err := time.Parse(time.RFC3339Nano, m.StringProp("sentAt")); err == nil {
			at = t
		}
		if at.Before(since(e).Add(-time.Minute)) || groupOf(e) != groupBack {
			continue // it is about something else, from before
		}
		section("ITS AGENT WAS TOLD", "cyan", "in the pane “"+v.s.PaneTitle(m.StringProp("paneId"))+"”, "+ago(at, now))
		out = append(out, wrapped(m.StringProp("text"), x, iw, "dim")...)
		if v.atWork(m.StringProp("paneId")) {
			out = append(out, line{Cells: []cell{{x: x, w: 1, text: "●", ink: "emerald"}, {x: x + 2, w: iw - 2, text: "the agent is at work", ink: "emerald"}}})
		}
		break
	}
	var shown string
	for _, name := range entrydiag.RunProps(e) {
		r, ok := v.b.run(e.StringProp(name))
		if !ok || r.id() == shown {
			continue
		}
		words, rInk := runWords(r, now)
		if shown != "" {
			out = append(out, line{}, line{Cells: []cell{{x: x, w: iw, text: "Earlier run: " + r.name() + " · " + words, ink: "dim"}}}.on(margin-1, w+2, target{onRun, r.id()}))
			continue
		}
		shown = r.id()
		section(strings.ToUpper(r.pipeline()), rInk, words)
		out = append(out, v.b.stepLines(r, x, iw, now)...)
		if step, tail := entrydiag.FailedStep(r.parts(), r.at(), func() string { return r.whole(r.at(), v.s) }); tail != "" {
			section("FAILED STEP OUTPUT", "rose", stepName(step))
			out = append(out, wrapped(tail, x, iw, "dim")...)
		}
	}
	section("EARLIER", "cyan")
	return readable(append(out, v.history(e, x, iw, now)...), w)
}

// notTold says that the one who handed an entry in does not know what became of it.
func (v view) notTold(e domain.Record) string {
	say := e.StringProp("told")
	if say == "" || say == "Told" || !slices.Contains([]string{groupWaits, groupBack, groupStopped}, groupOf(e)) {
		return ""
	}
	if again := domain.EntryTime(e, "tellAgainAt"); !again.IsZero() {
		say += ". Mabuchii tries it again at " + again.Local().Format("15:04")
	}
	return say
}

// readable lets the cursor stand on every line under a heading, so that j reaches the end of a
// page that is longer than the screen.
func readable(lines []line, w int) []line {
	for i, l := range lines {
		if len(l.Spots) == 0 && len(l.Cells) > 0 && l.Cells[0].x > margin {
			lines[i] = l.on(margin-1, w+2, target{onText, strconv.Itoa(i)})
		}
	}
	return lines
}

func shortCommit(e domain.Record) string {
	c := e.StringProp("commit")
	return c[:min(7, len(c))]
}

// standing is the state of an entry with how long it has been so.
func (v view) standing(e domain.Record, now time.Time) (string, string) {
	at, dur := since(e), long(now.Sub(since(e)))
	how, ink := v.howOf(e)
	switch groupOf(e) {
	case groupWaits:
		return entrydiag.WaitStanding(e, dur, at, now)
	case groupBack:
		return "given back " + dur + " ago", "rose"
	case groupStopped:
		return "stopped " + dur + " ago", "slate"
	}
	return how, ink
}

func tryLines(tries []try, x, w int) []line {
	names, times := make([]string, len(tries)), make([]string, len(tries))
	for i, t := range tries {
		names[i], times[i] = clean(t.What), took(time.Duration(t.Seconds*float64(time.Second)))
	}
	nameW, timeW := widest(max(12, w*2/5), names...), widest(10, times...)
	out := make([]line, 0, len(tries))
	for i, t := range tries {
		mark, ink := "✗", "rose"
		if t.OK {
			mark, ink = "✓", "emerald"
		}
		out = append(out, line{Cells: []cell{
			{x: x, w: 1, text: mark, ink: ink, bold: true},
			{x: x + 2, w: nameW, text: names[i]},
			{x: x + nameW + 5, w: w - nameW - timeW - 7, text: clean(t.Result), ink: "dim"},
			{x: x + w - timeW, w: timeW, text: times[i], ink: "muted", right: true},
		}})
	}
	return out
}

// mostLines is how much of one text stands on the page. o shows the run with all of it.
const mostLines = 60

func wrapped(body string, x, w int, ink string) []line {
	var out []line
	for _, part := range strings.Split(strings.ReplaceAll(escapes.ReplaceAllString(body, ""), "\t", "    "), "\n") {
		start := len(part) - len(strings.TrimLeft(part, " "))
		start = min(start, w/2)
		folded := []string{strings.TrimSpace(part)} // as it is, unless it is too long
		if render.StringWidth(folded[0]) > w-start {
			folded = render.Wrap(folded[0], w-start)
		}
		for _, l := range folded {
			if len(out) == mostLines {
				return append(out, text(x, w, "… o opens the run with all of it", "muted"))
			}
			out = append(out, text(x+start, w-start, l, ink))
		}
	}
	return out
}

// history is what happened to an entry, the oldest first.
func (v view) history(e domain.Record, x, w int, now time.Time) []line {
	type event struct {
		at     time.Time
		said   string
		target target
	}
	by := ""
	if a := agentOf(e, v.s); a != "" {
		by = " by " + a
	}
	all := []event{{at: handedIn(e), said: "handed in" + by}}
	for _, a := range v.b.answersOn(e) {
		var to target
		if a.ID != "" {
			to = target{onMade, "answer/" + a.ID}
		}
		all = append(all, event{at: a.CreatedAt, said: stepOf(a, v.s) + ": " + answerWords(a, v.s), target: to})
	}
	if r, ok := v.b.run(e.StringProp("runId")); ok {
		all = append(all, event{at: r.record().CreatedAt, said: "taken for " + r.name(), target: target{onRun, r.id()}})
	}
	slices.SortStableFunc(all, func(a, b event) int { return a.at.Compare(b.at) })
	out := make([]line, 0, len(all))
	for _, ev := range all {
		l := line{Cells: []cell{
			{x: x, w: w - 6, text: ev.said, ink: "dim"},
			{x: x + w - 4, w: 4, text: domain.AgeSince(ev.at, now), ink: "muted", right: true},
		}}
		if ev.target.Kind != "" {
			l = l.on(margin-1, w+2, ev.target)
		}
		out = append(out, l)
	}
	return out
}

func cutStep(id string) (runID string, i int) {
	at := strings.LastIndex(id, "/")
	if at < 0 {
		return id, 0
	}
	_, _ = fmt.Sscan(id[at+1:], &i)
	return id[:at], i
}
