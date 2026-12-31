package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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

// Putting away is kept in Mabuchii, nothing vanishes, and u takes it back. Grouping is a setting.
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
	h.press("u", "y")
	if scr = h.screen(); strings.Contains(scr, "ARCHIVED  ") || !strings.Contains(scr, "#412") {
		t.Fatalf("u takes the archiving back:\n%s", scr)
	}
	h.press("g", "g")
	h.press("z")
	if scr = h.screen(); !strings.Contains(scr, "SNOOZED  1") || !strings.Contains(scr, "comes back in") {
		t.Fatalf("a snoozed one is folded with the time it comes back:\n%s", scr)
	}
	if waiting, _ := h.a.ui.pullCounts(); waiting != 0 {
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
		if waiting, fresh := h.a.ui.wantCounts(); waiting != 1 || fresh != 1 {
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

// One pull request is one column: head, files, commits, checks, comments, and the changes at
// the bottom. enter on a file brings its changes into view and esc goes back to the row.
func TestOnePullRequestIsOneColumnAndEscGoesBack(t *testing.T) {
	h := newUI(t)
	seedPulls(t, h)
	ctx := context.Background()
	if _, err := h.st.Patch(ctx, domain.Ref{Kind: "pr", ID: "p-fail"}, map[string]any{"url": "https://example.test/acme/shop/pull/412", "seenAt": "2026-03-01T08:30:00Z"}); err != nil {
		t.Fatal(err)
	}
	at := func(clock string) time.Time { v, _ := time.Parse(time.RFC3339, "2026-03-01T"+clock+"Z"); return v }
	from := domain.FileSource{Kind: domain.FilesPull, ID: "https://example.test/acme/shop/pull/412"}
	body, _ := json.Marshal(domain.PullDetail{
		URL:  from.ID,
		Text: "Tries the lookup once more.\x1b[31m",
		Files: domain.NewFileList(from, []domain.ChangedFile{
			{Path: "tax/lookup.go", Letter: domain.LetterModified, Added: 2, Removed: 1},
			{Path: "tax/lookup_test.go", Letter: domain.LetterAdded, Added: 30},
		}, 2, nil),
		Patches: map[string]string{"tax/lookup.go": "@@ -10,3 +10,4 @@ func Lookup() {\n \ta := 1\n-\tb := 2\n+\tb := 3\n+\tretries := 4\n"},
		Commits: domain.NewCommitList(from.Name(), []domain.Commit{
			{Hash: "bbbbbbb2222", Subject: "Fix the test", Author: "tomas", At: at("09:00:00")},
			{Hash: "aaaaaaa1111", Subject: "Retry once", Author: "jo-work", At: at("08:00:00")},
		}, 2, nil),
		Checks: []domain.PullCheck{{Name: "unit", State: domain.CheckPassed, URL: "javascript:alert(1)"},
			{Name: "lint", State: domain.CheckFailed, Note: "timed out", URL: "https://example.test/checks/7"}},
		Comments: []domain.PullComment{{Who: "mira", Kind: "line", Path: "tax/lookup.go", Line: 12, Text: "Why twice?\n\nOnce is enough.", At: at("09:32:00")}},
	})
	if err := h.st.AskSourceDetail(ctx, domain.PullsSource, from.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.st.PutSourceDetail(ctx, domain.PullsSource, domain.SourceDetail{Key: from.ID, At: time.Now(), Body: body}); err != nil {
		t.Fatal(err)
	}
	h.press("g", "h")
	h.press("enter")
	scr := h.screen()
	order := []string{"acme/shop #412", "FILES  2", "tax/lookup.go", "COMMITS  2", "1 new since you looked", "Fix the test", "CHECKS  2   1 failed", "lint", "COMMENTS  1", "Why twice?", "DIFF"}
	last := -1
	for _, want := range order {
		i := strings.Index(scr, want)
		if i < last {
			t.Fatalf("%q is missing or out of its place:\n%s", want, scr)
		}
		last = i
	}
	if strings.Contains(scr, "\x1b[31m") || strings.Contains(scr, "retries := 4") {
		t.Fatalf("control characters are stripped, and no diff is open yet:\n%s", scr)
	}
	h.press("enter") // the first file
	if scr = h.screen(); !strings.Contains(scr, "retries := 4") || !strings.Contains(scr, "esc goes back to the row") {
		t.Fatalf("enter on a file brings its changes into view:\n%s", scr)
	}
	h.press("esc")
	if f, _ := h.a.factsOf(pagePull); f.Cursor.At != 0 || f.Extra["file"] != "tax/lookup.go" || !h.a.ui.onPage(pagePull) {
		t.Fatalf("esc goes back to the row of the file, got %q", f.Extra["file"])
	}
	// enter on a check opens its page when it has a web address, and nothing else.
	h.a.tell(pagePull, page.Select{Index: 4})
	h.press("enter")
	if scr = h.screen(); !strings.Contains(scr, "Opened https://example.test/checks/7") {
		t.Fatalf("enter on a check opens its page:\n%s", scr)
	}
	h.a.tell(pagePull, page.Select{Index: 5})
	h.press("enter")
	if scr = h.screen(); !strings.Contains(scr, "GitHub gives no page for this check") {
		t.Fatalf("an address that is no web address is not opened:\n%s", scr)
	}
	// enter on a comment shows its whole text, with its own lines.
	if strings.Contains(scr, "Why twice? Once is enough.") == false {
		t.Fatalf("a comment is one line until it is opened:\n%s", scr)
	}
	h.a.tell(pagePull, page.Select{Index: 6})
	h.press("enter")
	if scr = h.screen(); strings.Contains(scr, "Why twice? Once") || !strings.Contains(scr, "Once is enough.") {
		t.Fatalf("enter on a comment shows its whole text:\n%s", scr)
	}
	// Meanwhile the pull request moved in the list: the cursor is on it, not on its old row.
	if _, err := h.st.Patch(ctx, domain.Ref{Kind: "pr", ID: "p-fail"}, map[string]any{"checks": "passing", "checksFailed": 0, "draft": true, "status": "draft"}); err != nil {
		t.Fatal(err)
	}
	h.press("esc")
	h.screen()
	if f, _ := h.a.factsOf(pagePulls); !h.a.ui.onPage(pagePulls) || f.Focused.ID != "p-fail" || f.Cursor.At == 0 {
		t.Fatalf("esc on a row goes back to the list, on that pull request: page %q, on %q at %d:\n%s", h.a.ui.page, f.Focused.ID, f.Cursor.At, h.screen())
	}
}

func TestSearchFindsTheNoisePageByItsThreeNames(t *testing.T) {
	h := newUI(t)
	seedPulls(t, h)
	for _, word := range []string{"noise", "urusai", "うるさい"} {
		h.press("g", "h")
		h.press("g", "j")
		for _, r := range word {
			h.press(string(r))
		}
		pickFocused(h.a)
		if !h.a.ui.onPage(pageNoise) {
			t.Fatalf("searching the pages for %q must find the page, got %q:\n%s", word, h.a.ui.page, h.screen())
		}
	}
}
