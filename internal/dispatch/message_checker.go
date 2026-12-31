package dispatch

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
	"ofam.dev/o-agentkit/checker"
)

const (
	// maxHeld is how many messages are held within an hour. After that the rest go with a flag,
	// so a wrong rule cannot stop a night. Secrets do not count and are always held.
	maxHeld    = 5
	heldWithin = time.Hour
	// judgeTime is how long a message waits for the model. Then it goes, with a flag.
	judgeTime = 10 * time.Second
	// judgesAtOnce keeps a burst of messages from starting many programs.
	judgesAtOnce = 4
)

type verdict int

const (
	goes verdict = iota
	holds
	thinking // the model reads it; ask again in the next round
)

// messageChecker decides if a message from an agent may go. Only the courier's own goroutine
// uses it. The model runs aside, so a round never waits for it.
type messageChecker struct {
	d      *Dispatcher
	store  *store.Store
	judge  func(ctx context.Context, input string, message domain.Record) string // empty means no answer
	life   context.Context
	end    context.CancelFunc
	slots  chan struct{}
	asked  map[string]question
	passed map[string]string // hash of the text that was fine, by message
}

type question struct {
	sum    string
	found  []checker.Finding
	since  time.Time
	answer chan string
}

func newMessageChecker(d *Dispatcher, st *store.Store) *messageChecker {
	life, end := context.WithCancel(context.Background())
	return &messageChecker{
		d: d, store: st, judge: d.askClaude, life: life, end: end, slots: make(chan struct{}, judgesAtOnce),
		asked: map[string]question{}, passed: map[string]string{},
	}
}

func (m *messageChecker) stop() { m.end() }

// forget drops what it knows about messages that are not open any more.
func (m *messageChecker) forget(open []domain.Record) {
	if len(m.asked)+len(m.passed) == 0 {
		return
	}
	ids := map[string]bool{}
	for _, rec := range open {
		ids[rec.ID] = true
	}
	for id := range m.asked {
		if !ids[id] {
			delete(m.asked, id)
		}
	}
	for id := range m.passed {
		if !ids[id] {
			delete(m.passed, id)
		}
	}
}

// look says what happens to a message that would go without an okay now or soon.
func (m *messageChecker) look(ctx context.Context, rec domain.Record, now time.Time) verdict {
	text := rec.StringProp("text")
	hash := sha256.Sum256([]byte(text))
	sum := hex.EncodeToString(hash[:])
	if m.passed[rec.ID] == sum {
		return goes
	}
	if q, ok := m.asked[rec.ID]; ok && q.sum == sum {
		select {
		case answer := <-q.answer:
			delete(m.asked, rec.ID)
			return m.decide(ctx, rec, sum, q.found, answer, now)
		default:
		}
		if now.Sub(q.since) < judgeTime {
			return thinking
		}
		delete(m.asked, rec.ID)
		return m.decide(ctx, rec, sum, q.found, "", now)
	}
	// A held message stays held, also after a restart or when the checker is turned off.
	if old, has, err := m.store.MessageCheckFor(ctx, rec.ID); err == nil && has {
		if old.TextSum == sum {
			if old.Held {
				return holds
			}
			return m.pass(rec, sum)
		}
		_ = m.store.RemoveCheck(ctx, rec.ID)
	}
	mode := m.d.store.SettingString(ctx, domain.CheckerSetting, "")
	if mode != domain.CheckerOn && mode != domain.CheckerFlag || !fromAgent(rec) {
		return goes // not remembered: the setting can change while the message waits
	}
	found := checker.Look(text, m.facts(ctx, rec, now))
	switch {
	case len(found) == 0:
		return m.pass(rec, sum)
	case mode == domain.CheckerFlag:
		return m.flag(ctx, rec, sum, found[0], "", now)
	case found[0].Danger == checker.AlwaysDanger:
		return m.hold(ctx, rec, sum, found[0], now)
	case !needsJudge(found):
		return m.flag(ctx, rec, sum, found[0], "", now)
	case m.full(ctx, now):
		return m.flag(ctx, rec, sum, found[0], tooMany, now)
	}
	q := question{sum: sum, found: found, since: now, answer: make(chan string, 1)}
	m.asked[rec.ID] = q
	go m.read(rec, checker.JudgeInput(text, found), q.answer)
	return thinking
}

const (
	tooMany  = ". Not held, because five others were held within the hour"
	noAnswer = ". The model did not answer, so it was not held"
	// judgeOffLimits stands for an answer when no program may be asked on this machine.
	judgeOffLimits = "off limits"
	isOffLimits    = ". Not held, because every program that could check it is off limits on this machine"
)

func (m *messageChecker) read(message domain.Record, input string, answer chan<- string) {
	ctx, cancel := context.WithTimeout(m.life, judgeTime)
	defer cancel()
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
		answer <- m.judge(ctx, input, message)
	case <-ctx.Done():
		answer <- ""
	}
}

func (m *messageChecker) decide(ctx context.Context, rec domain.Record, sum string, found []checker.Finding, answer string, now time.Time) verdict {
	at := slices.IndexFunc(found, func(f checker.Finding) bool { return f.Danger == checker.NeedsJudge })
	switch answer {
	case checker.Hold:
		if m.full(ctx, now) {
			return m.flag(ctx, rec, sum, found[at], tooMany, now)
		}
		return m.hold(ctx, rec, sum, found[at], now)
	case checker.Flag:
		return m.flag(ctx, rec, sum, found[at], "", now)
	case checker.Fine:
		// The model was not asked about the other rules, so what they found stays.
		for _, f := range found {
			if f.Danger == checker.OnlyFlag {
				return m.flag(ctx, rec, sum, f, "", now)
			}
		}
		return m.pass(rec, sum)
	}
	if answer == judgeOffLimits {
		return m.flag(ctx, rec, sum, found[at], isOffLimits, now)
	}
	return m.flag(ctx, rec, sum, found[at], noAnswer, now)
}

func needsJudge(found []checker.Finding) bool {
	return slices.ContainsFunc(found, func(f checker.Finding) bool { return f.Danger == checker.NeedsJudge })
}

func (m *messageChecker) pass(rec domain.Record, sum string) verdict {
	m.passed[rec.ID] = sum
	return goes
}

func (m *messageChecker) flag(ctx context.Context, rec domain.Record, sum string, f checker.Finding, more string, now time.Time) verdict {
	_ = m.store.SaveCheck(ctx, store.MessageCheck{MessageID: rec.ID, TextSum: sum, Kind: f.Kind, Reason: f.Reason + more, At: now})
	return m.pass(rec, sum)
}

func (m *messageChecker) hold(ctx context.Context, rec domain.Record, sum string, f checker.Finding, now time.Time) verdict {
	err := m.store.SaveCheck(ctx, store.MessageCheck{MessageID: rec.ID, TextSum: sum, Kind: f.Kind, Reason: f.Reason, Held: true, At: now})
	if err != nil {
		if f.Danger == checker.AlwaysDanger {
			return holds // and the next round tries again
		}
		return m.pass(rec, sum) // held without a record, nobody would ever see it
	}
	_, _ = m.store.Patch(ctx, rec.Ref(), map[string]any{"note": domain.HeldNote, "title": domain.HideSecrets(rec.Title())})
	m.tellSender(ctx, rec)
	return holds
}

// tellSender writes to the sender's pane, because an agent that waits for an answer would
// otherwise wait all night.
func (m *messageChecker) tellSender(ctx context.Context, rec domain.Record) {
	from := rec.StringProp("fromPaneId")
	if from == "" || m.d.asksOwner(ctx, from) {
		return
	}
	_, _ = m.d.queueText(domain.WithOrigin(ctx, "Mabuchii"), PaneText{PaneID: from, Text: fmt.Sprintf(
		"Your message to %s is held for the owner: “%s”. Carry on with other work and do not send it again.",
		m.d.paneName(ctx, rec.StringProp("paneId")), domain.HideSecrets(domain.FirstLine(rec.StringProp("text"))),
	)}, domain.MessageWaiting)
}

func (m *messageChecker) full(ctx context.Context, now time.Time) bool {
	n, err := m.store.HeldSince(ctx, now.Add(-heldWithin), "secret")
	return err != nil || n >= maxHeld
}

// fromAgent is false for what the user set up or wrote: rules, schedules, pipelines, the web
// page and answers to questions. An agent without a pane shows as the command line.
func fromAgent(rec domain.Record) bool {
	return rec.StringProp("batchId") == "" && (rec.StringProp("fromPaneId") != "" || rec.StringProp("from") == "Command line")
}

func (m *messageChecker) facts(ctx context.Context, rec domain.Record, now time.Time) checker.Facts {
	since := now.Add(-time.Hour)
	from, to := rec.StringProp("fromPaneId"), rec.StringProp("paneId")
	facts := checker.Facts{Answered: m.answered(ctx, rec, now)}
	recent, _ := m.store.MessagesSince(ctx, since)
	panes := map[string]bool{}
	for _, other := range recent {
		otherFrom, otherTo := other.StringProp("fromPaneId"), other.StringProp("paneId")
		if other.StringProp("text") == rec.StringProp("text") && otherFrom == from && other.StringProp("from") == rec.StringProp("from") {
			panes[otherTo] = true
			if otherTo == to {
				facts.Repeats++
			}
		}
		if from != "" && (otherFrom == from && otherTo == to || otherFrom == to && otherTo == from) {
			facts.Exchange++
		}
		if other.ID == rec.ID {
			break // later ones count for themselves
		}
	}
	facts.Panes = len(panes)
	if facts.Exchange > 0 {
		ids := []string{from, to}
		for _, id := range []string{from, to} {
			if task := m.d.paneRecord(ctx, id).StringProp("taskId"); task != "" {
				ids = append(ids, task)
			}
		}
		facts.Progress, _ = m.store.ChangedSince(ctx, since, ids...)
	}
	return facts
}

// answered reports whether the user has answered a question of this sender, or said yes in its
// pane, within a day. It may be about something else, but a wrongly held message is worse.
func (m *messageChecker) answered(ctx context.Context, rec domain.Record, now time.Time) bool {
	from, since := rec.StringProp("fromPaneId"), now.Add(-24*time.Hour)
	task := cmp.Or(m.d.paneRecord(ctx, from).StringProp("taskId"), rec.StringProp("taskId"))
	filter := map[string]string{"status": "answered"}
	asked, _ := m.store.List(ctx, domain.Query{Kind: "decision", Filters: filter})
	questions, _ := m.store.List(ctx, domain.Query{Kind: "question", Filters: filter})
	for _, q := range append(asked, questions...) {
		mine := from != "" && q.StringProp("paneId") == from || task != "" && q.StringProp("taskId") == task
		if mine && q.StringProp("direction") != "from_user" && q.UpdatedAt.After(since) {
			return true
		}
	}
	if from == "" {
		return false
	}
	// A turn that Mabuchii made for a message is no word of the user.
	turns, _ := m.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": from, "role": "user"}})
	for _, turn := range turns {
		if turn.CreatedAt.After(since) && checker.SaysYes(turn.StringProp("prompt")) && !m.store.IsMessageTurn(ctx, turn.ID) {
			return true
		}
	}
	return false
}

// askClaude uses the summary harness with the user's own login. What it gets as input comes
// from an agent, so the harness runs without tools, and in an empty place.
func (d *Dispatcher) askClaude(ctx context.Context, input string, message domain.Record) string {
	answer := ""
	_, err := workers.AskAI(ctx, d.store, nil, d.judgeRequest(ctx, input), workers.AICall{
		Kind: domain.AIMessageCheck, Secret: true, Refs: []domain.Ref{message.Ref()},
		About: fmt.Sprintf("a message from “%s” to “%s”", cmp.Or(message.StringProp("from"), "an agent"), d.paneName(ctx, message.StringProp("paneId"))),
		Read: func(resp workers.AgentSummaryResponse) (string, error) {
			if answer = checker.ParseAnswer(resp.Stdout); answer == "" {
				return "", errors.New("no usable answer")
			}
			return map[string]string{checker.Hold: "held it", checker.Flag: "marked it", checker.Fine: "found it fine"}[answer], nil
		},
	})
	if domain.IsOffLimits(err) {
		return judgeOffLimits
	}
	if err != nil {
		return ""
	}
	return answer
}

// held reports whether the message waits for the user although others go by themselves.
func (s Sending) held() bool { return s.Message.StringProp("note") == domain.HeldNote }

func (d *Dispatcher) judgeRequest(ctx context.Context, input string) workers.AgentSummaryRequest {
	return workers.AgentSummaryRequest{
		Scope: "message", Harness: d.store.SettingString(ctx, domain.CheckerHarnessSetting, ""), Model: d.store.SettingString(ctx, domain.CheckerModelSetting, ""),
		System: checker.JudgeSystem, Prompt: input, Cwd: os.TempDir(), Timeout: judgeTime,
	}
}
