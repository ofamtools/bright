package keymap

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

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
	if !slices.Contains(report.MinorOnlyLower, "q") {
		t.Fatalf("expected q in MinorOnlyLower, got open=%v minorOnly=%v", report.OpenLower, report.MinorOnlyLower)
	}
	if !slices.Contains(report.OpenCtrl, "ctrl+x") {
		t.Fatalf("expected ctrl+x in OpenCtrl, got %v", report.OpenCtrl)
	}
	if len(report.PrefixOcclusions) == 0 {
		t.Fatalf("expected AnalyzeGaps to detect known g h -> g h * prefix occlusion")
	}
}

// TestAnalyzeGapsFollowsMabuchiiModeSemantics covers the Mabuchii rules that
// ofam.dev/o-tui/keymap.AnalyzeGaps does not share.
func TestAnalyzeGapsFollowsMabuchiiModeSemantics(t *testing.T) {
	report := AnalyzeGaps([]Binding{
		{Key: "x", Mode: "normal", When: "page==tasks", Action: "page.only"},
		{Key: "g h", Mode: "normal", Action: "global.chord"},
		{Key: "g", Mode: "minor.task", Action: "minor.single"},
		{Key: "g x", Mode: "minor.task", Action: "minor.chord"},
		{Key: "ctrl+a", Mode: "minor.pane.live", Action: "live.prefix"},
		{Key: "ctrl+a d", Mode: "minor.pane.live", Action: "live.detach"},
		{Key: "ctrl+a", Mode: "terminal", Action: "terminal.prefix"},
		{Key: "ctrl+a", Mode: "normal", Action: "normal.prefix"},
		{Key: "f14", Mode: "normal", Action: "global.function"},
	})

	for _, k := range []string{"ctrl+c", "ctrl+h", "ctrl+j", "ctrl+m"} {
		if slices.Contains(report.OpenCtrl, k) {
			t.Errorf("VT control alias %s is listed as open", k)
		}
	}
	if slices.Contains(report.OpenFunction, "f14") || !slices.Contains(report.OpenFunction, "f20") {
		t.Errorf("OpenFunction must cover f1..f20 without the bound f14, got %v", report.OpenFunction)
	}
	if !slices.Contains(report.OpenLower, "x") || slices.Contains(report.MinorOnlyLower, "x") {
		t.Errorf("a page-scoped key must not count as minor-only, got %v", report.MinorOnlyLower)
	}
	if len(report.MinorEncroachments) != 1 || report.MinorEncroachments[0].Action != "minor.single" {
		t.Errorf("only the single minor.task key encroaches, got %+v", report.MinorEncroachments)
	}
	var liveShort []string
	for _, o := range report.PrefixOcclusions {
		if o.LongMode == "minor.pane.live" {
			liveShort = append(liveShort, o.ShortMode)
		}
	}
	slices.Sort(liveShort)
	if !slices.Equal(liveShort, []string{"minor.pane.live", "terminal"}) {
		t.Errorf("live pane chords co-occur with terminal and live modes only, got %v", liveShort)
	}
}
