package signals

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestWhatIsTypedIsCapturedOnce(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	ext := NewExtractor(st)
	ext.SetNowFunc(func() time.Time { return now })
	urls := func() []string {
		t.Helper()
		recs, err := st.List(ctx, domain.Query{Kind: "link"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, rec := range recs {
			out = append(out, rec.StringProp("url"))
		}
		return out
	}

	// The keys tell what is not sent yet: nothing of it is captured.
	for _, text := range []string{"see https://docs.ex", "see https://docs.example.com/a"} {
		ext.ScanScreen(ctx, "pane-1", "", "❯ "+text, NewTyping(text, false))
	}
	if got := urls(); len(got) != 0 {
		t.Fatalf("captured while typing: %v", got)
	}
	// Sent, it is read as a whole.
	ext.ScanUserPrompt(ctx, "pane-1", "", "see https://docs.example.com/api")
	if got := urls(); len(got) != 1 || got[0] != "https://docs.example.com/api" {
		t.Fatalf("after sending: %v", got)
	}

	// Nobody knows the text after a completion: then a capture follows it, also after a pause
	// and an edit in the middle, and the prompt ends it.
	ext.ScanScreen(ctx, "pane-2", "", "❯ see https://other.example.com/gide/start", NewTyping("", true))
	now = now.Add(time.Minute)
	ext.ScanScreen(ctx, "pane-2", "", "❯ see https://other.example.com/guide/start", NewTyping("", true))
	now = now.Add(time.Minute)
	ext.ScanUserPrompt(ctx, "pane-2", "", "see https://other.example.com/guide/start?tab=2")
	if got := urls(); len(got) != 2 {
		t.Fatalf("an edit made another record: %v", got)
	}

	// What the agent wrote is no beginning of the next prompt.
	ext.ScanScreen(ctx, "pane-3", "", "Read https://agent.example.com/docs", NewTyping("", false))
	ext.ScanUserPrompt(ctx, "pane-3", "", "and https://agent.example.com/docs/more")
	if got := urls(); len(got) != 4 {
		t.Fatalf("the prompt took a link of the agent: %v", got)
	}
}

// What stood in the box and was sent as it was, or was taken out again, is not overwritten by
// the next prompt, however alike the two are.
func TestTheNextPromptKeepsWhatWasSent(t *testing.T) {
	ctx := context.Background()
	for name, sent := range map[string]string{
		"sent as it was":    "read internal/page/agents/draw.go",
		"sent without path": "read the drawing code",
	} {
		t.Run(name, func(t *testing.T) {
			st := openTestStore(t)
			_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
			now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
			ext := NewExtractor(st)
			ext.SetNowFunc(func() time.Time { return now })
			ext.ScanScreen(ctx, "pane-1", "", "❯ read internal/page/agents/draw.go", NewTyping("", true))
			ext.ScanUserPrompt(ctx, "pane-1", "", sent)
			now = now.Add(time.Minute)
			ext.ScanScreen(ctx, "pane-1", "", "❯ read internal/page/agents/keys.go", NewTyping("", true))
			ext.ScanUserPrompt(ctx, "pane-1", "", "read internal/page/agents/keys.go")
			recs, err := st.List(ctx, domain.Query{Kind: domain.CodeFileKind})
			if err != nil {
				t.Fatal(err)
			}
			if len(recs) != 2 {
				t.Fatalf("want both files, got %d: %+v", len(recs), recs)
			}
		})
	}
}

func TestPathAndURLForms(t *testing.T) {
	for text, want := range map[string]ExtractedDoc{
		"[plan](<docs/my plan.md>)":                  {Path: "docs/my plan.md"},
		"[plan](~/My Notes/plan.md)":                 {Path: "~/My Notes/plan.md"},
		`[plan](docs/plan.md "the plan")`:            {Path: "docs/plan.md"},
		"[code](internal/app/app.go#L10-L20)":        {Path: "internal/app/app.go", Location: "L10-L20"},
		"see internal/app/app.go:10-20, please":      {Path: "internal/app/app.go", Location: "10-20"},
		"see internal/app/app.go#L42.":               {Path: "internal/app/app.go", Location: "L42"},
		`open ~/My\ Notes/plan.md now`:               {Path: "~/My Notes/plan.md"},
		"in `~/proj/bright/docs/purpose.md`":         {Path: "~/proj/bright/docs/purpose.md"},
		"edit app/[slug]/page.tsx":                   {Path: "app/[slug]/page.tsx"},
		"see docs/überblick.md":                      {Path: "docs/überblick.md"},
		"+++ b/internal/app/app.go":                  {Path: "internal/app/app.go"},
		`"/Users/me/My Notes/spec.md:12" is the one`: {Path: "/Users/me/My Notes/spec.md", Location: "12"},
	} {
		got := ExtractDocuments(text)
		if len(got) != 1 || got[0].Path != want.Path || got[0].Location != want.Location {
			t.Errorf("%s: got %+v, want %+v", text, got, want)
		}
	}
	for text, want := range map[string]ExtractedLink{
		`[API](https://example.com/a_(b)?q=1&r=2#top "title")`: {URL: "https://example.com/a_(b)?q=1&r=2#top", Title: "API"},
		"**https://example.com/a?x=[1]**":                      {URL: "https://example.com/a?x=[1]", Title: "https://example.com/a?x=[1]"},
		"│ https://example.com/a │":                            {URL: "https://example.com/a", Title: "https://example.com/a"},
		"see www.example.com/docs?a=1.":                        {URL: "https://www.example.com/docs?a=1", Title: "https://www.example.com/docs?a=1"},
	} {
		if got := ExtractLinks(text); len(got) != 1 || got[0] != want {
			t.Errorf("%s: got %+v, want %+v", text, got, want)
		}
	}
	if got := ExtractLinks("https://example.com/very/lo…"); len(got) != 0 {
		t.Errorf("a cut link was captured: %+v", got)
	}
}
