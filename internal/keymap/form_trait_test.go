package keymap

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestFormTraitRoutesNavAndSubmitKeys(t *testing.T) {
	res := NewResolver(catalog.NewDefault(), nil)

	formFacts := domain.Facts{
		Page:        "tasks",
		MajorMode:   "picker",
		OverlayOpen: true,
		OverlayKind: "form",
		MinorModes:  []string{"minor.trait.form"},
		Extra:       map[string]string{"formActive": "true"},
	}

	cases := []struct {
		key  string
		want string
	}{
		{"tab", "form_next"},
		{"backtab", "form_prev"},
		{"ctrl+s", "form_submit"},
		{"shift+enter", "form_submit"},
	}
	for _, tc := range cases {
		m := res.Feed(tc.key, formFacts)
		if !m.Matched || m.Binding.Mode != "minor.trait.form" || m.Binding.Action != "ui.page.command" || m.Binding.Args["command"] != tc.want {
			t.Fatalf("key %q in form modal resolved to %+v, want minor.trait.form ui.page.command(%s)", tc.key, m, tc.want)
		}
	}

	// While typing in insert mode, shift+enter must remain readline newline, never hijacked by minor.trait.form.
	insertFacts := formFacts
	insertFacts.MajorMode = "insert"
	if m := res.Feed("shift+enter", insertFacts); !m.Matched || m.Binding.Mode != "insert" || m.Binding.Action != "ui.readline" {
		t.Fatalf("shift+enter in insert mode = %+v, want insert ui.readline(newline)", m)
	}

	// Unrelated modal without formActive must not match minor.trait.form.
	otherModal := domain.Facts{
		Page:        "tasks",
		MajorMode:   "picker",
		OverlayOpen: true,
		OverlayKind: "help",
		MinorModes:  []string{"minor.trait.form"},
	}
	for _, key := range []string{"tab", "backtab", "ctrl+s", "shift+enter"} {
		if m := res.Feed(key, otherModal); m.Matched && m.Binding.Mode == "minor.trait.form" {
			t.Fatalf("minor.trait.form leaked key %q into unrelated modal: %+v", key, m)
		}
	}
}
