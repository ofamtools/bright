package dispatch

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// summaryJob is one turn to summarize, as it was when Bright looked.
type summaryJob struct {
	turn   domain.Record
	scope  scopeData
	answer string            // the mark of its whole answer
	before store.SummaryCall // the summary that this one replaces, if there is one
	now    time.Time
	by     string // who asked to make it again; empty when Bright does it by itself
}

func newSummaryJob(turn, whole domain.Record, scope scopeData, before store.SummaryCall, now time.Time) summaryJob {
	return summaryJob{turn: turn, scope: scope, answer: answerMark(whole), before: before, now: now}
}

// askedFor is the job of somebody who asked for it.
func (j summaryJob) askedFor(by string) summaryJob {
	j.by = by
	return j
}

// reason says on the Helpers page why the summary is made, when it is not the first one.
func (j summaryJob) reason() string {
	why := ""
	if j.again() {
		why = ", made again"
	}
	switch {
	case j.by == ownerName:
		return why + ": asked for by you"
	case j.by != "":
		return why + ": asked for by " + j.by
	case j.again():
		return why + ": the turn went on"
	}
	return ""
}

func (j summaryJob) answerMark() string { return j.answer }

func (j summaryJob) about() (domain.Ref, scopeData) { return j.turn.Ref(), j.scope }

// again reports whether Bright made a summary of this turn before.
func (j summaryJob) again() bool { return j.before.TurnID != "" }

// nothingNew reports whether the summary from before was made from this very answer.
func (j summaryJob) nothingNew() bool { return j.again() && j.before.Answer == j.answer }

// mayReplace is false for a turn that somebody summarized in the meantime.
func (j summaryJob) mayReplace(now domain.Record) bool {
	return strings.TrimSpace(now.StringProp("summary")) == strings.TrimSpace(j.before.Summary)
}

// changed reports whether the turn is not as it was when Bright looked.
func (j summaryJob) changed(now domain.Record) bool { return !now.UpdatedAt.Equal(j.turn.UpdatedAt) }

// call is what is written down about this job.
func (j summaryJob) call(result string, cost float64, note string) store.SummaryCall {
	return store.SummaryCall{
		TurnID: j.turn.ID, Result: result, Cost: cost, Note: note,
		Session: j.turn.StringProp("sessionId"), Answer: j.answer, At: j.now, Asked: j.by != "",
	}
}

// answerMark is the same for two turns with the same answer.
func answerMark(turn domain.Record) string {
	words := strings.Join(strings.Fields(turn.StringProp("response")), " ")
	if words == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(words))
	return hex.EncodeToString(sum[:16])
}

// tagChanges are the tags that a summary puts on a turn and takes off it. On a turn whose
// summary is made again the tags of the one before go. A tag that any of its summaries had and that
// is not there now stays off, because somebody may have taken it off.
func (j summaryJob) tagChanges(has, wanted []string) (put, gone []string) {
	before := j.before.Tags
	in := func(list []string, tag string) bool {
		return slices.ContainsFunc(list, func(other string) bool {
			return strings.EqualFold(domain.NormalizeTagName(other), domain.NormalizeTagName(tag))
		})
	}
	for _, tag := range wanted {
		// A tag of the summary before is put again, so that the next one knows whose it is.
		if in(has, tag) && in(before, tag) || !in(has, tag) && !in(j.before.EverTags, tag) {
			put = append(put, tag)
		}
	}
	for _, tag := range before {
		if in(has, tag) && !in(wanted, tag) {
			gone = append(gone, tag)
		}
	}
	return put, gone
}
