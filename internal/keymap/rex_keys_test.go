package keymap

import (
	"bytes"
	"slices"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
)

func TestDecodeCtrlLeftBracketAsEsc(t *testing.T) {
	cases := []struct {
		label string
		raw   []byte
		want  string
	}{
		{"kitty ctrl+[", []byte("\x1b[91;5u"), "esc"},
		{"kitty ctrl+[ press", []byte("\x1b[91;5:1u"), "esc"},
		{"kitty ctrl+[ repeat", []byte("\x1b[91;5:2u"), "esc"},
		{"kitty ctrl+[ alternate shifted", []byte("\x1b[91:123;5u"), "esc"},
		{"kitty ctrl+[ capslock", []byte("\x1b[91;69u"), "esc"},
		{"kitty ctrl+[ numlock", []byte("\x1b[91;133u"), "esc"},
		{"modifyOtherKeys ctrl+[", []byte("\x1b[27;5;91~"), "esc"},
		{"kitty ctrl+[ release", []byte("\x1b[91;5:3u"), "release:esc"},
		// Shift/Alt modifiers on [ must remain distinct from Esc.
		{"kitty ctrl+shift+[ stays distinct", []byte("\x1b[91;6u"), "ctrl+shift+["},
		{"kitty ctrl+alt+[ stays distinct", []byte("\x1b[91;7u"), "ctrl+alt+["},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			keys := DecodeKeys(tc.raw)
			if len(keys) != 1 || keys[0].Name != tc.want {
				t.Fatalf("DecodeKeys(%q) = %+v, want Name=%q", tc.raw, keys, tc.want)
			}
		})
	}
}

func TestCtrlLeftBracketRawForAndLegacyRaw(t *testing.T) {
	const claude = 1 | 4
	const nvim = 1 | 2

	keys := DecodeKeys([]byte("\x1b[91;5u"))
	if len(keys) != 1 {
		t.Fatalf("DecodeKeys returned %d keys", len(keys))
	}
	k := keys[0]
	if !bytes.Equal(k.LegacyRaw(), []byte{0x1b}) {
		t.Fatalf("LegacyRaw = %x, want 1b", k.LegacyRaw())
	}
	if got := string(k.RawFor(Protocol{})); got != "\x1b" {
		t.Fatalf("RawFor(legacy) = %q, want ESC", got)
	}
	if got := string(k.RawFor(Protocol{Kitty: claude})); got != "\x1b[27u" {
		t.Fatalf("RawFor(kitty claude) = %q, want \\x1b[27u", got)
	}
	if got := string(k.RawFor(Protocol{Modify: 2})); got != "\x1b" {
		t.Fatalf("RawFor(modify=2) = %q, want ESC", got)
	}

	rel := DecodeKeys([]byte("\x1b[91;5:3u"))[0]
	if rel.LegacyRaw() != nil {
		t.Fatalf("release LegacyRaw = %x, want nil", rel.LegacyRaw())
	}
	if got := string(rel.RawFor(Protocol{Kitty: nvim})); got != "\x1b[27;1:3u" {
		t.Fatalf("release RawFor(nvim) = %q, want \\x1b[27;1:3u", got)
	}
}

func TestDecodeCtrlRVariants(t *testing.T) {
	const claude = 1 | 4
	cases := []struct {
		seq     []byte
		wantRaw string
	}{
		{[]byte{0x12}, "\x1b[114;5u"},
		{[]byte("\x1b[114;5u"), "\x1b[114;5u"},
		{[]byte("\x1b[114;5:1u"), "\x1b[114;5u"},
		{[]byte("\x1b[114;69u"), "\x1b[114;69u"}, // preserves CapsLock lock bit
		{[]byte("\x1b[114:82;5u"), "\x1b[114;5u"},
		{[]byte("\x1b[27;5;114~"), "\x1b[114;5u"},
	}
	for _, tc := range cases {
		keys := DecodeKeys(tc.seq)
		if len(keys) != 1 || keys[0].Name != "ctrl+r" {
			t.Fatalf("DecodeKeys(%q) = %+v, want ctrl+r", tc.seq, keys)
		}
		if !bytes.Equal(keys[0].LegacyRaw(), []byte{0x12}) {
			t.Fatalf("LegacyRaw(%q) = %x, want 12", tc.seq, keys[0].LegacyRaw())
		}
		if got := string(keys[0].RawFor(Protocol{Kitty: claude})); got != tc.wantRaw {
			t.Fatalf("RawFor(%q, claude) = %q, want %q", tc.seq, got, tc.wantRaw)
		}
	}
}

func TestParseKeyParityExtensions(t *testing.T) {
	cases := []struct {
		token string
		want  string
	}{
		{"ctrl+[", "esc"},
		{"ctrl+space", "ctrl+space"},
		{"ctrl+backspace", "ctrl+backspace"},
		{`ctrl+\`, `ctrl+\`},
		{"ctrl+]", "ctrl+]"},
		{"ctrl+^", "ctrl+^"},
		{"insert", "insert"},
		{"f1", "f1"},
		{"f12", "f12"},
		{"f14", "f14"},
		{"f16", "f16"},
		{"f20", "f20"},
	}
	for _, tc := range cases {
		k, err := ParseKey(tc.token)
		if err != nil {
			t.Fatalf("ParseKey(%q) error: %v", tc.token, err)
		}
		if k.Name != tc.want {
			t.Fatalf("ParseKey(%q).Name = %q, want %q", tc.token, k.Name, tc.want)
		}
		decoded := DecodeKeys(k.Raw)
		if len(decoded) != 1 || decoded[0].Name != tc.want {
			t.Fatalf("round-trip DecodeKeys(ParseKey(%q).Raw) = %+v, want %q", tc.token, decoded, tc.want)
		}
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
