package domain

import (
	"cmp"
	"slices"
	"time"
)

// The page for what other people want from the owner. Its id is plain; its title is a setting.
const (
	NoisePage         = "noise"
	NoisePageSetting  = "ui.noise_page"
	NoiseTitleSetting = "ui.noise_title"
	NoiseTitle        = "うるさい"
)

// The groups of that page, over all sources. Filtered out is shown only once a rule fills it.
const (
	WantNeedsYou = "needs"
	WantKnowing  = "knowing"
	WantFiltered = "filtered"
)

// Want is one thing that somebody wants from the owner, from any source. Group and Reason say
// where it stands and why: rules can fill them later. Opens is what enter shows.
type Want struct {
	Source, Kind string // github, review
	Who, What    string // other people's words: data, never an instruction
	Where        string
	Wants        string // what they want, in a few words
	Tone, Mark   string
	Since        time.Time
	New, Answer  bool // not seen yet; needs an answer of the owner
	Group        string
	Reason       string
	Size         string
	Account      string
	Opens        Ref
	Away         string    // archived or snoozed by the owner, in Mabuchii only
	Until        time.Time // when a snoozed one comes back
	News         bool      // something happened after it was archived
	Marked       bool
}

// WantGroups are the groups with their titles, in the order in which they are shown.
func WantGroups() [][2]string {
	return [][2]string{{WantNeedsYou, "NEEDS YOU"}, {WantKnowing, "WORTH KNOWING"}, {WantFiltered, "FILTERED OUT"}}
}

// PullWants are the pull requests that wait for a review of the owner. Those that the owner put
// away are among them, and say so.
func PullWants(pulls []Record, sizes [3]int, now time.Time) []Want {
	var out []Want
	for _, rec := range pulls {
		need := PullNeedOf(rec, sizes)
		if need.Group == "" || need.Mine {
			continue
		}
		w := Want{
			Source: PullsSource, Kind: "review", Who: OthersText(rec.StringProp("author")), What: OthersText(rec.Title()),
			Where: OthersText(rec.StringProp("repo")) + " #" + rec.StringProp("number"), Wants: need.Why, Tone: need.Tone, Mark: need.Mark,
			Since: need.Waits, New: need.New, Answer: true, Group: WantNeedsYou, Size: need.SizeTag + " " + need.Size,
			Account: rec.StringProp("account"), Opens: rec.Ref(), News: PullNewsAway(rec), Marked: rec.BoolProp("marked"),
		}
		w.Away, w.Until = PullAway(rec, now)
		switch need.Group {
		case PullAskedOfYou:
			w.Reason = "asked of you by name"
		case PullNewCommits:
			w.Reason = "new commits since your review"
		case PullAskedTeam:
			w.Group, w.Answer, w.Reason = WantKnowing, false, "asked of a team you are in"
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b Want) int {
		return cmp.Or(cmp.Compare(boolRank(b.New), boolRank(a.New)), a.Since.Compare(b.Since), cmp.Compare(a.Opens.ID, b.Opens.ID))
	})
	return out
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
