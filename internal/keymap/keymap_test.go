package keymap

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestEmacsMinorModeBindingSwitching(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)

	// Focused on a PR -> `r` triggers pr.review!
	prFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.pr"},
		FocusedKind: "pr",
		HasFocus:    true,
	}
	m2 := res.Feed("r", prFacts)
	if !m2.Matched || m2.Binding.Action != "pr.review" {
		t.Fatalf("expected pr.review for PR minor mode, got %+v", m2)
	}

	// Switch focus to a Slack message -> the EXACT SAME `r` triggers slack.reply!
	slackFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.slack_message"},
		FocusedKind: "slack_message",
		HasFocus:    true,
	}
	m3 := res.Feed("r", slackFacts)
	if !m3.Matched || m3.Binding.Action != "slack.reply" {
		t.Fatalf("expected slack.reply for Slack minor mode, got %+v", m3)
	}

	// Switch focus to a Video -> `x` triggers video.transcribe!
	vidFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.video"},
		FocusedKind: "video",
		HasFocus:    true,
	}
	m4 := res.Feed("x", vidFacts)
	if !m4.Matched || m4.Binding.Action != "video.transcribe" {
		t.Fatalf("expected video.transcribe for Video minor mode, got %+v", m4)
	}
}

func TestDecodeKeys(t *testing.T) {
	keys := DecodeKeys([]byte{0x01, 0x1b, '[', 'A', 'q', '\r'})
	want := []string{"ctrl+a", "up", "q", "enter"}
	if len(keys) != len(want) {
		t.Fatalf("want %v, got %+v", want, keys)
	}
	for i, w := range want {
		if keys[i].Name != w {
			t.Fatalf("idx %d: want %s, got %s", i, w, keys[i].Name)
		}
	}
}

func TestReloadPreservesPendingChord(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)
	facts := domain.Facts{Page: "feed", MajorMode: "normal"}

	m1 := res.Feed("g", facts)
	if !m1.Pending || res.Pending() != "g" {
		t.Fatalf("expected pending chord g, got %+v", m1)
	}

	// Simulate a background store refresh (e.g., agent output / pipeline tick) calling Reload.
	res.Reload(cat, nil)
	if res.Pending() != "g" {
		t.Fatalf("Reload wiped in-progress chord! pending=%q", res.Pending())
	}

	m2 := res.Feed("t", facts)
	if !m2.Matched || m2.Binding.Action != "ui.theme.cycle" {
		t.Fatalf("expected g t to complete after Reload, got %+v", m2)
	}
}

func TestDecodeF14AndInsert(t *testing.T) {
	// Xterm CSI 26~ -> f14, Kitty CSI 57377u -> f14, CSI 2~ -> insert
	cases := []struct {
		raw  []byte
		want string
	}{
		{[]byte("\x1b[26~"), "f14"},
		{[]byte("\x1b[1;2Q"), "f14"},
		{[]byte("\x1b[57377u"), "f14"},
		{[]byte("\x1b[57384u"), "f21"},
		{[]byte("\x1b[2~"), "insert"},
		{[]byte("\x1b[25~"), "f13"},
		{[]byte("\x1b[28~"), "f15"},
		{[]byte("\x1bOP"), "f1"},
		{[]byte("\x1b[1;2A"), "shift+up"},
		{[]byte("\x1b[1;5A"), "ctrl+up"},
		{[]byte("\x1b[13;5u"), "ctrl+enter"},
		{[]byte("\x1b[107;9u"), "super+k"},
		{[]byte("\x1b[27;5;13~"), "ctrl+enter"},
		{[]byte("\x1b[5;2~"), "shift+pgup"},
		{[]byte{0x00}, "ctrl+space"},
		{[]byte("\x1b[I"), "focus_in"},
		{[]byte("\x1b[O"), "focus_out"},
	}
	for _, tc := range cases {
		keys := DecodeKeys(tc.raw)
		if len(keys) != 1 || keys[0].Name != tc.want {
			t.Errorf("DecodeKeys(%q) = %+v, want %q", tc.raw, keys, tc.want)
		}
	}
}

func TestContextChainResolutionOrder(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)

	// 1. This page beats global motions even without numeric priority hacks (H on prototypes).
	protoFacts := domain.Facts{Page: "prototypes", MajorMode: "normal", HasFocus: false}
	m := res.Feed("H", protoFacts)
	if !m.Matched || m.Binding.ID != "bind.prototype.model_prev" {
		t.Fatalf("H on prototypes expected bind.prototype.model_prev, got %+v", m)
	}

	// 2. ActiveBindings places this noun -> this page -> global in ContextChain order.
	tasksFacts := domain.Facts{
		Page:        "tasks",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.task"},
		FocusedKind: "task",
		HasFocus:    true,
	}
	active := res.ActiveBindings(tasksFacts)
	lastScope := ScopeNoun
	for _, b := range active {
		sc := BindingScope(b)
		if sc < lastScope {
			t.Fatalf("ActiveBindings broke ContextChain order at %s (%s): scope %d after %d", b.ID, b.Key, sc, lastScope)
		}
		lastScope = sc
	}

	// 3. Focused dot beats page and global on enter.
	dotFacts := domain.Facts{Page: "tasks", MajorMode: "normal", DotFocused: true, HasFocus: true}
	if md := res.Feed("enter", dotFacts); !md.Matched || md.Binding.Action != "dot.open" {
		t.Fatalf("enter with dotFocused expected dot.open, got %+v", md)
	}

	// 4. User custom binding overrides built-ins cleanly.
	custom := []domain.Record{
		{
			ID:   "bind.custom.cycle",
			Kind: "binding",
			Props: map[string]any{
				"key":     "s",
				"mode":    "normal",
				"action":  "record.toggle_star",
				"label":   "custom star",
				"enabled": true,
			},
		},
	}
	res.Reload(cat, custom)
	if mc := res.Feed("s", tasksFacts); !mc.Matched || mc.Binding.Action != "record.toggle_star" {
		t.Fatalf("user custom binding on s must win over minor.task, got %+v", mc)
	}
}

func TestPageMinorModeScopeRankAndIsolation(t *testing.T) {
	if !IsPageMinorMode("minor.page.tasks") || IsPageMinorMode("minor.page") || IsPageMinorMode("minor.task") {
		t.Fatalf("IsPageMinorMode misclassified mode names")
	}
	if sc := BindingScope(Binding{Mode: "minor.page.tasks", Action: "task.hub_compose"}); sc != ScopePage {
		t.Fatalf("BindingScope(minor.page.tasks) = %v, want ScopePage", sc)
	}
	if sc := BindingScope(Binding{Mode: "minor.page", Action: "page.open"}); sc != ScopeNoun {
		t.Fatalf("BindingScope(minor.page) = %v, want ScopeNoun", sc)
	}

	// Noun minor mode (rank 2) beats page minor mode (rank 3) beats global (rank 5) beats motion (rank 6).
	res := NewResolver(nil, []domain.Record{
		{ID: "b.motion", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "ui.motion", "builtin": true, "enabled": true}},
		{ID: "b.global", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "global.act", "builtin": true, "enabled": true}},
		{ID: "b.page", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.page.tasks", "action": "page.act", "builtin": true, "enabled": true}},
		{ID: "b.noun", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.task", "action": "noun.act", "builtin": true, "enabled": true}},
	})
	both := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.task", "minor.page.tasks"}, FocusedKind: "task", HasFocus: true}
	if m := res.Feed("r", both); !m.Matched || m.Binding.Action != "noun.act" {
		t.Fatalf("expected minor.task to beat minor.page.tasks, got %+v", m)
	}
	pageOnly := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.page.tasks"}}
	if m := res.Feed("r", pageOnly); !m.Matched || m.Binding.Action != "page.act" {
		t.Fatalf("expected minor.page.tasks to beat global normal, got %+v", m)
	}
	// Modal isolation: minor.page.tasks must NOT fire while overlay is open or in picker/terminal mode.
	modal := domain.Facts{Page: "tasks", MajorMode: "picker", OverlayOpen: true, OverlayKind: "tasks", MinorModes: []string{"minor.page.tasks"}}
	if m := res.Feed("r", modal); m.Matched && m.Binding.Action == "page.act" {
		t.Fatalf("minor.page.tasks leaked into modal: %+v", m)
	}
	// CanMeet: page minor mode meets noun minor mode on same page, never another page minor mode.
	if !CanMeet(Binding{Mode: "minor.page.tasks"}, Binding{Mode: "minor.task"}) {
		t.Errorf("expected minor.page.tasks and minor.task to be able to meet")
	}
	if CanMeet(Binding{Mode: "minor.page.tasks"}, Binding{Mode: "minor.page.feed"}) {
		t.Errorf("two distinct minor.page.* modes must not meet")
	}
}
