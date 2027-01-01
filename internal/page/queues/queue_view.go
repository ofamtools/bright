package queues

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/queues/entrydiag"
	"ofam.dev/mabuchii/internal/render"
)

const (
	margin     = 3 // left and right of everything
	indent     = 2 // of what stands under a heading: the place of the star
	pastRuns   = 8
	manyQueues = 2 // from so many on they are named in a row at the top
)

// group is a part of the list of entries, with what the page calls it when the queue does not.
type group struct{ id, title, ink string }

var groups = []group{
	{groupTaken, "In this run", "amber"},
	{groupNext, "Next", "cyan"},
	{groupWaits, "Waits for you", "orange"},
	{groupBack, "Given back", "rose"},
	{groupStopped, "Stopped", "slate"},
}

// view is what the lines are made for.
type view struct {
	b *board
	s page.Snapshot
	w int
}

func (v view) inner() int { return v.w - 2*margin }

// queueLines is the page of one queue.
func (v view) queueLines(q domain.Record) []line {
	b, now, w := v.b, v.s.Now(), v.inner()
	if len(b.allQueues()) == 0 {
		return append(v.problem(), text(margin, w, "There is no queue yet. mabu pipeline read_file FILE brings the ones of a repo.", "muted"))
	}
	out := append(v.problem(), v.queueNames(q)...)
	if isTagWorkQueue(q) {
		out = append(out, v.tagQueueConfigLine(q)...)
	}
	runs := b.runsOf(q)
	var current run
	busy := false
	if i := slices.IndexFunc(runs, run.live); i >= 0 {
		current, busy = runs[i], true
	}
	state, ink := v.stateOf(q, current, busy)
	head := line{Cells: []cell{{x: margin, w: w, text: state, ink: ink, bold: true}}}
	if after := v.afterwards(runs); after != "" {
		width := render.StringWidth(after)
		if render.StringWidth(state)+4+width <= w {
			head.Cells = append(head.Cells, cell{x: margin, w: w, text: after, ink: "dim", right: true})
			out = append(out, head)
		} else {
			out = append(out, head, text(margin, w, after, "dim"))
		}
	} else {
		out = append(out, head)
	}
	out = append(out, line{})

	if busy {
		n := len(b.entriesOf(current.id()))
		more := []string{}
		if n > 0 {
			more = append(more, plural(n, "entry", "entries"))
		}
		if current.stepsChanged() {
			more = append(more, "its steps changed since: the next run has the new ones")
		}
		out = append(out, heading(margin, w, strings.ToUpper(current.pipeline()), "cyan", more...))
		out = append(append(out, b.stepLines(current, margin+indent, w-indent, now)...), line{})
	}
	out = append(out, v.table(q, runs, now)...)
	if isTagWorkQueue(q) {
		out = append(out, v.tagQueueWaitingLines(q, now)...)
	}
	return out
}

func (v view) problem() []line {
	if v.b.trouble() == "" {
		return nil
	}
	return []line{text(margin, v.inner(), "The queues could not be read: "+v.b.trouble(), "rose"), {}}
}

// queueNames is the row of queues, when there are several.
func (v view) queueNames(chosen domain.Record) []line {
	if len(v.b.allQueues()) < manyQueues {
		return nil
	}
	var l line
	x := margin
	for _, q := range v.b.allQueues() {
		name := q.Title()
		if n := v.waiting(q); n > 0 {
			name += " " + domain.FormatValue(n)
		}
		width := render.StringWidth(name)
		c := cell{x: x, w: width, text: name, ink: "muted"}
		if q.ID == chosen.ID {
			c.ink, c.bold = "cyan", true
		}
		l.Cells = append(l.Cells, c)
		l.Spots = append(l.Spots, spot{x: x, w: width, to: target{onQueue, q.ID}, only: true})
		x += width + 3
	}
	return []line{l, {}}
}

func (v view) waiting(q domain.Record) int {
	n := 0
	for _, e := range v.b.allEntries() {
		if e.StringProp("queueId") == q.ID && v.b.group(e) != "" {
			n++
		}
	}
	if isTagWorkQueue(q) {
		n += len(v.tagQueueWaitingRecords(q))
	}
	return n
}

// stateOf says what the queue does now, or when it starts.
func (v view) stateOf(q domain.Record, r run, busy bool) (string, string) {
	held := q.BoolProp("held")
	if busy {
		words, ink := runWords(r, v.s.Now())
		if held {
			words += " · held: it stops before its next step"
		}
		return r.name() + " " + words, ink
	}
	if held {
		return "Held: nothing starts until H is pressed again", "orange"
	}
	if isTagWorkQueue(q) {
		if st := strings.TrimSpace(q.StringProp("lastStatus")); st != "" {
			ink := "cyan"
			if strings.HasPrefix(st, "Error") || strings.Contains(st, "busy") || strings.Contains(st, "Low disk") {
				ink = "orange"
			} else if strings.HasPrefix(st, "Pulled") {
				ink = "emerald"
			}
			return st, ink
		}
		return "Ready: checks automatically", "cyan"
	}
	in := v.inQueue(q)
	due, ok := v.due(q)
	left := due.Sub(v.s.Now())
	if n := len(domain.QueueWaitsFor(q, in, v.b.goesOnIn(q))); n > 0 && (!ok || left > 0) {
		say := "Starts when " + plural(n, "more is ready", "more are ready")
		if ok {
			say += ", at the latest " + due.Local().Format("15:04")
		}
		return say, "cyan"
	}
	if ok {
		if left > 0 {
			return "Starts in " + took(left), "cyan"
		}
		if r, taken := v.b.turnOf(q.StringProp("runPipelineId")); taken {
			return "Starts when " + r.name() + " is through: only one at a time", "cyan"
		}
		return "Starts in a moment", "cyan"
	}
	if slices.ContainsFunc(in, func(e domain.Record) bool { return e.StringProp("state") == domain.EntryReady }) {
		return "Ready: r starts it", "cyan"
	}
	if st := strings.TrimSpace(q.StringProp("lastStatus")); st != "" && strings.Contains(st, "Stalled") {
		return st, "orange"
	}
	return "Nothing runs now", "dim"
}

func isTagWorkQueue(q domain.Record) bool {
	if strings.EqualFold(strings.TrimSpace(q.StringProp("queueKind")), "tag_work") {
		return true
	}
	return len(domain.Strings(q.Props["matchTags"])) > 0 && q.StringProp("runPipelineId") == ""
}

func (v view) tagQueueConfigLine(q domain.Record) []line {
	var parts []string
	if tags := domain.Strings(q.Props["matchTags"]); len(tags) > 0 {
		prefixed := make([]string, len(tags))
		for i, t := range tags {
			prefixed[i] = "#" + strings.TrimPrefix(strings.TrimSpace(t), "#")
		}
		parts = append(parts, "tags "+strings.Join(prefixed, ", "))
	}
	if q.BoolProp("requireIdle") {
		sec := q.IntProp("idleAfterSec")
		if sec <= 0 {
			sec = 1800
		}
		parts = append(parts, "after "+took(time.Duration(sec)*time.Second)+" idle")
	}
	checkSec := q.IntProp("checkEverySec")
	if checkSec <= 0 {
		checkSec = 60
	}
	parts = append(parts, "checks every "+took(time.Duration(checkSec)*time.Second))
	if maxA := q.IntProp("maxActiveAgents"); maxA > 0 {
		parts = append(parts, "max "+domain.FormatValue(maxA)+" agents")
	}
	if prof := strings.TrimSpace(q.StringProp("profileId")); prof != "" {
		parts = append(parts, "profile "+prof)
	}
	if len(parts) == 0 {
		return nil
	}
	return []line{text(margin, v.inner(), strings.Join(parts, " · "), "muted")}
}

func queueSourceKinds(q domain.Record) []string {
	var out []string
	for _, k := range domain.Strings(q.Props["sourceKinds"]) {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return []string{"checklist", "checklist_item"}
	}
	return out
}

func (v view) tagQueueWaitingRecords(q domain.Record) []domain.Record {
	if v.s == nil {
		return nil
	}
	var want []string
	for _, t := range domain.Strings(q.Props["matchTags"]) {
		if t = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")); t != "" {
			want = append(want, t)
		}
	}
	if len(want) == 0 {
		return nil
	}
	sources := queueSourceKinds(q)
	activeRefs := map[string]bool{}
	for _, e := range v.b.allEntries() {
		if e.StringProp("queueId") != q.ID || v.b.group(e) == "" {
			continue
		}
		sr := strings.TrimSpace(e.StringProp("sourceRef"))
		if sr != "" {
			activeRefs[sr] = true
		}
		if tid := strings.TrimSpace(e.StringProp("taskId")); tid != "" {
			activeRefs["task:"+tid] = true
		}
		if cid := strings.TrimSpace(e.StringProp("checklistId")); cid != "" && (sr == "" || strings.HasPrefix(sr, "checklist:")) {
			activeRefs["checklist:"+cid] = true
		}
	}
	matchesTag := func(rec domain.Record) bool {
		return slices.ContainsFunc(rec.Tags(), func(rt string) bool {
			return slices.Contains(want, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rt), "#")))
		})
	}
	blank := func(rec domain.Record) bool {
		return rec.BoolProp("spacer") || (strings.TrimSpace(rec.StringProp("title")) == "" && strings.TrimSpace(rec.StringProp("body")) == "")
	}
	statesByList := map[string][]domain.ListState{}
	var checklists []domain.Record
	for cl := range v.s.Records("checklist") {
		if !cl.BoolProp("archived") {
			checklists = append(checklists, cl)
			statesByList[cl.ID] = domain.ChecklistStates(cl, true)
		}
	}
	openItem := func(rec domain.Record, cid, state string) bool {
		if blank(rec) {
			return false
		}
		states := statesByList[cid]
		if len(states) == 0 {
			states = domain.DefaultTaskStates()
		}
		return !domain.IsTerminalState(states, state)
	}
	hasOpen := map[string]bool{}
	var items, tasks []domain.Record
	for it := range v.s.Records("checklist_item") {
		if it.BoolProp("archived") || strings.TrimSpace(it.StringProp("migratedToTaskId")) != "" {
			continue
		}
		items = append(items, it)
		if cid := strings.TrimSpace(it.StringProp("checklistId")); cid != "" && openItem(it, cid, orElse(strings.TrimSpace(it.StringProp("state")), strings.TrimSpace(it.StringProp("status")))) {
			hasOpen[cid] = true
		}
	}
	for tk := range v.s.Records("task") {
		if tk.BoolProp("archived") {
			continue
		}
		tasks = append(tasks, tk)
		if cid := domain.TaskChecklistID(tk); openItem(tk, cid, tk.StringProp("status")) {
			hasOpen[cid] = true
		}
	}
	search := domain.CompileFilterMode(v.s.FilterMode("*"), v.s.Search())
	keepSearch := func(rec domain.Record) bool {
		if search.IsEmpty() {
			return true
		}
		_, ok := search.MatchRecord(rec, "title")
		return ok
	}
	var out []domain.Record
	if slices.Contains(sources, "checklist") {
		for _, cl := range checklists {
			if !matchesTag(cl) || activeRefs[cl.Ref().String()] || !hasOpen[cl.ID] {
				continue
			}
			activeRefs[cl.Ref().String()] = true
			if keepSearch(cl) {
				out = append(out, cl)
			}
		}
	}
	wantItems, wantTasks := slices.Contains(sources, "checklist_item"), slices.Contains(sources, "task")
	if wantItems {
		for _, it := range items {
			cid := strings.TrimSpace(it.StringProp("checklistId"))
			if !matchesTag(it) || activeRefs[it.Ref().String()] || (cid != "" && activeRefs["checklist:"+cid]) || !openItem(it, cid, orElse(strings.TrimSpace(it.StringProp("state")), strings.TrimSpace(it.StringProp("status")))) {
				continue
			}
			if keepSearch(it) {
				out = append(out, it)
			}
		}
	}
	if wantItems || wantTasks {
		for _, tk := range tasks {
			cid := strings.TrimSpace(tk.StringProp("checklistId"))
			inCustomList := cid != "" && cid != domain.DefaultTasksChecklistID
			if (!wantTasks && !inCustomList) || !matchesTag(tk) || activeRefs[tk.Ref().String()] || activeRefs["checklist:"+domain.TaskChecklistID(tk)] || !openItem(tk, domain.TaskChecklistID(tk), tk.StringProp("status")) {
				continue
			}
			if keepSearch(tk) {
				out = append(out, tk)
			}
		}
	}
	return out
}

func (v view) tagQueueWaitingLines(q domain.Record, now time.Time) []line {
	recs := v.tagQueueWaitingRecords(q)
	if len(recs) == 0 {
		return nil
	}
	w := v.inner()
	out := []line{{}, heading(margin, w, "TAGGED & WAITING", "emerald", domain.FormatValue(len(recs)))}
	cols := list.FitColumns(margin+indent, w-indent, []list.Column{
		{ID: "title", Head: "ITEM", W: max(16, w*3/5)},
		{ID: "kind", Head: "KIND", W: 10},
		{ID: "age", Head: "AGE", W: 4, Right: true},
	})
	for _, rec := range recs {
		l := row(cols, map[string]cell{
			"title": {text: rec.Title(), ink: "text"},
			"kind":  {text: rec.Kind, ink: "muted"},
			"age":   {text: domain.AgeSince(rec.CreatedAt, now), ink: "muted"},
		})
		if v.s.Starred(rec) {
			l.Cells = append(l.Cells, cell{x: margin, w: 1, text: render.StarGlyph, ink: "amber", bold: true})
		}
		out = append(out, l.on(margin-1, w+2, target{onMade, rec.Kind + "/" + rec.ID}))
	}
	return out
}

// due is when the queue starts by itself, as it is now.
func (v view) due(q domain.Record) (time.Time, bool) {
	return domain.QueueStartsAt(q, v.inQueue(q), v.b.goesOnIn(q))
}

// inQueue are all entries of a queue.
func (v view) inQueue(q domain.Record) []domain.Record {
	var in []domain.Record
	for _, e := range v.b.allEntries() {
		if e.StringProp("queueId") == q.ID {
			in = append(in, e)
		}
	}
	return in
}

// startsWhen is the rule of the queue, as a remark.
func startsWhen(q domain.Record) string {
	switch q.StringProp("starts") {
	case domain.QueueAtOnce:
		return "starts at once"
	case domain.QueueAfterPause:
		when := "starts " + long(domain.QueuePause(q)) + " after the last one came in"
		if domain.QueueWaitsForOthers(q) {
			when += ", when the others are ready too"
		}
		return when
	}
	return "starts with r"
}

// afterwards is what the last run that went through started, and how that is.
func (v view) afterwards(runs []run) string {
	i := slices.IndexFunc(runs, func(r run) bool { return !r.live() && r.state() == "passed" })
	if i < 0 {
		return ""
	}
	parts := []string{runs[i].name() + " is done"}
	for _, r := range v.b.startedFrom(runs[i].id()) {
		words, _ := runWords(r, v.s.Now())
		if r.state() == "passed" {
			words = "done"
		}
		words, _, _ = strings.Cut(words, ":")
		parts = append(parts, r.pipeline()+" "+words)
	}
	return strings.Join(parts, " · ")
}

// table is the entries by group and the runs before, all under the same heads.
func (v view) table(q domain.Record, runs []run, now time.Time) []line {
	w, says := v.inner(), wordsOf(q)
	search := domain.CompileFilterMode(v.s.FilterMode("*"), v.s.Search())
	in := map[string][]domain.Record{}
	var all []domain.Record
	for _, e := range v.b.allEntries() {
		g := v.b.group(e)
		if e.StringProp("queueId") != q.ID || g == "" {
			continue
		}
		if _, ok := search.MatchFields(e.Title(), "", strings.Join([]string{e.Title(), e.StringProp("branch"), agentOf(e, v.s), e.StringProp("text")}, " ")); !ok && !search.IsEmpty() {
			continue
		}
		in[g] = append(in[g], e)
		all = append(all, e)
	}
	var past []run
	for _, r := range runs {
		if !r.live() && len(past) < pastRuns {
			past = append(past, r)
		}
	}

	var titles, branches, agents []string
	for _, e := range all {
		titles, branches, agents = append(titles, e.Title()), append(branches, e.StringProp("branch")), append(agents, agentOf(e, v.s))
	}
	for _, r := range past {
		titles, agents = append(titles, r.name()), append(agents, v.entriesIn(r))
	}
	entry := says.Entry
	if entry == "" {
		entry = "What"
	}
	branchW, agentW := widest(26, append(branches, "GIT")...), widest(26, append(agents, "AGENT")...)
	branchNeed := 100
	if !slices.ContainsFunc(branches, func(s string) bool { return s != "" }) {
		branchNeed = 1 << 20 // nothing here has a branch
	}
	cols := list.FitColumns(margin+indent, w-indent, []list.Column{
		{ID: "title", Head: strings.ToUpper(entry), W: max(12, widest(min(48, w*2/5), titles...))},
		{ID: "branch", Head: "GIT", W: branchW, Need: branchNeed},
		{ID: "agent", Head: "AGENT", W: agentW, Need: 88},
		{ID: "how", Head: "HOW IT IS"},
		{ID: "age", Head: "AGE", W: 4, Right: true},
	})
	var out []line
	if len(all) > 0 || len(past) > 0 {
		heads := map[string]cell{}
		for _, c := range cols {
			heads[c.ID] = cell{text: c.Head, ink: "muted"}
		}
		out = append(out, row(cols, heads))
	}
	for _, g := range groups {
		if len(in[g.id]) == 0 {
			continue
		}
		title, note := says.Groups[g.id], says.Notes[g.id]
		if title == "" {
			title = g.title
		}
		if note == "" {
			note = v.noteOn(q, g.id, in[g.id])
		}
		out = append(out, heading(margin, w, strings.ToUpper(title), g.ink, domain.FormatValue(len(in[g.id])), note))
		for _, e := range in[g.id] {
			how, ink := v.howOf(e)
			l := row(cols, map[string]cell{
				"title":  {text: e.Title(), ink: "text"},
				"branch": {text: e.StringProp("branch"), ink: "dim"},
				"agent":  {text: agentOf(e, v.s), ink: "dim"},
				"how":    {text: how, ink: ink},
				"age":    {text: domain.AgeSince(handedIn(e), now), ink: "muted"},
			})
			if v.s.Starred(e) {
				l.Cells = append(l.Cells, cell{x: margin, w: 1, text: render.StarGlyph, ink: "amber", bold: true})
			}
			out = append(out, l.on(margin-1, w+2, target{onEntry, e.ID}))
		}
		out = append(out, line{})
	}
	if len(all) == 0 {
		say := "Empty. In the folder of the work: mabu queue add"
		if !search.IsEmpty() {
			say = "Nothing in it fits the search."
		}
		out = append([]line{text(margin, w, say, "muted"), {}}, out...)
	}
	if len(past) > 0 {
		out = append(out, heading(margin, w, "EARLIER RUNS", "cyan", domain.FormatValue(len(past))))
		for _, r := range past {
			how, ink := runWords(r, now)
			if r.state() == "passed" {
				how = joined(", ", "done", took(r.span()))
			}
			out = append(out, row(cols, map[string]cell{
				"title": {text: r.name(), ink: "text"},
				"agent": {text: v.entriesIn(r), ink: "dim"},
				"how":   {text: how, ink: ink},
				"age":   {text: domain.AgeSince(r.ended(), now), ink: "muted"},
			}).on(margin-1, w+2, target{onRun, r.id()}))
		}
	}
	return out
}

// entriesIn is how many entries a run brought to its end, or nothing.
func (v view) entriesIn(r run) string {
	n := len(v.b.entriesOf(r.id()))
	if n == 0 {
		return ""
	}
	return plural(n, "entry", "entries")
}

// noteOn is the remark beside a group when the queue has none of its own.
func (v view) noteOn(q domain.Record, group string, in []domain.Record) string {
	switch group {
	case groupNext:
		return startsWhen(q)
	case groupWaits:
		return entrydiag.WaitNote(in, since, v.s.Now())
	case groupBack:
		if slices.ContainsFunc(in, func(e domain.Record) bool { return v.atWork(e.StringProp("paneId")) }) {
			if len(in) == 1 {
				return "its agent is at work on it"
			}
			return "an agent is at work on it"
		}
	}
	return ""
}

func (v view) atWork(paneID string) bool {
	if paneID == "" || !v.s.PaneAlive(paneID) {
		return false
	}
	pane, _ := v.s.Current(domain.Ref{Kind: "pane", ID: paneID})
	return pane.StringProp("runStatus") == "running"
}

// howOf is how an entry is, in a few words. The names of steps and answers come from records.
func (v view) howOf(e domain.Record) (string, string) {
	why := firstLine(e.StringProp("reason"))
	switch e.StringProp("state") {
	case domain.EntryTaken:
		if r, ok := v.b.run(e.StringProp("runId")); ok {
			if i := r.at(); i >= 0 && r.live() {
				return "at " + stepName(r.parts()[i].Name), "amber"
			}
		}
		return "taken", "amber"
	case domain.EntryReady:
		how := "ready"
		if all := v.b.answersOn(e); len(all) > 0 {
			how = all[len(all)-1].StringProp("answer") + ", ready"
		}
		if e.BoolProp("goesAlong") {
			how += ", goes along with the next"
		} else if why != "" {
			how += ": " + why
		}
		return how, "emerald"
	case domain.EntryWaitsForYou:
		return entrydiag.WaitHow(e, why, since(e), v.s.Now())
	case domain.EntryGivenBack:
		return orElse(why, "given back"), "rose"
	case domain.EntryStopped:
		return orElse(why, "stopped"), "slate"
	case domain.EntryDone:
		return joined(": ", "done", why), "emerald"
	case domain.EntryClosed:
		return "closed", "muted"
	}
	if d, ok := v.decision(e); ok {
		return d.Title(), "orange"
	}
	r, ok := v.b.run(e.StringProp("readyRunId"))
	if !ok || r.at() < 0 {
		q := v.b.queueByID(e.StringProp("queueId"))
		if other, taken := v.b.turnOf(q.StringProp("readyPipelineId")); taken && !q.BoolProp("held") {
			return "waits for its turn: " + other.pipeline() + " does one at a time", "cyan"
		} else if q.BoolProp("held") {
			return "waits: the queue is held", "orange"
		}
		return orElse(why, "just came in"), "cyan"
	}
	step := r.parts()[r.at()]
	how := "at " + stepName(step.Name)
	if step.Pane != "" {
		if pane, ok := v.s.Record(domain.Ref{Kind: "pane", ID: step.Pane}); ok && pane.StringProp("harness") != "" {
			how += " by " + pane.StringProp("harness")
		}
	}
	switch step.Status {
	case "failed":
		return stepName(step.Name) + " failed", "rose"
	case "needs_input":
		return how + ", waits for you", "orange"
	}
	return how, "cyan"
}

func orElse(text, other string) string {
	if text == "" {
		return other
	}
	return text
}

// detail tells more of what the cursor is on, below the list.
func (v view) detail(at target) []line {
	var out []line
	x, w := margin+indent, v.inner()-indent
	fact := func(label, say string) {
		if say = clean(say); say != "" {
			out = append(out, line{Cells: []cell{{x: x, w: 13, text: label, ink: "muted"}, {x: x + 15, w: w - 15, text: say, ink: "dim"}}})
		}
	}
	name := func(s string) { out = append(out, line{Cells: []cell{{x: x, w: w, text: s, bold: true}}}) }
	switch at.Kind {
	case onEntry:
		e := v.b.entry(at.ID)
		name(e.Title())
		if all := v.b.answersOn(e); len(all) > 0 {
			last := all[len(all)-1]
			say := answerWords(last, v.s)
			if n := len(all); n > 1 {
				say += " (" + plural(n, "answer", "answers") + " so far)"
			}
			fact(stepOf(last, v.s), say)
		}
		fact("Why", strings.Join(strings.Fields(e.StringProp("reason")), " "))
		fact("Its agent", v.notTold(e))
		fact("What is new", e.StringProp("text"))
	case onStep:
		runID, i := cutStep(at.ID)
		r, ok := v.b.run(runID)
		if !ok || i >= len(r.parts()) {
			return nil
		}
		p := r.parts()[i]
		name(stepName(p.Name))
		fact("Result", r.result(i))
		if p.Attempts > 1 {
			fact("Tries", "this is try "+domain.FormatValue(p.Attempts))
		}
	case onRun:
		r, ok := v.b.run(at.ID)
		if !ok {
			return nil
		}
		name(r.name())
		words, _ := runWords(r, v.s.Now())
		fact("How it is", words)
		var in []string
		for _, e := range v.b.entriesOf(r.id()) {
			in = append(in, e.Title())
		}
		fact("In it", strings.Join(in, ", "))
	}
	return out
}
