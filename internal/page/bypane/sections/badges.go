package sections

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Badge is a top-strip button that opens or picks the records it counts.
type Badge struct {
	kind, label string
	urgent      bool
	recs        []domain.Record
}

func (b Badge) Kind() string             { return b.kind }
func (b Badge) Label() string            { return b.label }
func (b Badge) Urgent() bool             { return b.urgent }
func (b Badge) Records() []domain.Record { return b.recs }

// WithLabel returns a copy of b with an updated label (used when filtering topics by sender).
func (b Badge) WithLabel(label string) Badge {
	b.label = label
	return b
}

// BadgeSectionHeading returns the uppercase section header for a selected badge.
func BadgeSectionHeading(b Badge) string {
	switch b.Kind() {
	case UnreadBadgeKind:
		return "UNREAD"
	case TopicsBadgeKind:
		return "TOPICS"
	case "questions":
		return "DECISIONS"
	case "messages":
		return "MESSAGES WAITING"
	case "files":
		return "CHANGED FILES"
	case "documents":
		return "DOCUMENTS"
	case "prs":
		return "PRS"
	case "services":
		return "RUNNING SERVICES"
	default:
		plural := PluralKind(2, b.Kind())
		_, rest, ok := strings.Cut(plural, " ")
		if ok && rest != "" {
			return strings.ToUpper(rest)
		}
		return strings.ToUpper(strings.ReplaceAll(b.Kind(), "_", " "))
	}
}

// DefaultBadgeAt returns the index of the badge that ui.by_pane_default_badge names, or the first
// non-unread badge when none matches (returning -1 when only the unread badge is present).
// An exact kind wins. Otherwise a badge answers to its kind and to its section heading,
// in singular or plural and in any case: "links", "Decisions", "queue entries".
func DefaultBadgeAt(badges []Badge, name string) int {
	if i := slices.IndexFunc(badges, func(b Badge) bool { return b.Kind() == name }); i >= 0 {
		return i
	}
	if want := singularName(name); want != "" {
		if i := slices.IndexFunc(badges, func(b Badge) bool {
			return singularName(b.Kind()) == want || singularName(BadgeSectionHeading(b)) == want
		}); i >= 0 {
			return i
		}
	}
	return slices.IndexFunc(badges, func(b Badge) bool { return b.Kind() != UnreadBadgeKind })
}

// IsUnreadItem reports whether a pane-linked record is unread and should appear in the Unread badge.
func IsUnreadItem(rec domain.Record) bool {
	if rec.Kind == "" || rec.ID == "" || rec.BoolProp("archived") {
		return false
	}
	switch rec.Kind {
	case "pane":
		return false
	case "turn":
		if !rec.BoolProp("unread") || domain.IsShellHarness(rec.StringProp("harness")) {
			return false
		}
		st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
		if st == "working" || st == "running" {
			return false
		}
		if st == "done" || st == "answered" {
			return true
		}
		return domain.TurnHasAnswer(rec)
	case "question", "decision":
		return rec.BoolProp("unread") || domain.IsNewDecision(rec)
	default:
		return rec.BoolProp("unread")
	}
}

// Task links can bring in sibling panes' records. Only questions and
// decisions can count as unread for the task without a pane owner.
func ownsUnread(rec domain.Record, paneID string) bool {
	owner, author := rec.StringProp("paneId"), rec.StringProp("authorPaneId")
	if rec.Kind == "turn" {
		return paneID != "" && owner == paneID
	}
	if owner == "" && author == "" {
		return rec.Kind == "question" || rec.Kind == "decision"
	}
	return (owner == "" || owner == paneID) && (author == "" || author == paneID)
}

func singularName(name string) string {
	name = strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(name), "_", " ")), " ")
	if stem, ok := strings.CutSuffix(name, "ies"); ok {
		return stem + "y"
	}
	return strings.TrimSuffix(name, "s")
}

// BadgeLineCount returns how many wrapped lines badges occupy inside width w.
func BadgeLineCount(badges []Badge, w, gap int) int {
	if len(badges) == 0 {
		return 0
	}
	x, lines := 0, 1
	for _, b := range badges {
		bw := runewidth.StringWidth(b.Label()) + 2
		if x > 0 && x+bw > w {
			x, lines = 0, lines+1
		}
		x += bw + gap
	}
	return lines
}

var structuralKinds = map[string]bool{
	"pane": true, "task": true, "lane": true, "turn": true, "topic": true, "project": true,
	"worktree": true, "repo": true, "tag": true, "profile": true, "harness": true,
	"setting": true, "mode": true, "binding": true, "theme": true, "noun": true, "view": true, "scope": true,
}

var extraKindOrder = []string{"link", "page", "snippet", "attachment", "command", "context", "file", "image", "video", "checklist"}

// BuildBadges builds the top badge strip for one pane. When in.AllDotBadges is false,
// only the 6 classic badges (questions, messages, files, documents, prs, services) are emitted,
// plus the leading N unread badge when in.UnreadBadge is on and unread items exist.
func BuildBadges(s page.Snapshot, in PaneInput) []Badge {
	questions, documents, prs, services := in.Questions, in.Documents, in.PRs, in.Services
	extras := map[string][]domain.Record{}
	var related []domain.Record
	if in.AllDotBadges || in.UnreadBadge {
		related = relatedRecords(s, in)
	}
	if in.AllDotBadges {
		seen := map[domain.Ref]bool{}
		questions, documents, prs, services = nil, nil, nil, nil
		ingest := func(rec domain.Record) {
			if rec.Kind == "" || rec.ID == "" || rec.BoolProp("archived") || seen[rec.Ref()] {
				return
			}
			switch rec.Kind {
			case "question", "decision":
				if domain.NeedsAnswer(rec) {
					seen[rec.Ref()], questions = true, append(questions, rec)
				}
			case "document":
				if in.IncludeCode || !domain.ShouldFileAsCodeFile(rec) {
					seen[rec.Ref()], documents = true, append(documents, rec)
				}
			case domain.CodeFileKind:
				if in.IncludeCode {
					seen[rec.Ref()], documents = true, append(documents, rec)
				}
			case "pr":
				seen[rec.Ref()], prs = true, append(prs, rec)
			case "service":
				if cmp.Or(rec.StringProp("status"), "running") == "running" {
					seen[rec.Ref()], services = true, append(services, rec)
				}
			default:
				if !structuralKinds[rec.Kind] {
					seen[rec.Ref()], extras[rec.Kind] = true, append(extras[rec.Kind], rec)
				}
			}
		}
		for _, list := range [][]domain.Record{in.Questions, in.Documents, in.PRs, in.Services} {
			for _, rec := range list {
				ingest(rec)
			}
		}
		for _, kind := range CachedExtraKinds {
			for _, rec := range in.ExtraByPane[kind][in.Pane.ID] {
				ingest(rec)
			}
			if in.TaskID != "" {
				for _, rec := range in.ExtraByTask[kind][in.TaskID] {
					ingest(rec)
				}
			}
		}
		for _, rec := range related {
			ingest(rec)
		}
	}

	var unread []domain.Record
	if in.UnreadBadge {
		seenUnread := map[domain.Ref]bool{in.Pane.Ref(): true}
		addUnread := func(rec domain.Record) {
			if seenUnread[rec.Ref()] || !IsUnreadItem(rec) || !ownsUnread(rec, in.Pane.ID) {
				return
			}
			seenUnread[rec.Ref()] = true
			unread = append(unread, rec)
		}
		for _, list := range [][]domain.Record{in.Turns, in.Questions, in.Documents, in.PRs, in.Services, related} {
			for _, rec := range list {
				addUnread(rec)
			}
		}
		for _, kind := range CachedExtraKinds {
			for _, rec := range in.ExtraByPane[kind][in.Pane.ID] {
				addUnread(rec)
			}
			if in.TaskID != "" {
				for _, rec := range in.ExtraByTask[kind][in.TaskID] {
					addUnread(rec)
				}
			}
		}
	}

	var badges []Badge
	add := func(kind, label string, urgent bool, recs []domain.Record) {
		if len(recs) > 0 {
			badges = append(badges, Badge{kind: kind, label: label, urgent: urgent, recs: recs})
		}
	}
	if len(unread) > 0 {
		add(UnreadBadgeKind, fmt.Sprintf("%d unread", len(unread)), false, unread)
	}
	qLabel := Plural(len(questions), "decision")
	if n := len(QuestionGroups(questions)); n > 1 {
		qLabel += fmt.Sprintf(" in %d groups", n)
	}
	add("questions", qLabel, true, questions)
	if in.Waiting > 0 {
		add("messages", Plural(in.Waiting, "message")+" waiting", true, []domain.Record{in.Pane})
	}
	if in.BadgeSection && in.TopicCount > 0 {
		badges = append(badges, Badge{kind: TopicsBadgeKind, label: Plural(in.TopicCount, "topic")})
	}
	if in.Worktree.BoolProp("dirty") {
		add("files", "changed files", false, []domain.Record{in.Worktree})
	}
	add("documents", Plural(len(documents), "document"), false, documents)
	add("prs", Plural(len(prs), "PR"), false, prs)
	add("services", Plural(len(services), "running service"), false, services)
	if !in.AllDotBadges {
		return badges
	}

	emitted := map[string]bool{}
	for _, kind := range extraKindOrder {
		if recs := extras[kind]; len(recs) > 0 {
			add(kind, PluralKind(len(recs), kind), false, recs)
			emitted[kind] = true
		}
	}
	var restKinds []string
	for kind := range extras {
		if !emitted[kind] {
			restKinds = append(restKinds, kind)
		}
	}
	slices.Sort(restKinds)
	for _, kind := range restKinds {
		add(kind, PluralKind(len(extras[kind]), kind), false, extras[kind])
	}
	return badges
}

// OpenBadge returns the page effects for pressing Enter / double-clicking on a badge.
func OpenBadge(b Badge, paneTitle, paneID string, now time.Time) []page.Effect {
	recs := b.Records()
	switch {
	case b.Kind() == "questions":
		groups := QuestionGroups(recs)
		if len(groups) == 1 {
			return []page.Effect{page.Follow{Record: recs[0]}}
		}
		pick := page.Pick{Title: b.Label() + " of " + paneTitle, Hint: "enter opens that group in Decisions", Arg: "question"}
		for _, g := range groups {
			pick.Choices = append(pick.Choices, page.Choice{
				ID: g[0].Ref().String(), Label: QuestionGroupTitle(g[0]), Detail: g[0].Title(), Badge: Plural(len(g), "decision"),
			})
		}
		return []page.Effect{pick}
	case b.Kind() == "messages":
		return []page.Effect{page.Run{Action: "ui.message.review", Args: map[string]any{"paneId": paneID}}}
	case len(recs) == 1:
		if recs[0].Kind == "question" || recs[0].Kind == "decision" || recs[0].Kind == "turn" {
			return []page.Effect{page.Follow{Record: recs[0]}}
		}
		return []page.Effect{page.Open{Ref: recs[0].Ref()}}
	}
	pick := page.Pick{Title: b.Label() + " of " + paneTitle, Hint: "enter opens it", Arg: "record"}
	if b.Kind() == UnreadBadgeKind {
		for _, row := range RowsForBadge(b, paneID) {
			rec := row.Record()
			pick.Choices = append(pick.Choices, page.Choice{
				ID: rec.Kind + ":" + rec.ID, Label: row.Title(), Detail: row.Meta(), Badge: domain.AgeSince(row.At(), now),
			})
		}
		return []page.Effect{pick}
	}
	for _, rec := range recs {
		pick.Choices = append(pick.Choices, page.Choice{
			ID: rec.Kind + ":" + rec.ID, Label: rec.Title(), Detail: RecordDetail(rec), Badge: domain.AgeSince(rec.UpdatedAt, now),
		})
	}
	return []page.Effect{pick}
}

// RecordDetail returns a short secondary detail string for pickers (status, host, or path).
func RecordDetail(rec domain.Record) string { return cmp.Or(rec.StringProp("status"), HostOrPath(rec)) }
