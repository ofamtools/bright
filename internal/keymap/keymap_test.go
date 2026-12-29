package keymap

import (
	"slices"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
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

func TestShiftEnterResolvesIdenticallyToAltEnterInInsertMode(t *testing.T) {
	res := NewResolver(catalog.NewDefault(), nil)
	facts := domain.Facts{MajorMode: "insert"}

	seqs := [][]byte{
		[]byte("\x1b[13;2u"),
		[]byte("\x1b[13;2:1u"),
		[]byte("\x1b[13:13;2u"),
		[]byte("\x1b[27;2;13~"),
		[]byte("\x1b[57414;2u"),
		[]byte("\x1b\r"),
		[]byte("\x1b[13;3u"),
		[]byte("\x1b[27;3;13~"),
	}
	for _, seq := range seqs {
		keys := DecodeKeys(seq)
		if len(keys) != 1 {
			t.Fatalf("DecodeKeys(%q) = %+v", seq, keys)
		}
		m := res.Feed(keys[0].Name, facts)
		if !m.Matched || m.Binding.Action != "ui.readline" || m.Binding.Args["operation"] != "newline" {
			t.Fatalf("seq %q (key %q) resolved to %+v, want ui.readline newline", seq, keys[0].Name, m)
		}
	}

	rel := DecodeKeys([]byte("\x1b[13;2:3u"))
	if m := res.Feed(rel[0].Name, facts); m.Matched {
		t.Fatalf("key release %q unexpectedly matched %+v", rel[0].Name, m)
	}
}

func TestFailedChordCancelsWithoutFiringTrailingKey(t *testing.T) {
	res := NewResolver(catalog.NewDefault(), nil)
	facts := domain.Facts{
		Page:        "tasks",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.task"},
		FocusedKind: "task",
		HasFocus:    true,
	}
	m1 := res.Feed("z", facts)
	if !m1.Pending {
		t.Fatalf("expected pending chord on z, got %+v", m1)
	}
	m2 := res.Feed("d", facts)
	if m2.Matched || m2.Pending || !m2.Cancelled || m2.Sequence != "z d" {
		t.Fatalf("expected failed chord z d to cancel without firing d, got %+v", m2)
	}
	if res.Pending() != "" {
		t.Fatalf("pending chord not cleared: %q", res.Pending())
	}
}

func TestHasCustomMatchAndAnalyzeGaps(t *testing.T) {
	cat := catalog.NewDefault()
	custom := []domain.Record{
		{
			ID:   "bind.custom.help_y",
			Kind: "binding",
			Props: map[string]any{
				"key":     "Y",
				"mode":    "normal",
				"action":  "ui.help.open",
				"label":   "custom help",
				"builtin": false,
				"enabled": true,
			},
		},
	}
	res := NewResolver(cat, custom)
	facts := domain.Facts{Page: "tasks", MajorMode: "normal"}
	if !res.HasCustomMatch("Y", facts) {
		t.Fatalf("expected HasCustomMatch(Y) = true")
	}
	if res.HasCustomMatch("j", facts) {
		t.Fatalf("expected HasCustomMatch(j) = false for builtin motion")
	}

	report := AnalyzeGaps(NewResolver(cat, nil).AllBindings())
	if !slices.Contains(report.OpenLower, "q") {
		t.Fatalf("expected q in OpenLower, got %v", report.OpenLower)
	}
	if !slices.Contains(report.OpenCtrl, "ctrl+x") {
		t.Fatalf("expected ctrl+x in OpenCtrl, got %v", report.OpenCtrl)
	}
	if len(report.PrefixOcclusions) == 0 {
		t.Fatalf("expected AnalyzeGaps to detect known g h -> g h * prefix occlusion")
	}
}
