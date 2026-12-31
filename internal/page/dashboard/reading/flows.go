package reading

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// flows are the queues that release, the runs of the other pipelines, and the lanes.
func (x *reader) flows() list {
	l := list{id: board.Flows, title: "Lanes & pipelines", tone: "amber", newKind: "lane", add: "+ New lane", empty: "No pipeline and no lane is at work",
		chips: []board.Filter{{ID: board.Active, Label: "Active"}, {ID: board.Blocked, Label: "Blocked"}, {ID: board.Done, Label: "Done"}}, row: x.flowRow}
	ofQueue := map[string]domain.Record{}
	for queue := range x.snap.Records("queue") {
		if queue.StringProp("queueKind") != "pipeline" || queue.BoolProp("archived") {
			continue
		}
		if run, ok := x.releaseRun(queue); ok {
			ofQueue[run.ID] = queue
			continue
		}
		if x.found(queue.Title()) {
			e := entry{rec: queue, queue: queue, at: queue.UpdatedAt, status: "waiting", in: []string{board.Active}}
			if queue.BoolProp("held") {
				e.status, e.in = "held", []string{board.Blocked}
			}
			l.put(e)
		}
	}
	for run := range x.snap.Records("run") {
		name := x.pipeline[run.StringProp("pipelineId")]
		if run.BoolProp("archived") || !x.found(cmp.Or(name, run.Title()), run.Title(), run.StringProp("status")) {
			continue
		}
		e := entry{rec: run, queue: ofQueue[run.ID], at: run.CreatedAt, status: run.StringProp("status")}
		e.rank, e.in = flowRank(e.status)
		if e.queue.ID != "" {
			e.rank = 0
		}
		l.put(e)
	}
	for _, root := range x.forest.Roots() {
		if !x.found(root.Title(), root.StringProp("summary")) {
			continue
		}
		state := domain.LaneStateOf(root)
		e := entry{rec: root, at: root.UpdatedAt, status: state.String(), rank: 4}
		switch {
		case state.Attention():
			e.rank, e.in = 1, []string{board.Blocked}
		case state.Running():
			e.rank, e.in = 2, []string{board.Active}
		case state.WorkDone() || state.Cancelled():
			e.rank, e.in = 5, []string{board.Done}
		}
		l.put(e)
	}
	return l
}

func flowRank(status string) (int, []string) {
	switch status {
	case "queued", "running":
		return 2, []string{board.Active}
	case "paused", "needs_input":
		return 1, []string{board.Active, board.Blocked}
	case "failed":
		return 5, []string{board.Blocked, board.Done}
	}
	return 5, []string{board.Done}
}

// releaseRun is the run that a queue is busy with.
func (x *reader) releaseRun(queue domain.Record) (domain.Record, bool) {
	var newest domain.Record
	for run := range x.snap.Records("run") {
		if id := run.StringProp("pipelineId"); id == "" || id != queue.StringProp("runPipelineId") {
			continue
		}
		if rank, _ := flowRank(run.StringProp("status")); rank < 5 && run.CreatedAt.After(newest.CreatedAt) {
			newest = run
		}
	}
	return newest, newest.ID != ""
}

func (x *reader) flowRow(e entry) board.Row {
	row := board.Row{Record: e.rec, Title: e.rec.Title(), Status: e.status, Since: e.at, Share: -1, Done: e.rank == 5}
	row.Glyph, row.Tone = look(e.status)
	switch e.rec.Kind {
	case "lane":
		state := domain.LaneStateOf(e.rec)
		row.Glyph, row.Tone, row.Pane = state.Glyph(), state.ColorToken(), e.rec.StringProp("paneId")
		row.Pills = []board.Pill{{Text: "lane", Tone: "pink"}}
		row.Detail = domain.FirstLine(e.rec.StringProp("summary"))
		row.Share, row.Count, row.Body = x.laneProgress(e.rec.ID)
	case "run":
		row.Title = cmp.Or(x.pipeline[e.rec.StringProp("pipelineId")], row.Title)
		row.Pills = []board.Pill{{Text: "pipeline", Tone: "amber"}}
		var step string
		row.Share, row.Count, step, row.Body = x.runProgress(e.rec)
		if row.Detail = cmp.Or(step, e.rec.Title()); row.Detail != row.Title {
			row.Title += " · " + row.Detail // a pipeline can have many runs
		}
	default:
		row.Body = body("What it does", "amber", e.rec.StringProp("description"))
	}
	if e.queue.ID != "" {
		row.Title, row.Pills = e.queue.Title(), []board.Pill{{Text: "release", Tone: "sky"}}
		waiting, lines := x.waiting(e.queue.ID)
		row.Body = append(row.Body, lines...)
		if waiting > 0 {
			row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d in the queue", waiting), Tone: "gold"})
		}
	}
	return row
}

func (x *reader) runProgress(run domain.Record) (share int, count, now string, lines []board.Line) {
	info := x.snap.Run(run)
	total := len(info.Results)
	if pipe, ok := x.snap.Record(domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")}); ok {
		total = max(total, len(x.snap.Steps(pipe)))
	}
	if len(info.Results) > 0 {
		lines = append(lines, board.Line{Text: "Steps", Tone: "amber", Head: true})
	}
	done := 0
	for _, step := range info.Results {
		glyph, tone := look(step.Status)
		lines = append(lines, board.Line{Text: glyph + " " + step.Name, Tone: tone})
		if step.Status == "passed" || step.Status == "skipped" {
			done++
		} else {
			now = step.Name
		}
	}
	return percent(done, total), fmt.Sprintf("%d/%d", done, total), now, append(lines, body("Why it stopped", "crimson", run.StringProp("error"))...)
}

// waiting counts what is handed in to a queue and not out yet.
func (x *reader) waiting(queue string) (n int, lines []board.Line) {
	for rec := range x.snap.Records("queue_entry") {
		state := rec.StringProp("state")
		if rec.StringProp("queueId") != queue || !domain.EntryWaits(state) && state != "taken" && state != "waits_for_you" {
			continue
		}
		if n++; n == 1 {
			lines = append(lines, board.Line{Text: "In the queue", Tone: "sky", Head: true})
		}
		glyph, tone := look(state)
		lines = append(lines, board.Line{Text: glyph + " " + rec.Title(), Tone: tone})
	}
	return n, lines
}

// capturedExts are files that were seen in a pane and that nobody reads as a document. What counts
// as code comes from the domain.
var capturedExts = []string{".json", ".jsonl", ".ndjson", ".yaml", ".yml", ".toml", ".log", ".out", ".lock", ".db", ".zip", ".gz", ".tar",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".mp4", ".mov", ".mp3", ".wav"}

// capturedFolders hold what programs write or run.
var capturedFolders = []string{"/runs/", "/attachments/", "/tmp/", "/tool-results/", "/bin/"}

// capturedFile reports whether a document is only a file that was seen: code, a program, an
// attachment, or the output of a run.
func capturedFile(rec domain.Record) bool {
	path := strings.ToLower(strings.TrimSpace(rec.StringProp("path")))
	name := cmp.Or(path, strings.ToLower(strings.TrimSpace(rec.Title())))
	return domain.ShouldFileAsCodeFile(rec) || domain.IsCodeFilePath(rec.StringProp("path")) || domain.IsCodeFilePath(name) ||
		slices.Contains(capturedExts, filepath.Ext(name)) ||
		slices.ContainsFunc(capturedFolders, func(folder string) bool { return strings.Contains(path, folder) })
}

// links are links, pull requests and pages together, and the documents if the owner wants them.
// There can be many thousand documents, so they are not even asked for otherwise.
func (x *reader) links() list {
	l := list{id: board.Links, title: "Links", tone: "gold", newKind: "link", add: "+ New link", empty: "No link was saved yet",
		chips: []board.Filter{{ID: board.Unread, Label: "Unread"}, {ID: board.PRs, Label: "PRs"}, {ID: board.Docs, Label: "Docs"}, {ID: board.Pinned, Label: "Pinned"}}}
	kinds := []string{"link", "pr", "page"}
	if x.snap.Flag(domain.DashboardLinksDocumentsSetting, false) {
		kinds = append(kinds, "document")
	}
	for _, kind := range kinds {
		for rec := range x.snap.Records(kind) {
			if rec.BoolProp("archived") || kind == "document" && capturedFile(rec) || !x.found(rec.Title(), rec.StringProp("url"), rec.StringProp("repo")) {
				continue
			}
			e := entry{rec: rec, at: rec.UpdatedAt, rank: 1, status: kind, unread: rec.BoolProp("unread") || rec.StringProp("reviewStatus") == "unreviewed"}
			switch kind {
			case "pr":
				changed := domain.PullTime(rec, "changedAt")
				e.unread, e.in = !changed.IsZero() && changed.After(domain.PullTime(rec, "seenAt")), append(e.in, board.PRs)
			case "document", "page":
				e.in = append(e.in, board.Docs)
			}
			if e.unread {
				e.in = append(e.in, board.Unread)
			}
			if rec.BoolProp("pinned") {
				e.rank, e.in = 0, append(e.in, board.Pinned)
			}
			l.put(e)
		}
	}
	l.drawnBy(func(e entry) board.Row {
		row := board.Row{Record: e.rec, Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, Share: -1, Detail: e.rec.StringProp("url")}
		row.Glyph, row.Tone = x.snap.Style(e.rec.Kind)
		if where := cmp.Or(e.rec.StringProp("repo"), e.rec.StringProp("domain")); where != "" {
			row.Pills = []board.Pill{{Text: domain.OthersText(where), Tone: "sky"}}
		}
		if e.rec.Kind == "pr" {
			row.Status = cmp.Or(e.rec.StringProp("status"), "open")
		}
		row.Body = append(body("Address", "sky", row.Detail), body("Text", "muted", cmp.Or(e.rec.StringProp("body"), e.rec.StringProp("description")))...)
		return row
	})
	return l
}

// helpers are the AI calls that the app makes by itself. They are no records.
func helpers(calls []domain.AICall, failed string) list {
	l := list{id: board.Helpers, title: "Helpers", tone: "slate", empty: cmp.Or(failed, "No helper has run yet"),
		chips: []board.Filter{{ID: board.Running, Label: "Running"}, {ID: board.Failed, Label: "Failed"}}}
	for _, call := range calls {
		e := entry{call: &call, at: call.StartedAt, rank: 1, status: call.State}
		switch call.State {
		case domain.AIRunning:
			e.rank, e.in = 0, []string{board.Running}
		case domain.AIFailed, domain.AIUnfinished:
			e.in = []string{board.Failed}
		}
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		row := board.Row{Call: e.call.ID, Title: e.call.Title(), Status: e.status, Detail: e.call.About, Since: e.at, Share: -1, Done: e.rank == 1}
		row.Glyph, row.Tone = look(e.status)
		if e.call.Model != "" {
			row.Pills = []board.Pill{{Text: e.call.Model, Tone: "violet"}}
		}
		row.Body = append(body("What for", "violet", e.call.About), body("Result", "teal", e.call.Result)...)
		row.Body = append(row.Body, body("Error", "crimson", e.call.Error)...)
		if e.call.EndedAt.After(e.call.StartedAt) {
			row.Body = append(row.Body, board.Line{Text: "Took " + e.call.EndedAt.Sub(e.call.StartedAt).Round(time.Second).String(), Tone: "muted"})
		}
		return row
	})
	return l
}

// noise is what other people want from the owner. Their words are shown as text only.
func (x *reader) noise() list {
	l := list{id: board.Noise, title: domain.NoiseTitle, tone: "rose", newKind: "task", empty: "Nobody wants anything from you",
		chips: []board.Filter{{ID: board.NeedsYou, Label: "Needs you"}, {ID: board.New, Label: "New"}}}
	for _, want := range domain.PullWants(slices.Collect(x.snap.Records("pr")), x.sizes(), x.now) {
		rec, ok := x.snap.Record(want.Opens)
		if !ok || want.Away != "" || !x.found(want.What, want.Who, want.Where, want.Wants) {
			continue
		}
		e := entry{rec: rec, want: &want, at: want.Since, rank: 1, unread: want.New}
		if want.Group == domain.WantNeedsYou {
			e.rank, e.in = 0, append(e.in, board.NeedsYou)
		}
		if want.New {
			e.in = append(e.in, board.New)
		}
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		w := e.want
		row := board.Row{Record: e.rec, Title: w.What, Status: w.Wants, Tone: w.Tone, Glyph: w.Mark, Detail: w.Who + " · " + w.Where,
			Since: w.Since, Unread: w.New, Share: -1, Pills: []board.Pill{{Text: w.Wants, Tone: w.Tone}}}
		row.Body = append(body("Who", "rose", strings.TrimSpace(w.Who+"  "+w.Where)), body("Wants", "rose", w.Wants)...)
		row.Body = append(row.Body, body("Why it is here", "muted", w.Reason)...)
		return row
	})
	return l
}

func (x *reader) sizes() [3]int {
	setting, _ := x.snap.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	return domain.PullSizes(setting.StringProp("value"))
}

// gauges are the figures at the top. They count the lists as the search leaves them, before any filter.
func (x *reader) gauges(lists []list, calls []domain.AICall) []board.Gauge {
	count := func(id, filter string) (n int) {
		for _, l := range lists {
			if l.is(id) {
				n += l.count(filter)
			}
		}
		return n
	}
	decisions := 0
	for rec := range x.snap.Records("decision") {
		if domain.NeedsAnswer(rec) {
			decisions++
		}
	}
	helpersNow := 0
	for _, c := range calls {
		if c.State == domain.AIRunning {
			helpersNow++
		}
	}
	figure := func(n int) string { return fmt.Sprint(n) }
	needs := count(board.Panes, board.NeedsYou)
	news := count(board.Agents, board.Unread) + count(board.Questions, board.Unread)
	waits, work := board.Agents, "agents at work"
	hasAgentTasks := slices.ContainsFunc(lists, func(l list) bool { return l.is(board.Agents) && l.makes("agent_task") })
	if hasAgentTasks {
		waits, work = board.Panes, "agent tasks open" // the box has requests then, and not panes
	}
	needYou := needs + decisions
	needDetail := fmt.Sprintf("%d agents · %d decisions", needs, decisions)
	if hasAgentTasks && x.flag(domain.DashboardNeedsYouIncludeAgentTasksSetting, true) {
		agentTaskNeeds := count(board.Agents, board.NeedsYou)
		needYou = needs + agentTaskNeeds + decisions
		needDetail = fmt.Sprintf("%d panes · %d tasks · %d decisions", needs, agentTaskNeeds, decisions)
		if needs == 0 && agentTaskNeeds > 0 {
			waits = board.Agents
		}
	}
	return []board.Gauge{
		{Figure: figure(needYou), Label: "need you", Detail: needDetail, Tone: toneOf(needYou, "gold"), Share: -1, Section: waits, Filter: board.NeedsYou},
		{Figure: figure(count(board.Agents, board.Running)), Label: work, Detail: fmt.Sprintf("in %d panes", len(x.live)), Tone: toneOf(count(board.Agents, board.Running), "cyan"), Share: -1, Section: board.Agents, Filter: board.Running},
		{Figure: figure(news), Label: "unread", Detail: fmt.Sprintf("%d agents · %d questions", count(board.Agents, board.Unread), count(board.Questions, board.Unread)), Tone: toneOf(news, "gold"), Share: -1, Section: board.Agents, Filter: board.Unread},
		x.releaseGauge(count(board.Flows, board.Active)),
		{Figure: figure(helpersNow), Label: "helpers", Detail: fmt.Sprintf("%d calls seen", len(calls)), Tone: toneOf(helpersNow, "violet"), Share: -1, Section: board.Helpers, Filter: board.All},
		{Figure: figure(x.openTasks), Label: "open tasks", Detail: fmt.Sprintf("%d questions wait", count(board.Questions, board.All)-count(board.Questions, board.Answered)), Tone: "emerald", Share: -1, Section: board.Tasks, Filter: board.Open},
	}
}

func toneOf(n int, tone string) string {
	if n == 0 {
		return "slate"
	}
	return tone
}

// releaseGauge says how far the release is, or how many branches wait for one.
func (x *reader) releaseGauge(active int) board.Gauge {
	g := board.Gauge{Figure: fmt.Sprint(active), Label: "flows at work", Tone: toneOf(active, "amber"), Share: -1, Section: board.Flows, Filter: board.Active}
	for queue := range x.snap.Records("queue") {
		if queue.StringProp("queueKind") != "pipeline" || queue.BoolProp("archived") {
			continue
		}
		waiting, _ := x.waiting(queue.ID)
		if run, ok := x.releaseRun(queue); ok {
			share, count, step, _ := x.runProgress(run)
			_, tone := look(run.StringProp("status"))
			g.Figure, g.Label, g.Detail, g.Share, g.Tone = fmt.Sprintf("%d%%", max(0, share)), "release "+count, cmp.Or(step, "starting"), max(0, share), tone
			return g
		}
		if queue.BoolProp("held") {
			g.Detail, g.Tone = "the release queue is held", "gold"
		} else if g.Detail == "" {
			g.Detail = fmt.Sprintf("%d wait for a release", waiting)
		}
	}
	return g
}
