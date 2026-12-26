package signals

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/transcript"
)

const (
	// The clock of the screen and that of the tool differ by the start of the tool and by
	// the time that a prompt waits in its queue.
	sameTextBefore = 2 * time.Minute
	sameTextAfter  = 2 * time.Hour
	alikeWithin    = 10 * time.Minute
	atOnce         = 3 * time.Second
)

// alike compares a prompt as Bright saw it with the one that the tool took in: 1 is equal.
// The keyboard loses pasted lines and has keys that were no text, so a part counts too.
func alike(seen, asked string) float64 {
	a := strings.Join(strings.Fields(typedPrompt(seen)), " ")
	b := strings.Join(strings.Fields(asked), " ")
	if a == b {
		return 1
	}
	if len(a) >= 12 && len(b) >= 12 {
		core := strings.TrimLeft(a, " .,;:!?0123456789")
		if len(core) >= 12 && (strings.Contains(b, core) || strings.Contains(a, b)) {
			return 0.95
		}
	}
	return min(likeness(a, b), 0.94)
}

// turnFit is one way to put a turn and an exchange together. Lower ranks are surer.
type turnFit struct {
	turn, exchange int
	rank           float64
	apart          time.Duration
}

// onlyTime is the rank of a fit where the texts differ and only the moment is the same.
const onlyTime = 4

// fitOf compares a turn of the pane of a conversation with one of its exchanges.
func fitOf(tr domain.Record, x transcript.Exchange, session string) (rank float64, apart time.Duration, ok bool) {
	apart = x.At().Sub(tr.CreatedAt).Abs()
	known := tr.StringProp("sessionId")
	if known != "" && known != session {
		return 0, apart, false
	}
	if known != "" && tr.StringProp("promptId") == x.ID() {
		return 0, 0, true
	}
	late := x.At().Sub(tr.CreatedAt)
	score := 0.0
	if late > -sameTextBefore && late < sameTextAfter {
		score = alike(tr.StringProp("prompt"), x.Prompt())
	}
	switch {
	case score == 1:
		return 1, apart, true
	case score > 0.6 && apart < alikeWithin:
		return 3 - score, apart, true
	case apart < atOnce && !domain.PromptFromAgent(tr):
		return onlyTime, apart, true
	}
	return 0, apart, false
}

// matchTurns gives each exchange the turn that Bright made for it, by their places.
func matchTurns(turns []domain.Record, all []transcript.Exchange, session string) map[int]int {
	var fits []turnFit
	for i, tr := range turns {
		for j, x := range all {
			if rank, apart, ok := fitOf(tr, x, session); ok {
				fits = append(fits, turnFit{turn: i, exchange: j, rank: rank, apart: apart})
			}
		}
	}
	slices.SortStableFunc(fits, func(a, b turnFit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.apart, b.apart))
	})
	found, used := map[int]int{}, map[int]bool{}
	for _, f := range fits {
		if _, taken := found[f.exchange]; !taken && !used[f.turn] {
			found[f.exchange], used[f.turn] = f.turn, true
		}
	}
	return found
}

// talkID names a conversation and the place of a prompt in it.
type talkID struct{ tool, session, path string }

// textPatch is what a turn needs to have the whole texts of an exchange. It is empty when
// the turn has them already. with is the turn that started the work, if that is another one.
func textPatch(tr domain.Record, x transcript.Exchange, talk talkID, with string, now time.Time) map[string]any {
	patch := map[string]any{}
	set := func(key string, value any) {
		if domain.FormatValue(tr.Props[key]) != domain.FormatValue(value) {
			patch[key] = value
		}
	}
	prompt, before := clipHookText(x.Prompt()), tr.StringProp("prompt")
	set("prompt", prompt)
	if !domain.PromptFromAgent(tr) {
		set("promptSource", domain.FromTranscript)
	}
	state := domain.TextWhole
	if x.Done() {
		answer, had := clipHookText(x.Answer()), tr.StringProp("response")
		switch {
		case answer == "" && had != "":
			state = domain.TextScreen // the agent saved nothing, so what the screen had stays
		case answer != had:
			patch["response"], patch["captureSource"] = answer, domain.FromTranscript
		case !domain.AnswerFromAgent(tr):
			patch["captureSource"] = domain.FromTranscript
		}
		if domain.UnfinishedStatus(tr.StringProp("status")) {
			patch["status"] = map[bool]string{true: "answered", false: "done"}[x.Stopped()]
		}
		if tr.BoolProp("hookOpen") && !domain.AnswerFromAgent(tr) {
			patch["hookOpen"] = false // no hook said that it came to an end
		}
		if with != "" || tr.StringProp("answeredWith") != "" {
			set("answeredWith", with)
		}
	}
	renewLabels(tr, before, prompt, patch)
	if x.Done() && (len(patch) > 0 || tr.StringProp(domain.TextStateProp) != state) {
		patch[domain.TextStateProp] = state
		if state == domain.TextWhole {
			patch["wholeAt"] = now.UTC().Format(time.RFC3339Nano)
		}
	}
	if tr.StringProp("promptId") == "" || tr.StringProp("sessionId") == "" {
		set("promptId", x.ID())
	}
	set("sessionId", talk.session)
	if tr.StringProp("transcriptPath") == "" {
		set("transcriptPath", talk.path)
	}
	return patch
}

// renewLabels makes the title and the summaries again that Bright made from the old texts.
// One that a person or a model wrote stays.
func renewLabels(tr domain.Record, before, prompt string, patch map[string]any) {
	flat := func(s string) string {
		return strings.TrimRight(strings.Join(strings.Fields(s), " "), "… ")
	}
	if title := flat(tr.StringProp("title")); before != prompt && title != "" && strings.HasPrefix(flat(before), title) {
		patch["title"] = promptTitle(prompt)
	}
	if old := tr.StringProp("promptSummary"); old != "" && before != prompt && old == domain.BuildOutgoingPromptSummary(before) {
		patch["promptSummary"] = domain.BuildOutgoingPromptSummary(prompt)
	}
	if old := tr.StringProp("summary"); old != "" && len(patch) > 0 && old == domain.BuildTurnSummary(tr, nil) {
		next := tr.Clone()
		for key, value := range patch {
			next.Props[key] = value
		}
		patch["summary"] = domain.BuildTurnSummary(next, nil)
	}
}
