package workers

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// summaryJob is one turn to summarize, as it was when Mabuchii looked.
type summaryJob struct {
	turn   domain.Record
	scope  scopeData
	answer string            // the mark of its whole answer
	before store.SummaryCall // the summary that this one replaces, if there is one
	now    time.Time
	by     string // who asked to make it again; empty when Mabuchii does it by itself
}

func newSummaryJob(turn, whole domain.Record, scope scopeData, before store.SummaryCall, now time.Time) summaryJob {
	return summaryJob{turn: turn, scope: scope, answer: answerMark(whole), before: before, now: now}
}

func (j summaryJob) askedFor(by string) summaryJob {
	j.by = by
	return j
}

func (j summaryJob) reason() string {
	why := ""
	if j.again() {
		why = ", made again"
	}
	switch {
	case j.by == OwnerName:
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

func (j summaryJob) again() bool { return j.before.TurnID != "" }

func (j summaryJob) nothingNew() bool { return j.again() && j.before.Answer == j.answer }

func (j summaryJob) mayReplace(now domain.Record) bool {
	return strings.TrimSpace(now.StringProp("summary")) == strings.TrimSpace(j.before.Summary)
}

func (j summaryJob) changed(now domain.Record) bool { return !now.UpdatedAt.Equal(j.turn.UpdatedAt) }

func (j summaryJob) call(result string, cost float64, note string) store.SummaryCall {
	return store.SummaryCall{
		TurnID: j.turn.ID, Result: result, Cost: cost, Note: note,
		Session: j.turn.StringProp("sessionId"), Answer: j.answer, At: j.now, Asked: j.by != "",
	}
}

func answerMark(turn domain.Record) string {
	words := strings.Join(strings.Fields(turn.StringProp("response")), " ")
	if words == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(words))
	return hex.EncodeToString(sum[:16])
}

func (j summaryJob) tagChanges(has, wanted []string) (put, gone []string) {
	before := j.before.Tags
	in := func(list []string, tag string) bool {
		return slices.ContainsFunc(list, func(other string) bool {
			return strings.EqualFold(domain.NormalizeTagName(other), domain.NormalizeTagName(tag))
		})
	}
	for _, tag := range wanted {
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
