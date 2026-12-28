package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// SummaryPromptDirective is appended to every prompt that generates summary or status-update
// content so outputs minimize cognitive load and stay scannable.
const SummaryPromptDirective = `Format this summary to minimize cognitive load and maximize scannability:
- Start with a short top-level outline (1-3 concise bullets).
- Use short bullet items, sub-bullets, and clear headings — NO large paragraphs.
- Put detailed sections below the outline.
- Include explicit links/refs to source panes, turns, documents, shared links, PRs, and running services for full context.`

// WrapSummaryPrompt ensures any summary-generating prompt carries the low-cognitive-load directive.
func WrapSummaryPrompt(prompt string) string {
	p := strings.TrimSpace(prompt)
	if strings.Contains(p, "minimize cognitive load") {
		return p
	}
	if p == "" {
		return SummaryPromptDirective
	}
	return p + "\n\n" + SummaryPromptDirective
}

// SummaryLink is a typed source reference attached to a SummarySubject.
type SummaryLink struct {
	Kind, ID, Ref, Label, URL string
	Unread                    *bool
}

// SummarySection is one titled bullet list inside a SummarySubject's evidence or context notes.
type SummarySection struct {
	Heading string
	Lines   []string
}

// SummaryHeading captures the identity, title, outline, and metadata of what is summarized.
type SummaryHeading struct {
	Ref                                       Ref
	Title, SubjectTitle, Status, SectionTitle string
	Outline, Meta                             []string
}

// SummaryProgress captures scope progress counts and turn coverage.
type SummaryProgress struct {
	Summary                           string
	TurnIDs                           []string
	DocCount, LinkCount, ServiceCount int
}

// SummaryEvidence captures structured report sections, source links, and extra agent context notes.
type SummaryEvidence struct {
	Sections     []SummarySection
	Links        []SummaryLink
	ContextNotes []SummarySection
}

// SummaryOpen captures open blockers and next steps waiting on the user or agents.
type SummaryOpen struct {
	Blockers, NextSteps []string
}

// SummarySubject is ONE pure immutable value object representing any summarizable scope
// (turn, pane, task, lane, project, or record). Model once, ask many: Report() projects
// PaneSummaryOutput and Context() projects bounded LLM context through one shared pipeline.
type SummarySubject struct {
	heading  SummaryHeading
	progress SummaryProgress
	evidence SummaryEvidence
	open     SummaryOpen
}

// NewSummarySubject constructs a pure SummarySubject value object from its four facets.
func NewSummarySubject(h SummaryHeading, p SummaryProgress, e SummaryEvidence, o SummaryOpen) SummarySubject {
	return SummarySubject{heading: h, progress: p, evidence: e, open: o}
}

func (s SummarySubject) Heading() SummaryHeading   { return s.heading }
func (s SummarySubject) Progress() SummaryProgress { return s.progress }
func (s SummarySubject) Evidence() SummaryEvidence { return s.evidence }
func (s SummarySubject) Open() SummaryOpen         { return s.open }

// Report projects the SummarySubject into a deterministic low-cognitive-load PaneSummaryOutput.
func (s SummarySubject) Report() PaneSummaryOutput {
	var b strings.Builder
	writeSec := func(heading string, lines []string, bullet bool) {
		if len(lines) == 0 {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("## " + heading + "\n")
		for _, line := range lines {
			if bullet {
				b.WriteString("- ")
			}
			b.WriteString(line + "\n")
		}
	}
	writeSec("Outline", s.heading.Outline, false)
	if s.heading.SectionTitle != "" {
		writeSec(s.heading.SectionTitle, s.heading.Meta, false)
	}
	writeSec("Blockers", s.open.Blockers, true)
	writeSec("Next Steps", s.open.NextSteps, true)
	for _, sec := range s.evidence.Sections {
		writeSec(sec.Heading, sec.Lines, false)
	}
	links := make([]map[string]any, 0, len(s.evidence.Links))
	for _, lk := range s.evidence.Links {
		entry := map[string]any{"kind": lk.Kind, "id": lk.ID, "ref": lk.Ref, "label": lk.Label}
		if lk.URL != "" {
			entry["url"] = lk.URL
		}
		if lk.Unread != nil {
			entry["unread"] = *lk.Unread
		}
		links = append(links, entry)
	}
	return PaneSummaryOutput{
		Title: s.heading.Title, Outline: strings.Join(s.heading.Outline, "\n"),
		Body: strings.TrimSpace(b.String()), TurnIDs: slices.Clone(s.progress.TurnIDs),
		DocCount: s.progress.DocCount, LinkCount: s.progress.LinkCount,
		ServiceCount: s.progress.ServiceCount, Links: links,
	}
}

// Context projects a bounded (<= 4000 rune) text context block for headless LLM summarization.
func (s SummarySubject) Context() string {
	var b strings.Builder
	b.WriteString(s.Report().Body)
	for _, note := range s.evidence.ContextNotes {
		if len(note.Lines) > 0 {
			b.WriteString("\n\n## " + note.Heading + "\n" + strings.Join(note.Lines, "\n"))
		}
	}
	return trimLine(b.String(), 4000)
}

// PaneSummaryInput gathers all domain records needed to build a single pane summary report.
type PaneSummaryInput struct {
	Pane                                     Record
	Turns, Documents, Links, RunningServices []Record
	TaskTitle, ProjectTitle                  string
}

// PaneSummaryOutput is the pure projected summary report content.
type PaneSummaryOutput struct {
	Title, Outline, Body              string
	TurnIDs                           []string
	DocCount, LinkCount, ServiceCount int
	Links                             []map[string]any
}

// TurnSummaryInput gathers domain records for a single turn-scope summary.
type TurnSummaryInput struct {
	Turn                               Record
	PaneTitle, TaskTitle, ProjectTitle string
}

// TaskSummaryInput gathers domain records for a task-scope summary.
type TaskSummaryInput struct {
	Task                                                                 Record
	Subtasks, Panes, Turns, Questions, Documents, Links, RunningServices []Record
	ProjectTitle                                                         string
}

// ProjectSummaryInput gathers domain records for a project-scope summary.
type ProjectSummaryInput struct {
	Project                                                Record
	Tasks, Panes, Turns, Documents, Links, RunningServices []Record
}

// LaneSummaryInput gathers domain records for a lane-scope summary.
type LaneSummaryInput struct {
	Lane                                                               Record
	ChildLanes, Tasks, Panes, Turns, Documents, Links, RunningServices []Record
	ProjectTitle                                                       string
}

func recordSummaryLink(r Record, label string, withURL bool) SummaryLink {
	lk := SummaryLink{Kind: r.Kind, ID: r.ID, Ref: r.Ref().String(), Label: cmp.Or(label, r.Title())}
	if withURL {
		lk.URL = r.StringProp("url")
	}
	return lk
}

func appendSummaryLinks(dst []SummaryLink, recs []Record, maxTotal int, withURL bool) []SummaryLink {
	for _, r := range recs {
		if maxTotal > 0 && len(dst) >= maxTotal {
			break
		}
		dst = append(dst, recordSummaryLink(r, r.Title(), withURL))
	}
	return dst
}

func turnIDsOf(turns []Record) []string {
	if len(turns) == 0 {
		return nil
	}
	out := make([]string, len(turns))
	for i, t := range turns {
		out[i] = t.ID
	}
	return out
}

func sortTurnsNewest(turns []Record) []Record {
	out := slices.Clone(turns)
	slices.SortStableFunc(out, func(a, b Record) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func servicesSection(svcs []Record, verbose bool) SummarySection {
	if len(svcs) == 0 {
		return SummarySection{}
	}
	lines := make([]string, 0, len(svcs)*2)
	for _, svc := range svcs {
		url := cmp.Or(svc.StringProp("url"), svc.StringProp("command"), svc.Title())
		if !verbose {
			lines = append(lines, fmt.Sprintf("- **%s** — %s (`service:%s`)", svc.Title(), url, svc.ID))
			continue
		}
		meta := svc.StringProp("status")
		if port := svc.IntProp("port"); port > 0 {
			meta += fmt.Sprintf(" :%d", port)
		}
		if pid := svc.IntProp("pid"); pid > 0 {
			meta += fmt.Sprintf(" pid=%d", pid)
		}
		lines = append(lines,
			fmt.Sprintf("- **%s** — %s (`service:%s`, %s)", svc.Title(), url, svc.ID, strings.TrimSpace(meta)),
			"  - Server is running; open URL or stop / ask agent to stop.",
		)
	}
	return SummarySection{Heading: fmt.Sprintf("Running Services (%d)", len(svcs)), Lines: lines}
}

func refsSection(heading string, recs []Record, limit int, statusOf func(Record) string) SummarySection {
	if len(recs) == 0 {
		return SummarySection{}
	}
	lines := make([]string, 0, len(recs))
	for i, r := range recs {
		if limit > 0 && i >= limit {
			lines = append(lines, fmt.Sprintf("- ...and %d more %s(s)", len(recs)-i, r.Kind))
			break
		}
		lines = append(lines, fmt.Sprintf("- [%s] **%s** (`%s`)", statusOf(r), trimLine(r.Title(), 72), r.Ref().String()))
	}
	return SummarySection{Heading: heading, Lines: lines}
}

func nonEmptySections(candidates ...SummarySection) (out []SummarySection) {
	for _, sec := range candidates {
		if len(sec.Lines) > 0 {
			out = append(out, sec)
		}
	}
	return out
}

func othersLine(others int) string {
	if others == 0 {
		return ""
	}
	return fmt.Sprintf("- %d more turn(s) without an answer from the agent", others)
}

// PaneSessionInfo resolves sessionId and transcriptPath from pane or its newest turn.
func PaneSessionInfo(pane Record, turns []Record) (sid, path string) {
	sid, path = strings.TrimSpace(pane.StringProp("sessionId")), strings.TrimSpace(pane.StringProp("transcriptPath"))
	for _, tr := range sortTurnsNewest(turns) {
		if sid != "" && path != "" {
			return sid, path
		}
		sid, path = cmp.Or(sid, strings.TrimSpace(tr.StringProp("sessionId"))), cmp.Or(path, strings.TrimSpace(tr.StringProp("transcriptPath")))
	}
	return sid, path
}

// SummarySubjectForPane models a pane and its recent turns/services/artifacts as a pure SummarySubject.
func SummarySubjectForPane(in PaneSummaryInput) SummarySubject {
	turns := sortTurnsNewest(in.Turns)
	paneTitle, paneStatus := cmp.Or(in.Pane.Title(), in.Pane.ID), cmp.Or(in.Pane.StringProp("runStatus"), in.Pane.StringProp("status"), "idle")
	telling, others := tellingTurns(turns)

	links := []SummaryLink{{Kind: "pane", ID: in.Pane.ID, Ref: "pane:" + in.Pane.ID, Label: paneTitle}}
	var outline []string
	for _, t := range telling {
		headline, unread := turnSays(t)[0], t.BoolProp("unread")
		links = append(links, SummaryLink{Kind: "turn", ID: t.ID, Ref: "turn:" + t.ID, Label: trimLine(headline, 72), Unread: &unread})
		if len(outline) < 3 {
			outline = append(outline, "- "+trimLine(headline, 84))
		}
	}
	if len(in.RunningServices) > 0 {
		svc := in.RunningServices[0]
		outline = append(outline, fmt.Sprintf("- Running service: %s (%d active)", cmp.Or(svc.StringProp("url"), svc.Title()), len(in.RunningServices)))
	}
	if len(outline) == 0 {
		outline = append(outline, fmt.Sprintf("- %s [%s]", paneTitle, strings.ToUpper(paneStatus)))
	}

	meta := []string{fmt.Sprintf("- **Pane:** %s (`pane:%s`) · **Status:** %s", paneTitle, in.Pane.ID, paneStatus)}
	if sid, tp := PaneSessionInfo(in.Pane, turns); sid != "" || tp != "" {
		meta = append(meta, fmt.Sprintf("- **Session:** %s · **Transcript:** %s", cmp.Or(sid, "—"), cmp.Or(tp, "—")))
	}
	if in.ProjectTitle != "" || in.TaskTitle != "" {
		meta = append(meta, fmt.Sprintf("- **Context:** Project=%s · Task=%s", cmp.Or(in.ProjectTitle, "Unassigned"), cmp.Or(in.TaskTitle, "Unassigned")))
	}
	meta = append(meta, fmt.Sprintf("- **Counts:** %d turn(s) · %d doc(s) · %d link(s) · %d running service(s)", len(turns), len(in.Documents), len(in.Links), len(in.RunningServices)))

	var turnLines, artifactLines []string
	for _, t := range telling {
		readBadge := "READ"
		if t.BoolProp("unread") {
			readBadge = "UNREAD"
		}
		prompt := trimLine(cmp.Or(firstMeaningfulLine(t.StringProp("prompt")), t.ID), 80)
		turnLines = append(turnLines, fmt.Sprintf("- [%s] **%s** (`turn:%s`, %s)", readBadge, prompt, t.ID, cmp.Or(t.StringProp("status"), "done")))
		for _, line := range turnSays(t) {
			if trimLine(line, 80) != prompt {
				turnLines = append(turnLines, "  - "+trimLine(line, 100))
			}
		}
	}
	if ol := othersLine(others); ol != "" {
		turnLines = append(turnLines, ol)
	}
	links = appendSummaryLinks(links, in.RunningServices, 0, true)
	for _, d := range in.Documents {
		artifactLines = append(artifactLines, fmt.Sprintf("- Doc: **%s** (`document:%s`) %s", d.Title(), d.ID, d.StringProp("path")))
		links = append(links, recordSummaryLink(d, d.Title(), false))
	}
	for _, l := range in.Links {
		artifactLines = append(artifactLines, fmt.Sprintf("- Link: **%s** (`link:%s`) %s", l.Title(), l.ID, l.StringProp("url")))
		links = append(links, recordSummaryLink(l, l.Title(), true))
	}
	sections := nonEmptySections(
		SummarySection{Heading: fmt.Sprintf("Turns (%d)", len(turns)), Lines: turnLines},
		servicesSection(in.RunningServices, true),
		SummarySection{Heading: "Documents & Shared Links", Lines: artifactLines},
	)

	title := paneTitle
	switch {
	case len(turns) > 1:
		title = fmt.Sprintf("%s (%d turns)", paneTitle, len(turns))
	case len(telling) == 1:
		title = fmt.Sprintf("%s · %s", paneTitle, trimLine(turnSays(telling[0])[0], 48))
	case len(in.RunningServices) > 0:
		title = fmt.Sprintf("%s · %d running svc", paneTitle, len(in.RunningServices))
	}
	return NewSummarySubject(
		SummaryHeading{Ref: in.Pane.Ref(), Title: title, SubjectTitle: paneTitle, Status: paneStatus, SectionTitle: "Activity Summary", Outline: outline, Meta: meta},
		SummaryProgress{TurnIDs: turnIDsOf(turns), DocCount: len(in.Documents), LinkCount: len(in.Links), ServiceCount: len(in.RunningServices)},
		SummaryEvidence{Sections: sections, Links: links}, SummaryOpen{},
	)
}

// SummarySubjectForRecord models any standalone record (PR, decision, document, link) as a SummarySubject.
func SummarySubjectForRecord(rec Record, projectTitle, taskTitle string) SummarySubject {
	st := cmp.Or(rec.StringProp("status"), rec.StringProp("checks"), "updated")
	meta := []string{fmt.Sprintf("- **Source:** `%s` · **Status:** %s", rec.Ref().String(), st)}
	if projectTitle != "" || taskTitle != "" {
		meta = append(meta, fmt.Sprintf("- **Context:** Project=%s · Task=%s", cmp.Or(projectTitle, "Unassigned"), cmp.Or(taskTitle, "Unassigned")))
	}
	if url := rec.StringProp("url"); url != "" {
		meta = append(meta, "- **URL:** "+url)
	}
	if body := firstMeaningfulLine(cmp.Or(rec.StringProp("summary"), rec.StringProp("body"), rec.StringProp("notes"))); body != "" {
		meta = append(meta, "- **Note:** "+trimLine(body, 110))
	}
	return NewSummarySubject(
		SummaryHeading{Ref: rec.Ref(), Title: fmt.Sprintf("%s: %s", strings.ToUpper(rec.Kind), rec.Title()), SubjectTitle: rec.Title(), Status: st, SectionTitle: "Details", Outline: []string{fmt.Sprintf("- %s [%s]", trimLine(rec.Title(), 80), st)}, Meta: meta},
		SummaryProgress{},
		SummaryEvidence{Links: []SummaryLink{recordSummaryLink(rec, rec.Title(), true)}},
		SummaryOpen{},
	)
}

// SummarySubjectForTurn models one conversation turn as a pure SummarySubject.
func SummarySubjectForTurn(in TurnSummaryInput) SummarySubject {
	sum := BuildTurnSummary(in.Turn)
	headline := cmp.Or(firstMeaningfulLine(sum), firstMeaningfulLine(in.Turn.StringProp("prompt")), in.Turn.Title(), in.Turn.ID)
	st := cmp.Or(in.Turn.StringProp("status"), "done")
	var outline, sumLines []string
	for _, line := range meaningfulLines(sum) {
		sumLines = append(sumLines, "- "+line)
		if len(outline) < 3 {
			outline = append(outline, "- "+trimLine(line, 90))
		}
	}
	if len(outline) == 0 {
		outline = []string{fmt.Sprintf("- %s [%s]", trimLine(headline, 84), st)}
	}
	meta := []string{fmt.Sprintf("- **Turn:** `%s` · **Status:** %s", in.Turn.Ref().String(), st)}
	if in.PaneTitle != "" || in.TaskTitle != "" || in.ProjectTitle != "" {
		meta = append(meta, fmt.Sprintf("- **Context:** Project=%s · Task=%s · Pane=%s", cmp.Or(in.ProjectTitle, "Unassigned"), cmp.Or(in.TaskTitle, "Unassigned"), cmp.Or(in.PaneTitle, "None")))
	}
	if p := firstMeaningfulLine(in.Turn.StringProp("prompt")); p != "" {
		meta = append(meta, "- **Prompt:** "+trimLine(p, 120))
	}
	return NewSummarySubject(
		SummaryHeading{Ref: in.Turn.Ref(), Title: trimLine(headline, 80), SubjectTitle: headline, Status: st, SectionTitle: "Turn Details", Outline: outline, Meta: meta},
		SummaryProgress{Summary: sum, TurnIDs: []string{in.Turn.ID}},
		SummaryEvidence{Sections: nonEmptySections(SummarySection{Heading: "Summary", Lines: sumLines}), Links: []SummaryLink{recordSummaryLink(in.Turn, trimLine(headline, 72), false)}},
		SummaryOpen{},
	)
}

// SummarySubjectForTask models a task, its subtasks, panes, turns, blockers, and next steps as a SummarySubject.
func SummarySubjectForTask(in TaskSummaryInput) SummarySubject {
	prog := BuildTodayTaskProgress(in.Task, in.Panes, in.Turns, in.Questions, in.RunningServices)
	doneSubs := len(filterRecords(in.Subtasks, func(sub Record) bool { return strings.EqualFold(sub.StringProp("status"), "done") }))
	outline := []string{fmt.Sprintf("- %s [%s]", trimLine(in.Task.Title(), 72), prog.Health), "- " + trimLine(prog.StatusLine, 84)}
	if len(in.Subtasks) > 0 {
		outline = append(outline, fmt.Sprintf("- Subtasks: %d/%d done · %d pane(s) · %d turn(s)", doneSubs, len(in.Subtasks), len(in.Panes), len(in.Turns)))
	}
	meta := []string{fmt.Sprintf("- **Task:** %s (`task:%s`) · **Status:** %s", in.Task.Title(), in.Task.ID, cmp.Or(in.Task.StringProp("status"), "todo"))}
	if in.ProjectTitle != "" {
		meta = append(meta, "- **Project:** "+in.ProjectTitle)
	}
	meta = append(meta, fmt.Sprintf("- **Progress:** %s (%d/%d subtasks done)", prog.StatusLine, doneSubs, len(in.Subtasks)))

	links := appendSummaryLinks(appendSummaryLinks([]SummaryLink{recordSummaryLink(in.Task, in.Task.Title(), false)}, in.Panes, 0, false), in.RunningServices, 0, true)
	var notes []SummarySection
	if txt := strings.TrimSpace(cmp.Or(in.Task.StringProp("body"), in.Task.StringProp("notes"))); txt != "" {
		notes = append(notes, SummarySection{Heading: "Task Notes", Lines: []string{trimLine(txt, 1000)}})
	}
	if telling, _ := tellingTurns(in.Turns); len(telling) > 0 {
		var lines []string
		for i, tr := range telling {
			if i >= 6 {
				break
			}
			lines = append(lines, fmt.Sprintf("- %s [%s]: %s", tr.ID, cmp.Or(tr.StringProp("status"), "done"), trimLine(turnSays(tr)[0], 120)))
		}
		notes = append(notes, SummarySection{Heading: "Recent Turns", Lines: lines})
	}
	return NewSummarySubject(
		SummaryHeading{Ref: in.Task.Ref(), Title: fmt.Sprintf("Task: %s", trimLine(in.Task.Title(), 68)), SubjectTitle: in.Task.Title(), Status: prog.Health, SectionTitle: "Task Summary", Outline: outline, Meta: meta},
		SummaryProgress{Summary: prog.StatusLine, TurnIDs: turnIDsOf(in.Turns), DocCount: len(in.Documents), LinkCount: len(in.Links), ServiceCount: len(in.RunningServices)},
		SummaryEvidence{Links: links, ContextNotes: notes},
		SummaryOpen{Blockers: prog.BlockedOn, NextSteps: prog.UserActions},
	)
}

// SummarySubjectForProject models a project roll-up as a pure SummarySubject.
func SummarySubjectForProject(in ProjectSummaryInput) SummarySubject {
	doneTasks, activeTasks, blockedTasks := 0, 0, 0
	for _, tk := range in.Tasks {
		switch strings.ToLower(strings.TrimSpace(tk.StringProp("status"))) {
		case "done":
			doneTasks++
		case "blocked":
			blockedTasks++
		default:
			activeTasks++
		}
	}
	outline := []string{
		fmt.Sprintf("- %s: %d/%d tasks done (%d active, %d blocked)", trimLine(in.Project.Title(), 52), doneTasks, len(in.Tasks), activeTasks, blockedTasks),
		fmt.Sprintf("- Activity: %d pane(s) · %d turn(s) · %d running service(s)", len(in.Panes), len(in.Turns), len(in.RunningServices)),
	}
	meta := []string{
		fmt.Sprintf("- **Project:** %s (`project:%s`) · **Status:** %s", in.Project.Title(), in.Project.ID, cmp.Or(in.Project.StringProp("status"), "active")),
		fmt.Sprintf("- **Tasks:** %d total (%d done · %d active · %d blocked)", len(in.Tasks), doneTasks, activeTasks, blockedTasks),
	}
	sections := nonEmptySections(
		refsSection("Tasks", in.Tasks, 10, func(r Record) string { return cmp.Or(r.StringProp("status"), "todo") }),
		servicesSection(in.RunningServices, false),
	)
	var notes []SummarySection
	if desc := strings.TrimSpace(in.Project.StringProp("description")); desc != "" {
		notes = append(notes, SummarySection{Heading: "Description", Lines: []string{trimLine(desc, 800)}})
	}
	return NewSummarySubject(
		SummaryHeading{Ref: in.Project.Ref(), Title: fmt.Sprintf("Project: %s", trimLine(in.Project.Title(), 68)), SubjectTitle: in.Project.Title(), Status: cmp.Or(in.Project.StringProp("status"), "active"), SectionTitle: "Project Roll-up", Outline: outline, Meta: meta},
		SummaryProgress{TurnIDs: turnIDsOf(in.Turns), DocCount: len(in.Documents), LinkCount: len(in.Links), ServiceCount: len(in.RunningServices)},
		SummaryEvidence{Sections: sections, Links: appendSummaryLinks([]SummaryLink{recordSummaryLink(in.Project, in.Project.Title(), false)}, in.Tasks, 12, false), ContextNotes: notes},
		SummaryOpen{},
	)
}

// SummarySubjectForLane models a workstream lane and its child lanes/tasks/panes/turns as a SummarySubject.
func SummarySubjectForLane(in LaneSummaryInput) SummarySubject {
	laneStatus := cmp.Or(LaneStatus(in.Lane), "planned")
	wave, branch, laneSum := strings.TrimSpace(in.Lane.StringProp("wave")), strings.TrimSpace(in.Lane.StringProp("branch")), strings.TrimSpace(in.Lane.StringProp("summary"))
	doneChildren := len(filterRecords(in.ChildLanes, func(ch Record) bool { return LaneStateOf(ch).WorkDone() }))
	headerLine := fmt.Sprintf("- %s [%s]", trimLine(in.Lane.Title(), 68), laneStatus)
	if wave != "" {
		headerLine += fmt.Sprintf(" (wave %s)", wave)
	}
	outline := []string{headerLine}
	if sumLine := firstMeaningfulLine(laneSum); sumLine != "" {
		outline = append(outline, "- "+trimLine(sumLine, 84))
	}
	if len(in.ChildLanes) > 0 {
		outline = append(outline, fmt.Sprintf("- Child lanes: %d/%d done · %d task(s) · %d pane(s) · %d turn(s)", doneChildren, len(in.ChildLanes), len(in.Tasks), len(in.Panes), len(in.Turns)))
	} else {
		outline = append(outline, fmt.Sprintf("- %d task(s) · %d pane(s) · %d turn(s)", len(in.Tasks), len(in.Panes), len(in.Turns)))
	}

	meta := []string{fmt.Sprintf("- **Lane:** %s (`lane:%s`) · **Status:** %s", in.Lane.Title(), in.Lane.ID, laneStatus)}
	for _, kv := range [][2]string{{"Wave", wave}, {"Branch", branch}, {"Project", in.ProjectTitle}, {"Summary", trimLine(firstMeaningfulLine(laneSum), 120)}} {
		if kv[1] != "" {
			if kv[0] == "Branch" {
				meta = append(meta, "- **Branch:** `"+kv[1]+"`")
			} else {
				meta = append(meta, "- **"+kv[0]+":** "+kv[1])
			}
		}
	}

	var turnLines []string
	if len(in.Turns) > 0 {
		telling, others := tellingTurns(in.Turns)
		if ol := othersLine(others); ol != "" {
			turnLines = append(turnLines, ol)
		}
		for i, tr := range telling {
			if i >= 8 {
				turnLines = append(turnLines, fmt.Sprintf("- ...and %d more turn(s)", len(telling)-i))
				break
			}
			turnLines = append(turnLines, fmt.Sprintf("- [%s] %s (`turn:%s`)", cmp.Or(tr.StringProp("status"), "done"), trimLine(turnSays(tr)[0], 96), tr.ID))
		}
	}
	sections := nonEmptySections(
		refsSection(fmt.Sprintf("Child Lanes (%d/%d done)", doneChildren, len(in.ChildLanes)), in.ChildLanes, 0, func(r Record) string { return cmp.Or(LaneStatus(r), "planned") }),
		refsSection(fmt.Sprintf("Linked Tasks (%d)", len(in.Tasks)), in.Tasks, 0, func(r Record) string { return cmp.Or(r.StringProp("status"), "todo") }),
		refsSection(fmt.Sprintf("Linked Panes (%d)", len(in.Panes)), in.Panes, 0, func(r Record) string { return cmp.Or(r.StringProp("runStatus"), r.StringProp("status"), "idle") }),
		SummarySection{Heading: fmt.Sprintf("Recent Turns (%d)", len(in.Turns)), Lines: turnLines},
		servicesSection(in.RunningServices, false),
	)
	links := []SummaryLink{recordSummaryLink(in.Lane, in.Lane.Title(), false)}
	links = appendSummaryLinks(links, in.ChildLanes, 16, false)
	links = appendSummaryLinks(links, in.Tasks, 0, false)
	links = appendSummaryLinks(links, in.Panes, 0, false)
	links = appendSummaryLinks(links, in.RunningServices, 0, true)
	var notes []SummarySection
	if laneSum != "" {
		notes = append(notes, SummarySection{Heading: "Lane Notes", Lines: []string{trimLine(laneSum, 1000)}})
	}
	return NewSummarySubject(
		SummaryHeading{Ref: in.Lane.Ref(), Title: fmt.Sprintf("Lane: %s", trimLine(in.Lane.Title(), 68)), SubjectTitle: in.Lane.Title(), Status: laneStatus, SectionTitle: "Lane Summary", Outline: outline, Meta: meta},
		SummaryProgress{Summary: laneSum, TurnIDs: turnIDsOf(in.Turns), DocCount: len(in.Documents), LinkCount: len(in.Links), ServiceCount: len(in.RunningServices)},
		SummaryEvidence{Sections: sections, Links: links, ContextNotes: notes},
		SummaryOpen{},
	)
}

func BuildPaneSummaryReport(in PaneSummaryInput) PaneSummaryOutput {
	return SummarySubjectForPane(in).Report()
}
func BuildRecordSummaryReport(r Record, p, t string) PaneSummaryOutput {
	return SummarySubjectForRecord(r, p, t).Report()
}
func BuildTurnSummaryReport(in TurnSummaryInput) PaneSummaryOutput {
	return SummarySubjectForTurn(in).Report()
}
func BuildTaskSummaryReport(in TaskSummaryInput) PaneSummaryOutput {
	return SummarySubjectForTask(in).Report()
}
func BuildProjectSummaryReport(in ProjectSummaryInput) PaneSummaryOutput {
	return SummarySubjectForProject(in).Report()
}
func BuildLaneSummaryReport(in LaneSummaryInput) PaneSummaryOutput {
	return SummarySubjectForLane(in).Report()
}
func RenderPaneSummaryContext(in PaneSummaryInput) string { return SummarySubjectForPane(in).Context() }
func RenderTaskSummaryContext(in TaskSummaryInput) string { return SummarySubjectForTask(in).Context() }
func RenderProjectSummaryContext(in ProjectSummaryInput) string {
	return SummarySubjectForProject(in).Context()
}
func RenderLaneSummaryContext(in LaneSummaryInput) string { return SummarySubjectForLane(in).Context() }

// AgentActionItem describes what a single agent pane can do autonomously for a Today task.
type AgentActionItem struct {
	PaneID    string `json:"paneId"`
	AgentName string `json:"agentName"`
	Summary   string `json:"summary"`
}

// TodayTaskProgress is the short, task-focused Today progress update (distinct from full summary reports).
type TodayTaskProgress struct {
	Health            string            `json:"health"` // done, good, blocked, needs_you, in_progress
	StatusLine        string            `json:"statusLine"`
	BlockedOn         []string          `json:"blockedOn,omitempty"`
	UserActions       []string          `json:"userActions,omitempty"`
	AgentActions      []AgentActionItem `json:"agentActions,omitempty"`
	ChecklistMarkdown string            `json:"checklistMarkdown"`
}

// BuildTodayTaskProgress computes the concise Today progress update and detailed user checklist for one Today task.
func BuildTodayTaskProgress(task Record, panes, turns, questions, services []Record) TodayTaskProgress {
	st := strings.ToLower(strings.TrimSpace(task.StringProp("status")))
	var blocked, userActions []string
	var agentActions []AgentActionItem
	for _, q := range questions {
		if NeedsAnswer(q) {
			blocked = append(blocked, "Open decision: "+trimLine(q.Title(), 72))
			userActions = append(userActions, fmt.Sprintf("Answer question (%s): %s", q.ID, trimLine(q.Title(), 68)))
		}
	}
	activePanes := 0
	for _, p := range panes {
		switch strings.ToLower(cmp.Or(p.StringProp("runStatus"), p.StringProp("status"), "idle")) {
		case "needs_input":
			blocked = append(blocked, "Agent waiting on input: "+p.Title())
			userActions = append(userActions, fmt.Sprintf("Reply to %s (`pane:%s`) to unblock execution", p.Title(), p.ID))
		case "running", "working":
			activePanes++
			agentActions = append(agentActions, AgentActionItem{PaneID: p.ID, AgentName: p.Title(), Summary: "Currently running — monitor until turn completes"})
		case "idle":
			agentActions = append(agentActions, AgentActionItem{PaneID: p.ID, AgentName: p.Title(), Summary: "Idle — can continue next implementation or verification step when prompted"})
		case "failed":
			blocked = append(blocked, "Pane failed: "+p.Title())
			userActions = append(userActions, fmt.Sprintf("Inspect failure in %s (`pane:%s`) and re-prompt or fix", p.Title(), p.ID))
		}
	}
	if unread := len(filterRecords(turns, func(tr Record) bool { return tr.BoolProp("unread") })); unread > 0 {
		userActions = append(userActions, fmt.Sprintf("Review %d unread turn update(s) in Feed", unread))
	}
	for _, svc := range services {
		if svc.StringProp("status") == "running" {
			userActions = append(userActions, fmt.Sprintf("Verify or stop running service %s (%s)", svc.Title(), cmp.Or(svc.StringProp("url"), svc.Title())))
		}
	}

	health, statusLine := "good", "On track — ready for next step"
	switch {
	case st == "done":
		health, statusLine = "done", "Done — all set for today"
	case st == "blocked" || len(blocked) > 0:
		health, statusLine = "blocked", "Blocked — needs resolution"
		if len(blocked) > 0 {
			statusLine = "Blocked — " + blocked[0]
		}
	case st == "review":
		health, statusLine = "needs_you", "Ready for your review"
		userActions = append(userActions, "Review completed work and mark task done or request changes")
	case activePanes > 0:
		health, statusLine = "good", fmt.Sprintf("Good — %d agent(s) actively making progress", activePanes)
	case len(panes) == 0:
		health, statusLine = "needs_you", "No agent assigned yet"
		userActions = append(userActions, "Dispatch an agent (`a`) or start work on this task")
	}
	if len(userActions) == 0 && health != "done" {
		userActions = append(userActions, "Confirm acceptance criteria and mark task done when ready")
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# Today Checklist: %s\n\n- **Status:** %s (`%s`)\n- **Task:** `task:%s`\n", task.Title(), statusLine, health, task.ID)
	if len(blocked) > 0 {
		md.WriteString("\n## Blocked / Waiting On\n- " + strings.Join(blocked, "\n- ") + "\n")
	}
	md.WriteString("\n## Steps for You\n")
	if len(userActions) == 0 {
		md.WriteString("- [x] Nothing waiting on you right now.\n")
	} else {
		md.WriteString("- [ ] " + strings.Join(userActions, "\n- [ ] ") + "\n")
	}
	md.WriteString("\n## What Agents Can Do\n")
	if len(agentActions) == 0 {
		md.WriteString("- No active agent panes linked yet — press `a` on the task to dispatch one.\n")
	} else {
		for _, aa := range agentActions {
			fmt.Fprintf(&md, "- **%s** (`pane:%s`): %s\n", aa.AgentName, aa.PaneID, aa.Summary)
		}
	}
	if sec := servicesSection(filterRecords(services, func(s Record) bool { return s.StringProp("status") == "running" }), false); len(sec.Lines) > 0 {
		md.WriteString("\n## Running Services\n" + strings.Join(sec.Lines, "\n") + "\n")
	}
	return TodayTaskProgress{Health: health, StatusLine: statusLine, BlockedOn: blocked, UserActions: userActions, AgentActions: agentActions, ChecklistMarkdown: strings.TrimSpace(md.String())}
}

func filterRecords(recs []Record, keep func(Record) bool) (out []Record) {
	for _, r := range recs {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func filterOwnedArtifacts(owns func(Record) bool, turns, docs, links, svcs []Record) (t, d, l, running []Record) {
	return filterRecords(turns, owns), filterRecords(docs, owns), filterRecords(links, owns),
		filterRecords(svcs, func(r Record) bool { return strings.EqualFold(r.StringProp("status"), "running") && owns(r) })
}

// AssembleTaskSummaryInput filters flat store record lists into a TaskSummaryInput for one task.
func AssembleTaskSummaryInput(tk Record, projTitle string, allTasks, allPanes, allTurns, allQs, allDocs, allLinks, allSvcs []Record) TaskSummaryInput {
	in := TaskSummaryInput{Task: tk, ProjectTitle: projTitle, Subtasks: filterRecords(allTasks, func(r Record) bool { return r.StringProp("parentId") == tk.ID })}
	paneSet := map[string]bool{}
	for _, p := range allPanes {
		if p.StringProp("taskId") == tk.ID {
			in.Panes, paneSet[p.ID] = append(in.Panes, p), true
		}
	}
	owns := func(r Record) bool { return r.StringProp("taskId") == tk.ID || paneSet[r.StringProp("paneId")] }
	in.Questions = filterRecords(allQs, owns)
	in.Turns, in.Documents, in.Links, in.RunningServices = filterOwnedArtifacts(owns, allTurns, allDocs, allLinks, allSvcs)
	return in
}

// AssembleProjectSummaryInput filters flat store record lists into a ProjectSummaryInput for one project.
func AssembleProjectSummaryInput(proj Record, allTasks, allPanes, allTurns, allDocs, allLinks, allSvcs []Record) ProjectSummaryInput {
	in := ProjectSummaryInput{Project: proj}
	taskSet, paneSet := map[string]bool{}, map[string]bool{}
	for _, tk := range allTasks {
		if tk.StringProp("projectId") == proj.ID {
			in.Tasks, taskSet[tk.ID] = append(in.Tasks, tk), true
		}
	}
	for _, p := range allPanes {
		if p.StringProp("projectId") == proj.ID || taskSet[p.StringProp("taskId")] {
			in.Panes, paneSet[p.ID] = append(in.Panes, p), true
		}
	}
	owns := func(r Record) bool {
		return r.StringProp("projectId") == proj.ID || taskSet[r.StringProp("taskId")] || paneSet[r.StringProp("paneId")]
	}
	in.Turns, in.Documents, in.Links, in.RunningServices = filterOwnedArtifacts(owns, allTurns, allDocs, allLinks, allSvcs)
	return in
}

// AssemblePaneSummaryInput filters pane turns and services into PaneSummaryInput and reports
// whether there is no unread turn that it can tell about and no running service (empty == true).
func AssemblePaneSummaryInput(pane Record, taskTitle, projTitle string, allTurns, allDocs, allLinks, allSvcs []Record) (PaneSummaryInput, bool) {
	unreadTurns := filterRecords(allTurns, func(t Record) bool { return t.BoolProp("unread") })
	runningSvcs := filterRecords(allSvcs, func(s Record) bool { return strings.EqualFold(s.StringProp("status"), "running") })
	turns := unreadTurns
	if len(turns) == 0 {
		turns = allTurns
	}
	telling, _ := tellingTurns(unreadTurns)
	return PaneSummaryInput{Pane: pane, Turns: turns, Documents: allDocs, Links: allLinks, RunningServices: runningSvcs, TaskTitle: taskTitle, ProjectTitle: projTitle}, len(telling) == 0 && len(runningSvcs) == 0
}

// AssembleLaneSummaryInput filters flat store record lists into a LaneSummaryInput for one lane,
// delegating child-lane traversal to the canonical LaneForest.
func AssembleLaneSummaryInput(
	lane Record, projTitle string, linkedTaskIDs, linkedPaneIDs []string,
	allLanes, allTasks, allPanes, allTurns, allDocs, allLinks, allSvcs []Record,
) LaneSummaryInput {
	in := LaneSummaryInput{Lane: lane, ProjectTitle: projTitle, ChildLanes: BuildLaneForest(allLanes).Descendants(lane.ID)}
	laneSet, taskSet, paneSet := map[string]bool{lane.ID: true}, map[string]bool{}, map[string]bool{}
	addID := func(set map[string]bool, id string) {
		if id = strings.TrimSpace(id); id != "" {
			set[id] = true
		}
	}
	for _, r := range append([]Record{lane}, in.ChildLanes...) {
		laneSet[r.ID] = true
		addID(taskSet, r.StringProp("taskId"))
		addID(paneSet, r.StringProp("paneId"))
		addID(paneSet, r.StringProp("orchestratorPaneId"))
	}
	for _, id := range linkedTaskIDs {
		addID(taskSet, id)
	}
	for _, id := range linkedPaneIDs {
		addID(paneSet, id)
	}
	in.Tasks = filterRecords(allTasks, func(tk Record) bool { return taskSet[tk.ID] })
	for _, p := range allPanes {
		if paneSet[p.ID] || laneSet[p.StringProp("laneId")] || taskSet[p.StringProp("taskId")] {
			in.Panes, paneSet[p.ID] = append(in.Panes, p), true
		}
	}
	owns := func(r Record) bool {
		return laneSet[r.StringProp("laneId")] || paneSet[r.StringProp("paneId")] || taskSet[r.StringProp("taskId")]
	}
	in.Turns, in.Documents, in.Links, in.RunningServices = filterOwnedArtifacts(owns, allTurns, allDocs, allLinks, allSvcs)
	in.Turns = sortTurnsNewest(in.Turns)
	return in
}
