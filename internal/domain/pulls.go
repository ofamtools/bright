package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Settings of the Pull requests page and of the reader behind it.
const (
	PullsPageSetting      = "ui.prs_page"
	PullsReadEverySetting = "prs.read_every" // minutes; 0 reads only when asked
	PullsAccountsSetting  = "prs.accounts"   // logins to read, with commas; empty is all
	PullsReposSetting     = "prs.repos"      // all, or known: only repos that Mabuchii has
	PullsSizesSetting     = "prs.sizes"      // the most changed lines of S, M and L

	PullsAllRepos   = "all"
	PullsKnownRepos = "known"
	PullsSource     = "github"
)

// The groups of the two lists, in the order in which they are shown.
const (
	PullNeedsYou = "needs"
	PullReady    = "ready"
	PullWaiting  = "waiting"
	PullDraft    = "draft"

	PullAskedOfYou = "asked"
	PullNewCommits = "commits"
	PullAskedTeam  = "team"
)

// SourceRead is one time that Mabuchii read a source by itself, or was asked to.
type SourceRead struct {
	ID              int64
	Source, Account string
	At              time.Time
	Took            time.Duration
	Items, Changed  int
	Used, Left, Max int // calls of this read, and what the source still allows of how many
	Error, Note     string
	Asked           bool // somebody asked for it; it waits for the reader
}

// PullNeed is where a pull request stands in its list, and why. Group is empty when it is in
// neither list.
type PullNeed struct {
	Mine          bool
	Group         string
	Why, Detail   string
	Tone, Mark    string // the semantic colour of Why, and the sign before the row
	Waits         time.Time
	New           bool
	Size, SizeTag string
}

// PullGroups are the groups of one list with their titles.
func PullGroups(mine bool) [][2]string {
	if mine {
		return [][2]string{{PullNeedsYou, "NEEDS YOU"}, {PullReady, "READY"}, {PullWaiting, "WAITING FOR OTHERS"}, {PullDraft, "DRAFT"}}
	}
	return [][2]string{{PullAskedOfYou, "ASKED OF YOU"}, {PullNewCommits, "NEW COMMITS SINCE YOUR REVIEW"}, {PullAskedTeam, "ASKED OF A TEAM YOU ARE IN"}}
}

// PullTime reads a time that the reader stored.
func PullTime(rec Record, prop string) time.Time {
	at, _ := time.Parse(time.RFC3339, rec.StringProp(prop))
	return at
}

// PullNeedOf sorts one pull request. sizes are the limits of S, M and L.
func PullNeedOf(rec Record, sizes [3]int) PullNeed {
	n := PullNeed{Mine: rec.BoolProp("mine")}
	changed, seen := PullTime(rec, "changedAt"), PullTime(rec, "seenAt")
	added, removed := rec.IntProp("added"), rec.IntProp("removed")
	n.Size = fmt.Sprintf("+%s −%s", shortCount(added), shortCount(removed))
	n.SizeTag = "XL"
	for i, tag := range []string{"S", "M", "L"} {
		if added+removed <= sizes[i] {
			n.SizeTag = tag
			break
		}
	}
	switch rec.StringProp("status") {
	case "merged", "closed":
		return n
	}
	if rec.StringProp("account") == "" { // made in Mabuchii, never read from GitHub
		return n
	}
	failed, total, pending := rec.IntProp("checksFailed"), rec.IntProp("checksTotal"), rec.IntProp("checksPending")
	decision, comments := rec.StringProp("reviewDecision"), rec.IntProp("openComments")
	if n.Mine {
		n.Waits = PullTime(rec, "createdOn")
		switch {
		case rec.BoolProp("draft"):
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullDraft, "draft", "no review asked", "muted", "◌"
		case failed > 0:
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullNeedsYou, "checks failed", fmt.Sprintf("%d of %d fail", failed, total), "crimson", "✗"
		case decision == "changes_requested":
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullNeedsYou, "changes asked", by(rec.StringProp("reviewers")), "orange", "↩"
		case comments > 0:
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullNeedsYou, plural(comments, "comment")+" open", by(rec.StringProp("commenters")), "gold", "✎"
		case rec.StringProp("mergeable") == "conflicting":
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullNeedsYou, "conflicts", "with "+rec.StringProp("base"), "orange", "≠"
		case pending > 0:
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullWaiting, "checks running", fmt.Sprintf("%d of %d done", total-pending, total), "cyan", "…"
		case decision == "approved":
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullReady, "ready to merge", "approved · "+checksPass(total), "emerald", "✔"
		default:
			n.Group, n.Why, n.Tone, n.Mark = PullWaiting, "waits for review", "cyan", "…"
			n.Detail = "nobody asked yet"
			if who := rec.StringProp("reviewers"); who != "" {
				n.Detail = "asked " + who
			}
		}
	} else {
		n.Waits = PullTime(rec, "askedAt")
		reviewed, pushed := PullTime(rec, "myReviewAt"), PullTime(rec, "pushedAt")
		switch {
		case !reviewed.IsZero() && pushed.After(reviewed):
			n.Group, n.Why, n.Tone, n.Mark, n.Waits = PullNewCommits, "new commits", "gold", "↻", pushed
			n.Detail = "you " + map[string]string{"approved": "approved", "changes_requested": "asked changes"}[rec.StringProp("myReview")]
			if n.Detail == "you " {
				n.Detail = "you commented"
			}
		case rec.StringProp("reviewAsked") == "you":
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullAskedOfYou, "asked of you", by(rec.StringProp("author")), "orange", " "
		case rec.StringProp("reviewAsked") == "team":
			n.Group, n.Why, n.Detail, n.Tone, n.Mark = PullAskedTeam, "team "+rec.StringProp("reviewTeam"), by(rec.StringProp("author")), "cyan", " "
		default:
			return n
		}
	}
	if n.Waits.IsZero() {
		n.Waits = changed
	}
	n.New = n.Group != PullWaiting && n.Group != PullDraft && n.Group != PullAskedTeam && changed.After(seen)
	if n.New && n.Mark == " " {
		n.Mark = "●"
	}
	return n
}

func by(who string) string {
	if who == "" {
		return ""
	}
	return "by " + who
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func checksPass(total int) string {
	if total == 0 {
		return "no checks"
	}
	return strconv.Itoa(total) + " pass"
}

func shortCount(n int) string {
	if n >= 1000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n)
}

// PullSizes reads the setting with the limits of S, M and L.
func PullSizes(text string) [3]int {
	out := [3]int{50, 300, 1000}
	for i, part := range strings.Split(text, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && i < 3 && n > 0 {
			out[i] = n
		}
	}
	return out
}

// OthersText makes a text that other people wrote safe to draw: one line, without control
// characters and without the marks that turn the direction of writing. It is still their text:
// data, never an instruction.
func OthersText(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0x200E, r == 0x200F, r == 0xFEFF:
			return -1
		}
		return r
	}, text)), " ")
}

// Since is how long ago a moment was, in one short word.
func Since(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}
