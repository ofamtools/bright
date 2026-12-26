package activity

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/view"
)

const artifactFetchLimit = 100

// category is the active timeline filter tab. The zero value shows all activity.
type category int

const (
	catAll category = iota
	catSummaries
	catTurns
	catRuns
	catSignals
	catCount
)

var categoryDefs = [catCount]struct {
	key   string
	label string
}{
	catAll:       {key: "all", label: "All"},
	catSummaries: {key: "summaries", label: "Summaries"},
	catTurns:     {key: "turns", label: "Turns"},
	catRuns:      {key: "runs", label: "Runs"},
	catSignals:   {key: "signals", label: "Signals"},
}

func (c category) key() string {
	if c < 0 || c >= catCount {
		return categoryDefs[catAll].key
	}
	return categoryDefs[c].key
}

func (c category) label() string {
	if c < 0 || c >= catCount {
		return categoryDefs[catAll].label
	}
	return categoryDefs[c].label
}

func wrapCategory(i int) category {
	n := int(catCount)
	return category((i%n + n) % n)
}

// entry is a single pure-value item in the chronological activity timeline.
type entry struct {
	rec         domain.Record
	cat         category
	at          time.Time
	status      string
	statusColor string
	summary     string
}

type metaRow struct {
	label string
	value string
	color string
}

type timeline struct {
	entries []entry
	counts  [catCount]int
	running int
	failed  int
}

func enabled(s page.Snapshot) bool {
	return s.Flag("ui.activity_page", true)
}

// collectTimeline aggregates activity records across cached and store-backed nouns,
// sorts newest-first, computes per-category counts after search, and filters by cat.
func collectTimeline(s page.Snapshot, cat category, query string) timeline {
	return collectTitled(s, cat, query, nil)
}

// collectTitled is collectTimeline whose search also looks in the title that a row shows
// (shown), where that is not the record's own: a report is titled by its turn. shown is
// asked only while a search is typed.
func collectTitled(s page.Snapshot, cat category, query string, shown func(domain.Record) string) timeline {
	if !enabled(s) {
		return timeline{}
	}

	seen := map[domain.Ref]bool{}
	var all []entry
	add := func(rec domain.Record, c category) {
		ref := rec.Ref()
		if ref.IsZero() || seen[ref] {
			return
		}
		seen[ref] = true
		st, stCol := entryStatus(rec)
		all = append(all, entry{
			rec:         rec,
			cat:         c,
			at:          eventTime(rec),
			status:      st,
			statusColor: stCol,
			summary:     entrySummary(rec, s),
		})
	}

	sources := []struct {
		kind string
		cat  category
	}{
		{"summary_report", catSummaries},
		{"run", catRuns},
		{"turn", catTurns},
		{"decision", catSignals},
		{"question", catSignals},
		{"link", catSignals},
		{"pr", catSignals},
		{"document", catSignals},
		{"snippet", catSignals},
	}
	for _, src := range sources {
		if seq := s.Records(src.kind); seq != nil {
			for rec := range seq {
				add(rec, src.cat)
			}
		}
	}
	for _, rec := range s.Latest("artifact", artifactFetchLimit) {
		add(rec, catSignals)
	}

	slices.SortFunc(all, func(a, b entry) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		if c := b.rec.CreatedAt.Compare(a.rec.CreatedAt); c != 0 {
			return c
		}
		if c := cmp.Compare(b.rec.Epoch, a.rec.Epoch); c != 0 {
			return c
		}
		return cmp.Or(cmp.Compare(a.rec.Kind, b.rec.Kind), cmp.Compare(b.rec.ID, a.rec.ID))
	})

	tokens := searchTokens(query)
	var out timeline
	for _, e := range all {
		title := ""
		if len(tokens) > 0 && shown != nil {
			title = shown(e.rec)
		}
		if len(tokens) > 0 && !matchesTokens(e, s, tokens, title) {
			continue
		}
		out.counts[catAll]++
		if e.cat > catAll && e.cat < catCount {
			out.counts[e.cat]++
		}
		if isRunningStatus(e.status) {
			out.running++
		}
		if isFailedStatus(e.status) {
			out.failed++
		}
		if cat == catAll || e.cat == cat {
			out.entries = append(out.entries, e)
		}
	}
	return out
}

func eventTime(rec domain.Record) time.Time {
	if !rec.UpdatedAt.IsZero() {
		return rec.UpdatedAt
	}
	return rec.CreatedAt
}

func entryDay(e entry) string {
	if e.at.IsZero() {
		return ""
	}
	return e.at.Local().Format("2006-01-02")
}

func searchTokens(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	return strings.Fields(q)
}

func matchesTokens(e entry, s page.Snapshot, tokens []string, shown string) bool {
	rec := e.rec
	parts := []string{
		rec.SearchText("title"),
		shown,
		rec.Ref().String(),
		e.cat.label(),
		e.status,
		e.summary,
		s.ProjectTitle(rec),
		s.TaskTitle(rec.StringProp("taskId")),
		s.PaneTitle(rec.StringProp("paneId")),
	}
	haystack := strings.ToLower(strings.Join(parts, " "))
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func entryStatus(rec domain.Record) (label, colorName string) {
	switch rec.Kind {
	case "summary_report":
		if rec.BoolProp("read") {
			return "read", "muted"
		}
		return "unread", "amber"
	case "run":
		st := normStatus(rec.StringProp("status"), "queued")
		return st, statusColorName(st)
	case "turn":
		st := normStatus(rec.StringProp("status"), "queued")
		return st, statusColorName(st)
	case "question", "decision":
		st := normStatus(rec.StringProp("status"), "open")
		if domain.NeedsAnswer(rec) {
			return "open", "amber"
		}
		if st == "open" {
			return "open", "muted" // nobody waits for an answer
		}
		return st, statusColorName(st)
	case "pr":
		st := normStatus(rec.StringProp("status"), "open")
		if strings.EqualFold(strings.TrimSpace(rec.StringProp("checks")), "failing") && st == "open" {
			return "failing", "rose"
		}
		return st, statusColorName(st)
	case "snippet":
		if lang := strings.TrimSpace(rec.StringProp("language")); lang != "" {
			return lang, "violet"
		}
		return "saved", "violet"
	case "link":
		st := normStatus(rec.StringProp("status"), "saved")
		return st, statusColorName(st)
	default:
		st := normStatus(rec.StringProp("status"), "captured")
		return st, statusColorName(st)
	}
}

func normStatus(raw, fallback string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return fallback
	}
	return s
}

func statusColorName(st string) string {
	if spec, ok := domain.LookupStatusIndicator(st); ok && spec.ColorToken != "" {
		return spec.ColorToken
	}
	return "muted"
}

func statusGlyph(st string) string {
	switch st {
	case "running", "working":
		return "●"
	case "done", "passed", "passing", "approved", "merged", "final", "summarized":
		return "✓"
	case "failed", "failing", "blocked", "error":
		return "✗"
	case "cancelled", "closed", "dismissed":
		return "⊘"
	case "queued", "pending", "draft":
		return "◷"
	case "needs_input", "open":
		return "?"
	case "unread":
		return "●"
	case "read":
		return "○"
	case "answered":
		return "↩"
	default:
		return "◆"
	}
}

func isRunningStatus(st string) bool {
	return st == "running" || st == "working" || st == "queued" || st == "needs_input"
}

func isFailedStatus(st string) bool {
	return st == "failed" || st == "failing" || st == "blocked" || st == "error"
}

func entrySummary(rec domain.Record, s page.Snapshot) string {
	switch rec.Kind {
	case "summary_report":
		var parts []string
		if n := rec.IntProp("turnCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%dt", n))
		}
		if n := rec.IntProp("docCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d doc", n))
		}
		if n := rec.IntProp("linkCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d link", n))
		}
		if n := rec.IntProp("serviceCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d svc", n))
		}
		if outline := singleLine(rec.StringProp("outline")); outline != "" {
			parts = append(parts, outline)
		} else if proj := s.ProjectTitle(rec); proj != "" {
			parts = append(parts, proj)
		}
		return strings.Join(parts, " · ")
	case "run":
		var parts []string
		if step := strings.TrimSpace(rec.StringProp("currentStep")); step != "" {
			parts = append(parts, "step "+step)
		}
		if info := s.Run(rec); info.Task != "" {
			parts = append(parts, info.Task)
		}
		if sum := singleLine(rec.StringProp("summary")); sum != "" {
			parts = append(parts, sum)
		}
		return strings.Join(parts, " · ")
	case "turn":
		var parts []string
		if h := cmp.Or(rec.StringProp("model"), rec.StringProp("harness")); h != "" {
			parts = append(parts, h)
		}
		if owner := cmp.Or(s.TaskTitle(rec.StringProp("taskId")), s.PaneTitle(rec.StringProp("paneId"))); owner != "" {
			parts = append(parts, owner)
		}
		if body := singleLine(strings.Join(turnSays(rec, "line", turnLineView, s), " ")); body != "" {
			parts = append(parts, body)
		}
		return strings.Join(parts, " · ")
	case "question", "decision":
		var parts []string
		if owner := cmp.Or(s.TaskTitle(rec.StringProp("taskId")), s.PaneTitle(rec.StringProp("paneId"))); owner != "" {
			parts = append(parts, owner)
		}
		if det := singleLine(cmp.Or(rec.StringProp("answer"), rec.StringProp("details"))); det != "" {
			parts = append(parts, det)
		}
		return strings.Join(parts, " · ")
	case "pr":
		var parts []string
		repo := strings.TrimSpace(rec.StringProp("repo"))
		if num := rec.IntProp("number"); num > 0 {
			if repo != "" {
				parts = append(parts, fmt.Sprintf("%s#%d", repo, num))
			} else {
				parts = append(parts, fmt.Sprintf("#%d", num))
			}
		} else if repo != "" {
			parts = append(parts, repo)
		}
		if br := strings.TrimSpace(rec.StringProp("branch")); br != "" {
			parts = append(parts, br)
		}
		if ch := strings.TrimSpace(rec.StringProp("checks")); ch != "" {
			parts = append(parts, "checks:"+ch)
		}
		return strings.Join(parts, " · ")
	case "link":
		return joinNonEmpty(" · ", rec.StringProp("topic"), rec.StringProp("url"), singleLine(rec.StringProp("summary")))
	case "document":
		return joinNonEmpty(" · ", rec.StringProp("path"), rec.StringProp("format"), s.TaskTitle(rec.StringProp("taskId")))
	case "snippet":
		return joinNonEmpty(" · ", rec.StringProp("language"), s.TaskTitle(rec.StringProp("taskId")), s.PaneTitle(rec.StringProp("paneId")))
	default:
		return joinNonEmpty(" · ", singleLine(rec.StringProp("summary")), rec.StringProp("path"), rec.StringProp("url"), s.TaskTitle(rec.StringProp("taskId")))
	}
}

func entryDuration(rec domain.Record, s page.Snapshot) string {
	if raw := strings.TrimSpace(rec.StringProp("duration")); raw != "" {
		return raw
	}
	if ms := rec.IntProp("durationMs"); ms > 0 {
		return formatDurationMs(int64(ms))
	}
	if sec := rec.IntProp("durationSec"); sec > 0 {
		return formatDurationMs(int64(sec) * 1000)
	}
	if rec.Kind == "run" {
		var total int64
		for _, res := range s.Run(rec).Results {
			total += res.DurationMs
		}
		if total > 0 {
			return formatDurationMs(total)
		}
	}
	return ""
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	sec := ms / 1000
	return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
}

func formatRelative(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	if d < 0 {
		d = -d
		if d < time.Minute {
			return "now"
		}
		if d < time.Hour {
			return fmt.Sprintf("in %dm", int(d.Minutes()))
		}
		if d < 24*time.Hour {
			return fmt.Sprintf("in %dh", int(d.Hours()))
		}
		return t.Local().Format("Jan 02")
	}
	if d < 45*time.Second {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", max(1, int(d.Minutes())))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	if d < 14*24*time.Hour {
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("Jan 02")
}

func formatAbsolute(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func entryMeta(e entry, s page.Snapshot) []metaRow {
	rec := e.rec
	now := s.Now()
	rows := []metaRow{
		{label: "Ref", value: rec.Ref().String()},
		{label: "Category", value: e.cat.label()},
		{label: "Status", value: e.status, color: e.statusColor},
		{label: "When", value: formatRelative(e.at, now) + " · " + formatAbsolute(e.at)},
	}
	if dur := entryDuration(rec, s); dur != "" {
		rows = append(rows, metaRow{label: "Duration", value: dur, color: "cyan"})
	}
	if model := joinNonEmpty(" / ", rec.StringProp("model"), rec.StringProp("harness"), rec.StringProp("profile")); model != "" {
		rows = append(rows, metaRow{label: "Model", value: model, color: "violet"})
	}
	if proj := s.ProjectTitle(rec); proj != "" {
		rows = append(rows, metaRow{label: "Project", value: proj})
	}
	if task := s.TaskTitle(rec.StringProp("taskId")); task != "" {
		rows = append(rows, metaRow{label: "Task", value: task})
	}
	if pane := s.PaneTitle(rec.StringProp("paneId")); pane != "" {
		rows = append(rows, metaRow{label: "Pane", value: pane})
	}
	if target := entryTarget(rec); target != "" {
		rows = append(rows, metaRow{label: "Target", value: target, color: "blue"})
	}
	if stats := entryStats(rec, s); stats != "" {
		rows = append(rows, metaRow{label: "Metrics", value: stats, color: "cyan"})
	}
	return rows
}

func entryTarget(rec domain.Record) string {
	switch rec.Kind {
	case "run":
		return joinNonEmpty(" · ", rec.StringProp("pipelineId"), rec.StringProp("currentStep"))
	case "summary_report":
		sk, sid := strings.TrimSpace(rec.StringProp("sourceKind")), strings.TrimSpace(rec.StringProp("sourceId"))
		if sk != "" && sid != "" {
			return sk + ":" + sid
		}
		return sk
	case "pr":
		repo := strings.TrimSpace(rec.StringProp("repo"))
		if num := rec.IntProp("number"); num > 0 && repo != "" {
			return fmt.Sprintf("%s#%d (%s)", repo, num, cmp.Or(rec.StringProp("branch"), "—"))
		}
		return joinNonEmpty(" · ", repo, rec.StringProp("branch"), rec.StringProp("url"))
	case "link":
		return cmp.Or(rec.StringProp("url"), rec.StringProp("topic"))
	case "document":
		return rec.StringProp("path")
	default:
		return cmp.Or(rec.StringProp("url"), rec.StringProp("path"), rec.StringProp("source"))
	}
}

func entryStats(rec domain.Record, s page.Snapshot) string {
	switch rec.Kind {
	case "summary_report":
		var parts []string
		if n := rec.IntProp("turnCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d turns", n))
		}
		if n := rec.IntProp("docCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d docs", n))
		}
		if n := rec.IntProp("linkCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d links", n))
		}
		if n := rec.IntProp("serviceCount"); n > 0 {
			parts = append(parts, fmt.Sprintf("%d services", n))
		}
		if n := rec.IntProp("updatedCount"); n > 1 {
			parts = append(parts, fmt.Sprintf("updated %dx", n))
		}
		return strings.Join(parts, " · ")
	case "run":
		info := s.Run(rec)
		if len(info.Results) == 0 {
			return ""
		}
		passed, failed := 0, 0
		for _, r := range info.Results {
			switch r.Status {
			case "passed", "done":
				passed++
			case "failed":
				failed++
			}
		}
		if failed > 0 {
			return fmt.Sprintf("%d/%d passed · %d failed", passed, len(info.Results), failed)
		}
		return fmt.Sprintf("%d/%d steps passed", passed, len(info.Results))
	default:
		return ""
	}
}

func entryPreviewText(e entry, s page.Snapshot) string {
	rec := e.rec
	var blocks []string
	addBlock := func(heading, body string) {
		body = strings.TrimSpace(body)
		if body == "" {
			return
		}
		if heading != "" {
			blocks = append(blocks, heading+"\n"+body)
		} else {
			blocks = append(blocks, body)
		}
	}

	switch rec.Kind {
	case "summary_report":
		addBlock("", rec.StringProp("outline"))
		addBlock("", rec.StringProp("body"))
	case "run":
		info := s.Run(rec)
		var lines []string
		if h := strings.TrimSpace(info.Header); h != "" {
			lines = append(lines, h)
		}
		if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" && sum != strings.TrimSpace(info.Header) {
			lines = append(lines, sum)
		}
		for i, res := range info.Results {
			line := fmt.Sprintf("%s Step %d [%s]", statusGlyph(res.Status), i+1, cmp.Or(res.Status, "pending"))
			if res.DurationMs > 0 {
				line += " (" + formatDurationMs(res.DurationMs) + ")"
			}
			if out := singleLine(res.Output); out != "" {
				line += " — " + out
			}
			lines = append(lines, line)
		}
		addBlock("", strings.Join(lines, "\n"))
	case "turn":
		addBlock("", strings.Join(turnSays(rec, "open", turnOpenView, s), "\n"))
	case "question", "decision":
		addBlock("Details:", rec.StringProp("details"))
		addBlock("Answer:", rec.StringProp("answer"))
	case "document":
		addBlock("", rec.StringProp("body"))
		if len(blocks) == 0 {
			addBlock("Path:", rec.StringProp("path"))
		}
	case "link":
		addBlock("", rec.StringProp("summary"))
		addBlock("URL:", rec.StringProp("url"))
	case "pr":
		addBlock("URL:", rec.StringProp("url"))
		addBlock("", rec.StringProp("summary"))
		addBlock("", rec.StringProp("body"))
	case "snippet":
		addBlock("", rec.StringProp("code"))
	default:
		addBlock("", rec.StringProp("summary"))
		addBlock("", rec.StringProp("body"))
		addBlock("", rec.StringProp("description"))
		addBlock("", rec.StringProp("content"))
		addBlock("", rec.StringProp("output"))
		if len(blocks) == 0 {
			addBlock("", cmp.Or(rec.StringProp("url"), rec.StringProp("path")))
		}
	}
	if len(blocks) == 0 {
		return "No payload preview available. Press enter to inspect all properties on Show."
	}
	return strings.Join(blocks, "\n\n")
}

func singleLine(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, sep)
}

// turnSays is a turn as its view for a shape says it (turn.line for the list, turn.open for
// the detail), as unwrapped lines. The place offers @tail, the last lines of the pane.
func turnSays(rec domain.Record, shape, fallback string, s page.Snapshot) []string {
	var tail []string
	if pane := rec.StringProp("paneId"); pane != "" {
		tail = s.RecentLines(pane, 8)
	}
	return view.Said(view.Shaped(s, rec, shape, fallback, view.Tail("activity", tail)).Lines(1 << 12))
}
