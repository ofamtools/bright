package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAutoTagInlineHashtagsOnCreatePatchAndSetProperty(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// 1. Create task with inline #hashtags in title & body -> merges onto tags without rewriting text.
	origTitle := "Ship #auth #foo-bar #area:backend #fff https://ex.co#frag"
	tk, err := st.Create(ctx, "task", "t-auto-1", map[string]any{
		"title": origTitle,
		"body":  "# Heading\nAlso check #perf and #123 and #1a2b3c",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if tk.StringProp("title") != origTitle {
		t.Fatalf("title was rewritten: got %q, want %q", tk.StringProp("title"), origTitle)
	}
	wantTags := []string{"area:backend", "auth", "foo-bar", "perf", "task"}
	if got := tk.Tags(); !slices.Equal(got, wantTags) {
		t.Fatalf("tags on create = %v, want %v", got, wantTags)
	}

	// 2. Long title (>72 chars) with hashtag at the end still extracts inline tag.
	longTitle := "Investigate a very long multi-word task description that gets compacted into body with #endtag"
	longTk, err := st.Create(ctx, "task", "t-auto-long", map[string]any{"title": longTitle})
	if err != nil {
		t.Fatalf("create long task: %v", err)
	}
	if !longTk.HasTag("endtag") {
		t.Fatalf("expected #endtag extracted from long title, got tags %v", longTk.Tags())
	}

	// 3. Patch & SetProperty on prompt / description / title merge new tags while preserving existing tags.
	updated, err := st.SetProperty(ctx, tk.Ref(), "description", "Follow up on #qa and #auth")
	if err != nil {
		t.Fatalf("SetProperty description: %v", err)
	}
	if !updated.HasTag("qa") || !updated.HasTag("auth") || !updated.HasTag("perf") {
		t.Fatalf("SetProperty tags = %v, want qa + existing tags", updated.Tags())
	}

	turn, err := st.Create(ctx, "turn", "tr-auto-1", map[string]any{
		"prompt": "Debug #latency in #ui",
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	for _, want := range []string{"ai", "latency", "turn", "ui"} {
		if !turn.HasTag(want) {
			t.Fatalf("turn tags = %v, missing %q", turn.Tags(), want)
		}
	}

	// 4. Removing a tag manually and patching another field does NOT resurrect removed tags from untouched title.
	if _, err := st.SetProperty(ctx, tk.Ref(), "tags", []string{"task", "kept"}); err != nil {
		t.Fatalf("manual tag edit: %v", err)
	}
	afterDesc, err := st.Patch(ctx, tk.Ref(), map[string]any{"description": "Plain notes with #fresh"})
	if err != nil {
		t.Fatalf("patch description: %v", err)
	}
	if afterDesc.HasTag("auth") {
		t.Fatalf("patching description resurrected manually removed tag 'auth': %v", afterDesc.Tags())
	}
	if !afterDesc.HasTag("kept") || !afterDesc.HasTag("fresh") {
		t.Fatalf("expected kept + fresh tags, got %v", afterDesc.Tags())
	}

	// 5. Internal/config kinds (setting, theme) never get inline auto-tagged.
	cfgRec, err := st.Create(ctx, "setting", "ui.sample_opt", map[string]any{
		"description": "Toggle #word parsing",
		"value":       true,
	})
	if err != nil {
		t.Fatalf("create setting: %v", err)
	}
	if len(cfgRec.Tags()) != 0 {
		t.Fatalf("setting should not be inline auto-tagged, got %v", cfgRec.Tags())
	}

	// 6. Opt-out via setting:ui.inline_autotag=false disables inline auto-tagging on Create and Patch.
	if _, err := st.Upsert(ctx, "setting", "ui.inline_autotag", map[string]any{"value": false}); err != nil {
		t.Fatalf("set ui.inline_autotag=false: %v", err)
	}
	disabledTk, err := st.Create(ctx, "task", "t-auto-off", map[string]any{
		"title": "Should not tag #disabled",
	})
	if err != nil {
		t.Fatalf("create with autotag off: %v", err)
	}
	if disabledTk.HasTag("disabled") {
		t.Fatalf("ui.inline_autotag=false should skip inline auto-tagging on create, got %v", disabledTk.Tags())
	}
	patchedOff, err := st.SetProperty(ctx, disabledTk.Ref(), "body", "Still should not tag #nope")
	if err != nil {
		t.Fatalf("patch with autotag off: %v", err)
	}
	if patchedOff.HasTag("nope") {
		t.Fatalf("ui.inline_autotag=false should skip inline auto-tagging on patch, got %v", patchedOff.Tags())
	}
	_ = domain.Ref{}
}
