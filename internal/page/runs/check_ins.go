package runs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// mostCheckIns is how many of them stand beside a step.
const mostCheckIns = 8

// goings are the check-ins of a run: what Bright asked its agents, and what they said. The newest
// is first.
type goings struct{ recs []domain.Record }

func readGoings(rec domain.Record, s page.Snapshot) goings {
	asked, ok := s.(page.CheckIns)
	if !ok {
		return goings{}
	}
	recs := slices.Clone(asked.CheckIns(rec.ID))
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		return domain.CheckInMoment(b).Compare(domain.CheckInMoment(a))
	})
	return goings{recs}
}

func (g goings) of(step string) goings {
	var out []domain.Record
	for _, rec := range g.recs {
		if rec.StringProp("stepId") == step {
			out = append(out, rec)
		}
	}
	return goings{out}
}

// past leaves out what was to come.
func (g goings) past() goings {
	return goings{slices.DeleteFunc(slices.Clone(g.recs), func(rec domain.Record) bool { return rec.StringProp("state") == domain.CheckInPlanned })}
}

// into is how far into its step something happened.
func into(rec domain.Record, prop string) string {
	return long(domain.CheckInTime(rec, prop).Sub(domain.CheckInTime(rec, "startedAt")))
}

func said(rec domain.Record) string {
	parts := []string{oneLine(rec.StringProp("doing"))}
	if holdup := oneLine(rec.StringProp("holdup")); holdup != "" {
		parts = append(parts, "held up by: "+holdup)
	}
	if left := oneLine(rec.StringProp("left")); left != "" {
		parts = append(parts, "still to do: "+left)
	}
	text := strings.Join(parts, " · ")
	if rec.BoolProp("stuck") {
		text = "It is stuck. " + text
	}
	return text
}

// stuck is what an agent needs who said that it is stuck, while the owner has not decided, or "".
func (g goings) stuck(s page.Snapshot) string {
	for _, rec := range g.recs {
		if rec.BoolProp("stuck") {
			if asked, ok := s.Record(domain.Ref{Kind: "decision", ID: rec.StringProp("decisionId")}); ok && domain.StillStuck(rec, asked) {
				return oneLine(rec.StringProp("holdup"))
			}
		}
	}
	return ""
}

// newest is the last thing that the agent who has a step now said, in one line, or "".
func (g goings) newest(started time.Time) string {
	for _, rec := range g.recs {
		if rec.StringProp("state") == domain.CheckInAnswered && !domain.CheckInTime(rec, "startedAt").Before(started.Truncate(time.Second)) {
			return "after " + into(rec, "answeredAt") + ": " + said(rec)
		}
	}
	return ""
}

// lines are a label and a text for each of them, what comes next first.
func (g goings) lines(now time.Time) (out [][2]string) {
	var past [][2]string
	for _, rec := range g.recs {
		question := oneLine(rec.StringProp("text"))
		switch rec.StringProp("state") {
		case domain.CheckInPlanned:
			due := domain.CheckInTime(rec, "dueAt")
			switch {
			case due.IsZero():
				out = append(out, [2]string{"Next", "Bright does not ask any more"})
			case due.After(now) && domain.CheckInTime(rec, "restUntil").Equal(due):
				out = append(out, [2]string{"Next", fmt.Sprintf("You let it go on. Bright asks at %s: %s", due.Local().Format("15:04"), question)})
			case due.After(now):
				out = append(out, [2]string{"Next", fmt.Sprintf("Bright asks at %s: %s", due.Local().Format("15:04"), question)})
			default:
				out = append(out, [2]string{"Next", "Bright asks now: " + question})
			}
		case domain.CheckInWaiting:
			why := "until the agent is free: "
			if rec.BoolProp("notAsked") {
				why = "it works without a break and could not be asked: "
			}
			past = append(past, [2]string{"Waits", why + question})
		case domain.CheckInAsked:
			past = append(past, [2]string{into(rec, "askedAt"), howAsked(rec) + question})
		case domain.CheckInAnswered:
			past = append(past, [2]string{into(rec, "answeredAt"), said(rec)})
			if rec.StringProp("askedAt") != "" {
				past = append(past, [2]string{into(rec, "askedAt"), howAsked(rec) + question})
			}
		case domain.CheckInDropped:
			why := oneLine(rec.StringProp("note"))
			if rec.BoolProp("notAsked") {
				why = "It worked without a break and could not be asked. " + why
			}
			past = append(past, [2]string{"Not asked", why})
		}
	}
	if more := len(past) - mostCheckIns; more > 0 {
		past = append(past[:mostCheckIns], [2]string{"Before that", plural(more, "more line", "more lines") + ": bright check_in list"})
	}
	return append(out, past...)
}

// howAsked says how a question reached the agent.
func howAsked(rec domain.Record) string {
	if rec.BoolProp("askedAtWork") {
		if rec.StringProp("state") == domain.CheckInAsked && rec.StringProp("freeAt") == "" {
			return "Bright asked. It is busy, has not read it yet: "
		}
		return "Bright asked while it worked: "
	}
	return "Bright asked: "
}

// howItGoes stands beside step i.
func (r run) howItGoes(c page.Canvas, s page.Snapshot, i, x, w int) []block {
	asked := readGoings(r.rec, s).of(r.part(i).ID)
	if r.state() == lost { // nobody asks then
		asked = asked.past()
	}
	lines := asked.lines(s.Now())
	if len(lines) == 0 {
		return nil
	}
	more := ""
	if st := r.part(i).Status; st == "running" || st == "needs_input" {
		more = "running for " + long(r.ranFor(i))
	}
	out := []block{heading(c, x, w, "HOW IT GOES", more)}
	for _, line := range lines {
		out = append(out, labelled(c, x, w, line[0], line[1], 3)...)
	}
	return append(out, blank())
}
