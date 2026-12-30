package bypane

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
)

func richSectionsShop() *data {
	d := talkShop()
	d.add("pr", "pr-1", 2*time.Minute, map[string]any{"paneId": "pane-ask", "title": "One-step checkout PR", "status": "open"})
	d.add("service", "svc-1", 1*time.Minute, map[string]any{"paneId": "pane-ask", "title": "dev-server", "status": "running"})
	d.add("link", "lnk-1", 6*time.Minute, map[string]any{"paneId": "pane-ask", "title": "Stripe Checkout Docs", "url": "https://www.stripe.com/docs/checkout"})
	d.add("link", "lnk-2", 5*time.Minute, map[string]any{"paneId": "pane-ask", "title": "RFC Spec", "url": "https://docs.example.dev/rfc-42"})
	d.add("snippet", "snp-1", 3*time.Minute, map[string]any{"paneId": "pane-ask", "title": "Retry helper"})
	d.add("snippet", "snp-2", 2*time.Minute, map[string]any{"paneId": "pane-ask", "title": "Tax formula"})
	d.add("page", "pg-1", 7*time.Minute, map[string]any{"paneId": "pane-ask", "title": "Rollout Plan", "slug": "rollout-plan"})
	d.add("attachment", "att-1", 4*time.Minute, map[string]any{"title": "Wireframe PNG"})
	d.add("attachment", "att-2", 3*time.Minute, map[string]any{"title": "Trace log"})
	d.add("command", "cmd-1", 4*time.Minute, map[string]any{"title": "Run checkout smoke test"})
	d.dots = map[string][]domain.DotSpec{
		"pane-ask": {
			{Ref: domain.Ref{Kind: "attachment", ID: "att-1"}, Kind: "attachment", Label: "Wireframe PNG"},
			{Ref: domain.Ref{Kind: "attachment", ID: "att-2"}, Kind: "attachment", Label: "Trace log"},
		},
	}
	d.link("pane:pane-ask", "uses", "command:cmd-1")
	d.recs["document"][0].Props["path"] = "/Users/tester/proj/bright/docs/checkout.md"
	return d
}

// All-dots badges appear for link, snippet, page, attachment, and command alongside the classic badges,
// and in classic modal mode (ui.by_pane_badge_section=false) Enter opens single-item badges directly
// or picks from multi-item badges.
func TestAllDotBadgesShowEveryLinkedKindAndOptOut(t *testing.T) {
	d := richSectionsShop()
	d.disable(sections.BadgeSectionSetting)
	p := open(d, 150, 44)
	got := strings.Join(frame(p, d, 150, 44), "\n")
	for _, want := range []string{
		"1 decision", "3 documents", "1 PR", "1 running service",
		"2 links", "1 page", "2 snippets", "2 attachments", "1 command",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("all-dots badge strip missing %q:\n%s", want, got)
		}
	}

	// Clicking/opening a single-item badge (1 page) opens the record directly.
	eff := p.Do(page.Click{Kind: "badge", ID: "page", Double: true}, d)
	if len(eff) != 1 {
		t.Fatalf("double-click on 1 page badge = %#v, want Open{page:pg-1}", eff)
	}
	if op, ok := eff[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "page", ID: "pg-1"}) {
		t.Fatalf("double-click on 1 page badge = %#v, want Open{page:pg-1}", eff)
	}
	// Opening a multi-item badge (2 attachments) returns a Pick listing both attachments.
	eff = p.Do(page.Click{Kind: "badge", ID: "attachment", Double: true}, d)
	pick, ok := eff[0].(page.Pick)
	if !ok || len(pick.Choices) != 2 || pick.Choices[0].ID != "attachment:att-1" {
		t.Fatalf("2 attachments badge = %#v, want Pick with 2 attachments", eff)
	}

	// Opt-out (ui.by_pane_all_dot_badges = false) restores only the classic 6 badges.
	d.disable(sections.AllDotBadgesSetting)
	p.builtAt = time.Time{}
	off := strings.Join(frame(p, d, 150, 44), "\n")
	for _, keep := range []string{"1 decision", "3 documents", "1 PR", "1 running service"} {
		if !strings.Contains(off, keep) {
			t.Errorf("opt-out lost classic badge %q:\n%s", keep, off)
		}
	}
	for _, gone := range []string{"2 links", "1 page", "2 snippets", "2 attachments", "1 command"} {
		if strings.Contains(off, gone) {
			t.Errorf("opt-out %s=false still showed %q:\n%s", sections.AllDotBadgesSetting, gone, off)
		}
	}
}

// Selected badge inline section (default ui.by_pane_badge_section=true) puts Topics in the badge
// strip and replaces both Documents & Links and Topics with the selected badge's inline items—no
// picker modal opens when clicking or pressing Enter on a badge.
func TestSelectedBadgeInlineSectionReplacesModalAndStacks(t *testing.T) {
	d := richSectionsShop()
	p := open(d, 150, 44)
	got := strings.Join(frame(p, d, 150, 44), "\n")
	if !strings.Contains(got, "3 topics") {
		t.Fatalf("expected topics badge in strip:\n%s", got)
	}
	if !strings.Contains(got, "TOPICS") || strings.Contains(got, "DOCUMENTS & LINKS") {
		t.Fatalf("default selected badge (topics) should show TOPICS and not stacked DOCUMENTS & LINKS:\n%s", got)
	}

	// Clicking 2 attachments replaces TOPICS inline with ATTACHMENTS 2 (no modal).
	if eff := p.Do(page.Click{Kind: "badge", ID: "attachment"}, d); len(eff) != 0 {
		t.Fatalf("single-click on badge should switch inline without opening a modal, got %#v", eff)
	}
	attScr := strings.Join(frame(p, d, 150, 44), "\n")
	if !strings.Contains(attScr, "ATTACHMENTS") || !strings.Contains(attScr, "Wireframe PNG") || !strings.Contains(attScr, "Trace log") {
		t.Fatalf("expected ATTACHMENTS inline rows after clicking attachment badge:\n%s", attScr)
	}
	if strings.Contains(attScr, "TOPICS") || strings.Contains(attScr, "DOCUMENTS & LINKS") {
		t.Fatalf("switching to attachment badge should replace TOPICS/DOCUMENTS & LINKS:\n%s", attScr)
	}
	if !strings.Contains(attScr, "CONVERSATION") {
		t.Fatalf("CONVERSATION should remain visible below inline badge section:\n%s", attScr)
	}

	// Pressing Enter on the badge focuses the first inline row instead of popping a modal.
	if eff := press(p, d, "open"); len(eff) != 0 {
		t.Fatalf("enter on badge in inline mode must not pop a modal, got %#v", eff)
	}
	if p.stop != stopDocs {
		t.Fatalf("enter on attachment badge should move focus to inline section (stopDocs), got %q", p.stop)
	}
	eff := press(p, d, "open")
	if len(eff) != 1 {
		t.Fatalf("enter on focused attachment row = %#v, want Open{attachment:att-1}", eff)
	}
	if op, ok := eff[0].(page.Open); !ok || op.Ref.Kind != "attachment" {
		t.Fatalf("enter on focused attachment row = %#v, want Open{attachment:...}", eff)
	}

	// Switching to questions badge shows DECISIONS inline and Enter follows the decision.
	p.Do(page.Click{Kind: "badge", ID: "questions", Double: true}, d)
	qScr := strings.Join(frame(p, d, 150, 44), "\n")
	if !strings.Contains(qScr, "DECISIONS") || p.stop != stopDocs {
		t.Fatalf("double-click on questions badge should show DECISIONS inline and focus it:\n%s", qScr)
	}
	if eff := press(p, d, "open"); len(eff) != 1 {
		t.Fatalf("enter on inline decision row = %#v, want Follow", eff)
	} else if _, ok := eff[0].(page.Follow); !ok {
		t.Fatalf("enter on inline decision row = %#v, want Follow", eff)
	}

	// Switching back to topics badge restores TOPICS inline.
	p.Do(page.Click{Kind: "badge", ID: sections.TopicsBadgeKind}, d)
	topScr := strings.Join(frame(p, d, 150, 44), "\n")
	if !strings.Contains(topScr, "TOPICS") || strings.Contains(topScr, "DECISIONS") {
		t.Fatalf("clicking topics badge should restore TOPICS inline:\n%s", topScr)
	}
}

// When ui.by_pane_badge_section is off, broken-out clickable Documents & Links rows appear above
// Topics and Conversation, support j/k navigation across all 5 stops, Enter opens the focused record,
// + N more toggles cleanly, and Conversation always remains visible at the bottom.
func TestDocumentsAndLinksRowsNavigationExpandAndOptOut(t *testing.T) {
	d := richSectionsShop()
	d.disable(sections.BadgeSectionSetting)
	for i := range 6 {
		d.add("link", fmt.Sprintf("lnk-extra-%d", i), time.Duration(-i)*time.Minute, map[string]any{
			"paneId": "pane-ask", "title": fmt.Sprintf("Extra link %d", i), "url": fmt.Sprintf("https://extra%d.example.com/guide", i),
		})
	}

	for _, size := range [][2]int{{180, 50}, {132, 42}, {80, 30}, {80, 24}} {
		w, h := size[0], size[1]
		p := open(d, w, h)
		lines := frame(p, d, w, h)
		scr := strings.Join(lines, "\n")
		lineOf := func(sub string) int {
			return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, sub) })
		}
		docY, topY, talkY := lineOf("DOCUMENTS & LINKS"), lineOf("TOPICS"), lineOf("CONVERSATION")
		if docY < 0 || topY < 0 || !(docY < topY) {
			t.Fatalf("%dx%d: expected DOCUMENTS & LINKS (%d) < TOPICS (%d):\n%s", w, h, docY, topY, scr)
		}
		if h >= 30 && (talkY < 0 || !(topY < talkY)) {
			t.Fatalf("%dx%d: expected TOPICS (%d) < CONVERSATION (%d):\n%s", w, h, topY, talkY, scr)
		}
		if !strings.Contains(scr, "◫") || !strings.Contains(scr, "Rollout Plan") {
			t.Fatalf("%dx%d: expected page glyph and title in Documents & Links:\n%s", w, h, scr)
		}
		if w >= 132 && (!strings.Contains(scr, "↗") || !strings.Contains(scr, "stripe.com")) {
			t.Fatalf("%dx%d: expected link glyph and host in Documents & Links:\n%s", w, h, scr)
		}
		if !strings.Contains(scr, " more") {
			t.Fatalf("%dx%d: expected collapsed + N more row in Documents & Links:\n%s", w, h, scr)
		}
		if h >= 36 && !strings.Contains(scr, "The button is too small") {
			t.Fatalf("%dx%d: Conversation content missing at bottom:\n%s", w, h, scr)
		} else if h >= 30 && !strings.Contains(scr, "You") {
			t.Fatalf("%dx%d: Conversation header missing at bottom:\n%s", w, h, scr)
		}
	}

	// Verify 5-stop navigation: WORK -> BADGES -> DOCS -> TOPICS -> CONVERSATION and back.
	p := open(d, 132, 44)
	press(p, d, "open") // enters stopTalk
	if p.stop != stopTalk {
		t.Fatalf("expected stopTalk, got %q", p.stop)
	}
	seenStops := []string{p.stop}
	for range 20 {
		press(p, d, "k")
		if seenStops[len(seenStops)-1] != p.stop {
			seenStops = append(seenStops, p.stop)
		}
		if p.stop == stopWork {
			break
		}
	}
	wantStops := []string{stopTalk, stopTopics, stopDocs, stopBadges, stopWork}
	if !slices.Equal(seenStops, wantStops) {
		t.Fatalf("upward stop sequence = %v, want %v", seenStops, wantStops)
	}

	// Move down into DOCS, check Focused record and Enter opens it directly.
	press(p, d, "j")
	for p.stop != stopDocs {
		press(p, d, "j")
	}
	if f := p.Facts(d); !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "page", ID: "pg-1"}) {
		t.Fatalf("first doc row focus = %v (%v), want page:pg-1", f.Focused.Ref(), f.HasFocused)
	}
	if eff := press(p, d, "open"); len(eff) != 1 {
		t.Fatalf("enter on page row = %#v, want Open{page:pg-1}", eff)
	} else if op, ok := eff[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "page", ID: "pg-1"}) {
		t.Fatalf("enter on page row = %#v, want Open{page:pg-1}", eff)
	}

	// Step to the link row and verify Enter opens link:lnk-1.
	press(p, d, "j")
	if eff := press(p, d, "open"); len(eff) != 1 {
		t.Fatalf("enter on link row = %#v, want Open{link:lnk-1}", eff)
	} else if op, ok := eff[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "link", ID: "lnk-1"}) {
		t.Fatalf("enter on link row = %#v, want Open{link:lnk-1}", eff)
	}

	// Keep + Resume preserves stopDocs and focused doc key.
	raw, err := json.Marshal(p.Keep(d))
	if err != nil {
		t.Fatal(err)
	}
	resumed := newPage()
	resumed.Resume(raw, d)
	if resumed.stop != stopDocs || resumed.doc != "link:lnk-1" {
		t.Fatalf("Resume lost doc focus: stop=%q doc=%q", resumed.stop, resumed.doc)
	}

	// Toggle "+ N more" -> expands with "− show fewer" while keeping Conversation visible, then h collapses.
	p.Do(page.Click{Kind: "doc", ID: moreDocs}, d)
	expanded := strings.Join(frame(p, d, 132, 44), "\n")
	if p.more != moreDocs || !strings.Contains(expanded, "show fewer") || !strings.Contains(expanded, "CONVERSATION") {
		t.Fatalf("expanding Documents & Links should show 'show fewer' and keep Conversation:\n%s", expanded)
	}
	press(p, d, "h")
	if p.more != "" || p.doc != moreDocs {
		t.Fatalf("h should collapse Documents & Links onto %q, got more=%q doc=%q", moreDocs, p.more, p.doc)
	}

	// Opt-out (ui.by_pane_doc_rows = false) hides DOCUMENTS & LINKS completely.
	d.disable(sections.DocRowsSetting)
	p.builtAt = time.Time{}
	off := strings.Join(frame(p, d, 132, 44), "\n")
	if strings.Contains(off, "DOCUMENTS & LINKS") {
		t.Fatalf("opt-out %s=false still rendered DOCUMENTS & LINKS:\n%s", sections.DocRowsSetting, off)
	}
	if !strings.Contains(off, "TOPICS") || !strings.Contains(off, "CONVERSATION") {
		t.Fatalf("opt-out should still render TOPICS and CONVERSATION:\n%s", off)
	}
}

// ui.by_pane_default_badge selects the badge that a pane starts on, by the names in its description.
func TestDefaultBadgeSettingSelectsTheBadge(t *testing.T) {
	for value, want := range map[string]string{"documents": "DOCUMENTS", "links": "LINKS", "pages": "PAGES", "first": "DECISIONS"} {
		d := richSectionsShop()
		d.add("setting", sections.DefaultBadgeSetting, 0, map[string]any{"value": value})
		scr := strings.Join(frame(open(d, 150, 44), d, 150, 44), "\n")
		if !strings.Contains(scr, want) || strings.Contains(scr, "TOPICS") {
			t.Errorf("default badge %q should show %s:\n%s", value, want, scr)
		}
	}
}

// An open topic closes with its section, so the conversation is whole again and esc goes to the panes.
func TestLeavingTheTopicsBadgeClosesTheOpenTopic(t *testing.T) {
	d := richSectionsShop()
	p := open(d, 150, 44)
	all := len(p.shown())
	p.Do(page.Command{Name: "topic", Arg: "topi-form"}, d)
	if !p.stacked() || len(p.shown()) >= all {
		t.Fatalf("the topic should be open: stacked %v, %d of %d exchanges", p.stacked(), len(p.shown()), all)
	}
	p.Do(page.Click{Kind: "badge", ID: "documents"}, d)
	if f := p.Facts(d); p.topic != "" || f.Extra["chosen"] != "" || len(p.shown()) != all {
		t.Fatalf("topic %q, chosen %q, %d of %d exchanges", p.topic, f.Extra["chosen"], len(p.shown()), all)
	}
	p.Do(page.Click{Kind: "badge", ID: sections.TopicsBadgeKind}, d)
	if p.stacked() {
		t.Fatal("the topic opened again with its badge")
	}
}
