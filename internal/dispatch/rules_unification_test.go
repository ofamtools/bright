package dispatch_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func newRulesTestDispatcher(t *testing.T) (*store.Store, *dispatch.Dispatcher) {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st, dispatch.New(st, catalog.NewDefault(), nil, nil)
}

// TestRulesUnificationDecision5 verifies that every Decision #5 action in
// handlers_elements.go and handlers_workspace.go executes store property-transition
// rules rather than bypassing them with raw store.Patch / store.SetProperty calls.
func TestRulesUnificationDecision5(t *testing.T) {
	cases := []struct {
		name       string
		seedKind   string
		seedID     string
		seedProps  map[string]any
		extraSeed  func(t *testing.T, st *store.Store)
		ruleProp   string
		ruleTo     string
		action     string
		args       map[string]any
		wantMarker string
	}{
		{
			name:       "slack.reply triggers rules on status",
			seedKind:   "slack_message",
			seedID:     "sm-1",
			seedProps:  map[string]any{"title": "Ping", "channel": "#dev", "status": "open", "unread": true},
			ruleProp:   "status",
			ruleTo:     "replied",
			action:     "slack.reply",
			args:       map[string]any{"id": "sm-1", "text": "Handled"},
			wantMarker: "slack.reply-fired",
		},
		{
			name:       "slack.promote_task triggers rules on unread",
			seedKind:   "slack_message",
			seedID:     "sm-2",
			seedProps:  map[string]any{"title": "Bug report", "channel": "#ops", "status": "open", "unread": true},
			ruleProp:   "unread",
			ruleTo:     "false",
			action:     "slack.promote_task",
			args:       map[string]any{"id": "sm-2"},
			wantMarker: "slack.promote-fired",
		},
		{
			name:       "link.summarize triggers rules on status",
			seedKind:   "link",
			seedID:     "lnk-1",
			seedProps:  map[string]any{"title": "Spec", "url": "https://example.com/spec", "status": "new"},
			ruleProp:   "status",
			ruleTo:     "summarized",
			action:     "link.summarize",
			args:       map[string]any{"id": "lnk-1"},
			wantMarker: "link.summarize-fired",
		},
		{
			name:      "link.attach_task triggers rules on taskId",
			seedKind:  "link",
			seedID:    "lnk-2",
			seedProps: map[string]any{"title": "Ref", "url": "https://example.com/ref"},
			extraSeed: func(t *testing.T, st *store.Store) {
				if _, err := st.Create(context.Background(), "task", "t-link", map[string]any{"title": "Link target"}); err != nil {
					t.Fatal(err)
				}
			},
			ruleProp:   "taskId",
			ruleTo:     "t-link",
			action:     "link.attach_task",
			args:       map[string]any{"id": "lnk-2", "taskId": "t-link"},
			wantMarker: "link.attach_task-fired",
		},
		{
			name:       "question.answer_batch triggers rules on status",
			seedKind:   "question",
			seedID:     "q-batch-1",
			seedProps:  map[string]any{"title": "Ship it?", "status": "open"},
			ruleProp:   "status",
			ruleTo:     "answered",
			action:     "question.answer_batch",
			args:       map[string]any{"answers": map[string]any{"q-batch-1": "Yes"}},
			wantMarker: "question.answer_batch-fired",
		},
		{
			name:       "page.update triggers rules on summary",
			seedKind:   "page",
			seedID:     "pg-1",
			seedProps:  map[string]any{"title": "Plan", "pageKind": "markdown", "summary": "draft"},
			ruleProp:   "summary",
			ruleTo:     "final",
			action:     "page.update",
			args:       map[string]any{"id": "pg-1", "summary": "final"},
			wantMarker: "page.update-fired",
		},
		{
			name:       "page.cycle_template triggers rules on template",
			seedKind:   "page",
			seedID:     "pg-2",
			seedProps:  map[string]any{"title": "Notes", "pageKind": "markdown"},
			ruleProp:   domain.TemplateProp,
			ruleTo:     "nav",
			action:     "page.cycle_template",
			args:       map[string]any{"id": "pg-2", "template": "nav"},
			wantMarker: "page.cycle_template-fired",
		},
		{
			name:       "schedule.toggle triggers rules on enabled",
			seedKind:   "schedule",
			seedID:     "sch-1",
			seedProps:  map[string]any{"title": "Check", "enabled": false, "everySeconds": 300},
			ruleProp:   "enabled",
			ruleTo:     "true",
			action:     "schedule.toggle",
			args:       map[string]any{"id": "sch-1"},
			wantMarker: "schedule.toggle-fired",
		},
		{
			name:       "pomodoro.start triggers rules on state",
			seedKind:   "pomodoro",
			seedID:     "pomo-1",
			seedProps:  map[string]any{"title": "Timer", "state": "stopped", "focusMinutes": 25},
			ruleProp:   "state",
			ruleTo:     "focus",
			action:     "pomodoro.start",
			args:       map[string]any{"id": "pomo-1"},
			wantMarker: "pomodoro.start-fired",
		},
		{
			name:       "pomodoro.pick triggers rules on state",
			seedKind:   "pomodoro",
			seedID:     "pomo-2",
			seedProps:  map[string]any{"title": "Timer 2", "state": "focus", "breakMinutes": 5},
			ruleProp:   "state",
			ruleTo:     "break",
			action:     "pomodoro.pick",
			args:       map[string]any{"id": "pomo-2", "state": "break"},
			wantMarker: "pomodoro.pick-fired",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, d := newRulesTestDispatcher(t)
			if tc.extraSeed != nil {
				tc.extraSeed(t, st)
			}
			if _, err := st.Upsert(ctx, tc.seedKind, tc.seedID, tc.seedProps); err != nil {
				t.Fatalf("seed %s:%s: %v", tc.seedKind, tc.seedID, err)
			}
			if _, err := st.Create(ctx, "task", "marker-task", map[string]any{"title": "Marker", "status": "todo"}); err != nil {
				t.Fatalf("seed marker task: %v", err)
			}
			if _, err := st.Create(ctx, "rule", "rule-test", map[string]any{
				"title":      "Fire on " + tc.action,
				"enabled":    true,
				"targetKind": tc.seedKind,
				"property":   tc.ruleProp,
				"toValue":    tc.ruleTo,
				"phase":      domain.RulePhaseAfter,
				"action":     "record.set",
				"actionArgs": map[string]any{
					"kind":  "task",
					"id":    "marker-task",
					"key":   "note",
					"value": tc.wantMarker,
				},
			}); err != nil {
				t.Fatalf("seed rule: %v", err)
			}

			if _, err := d.Execute(ctx, tc.action, tc.args); err != nil {
				t.Fatalf("Execute(%s): %v", tc.action, err)
			}
			marker, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "marker-task"})
			if err != nil {
				t.Fatalf("get marker: %v", err)
			}
			if got := marker.StringProp("note"); got != tc.wantMarker {
				t.Fatalf("%s did not fire after-transition rule: marker.note=%q, want %q", tc.action, got, tc.wantMarker)
			}
		})
	}
}

func TestRulesUnificationBeforeRuleBlocksMutation(t *testing.T) {
	ctx := context.Background()
	st, d := newRulesTestDispatcher(t)

	if _, err := st.Upsert(ctx, "page", "pg-locked", map[string]any{"title": "Locked", "pageKind": "markdown", "summary": "v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "rule", "rule-block", map[string]any{
		"title":       "Block page summary change",
		"enabled":     true,
		"targetKind":  "page",
		"property":    "summary",
		"toValue":     "blocked",
		"phase":       domain.RulePhaseBefore,
		"stopOnError": true,
		"action":      "nonexistent.failing_action",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Execute(ctx, "page.update", map[string]any{"id": "pg-locked", "summary": "blocked"}); err == nil {
		t.Fatal("expected before-rule with stopOnError=true to block page.update")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "pg-locked"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.StringProp("summary"); got != "v1" {
		t.Fatalf("page.summary mutated despite blocking before-rule: got %q, want %q", got, "v1")
	}
}

func TestLinkAttachTaskStopsAtABlockingRule(t *testing.T) {
	ctx := context.Background()
	st, d := newRulesTestDispatcher(t)
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"task", "t-1", map[string]any{"title": "Target"}},
		{"link", "lnk-locked", map[string]any{"title": "Locked", "url": "https://example.com"}},
		{"rule", "rule-block", map[string]any{
			"title": "Block attaching", "enabled": true, "targetKind": "link", "property": "taskId", "toValue": "t-1",
			"phase": domain.RulePhaseBefore, "stopOnError": true,
			"action": "task.add_subtask", "actionArgs": map[string]any{"id": "gone", "title": "x"},
		}},
	} {
		if _, err := st.Create(ctx, r.kind, r.id, r.props); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := d.Execute(ctx, "link.attach_task", map[string]any{"id": "lnk-locked", "taskId": "t-1"}); err == nil {
		t.Fatal("expected the before-rule to block link.attach_task")
	}
	rels, err := st.Related(ctx, domain.Ref{Kind: "link", ID: "lnk-locked"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 0 {
		t.Fatalf("a blocked link.attach_task left relations: %+v", rels)
	}
}
