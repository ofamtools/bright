package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedNounCompositionFreshAndUpgrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// Ensure defaultNouns has no duplicate kinds.
	seen := map[string]bool{}
	for _, n := range defaultNouns() {
		if seen[n.Kind] {
			t.Errorf("duplicate noun kind %q in defaultNouns()", n.Kind)
		}
		seen[n.Kind] = true
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	wantAlso := map[string][]string{
		"attachment": {"file", "image", "clipboard"},
		"image":      {"file"},
		"document":   {"file"},
		"code_file":  {"file"},
		"video":      {"file"},
		"worktree":   {"dir"},
		"repo":       {"dir"},
	}
	for kind, want := range wantAlso {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatalf("get noun:%s: %v", kind, err)
		}
		if got := rec.NounSchema().Also; !slices.Equal(got, want) {
			t.Fatalf("noun:%s also = %v, want %v", kind, got, want)
		}
	}

	// Nouns with ambiguous or non-`path` properties must never compose file/dir automatically.
	for _, kind := range []string{"context", "extension", "queue_entry", "dictation"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatalf("get noun:%s: %v", kind, err)
		}
		if got := rec.NounSchema().Also; len(got) != 0 {
			t.Fatalf("noun:%s must not compose file/dir, got also = %v", kind, got)
		}
	}

	if _, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "clipboard"}); err != nil {
		t.Fatalf("get noun:clipboard: %v", err)
	}
	for _, modeID := range []string{"minor.attachment", "minor.file", "minor.image", "minor.clipboard", "minor.url"} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: modeID}); err != nil {
			t.Fatalf("missing mode %q: %v", modeID, err)
		}
	}

	// minor.url uses single-purpose hasProp:url and has lower priority than noun-specific modes.
	urlMode, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: "minor.url"})
	if err != nil {
		t.Fatalf("get mode:minor.url: %v", err)
	}
	if !urlMode.BoolProp("enabled") || urlMode.StringProp("targetKind") != "" || urlMode.StringProp("when") != "hasProp:url" {
		t.Fatalf("unexpected minor.url props: enabled=%v targetKind=%q when=%q",
			urlMode.BoolProp("enabled"), urlMode.StringProp("targetKind"), urlMode.StringProp("when"))
	}
	for _, higher := range []string{"minor.pr", "minor.link", "minor.service", "minor.slack_message", "minor.context"} {
		mRec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: higher})
		if err != nil {
			t.Fatalf("get %s: %v", higher, err)
		}
		if urlMode.IntProp("priority") >= mRec.IntProp("priority") {
			t.Fatalf("minor.url priority (%d) must be lower than %s (%d)",
				urlMode.IntProp("priority"), higher, mRec.IntProp("priority"))
		}
	}

	// Simulate an older DB where composed nouns had no `also` and legacy file/dir bindings lacked guards.
	attRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "attachment"})
	if err != nil {
		t.Fatalf("get noun:attachment: %v", err)
	}
	for _, kind := range []string{"attachment", "document", "code_file", "video", "worktree", "repo"} {
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: "noun", ID: kind}, "also", nil); err != nil {
			t.Fatalf("unset also on %s: %v", kind, err)
		}
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.file.open_os"}, "when", "focusedKind==file"); err != nil {
		t.Fatalf("set legacy when on spec.file.open_os: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.file.open_mabuchii"}, "when", ""); err != nil {
		t.Fatalf("clear when on spec.file.open_mabuchii: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.dir.open_mabuchii"}, "when", ""); err != nil {
		t.Fatalf("clear when on spec.dir.open_mabuchii: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.dir.reveal"}, "when", "focusedKind==dir"); err != nil {
		t.Fatalf("set legacy when on spec.dir.reveal: %v", err)
	}
	if err := seedNounComposition(ctx, st); err != nil {
		t.Fatalf("seedNounComposition upgrade: %v", err)
	}
	for kind, want := range wantAlso {
		upgraded, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatalf("re-read noun:%s: %v", kind, err)
		}
		if got := upgraded.NounSchema().Also; !slices.Equal(got, want) {
			t.Fatalf("upgraded noun:%s also = %v, want %v", kind, got, want)
		}
	}
	for id, wantWhen := range map[string]string{
		"spec.file.open_os":       "",
		"spec.file.open_mabuchii": "focusedKind!=document && focusedKind!=video",
		"spec.dir.open_mabuchii":  "page!=worktrees && page!=repos",
		"spec.dir.reveal":         "page!=worktrees && page!=repos && page!=dirty",
	} {
		upgradedBind, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: id})
		if err != nil {
			t.Fatalf("re-read %s: %v", id, err)
		}
		if got := upgradedBind.StringProp("when"); got != wantWhen {
			t.Fatalf("upgraded %s when = %q, want %q", id, got, wantWhen)
		}
	}

	// An emptied `also` is the owner's choice and stays empty at the next start.
	if _, err := st.SetProperty(ctx, attRec.Ref(), "also", []string{}); err != nil {
		t.Fatalf("empty also: %v", err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults after emptying also: %v", err)
	}
	emptied, err := st.Get(ctx, attRec.Ref())
	if err != nil {
		t.Fatalf("re-read noun:attachment: %v", err)
	}
	if got := emptied.NounSchema().Also; len(got) != 0 {
		t.Fatalf("emptied attachment also = %v, want it to stay empty", got)
	}
}

// TestCompositionModesNeverUseOverloadedHasProp enforces the owner's no-double-purpose-props
// rule: no seeded mode may guard on `hasProp:` over generic/overloaded display or ambiguous props.
func TestCompositionModesNeverUseOverloadedHasProp(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}
	modes, err := st.List(ctx, domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	forbidden := map[string]bool{
		"title":   true,
		"summary": true,
		"status":  true,
		"body":    true,
		"path":    true,
	}
	for _, m := range modes {
		when := m.StringProp("when")
		for _, tok := range strings.FieldsFunc(when, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '&' || r == '|' || r == '!' || r == '(' || r == ')'
		}) {
			if prop, ok := strings.CutPrefix(tok, "hasProp:"); ok && forbidden[prop] {
				t.Errorf("seeded mode %q uses forbidden overloaded hasProp:%s (when=%q)", m.ID, prop, when)
			}
		}
	}
}
