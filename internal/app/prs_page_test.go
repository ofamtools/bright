package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"github.com/mattn/go-runewidth"
)

func seedPulls(t *testing.T, h *uiHarness) {
	t.Helper()
	at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	base := func(more map[string]any) map[string]any {
		p := map[string]any{"account": "jo-work", "status": "open", "repo": "acme/shop", "changedAt": at(time.Hour), "seenAt": at(time.Minute)}
		for k, v := range more {
			p[k] = v
		}
		return p
	}
	for id, p := range map[string]map[string]any{
		"p-fail":  base(map[string]any{"title": "Retry tax lookup", "number": 412, "mine": true, "checksFailed": 2, "checksTotal": 9}),
		"p-draft": base(map[string]any{"title": "Weekly plan page", "number": 23, "mine": true, "draft": true}),
		"p-asked": base(map[string]any{"title": "Refunds in parts", "number": 414, "author": "tomas", "reviewAsked": "you", "askedAt": at(72 * time.Hour), "changedAt": at(time.Second)}),
		"p-team":  base(map[string]any{"title": "Upgrade the dates", "number": 975, "author": "mira", "reviewAsked": "team", "reviewTeam": "web"}),
	} {
		if _, err := h.st.Create(context.Background(), "pr", id, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.st.AddSourceRead(context.Background(), domain.SourceRead{Source: domain.PullsSource, Account: "jo-work", At: time.Now().Add(-2 * time.Minute), Items: 4, Left: 4990, Max: 5000}); err != nil {
		t.Fatal(err)
	}
}

func TestPullRequestsPageShowsMineAndLeadsToTheReviews(t *testing.T) {
	h := newUI(t)
	seedPulls(t, h)
	h.press("g", "h")
	scr := h.screen()
	for _, want := range []string{"Your pull requests", "jo-work  2", "checks failed", "Weekly plan page", "1 review waits for you", "Read 2m ago"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("the page lacks %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "Refunds in parts") || strings.Index(scr, "Retry tax lookup") > strings.Index(scr, "Weekly plan page") {
		t.Fatalf("reviews are not shown here, and what needs the owner is first:\n%s", scr)
	}
	if rec, ok := h.a.focusedRecord(); !ok || rec.ID != "p-fail" {
		t.Fatalf("the row in focus is the record that actions get, got %v", rec.ID)
	}
	h.press("tab") // leads over to what others want
	scr = h.screen()
	for _, want := range []string{domain.NoiseTitle, "NEEDS YOU", "Refunds in parts", "asked of you", "WORTH KNOWING", "team web"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("the other page lacks %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "FILTERED OUT") || strings.Contains(scr, "Retry tax lookup") {
		t.Fatalf("no empty group, and none of the owner's own:\n%s", scr)
	}
	h.press("tab")
	if scr = h.screen(); !strings.Contains(scr, "nothing written") {
		t.Fatalf("the Reading tab lists each read:\n%s", scr)
	}
}

// Putting away is kept in Bright, nothing vanishes, and u takes it back. Grouping is a setting.
func TestPullRequestsAreArchivedSnoozedAndGrouped(t *testing.T) {
	h := newUI(t)
	seedPulls(t, h)
	h.press("g", "h")
	h.press("d")
	scr := h.screen()
	if !strings.Contains(scr, "ARCHIVED  1") || strings.Contains(scr, "#412") {
		t.Fatalf("an archived one is folded at the bottom with a count:\n%s", scr)
	}
	h.press("G")
	h.press("enter")
	if scr = h.screen(); !strings.Contains(scr, "#412") {
		t.Fatalf("enter on the folded line shows them:\n%s", scr)
	}
	h.press("u")
	if scr = h.screen(); strings.Contains(scr, "ARCHIVED  ") || !strings.Contains(scr, "#412") {
		t.Fatalf("u takes the archiving back:\n%s", scr)
	}
	h.press("g", "g")
	h.press("z")
	if scr = h.screen(); !strings.Contains(scr, "SNOOZED  1") || !strings.Contains(scr, "comes back in") {
		t.Fatalf("a snoozed one is folded with the time it comes back:\n%s", scr)
	}
	if waiting, _ := h.a.pullCounts(); waiting != 0 {
		t.Fatalf("a snoozed one does not count as waiting, got %d", waiting)
	}
	h.press("b")
	if scr = h.screen(); !strings.Contains(scr, "acme/shop  1") || h.a.ui.settingValue(domain.PullsGroupSetting, "") != domain.PullsByRepo {
		t.Fatalf("b groups by repo and keeps it as the setting:\n%s", scr)
	}
}

// The title is two cells a character. Nothing may be cut through the middle of one, and every
// line stays as wide as the screen.
func TestTheNoiseTitleIsASettingAndWideCharactersLineUp(t *testing.T) {
	h := newUI(t)
	seedPulls(t, h)
	for _, title := range []string{domain.NoiseTitle, "うるさいうるさいうるさいうるさいうるさい", "Noise"} {
		if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.NoiseTitleSetting}, "value", title); err != nil {
			t.Fatal(err)
		}
		h.press("g", "J")
		scr := h.screen()
		if waiting, fresh := h.a.wantCounts(); waiting != 1 || fresh != 1 {
			t.Fatalf("the side list counts what needs the owner: %d waiting, %d new", waiting, fresh)
		}
		if !strings.Contains(scr, title[:len("Noise")]) && !strings.Contains(scr, "うるさい") {
			t.Fatalf("title %q is not on the screen:\n%s", title, scr)
		}
		for i, line := range strings.Split(strings.TrimRight(scr, "\n"), "\n") {
			if w := runewidth.StringWidth(line); w > uiW {
				t.Fatalf("title %q: line %d is %d cells wide, the screen is %d:\n%s", title, i, w, uiW, line)
			}
			if strings.ContainsRune(line, '\uFFFD') {
				t.Fatalf("title %q: line %d has half a character:\n%s", title, i, line)
			}
		}
	}
}
