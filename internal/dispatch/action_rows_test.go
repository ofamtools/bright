package dispatch

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type props = map[string]any

const anyValue = "(any value)" // for a time or another value that is new each time

// actionRow is one action: what goes in, and what it must have done to the data. Every record,
// property and link that changes must be in the row, so an action that does more fails too. A
// new record is "kind:new".
type actionRow struct {
	action string
	args   props
	want   map[string]props
	links  []string // "+from edge to" for a new link, "-from edge to" for one that is gone
	first  props    // properties to change before, by "kind:id property"
}

func actionRows() []actionRow {
	turn := props{"releasePaneId": "p-work", "releaseSince": anyValue, "releaseVersion": "v2"}
	free := props{"releasePaneId": "", "releaseSince": "", "releaseVersion": ""}
	held := props{"repo:r1 releasePaneId": "p-work", "repo:r1 releaseSince": "2026-01-02T03:04:05Z", "repo:r1 releaseVersion": "v1"}
	return []actionRow{
		{action: "question.dismiss", args: props{"id": "q1"}, want: map[string]props{"question:q1": {"status": "dismissed", "unread": false}}},
		{action: "decision.dismiss", args: props{"id": "d1"}, want: map[string]props{"decision:d1": {"status": "dismissed", "unread": false}}},
		{action: "message.wait", args: props{"id": "m1"}, want: map[string]props{"message:m1": {"state": "waiting", "approvedAt": "", "note": ""}}},
		{action: "slack.resolve", args: props{"id": "s1"}, want: map[string]props{"slack_message:s1": {"status": "resolved", "unread": false}}},
		{action: "slack.reply", args: props{"id": "s1", "text": "On it"}, want: map[string]props{"slack_message:s1": {"status": "replied", "unread": false, "lastReply": "On it"}}},
		{action: "link.attach_task", args: props{"id": "l1", "taskId": "t2"}, want: map[string]props{"link:l1": {"taskId": "t2"}}, links: []string{"+task:t2 references link:l1"}},

		{action: "relation.remove", args: props{"fromKind": "task", "fromId": "t1", "edge": "blocks", "toKind": "task", "toId": "t3"}, links: []string{"-task:t1 blocks task:t3"}},
		{action: "record.toggle_pin", args: props{"kind": "task", "id": "t1"}, want: map[string]props{"task:t1": {"pinned": true}}},
		{action: "record.duplicate", args: props{"kind": "task", "id": "t2"}, want: map[string]props{"task:new": {"title": "Second (copy)", "status": "todo", "order": 20}}},
		{action: "record.paste", args: props{"kind": "task", "text": "Pasted", "afterId": "t1"}, want: map[string]props{
			"task:new": {"title": "Pasted", "status": "todo"}, "checklist:list-tasks": {"itemOrder": anyValue}}},
		{action: "tag.create", args: props{"name": "#Fresh", "color": "blue"}, want: map[string]props{"tag:new": {"name": "Fresh", "color": "blue"}}},
		{action: "tag.set", args: props{"kind": "task", "id": "t1", "tags": "old"}, want: map[string]props{"task:t1": {"tags": []string{"old"}}}, links: []string{"-task:t1 tagged tag:keep"}},
		{action: "tag.remove", args: props{"kind": "task", "id": "t1", "tag": "OLD"}, want: map[string]props{"task:t1": {"tags": []string{"keep"}}}, links: []string{"-task:t1 tagged tag:old"}},

		{action: "task.indent", args: props{"id": "t2"}, want: map[string]props{"task:t2": {"parentId": "t1", "level": 2}, "checklist:list-tasks": {"itemOrder": []string{"t1", "t2", "t3"}}}, links: []string{"+task:t2 child_of task:t1"}},
		{action: "task.move_up", args: props{"id": "t2"}, want: map[string]props{"checklist:list-tasks": {"itemOrder": []string{"t2", "t1", "t3"}}}},
		{action: "task.move_down", args: props{"id": "t1"}, want: map[string]props{"checklist:list-tasks": {"itemOrder": []string{"t2", "t1", "t3"}}}},
		{action: "task.move_top", args: props{"id": "t3"}, want: map[string]props{"checklist:list-tasks": {"itemOrder": []string{"t3", "t1", "t2"}}}},
		{action: "task.move_bottom", args: props{"id": "t1"}, first: props{"task:t3 status": "done"}, want: map[string]props{"checklist:list-tasks": {"itemOrder": []string{"t2", "t1", "t3"}}}},
		{action: "task.move_done", args: props{"id": "t1"}, want: map[string]props{"task:t1": {"status": "done", "completedAt": anyValue}, "checklist:list-tasks": {"itemOrder": []string{"t2", "t3", "t1"}}}},
		{action: "task.move", args: props{"id": "t3", "parentId": "t1"}, want: map[string]props{"task:t3": {"parentId": "t1", "level": 2}, "checklist:list-tasks": {"itemOrder": []string{"t1", "t3", "t2"}}}, links: []string{"+task:t3 child_of task:t1"}},
		{action: "task.rollover_today", args: props{"id": "t3"}, want: map[string]props{"task:new": {"title": "Third", "status": "todo", "rolledOverFrom": "t3", "todayDate": anyValue}}, links: []string{"+task:new rolled_over_from task:t3"}},
		{action: "turn.toggle_read", args: props{"id": "u1"}, want: map[string]props{"turn:u1": {"unread": false}}},
		{action: "turn.toggle_star", args: props{"id": "u1"}, want: map[string]props{"turn:u1": {"starred": true}}},
		{action: "summary.mark_read", args: props{"id": "sum1"}, want: map[string]props{"summary_report:sum1": {"read": true, "readAt": anyValue}, "turn:u1": {"unread": false}}},
		{action: "summary.toggle_read", args: props{"id": "sum1"}, first: props{"summary_report:sum1 read": true}, want: map[string]props{"summary_report:sum1": {"read": false}}},
		{action: "summary.care", args: props{"sourceKind": "pr"}, first: props{"setting:summary.ignored_types value": "pr,video"}, want: map[string]props{"setting:summary.ignored_types": {"value": "video"}}},

		{action: "schedule.toggle", args: props{"id": "sch1"}, want: map[string]props{"schedule:sch1": {"enabled": true, "nextRunAt": anyValue}}},
		{action: "pomodoro.start", args: props{"id": "pomo"}, want: map[string]props{"pomodoro:pomo": {"state": "focus", "remainingSec": 1200}}},
		{action: "pomodoro.pause", args: props{"id": "pomo"}, first: props{"pomodoro:pomo state": "focus"}, want: map[string]props{"pomodoro:pomo": {"state": "paused"}}},
		{action: "pomodoro.stop", args: props{"id": "pomo"}, first: props{"pomodoro:pomo state": "focus"}, want: map[string]props{"pomodoro:pomo": {"state": "stopped", "remainingSec": 1200}}},
		{action: "pomodoro.reset", args: props{"id": "pomo"}, first: props{"pomodoro:pomo state": "paused"}, want: map[string]props{"pomodoro:pomo": {"state": "stopped", "remainingSec": 1200}}},
		{action: "pipeline.complete_step", args: props{"runId": "run1", "stepId": "build", "token": "secret", "summary": "Built"}, want: map[string]props{"step_signal:new": {"runId": "run1", "stepId": "build", "status": "passed", "summary": "Built"}}},

		{action: "worktree.link", args: props{"id": "w1", "taskId": "t1"}, want: map[string]props{"worktree:w1": {"taskId": "t1"}}, links: []string{"+task:t1 has_artifact worktree:w1"}},
		{action: "worktree.unlink", args: props{"id": "w1", "laneId": "lane1"}, want: map[string]props{"lane:lane1": {"worktreeId": "", "branch": ""}}, links: []string{"-lane:lane1 uses_worktree worktree:w1"}},
		{action: "coordination.report", args: props{"paneId": "p-work", "summary": "Half done", "files": "a.go"}, want: map[string]props{"lane:lane1": {"summary": "Half done", "files": "a.go"}}},
		{action: "coordination.done", args: props{"paneId": "p-work", "summary": "Finished"}, want: map[string]props{"lane:lane1": {"summary": "Finished", "laneStatus": "done"}, "stage_log:work": {"state": "done", "endedAt": anyValue}}},
		{action: "coordination.done", args: props{"paneId": "p-boss", "laneId": "lane1"}, want: map[string]props{"lane:lane1": {"laneStatus": "done"}, "stage_log:work": {"state": "done", "endedAt": anyValue}}},
		{action: "coordination.claim_release", args: props{"paneId": "p-work", "version": "v2"}, want: map[string]props{"repo:r1": turn}},
		{action: "coordination.release_done", args: props{"paneId": "p-work"}, first: held, want: map[string]props{"repo:r1": free}},
		{action: "coordination.free_release", args: props{"paneId": "p-work"}, first: held, want: map[string]props{"repo:r1": free}},
	}
}

// fillForRows makes the data that the rows work on.
func fillForRows(t *testing.T, path string) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		ref string
		p   props
	}{
		{"tag:keep", props{"name": "keep"}},
		{"tag:old", props{"name": "old"}},
		{"task:t1", props{"title": "First", "status": "todo", "order": 10, "level": 1, "tags": []string{"keep", "old"}}},
		{"task:t2", props{"title": "Second", "status": "todo", "order": 20, "level": 1}},
		{"task:t3", props{"title": "Third", "status": "doing", "order": 30, "level": 1, "todayDate": "2026-01-02"}},
		{"question:q1", props{"title": "Which one?", "status": "open"}},
		{"decision:d1", props{"title": "Blue or red?", "status": "open"}},
		{"pane:p-work", props{"title": "Worker", "worktreeId": "w1"}},
		{"pane:p-boss", props{"title": "Boss", "worktreeId": "w1"}},
		{"stage_log:work", props{"title": "Tests", "logKind": "stage", "stage": "testing", "state": "active", "paneId": "p-work"}},
		{"stage_log:boss", props{"title": "Review", "logKind": "stage", "stage": "reviewing", "state": "active", "paneId": "p-boss"}},
		{"message:m1", props{"title": "Hello", "text": "Hello", "paneId": "p-work", "state": "approved", "approvedAt": "2026-01-02T03:04:05Z", "note": "Fine"}},
		{"slack_message:s1", props{"title": "Is it up?", "channel": "#dev", "status": "open", "unread": true}},
		{"video:v1", props{"title": "Demo", "path": "/none.mp4", "status": "new"}},
		{"link:l1", props{"title": "Docs", "url": "https://example.com"}},
		{"turn:u1", props{"title": "Build it", "prompt": "Build it", "status": "done", "unread": true}},
		{"summary_report:sum1", props{"title": "Build", "sourceKind": "turn", "read": false, "turnIds": []string{"u1"}}},
		{"setting:summary.ignored_types", props{"value": ""}},
		{"schedule:sch1", props{"title": "Hourly", "enabled": false, "everySeconds": 3600}},
		{"pomodoro:pomo", props{"title": "Focus", "state": "stopped", "focusMinutes": 20, "remainingSec": 7}},
		{"run:run1", props{"title": "Run", "status": "running", "stepLogs": []any{props{"id": "build", "token": "secret", "status": "running"}}}},
		{"repo:r1", props{"title": "Example", "path": "/none/example"}},
		{"worktree:w1", props{"title": "Example", "path": "/none/example", "repoId": "r1", "branch": "main", "status": "active"}},
		{"lane:lane1", props{"title": "The work", "laneStatus": "running", "paneId": "p-work", "worktreeId": "w1", "branch": "main", "repoId": "r1"}},
	} {
		if _, err := st.Upsert(t.Context(), refOf(r.ref).Kind, refOf(r.ref).ID, r.p); err != nil {
			t.Fatal(r.ref, err)
		}
	}
	for _, link := range []string{"task:t1 tagged tag:keep", "task:t1 tagged tag:old", "task:t1 blocks task:t3", "lane:lane1 uses_worktree worktree:w1"} {
		w := strings.Fields(link)
		if _, err := st.Relate(t.Context(), refOf(w[0]), w[1], refOf(w[2]), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil { // that also puts everything into the one file
		t.Fatal(err)
	}
}

func refOf(text string) domain.Ref {
	kind, id, _ := strings.Cut(text, ":")
	return domain.Ref{Kind: kind, ID: id}
}

func asText(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// dataNow is every property and every link of the store: "record property" and "link", and
// the text of the property.
func dataNow(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	recs, err := st.List(t.Context(), domain.Query{IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	rels, err := st.AllRelations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, rec := range recs {
		out[rec.Ref().String()] = "is there"
		for key, value := range rec.Props {
			out[rec.Ref().String()+" "+key] = asText(value)
		}
	}
	for _, r := range rels {
		if out[r.From.String()+" "+r.Edge] == r.To.ID {
			continue // the store makes this link from the property
		}
		out[fmt.Sprintf("%s %s %s", r.From, r.Edge, r.To)] = "link"
	}
	return out
}

// changesOf lists what is different, with the ID of a new record written as "new".
func changesOf(before, after map[string]string) map[string]string {
	name := func(at string) string {
		words := strings.Fields(at)
		for i, w := range words {
			if after[w] != "" && before[w] == "" {
				words[i] = refOf(w).Kind + ":new"
			}
		}
		return strings.Join(words, " ")
	}
	out := map[string]string{}
	for at, now := range after {
		switch was := before[at]; {
		case was == now:
		case now == "link":
			out["+"+name(at)] = ""
		default:
			out[name(at)] = now
		}
	}
	for at, was := range before {
		if _, still := after[at]; !still && was == "link" {
			out["-"+at] = ""
		} else if !still && was != "" {
			out[at] = ""
		}
	}
	return out
}

// TestActions runs each row on its own copy of one small filled database, without the app.
// Writing a copy and opening it takes 2 to 5 ms.
func TestActions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // nothing can be started
	t.Setenv("MABUCHII_NO_EXEC", "1")
	for _, name := range []string{"MABUCHII_PANE_ID", "MABUCHII_TASK_ID", "MABUCHII_RUN_ID", "MABUCHII_STEP_ID", "MABUCHII_STEP_TOKEN"} {
		t.Setenv(name, "")
	}
	filled := filepath.Join(t.TempDir(), "filled.db")
	fillForRows(t, filled)
	file, err := os.ReadFile(filled)
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	for _, row := range actionRows() {
		t.Run(row.action, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "copy.db")
			if err := os.WriteFile(path, file, 0o600); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for at, value := range row.first {
				ref, key, _ := strings.Cut(at, " ")
				if _, err := st.SetProperty(t.Context(), refOf(ref), key, value); err != nil {
					t.Fatal(err)
				}
			}
			before := dataNow(t, st)
			res, err := New(st, cat, nil, nil).Execute(t.Context(), row.action, row.args)
			if err != nil {
				t.Fatal(err)
			}
			if _, answered := res.Answer(); answered {
				t.Error("it changes data, and gives that as an answer: the owner would be taken to another page. Set Done, not Data")
			}
			checkRow(t, row, changesOf(before, dataNow(t, st)))
		})
	}
}

func checkRow(t *testing.T, row actionRow, changed map[string]string) {
	t.Helper()
	done := func(at, want string) {
		if got, ok := changed[at]; !ok {
			t.Errorf("not done: %s %s", at, want)
		} else if got != want && (want != anyValue || got == "") {
			t.Errorf("%s is %q, want %q", at, got, want)
		}
		delete(changed, at)
	}
	for _, link := range row.links {
		done(link, "")
	}
	for ref, want := range row.want {
		for key, value := range want {
			done(ref+" "+key, asText(value))
		}
	}
	for _, at := range slices.Sorted(maps.Keys(changed)) {
		ref, _, _ := strings.Cut(at, " ")
		if strings.HasSuffix(ref, ":new") && row.want[ref] != nil {
			continue // the row says what matters in a new record
		}
		t.Errorf("not in the row: %s is now %q", at, changed[at])
	}
}

// TestActionsWithoutATest names the actions that have no row above and that no other test
// names. It does not fail: gate.sh and GitHub show the list, so that the gap is seen.
func TestActionsWithoutATest(t *testing.T) {
	named := map[string]bool{}
	for _, row := range actionRows() {
		named[row.action] = true
	}
	id := regexp.MustCompile(`"[a-z_]+(\.[a-z_]+)+"`)
	err := filepath.WalkDir("../..", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		for _, m := range id.FindAllString(string(text), -1) {
			named[strings.Trim(m, `"`)] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var none []string
	all := catalog.NewDefault().All()
	for _, sp := range all {
		if !named[sp.ID] {
			none = append(none, sp.ID)
		}
	}
	t.Logf("%d of %d actions have no test that names them:\n%s", len(none), len(all), strings.Join(none, "\n"))
}
