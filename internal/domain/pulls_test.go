package domain

import (
	"slices"
	"testing"
	"time"
)

func pullRec(id string, props map[string]any) Record {
	base := map[string]any{"account": "jo-work", "status": "open", "title": id, "changedAt": "2026-03-01T09:00:00Z", "seenAt": "2026-03-01T10:00:00Z"}
	for k, v := range props {
		base[k] = v
	}
	return Record{Kind: "pr", ID: id, Props: base}
}

func TestPullRequestsAreSortedByWhatNeedsTheOwner(t *testing.T) {
	sizes := PullSizes("50,300,1000")
	for name, tc := range map[string]struct {
		props map[string]any
		group string
		why   string
	}{
		"failed":   {map[string]any{"mine": true, "checksFailed": 2, "checksTotal": 9, "reviewDecision": "approved"}, PullNeedsYou, "checks failed"},
		"changes":  {map[string]any{"mine": true, "reviewDecision": "changes_requested"}, PullNeedsYou, "changes asked"},
		"comments": {map[string]any{"mine": true, "openComments": 1}, PullNeedsYou, "1 comment open"},
		"ready":    {map[string]any{"mine": true, "reviewDecision": "approved", "checksTotal": 4}, PullReady, "ready to merge"},
		"running":  {map[string]any{"mine": true, "checksPending": 1, "checksTotal": 4}, PullWaiting, "checks running"},
		"waits":    {map[string]any{"mine": true}, PullWaiting, "waits for review"},
		"draft":    {map[string]any{"mine": true, "draft": true, "checksFailed": 1}, PullDraft, "draft"},
		"asked":    {map[string]any{"reviewAsked": "you"}, PullAskedOfYou, "asked of you"},
		"commits":  {map[string]any{"myReviewAt": "2026-02-27T08:00:00Z", "pushedAt": "2026-02-28T08:00:00Z", "myReview": "approved"}, PullNewCommits, "new commits"},
		"team":     {map[string]any{"reviewAsked": "team", "reviewTeam": "web"}, PullAskedTeam, "team web"},
		"reviewed": {map[string]any{"myReviewAt": "2026-02-27T08:00:00Z", "pushedAt": "2026-02-26T08:00:00Z"}, "", ""},
		"merged":   {map[string]any{"mine": true, "status": "merged"}, "", ""},
		"local":    {map[string]any{"mine": true, "account": ""}, "", ""},
	} {
		if got := PullNeedOf(pullRec(name, tc.props), sizes); got.Group != tc.group || got.Why != tc.why {
			t.Errorf("%s: group %q why %q, want %q %q", name, got.Group, got.Why, tc.group, tc.why)
		}
	}
	fresh := PullNeedOf(pullRec("new", map[string]any{"reviewAsked": "you", "changedAt": "2026-03-01T11:00:00Z", "added": 400, "removed": 300}), sizes)
	if !fresh.New || fresh.SizeTag != "L" || fresh.Mark != "●" {
		t.Errorf("changed after it was seen: %+v", fresh)
	}
}

func TestWhatOthersWantHasAGroupAndAReason(t *testing.T) {
	wants := PullWants([]Record{
		pullRec("mine", map[string]any{"mine": true}),
		pullRec("team", map[string]any{"reviewAsked": "team", "reviewTeam": "web", "askedAt": "2026-02-20T08:00:00Z"}),
		pullRec("asked", map[string]any{"reviewAsked": "you", "author": "tomas", "askedAt": "2026-02-25T08:00:00Z"}),
		pullRec("later", map[string]any{"reviewAsked": "you", "snoozedUntil": "2026-03-02T08:00:00Z"}),
		pullRec("old", map[string]any{"reviewAsked": "you", "archived": true, "archivedAt": "2026-02-01T08:00:00Z"}),
	}, PullSizes(""), time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC))
	away := map[string]Want{}
	wants = slices.DeleteFunc(wants, func(w Want) bool {
		away[w.Away] = w
		return w.Away != ""
	})
	if away[PullSnoozed].Opens.ID != "later" || away[PullArchived].Opens.ID != "old" || !away[PullArchived].News {
		t.Fatalf("what the owner put away says so, and says when something happened since: %+v", away)
	}
	if len(wants) != 2 {
		t.Fatalf("the owner's own pull request is no want of others: %+v", wants)
	}
	for _, w := range wants {
		switch w.Opens.ID {
		case "asked":
			if w.Group != WantNeedsYou || !w.Answer || w.Reason == "" || w.Who != "tomas" || w.Source != PullsSource || w.Since.IsZero() {
				t.Errorf("asked by name: %+v", w)
			}
		case "team":
			if w.Group != WantKnowing || w.Answer || w.Reason == "" {
				t.Errorf("asked of a team: %+v", w)
			}
		}
	}
}

func TestOthersTextIsMadeSafeToDraw(t *testing.T) {
	if got := OthersText("Fix\x1b[31m tax\n\u202Elookup\x07\tnow"); got != "Fix[31m tax lookup now" {
		t.Errorf("got %q", got)
	}
	if Since(time.Time{}, time.Now()) != "" {
		t.Error("no time has no age")
	}
}

// A snoozed pull request comes back at its time by itself: whether it is away depends on the
// clock alone, so it also holds when Mabuchii was closed at that time.
func TestASnoozedPullRequestComesBackAtItsTime(t *testing.T) {
	at := time.Date(2026, 3, 1, 22, 0, 0, 0, time.Local)
	until := SnoozeUntil(at, 1)
	if until.Hour() != 8 || until.Day() != 2 || !SnoozeUntil(at, 3).Equal(until.AddDate(0, 0, 2)) {
		t.Fatalf("snoozed until %v", until)
	}
	rec := pullRec("later", map[string]any{"mine": true, "snoozedUntil": until.UTC().Format(time.RFC3339)})
	if how, back := PullAway(rec, until.Add(-time.Minute)); how != PullSnoozed || !back.Equal(until) {
		t.Fatalf("before its time it is away: %q %v", how, back)
	}
	if how, _ := PullAway(rec, until.Add(time.Minute)); how != "" {
		t.Fatalf("after its time it is back, got %q", how)
	}
}
