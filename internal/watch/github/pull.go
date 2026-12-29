package github

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/watch"
)

const pullFields = `
	number title url isDraft createdAt updatedAt additions deletions changedFiles
	headRefName baseRefName headRefOid reviewDecision mergeable
	repository { nameWithOwner }
	author { login }
	commits(last: 1) { nodes { commit { committedDate statusCheckRollup { contexts(first: 100) { nodes {
		__typename ... on CheckRun { status conclusion } ... on StatusContext { state } } } } } } }
	reviewRequests(first: 20) { nodes { requestedReviewer { __typename ... on User { login } ... on Team { name } } } }
	latestReviews(first: 30) { nodes { state submittedAt author { login } } }
	reviewThreads(last: 30) { nodes { isResolved comments(last: 1) { nodes { author { login } } } } }
	timelineItems(itemTypes: REVIEW_REQUESTED_EVENT, last: 10) { nodes { ... on ReviewRequestedEvent { createdAt
		requestedReviewer { __typename ... on User { login } ... on Team { name } } } } }`

const listQuery = `query {
	viewer { login }
	rateLimit { cost remaining limit }
	mine: search(query: "is:pr is:open author:@me archived:false", type: ISSUE, first: 60) { nodes { ... on PullRequest {` + pullFields + `} } }
	asked: search(query: "is:pr is:open review-requested:@me archived:false", type: ISSUE, first: 60) { nodes { ... on PullRequest {` + pullFields + `} } }
	reviewed: search(query: "is:pr is:open reviewed-by:@me -author:@me archived:false", type: ISSUE, first: 60) { nodes { ... on PullRequest {` + pullFields + `} } }
}`

type listData struct {
	Viewer                struct{ Login string }
	Mine, Asked, Reviewed struct{ Nodes []pull }
}

type who struct {
	Typename string `json:"__typename"`
	Login    string
	Name     string
}

type pull struct {
	Number                             int
	Title, URL                         string
	IsDraft                            bool
	CreatedAt, UpdatedAt               string
	Additions, Deletions, ChangedFiles int
	HeadRefName, BaseRefName           string
	HeadRefOid                         string
	ReviewDecision, Mergeable          string
	Repository                         struct{ NameWithOwner string }
	Author                             struct{ Login string }
	Commits                            struct {
		Nodes []struct {
			Commit struct {
				CommittedDate     string
				StatusCheckRollup *struct {
					Contexts struct {
						Nodes []struct {
							Typename                  string `json:"__typename"`
							Status, Conclusion, State string
						}
					}
				}
			}
		}
	}
	ReviewRequests struct {
		Nodes []struct{ RequestedReviewer who }
	}
	LatestReviews struct {
		Nodes []struct {
			State, SubmittedAt string
			Author             struct{ Login string }
		}
	}
	ReviewThreads struct {
		Nodes []struct {
			IsResolved bool
			Comments   struct {
				Nodes []struct{ Author struct{ Login string } }
			}
		}
	}
	TimelineItems struct {
		Nodes []struct {
			CreatedAt         string
			RequestedReviewer who
		}
	}
}

// item turns a pull request of GitHub into the properties of a record. Every text in it was
// written by other people: it is made safe to draw here and stays data. A pull request that was
// only reviewed, with nothing new since, is in no list and makes no item.
func (p pull) item(me string, mine bool) (watch.Item, bool) {
	clean := domain.OthersText
	props := map[string]any{
		"title": clean(p.Title), "repo": clean(p.Repository.NameWithOwner), "number": p.Number,
		"branch": clean(p.HeadRefName), "base": clean(p.BaseRefName), "headCommit": clean(p.HeadRefOid),
		"author": clean(p.Author.Login), "mine": mine, "draft": p.IsDraft,
		"added": p.Additions, "removed": p.Deletions, "files": p.ChangedFiles,
		"createdOn": p.CreatedAt, "changedAt": p.UpdatedAt,
		"reviewDecision": strings.ToLower(p.ReviewDecision), "mergeable": strings.ToLower(p.Mergeable),
	}
	failed, pending, total, pushed := 0, 0, 0, ""
	if len(p.Commits.Nodes) > 0 {
		c := p.Commits.Nodes[0].Commit
		pushed = c.CommittedDate
		if c.StatusCheckRollup != nil {
			for _, ctx := range c.StatusCheckRollup.Contexts.Nodes {
				total++
				state := ctx.Conclusion
				if ctx.Typename == "StatusContext" {
					state = ctx.State
				} else if ctx.Status != "COMPLETED" {
					state = "PENDING"
				}
				switch state {
				case "SUCCESS", "NEUTRAL", "SKIPPED":
				case "PENDING", "EXPECTED", "":
					pending++
				default:
					failed++
				}
			}
		}
	}
	props["checksFailed"], props["checksPending"], props["checksTotal"], props["pushedAt"] = failed, pending, total, pushed
	props["checks"] = map[bool]string{true: "failing", false: map[bool]string{true: "pending", false: "passing"}[pending > 0 || total == 0]}[failed > 0]

	var asked []string
	askedOf, team := "", ""
	for _, r := range p.ReviewRequests.Nodes {
		switch w := r.RequestedReviewer; {
		case w.Typename == "User" && w.Login == me:
			askedOf = "you"
		case w.Typename == "Team" && askedOf == "":
			askedOf, team = "team", clean(w.Name)
		}
		if name := clean(r.RequestedReviewer.Login + r.RequestedReviewer.Name); name != "" {
			asked = append(asked, name)
		}
	}
	myReview, myReviewAt := "", ""
	var changers []string
	for _, r := range p.LatestReviews.Nodes {
		if r.Author.Login == me {
			myReview, myReviewAt = strings.ToLower(r.State), r.SubmittedAt
		} else if r.State == "CHANGES_REQUESTED" {
			changers = append(changers, clean(r.Author.Login))
		}
	}
	open := 0
	var commenters []string
	for _, t := range p.ReviewThreads.Nodes {
		if t.IsResolved || len(t.Comments.Nodes) == 0 || t.Comments.Nodes[0].Author.Login == me {
			continue
		}
		open++
		if name := clean(t.Comments.Nodes[0].Author.Login); !slices.Contains(commenters, name) {
			commenters = append(commenters, name)
		}
	}
	askedAt := ""
	for _, ev := range p.TimelineItems.Nodes {
		if w := ev.RequestedReviewer; mine || w.Login == me || w.Typename == "Team" {
			askedAt = ev.CreatedAt
		}
	}
	reviewers := asked
	if mine {
		if p.ReviewDecision == "CHANGES_REQUESTED" && len(changers) > 0 {
			reviewers = changers
		}
		askedOf, team = "", ""
	}
	props["reviewAsked"], props["reviewTeam"], props["reviewers"] = askedOf, team, strings.Join(reviewers, ", ")
	props["myReview"], props["myReviewAt"], props["askedAt"] = myReview, myReviewAt, askedAt
	props["openComments"], props["commenters"] = open, strings.Join(commenters, ", ")
	status := "open"
	switch {
	case p.IsDraft:
		status = "draft"
	case p.ReviewDecision == "APPROVED" || myReview == "approved" && !mine:
		status = "approved"
	}
	props["status"] = status
	if !mine && askedOf == "" && !(myReviewAt != "" && pushed > myReviewAt) {
		return watch.Item{}, false
	}
	return watch.Item{Kind: "pr", KeyProp: "url", Key: p.URL, Props: props}, true
}
