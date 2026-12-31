// Package turntext gives the whole prompt and answer of a turn. Mabuchii stores what a hook
// reports or what the screen showed. When that is missing or cut, the text is read from the
// conversation that the agent saved, at that moment. Nothing here writes to the database.
package turntext

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/transcript"
)

// NoteProp is on the copy of a turn whose text could not be read, and says why. It is never
// stored.
const NoteProp = domain.TextNoteProp

// cutMark ends a text that was too long to store.
const cutMark = "… (cut: the text was longer)"

// Clip shortens a text to what is stored of it.
func Clip(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "\n\n" + cutMark
}

// CutShort reports whether a stored text ends with the mark of a text that was too long to
// store.
func CutShort(text string) bool { return strings.HasSuffix(strings.TrimSpace(text), cutMark) }

// Missing reports whether the copy of a finished turn for reading has more, or less, than is
// stored: the agent's file has more text, or the answer is with another turn.
func Missing(turn domain.Record) bool {
	if strings.TrimSpace(turn.StringProp(domain.TurnParentIDProp)) != "" {
		return false
	}
	if turn.StringProp(domain.AnsweredWithProp) != "" {
		return true
	}
	if domain.CompletedCommand(turn) != "" || !transcript.Saves(turn.StringProp("harness")) || domain.UnfinishedStatus(turn.StringProp("status")) {
		return false
	}
	cut := func(key string) bool { return strings.HasSuffix(turn.StringProp(key), cutMark) }
	state := turn.StringProp(domain.TextStateProp)
	empty := strings.TrimSpace(turn.StringProp("response")) == "" && (state == domain.TextWhole || state == domain.TextScreen)
	return empty || !domain.PromptFromAgent(turn) || !domain.AnswerFromAgent(turn) || cut("prompt") || cut("response")
}

// Live reports whether an unfinished turn can read the agent's latest non-final response
// directly from its saved conversation file.
func Live(turn domain.Record) bool {
	if strings.TrimSpace(turn.StringProp(domain.TurnParentIDProp)) != "" {
		return false
	}
	return domain.UnfinishedStatus(turn.StringProp("status")) && transcript.Saves(turn.StringProp("harness"))
}

// Whole is the turn with its whole prompt and response, from the store or from the file of
// the agent. It reads files, so a page must not wait for it. The copy is for reading only.
func Whole(ctx context.Context, st *store.Store, turn domain.Record) domain.Record {
	return All(ctx, st, []domain.Record{turn})[0]
}

// Read is Whole for a reader that wants the answer of a turn, such as a summary: of several
// replies the response is the last one, unless the setting shows all of them.
func Read(ctx context.Context, st *store.Store, turn domain.Record) domain.Record {
	return ReadAll(ctx, st, []domain.Record{turn})[0]
}

// ReadAll is Read for many turns.
func ReadAll(ctx context.Context, st *store.Store, turns []domain.Record) []domain.Record {
	return Answered(ctx, st, All(ctx, st, turns))
}

// Answered leaves of several replies only the last one, the answer, unless the setting shows all
// of them. Give it turns with their whole texts.
func Answered(ctx context.Context, st *store.Store, turns []domain.Record) []domain.Record {
	out := turns
	if st.SettingBool(ctx, domain.AllRepliesSetting, false) {
		return out
	}
	allowHarnesses := domain.DefaultAllRepliesHarnesses
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AllRepliesHarnessesSetting}); err == nil {
		allowHarnesses = rec.StringProp("value")
	}
	for i, turn := range out {
		if strings.TrimSpace(turn.StringProp(domain.TurnParentIDProp)) != "" {
			continue
		}
		if domain.SeveralReplies(turn.StringProp("response")) && !domain.MatchesHarnessList(turn.StringProp("harness"), allowHarnesses) {
			if &out[0] == &turns[0] { // not the slice of the caller
				out = append([]domain.Record(nil), out...)
			}
			out[i] = domain.WithLastReply(turn)
		}
	}
	return out
}

// All is Whole for many turns, and reads each file once.
func All(ctx context.Context, st *store.Store, turns []domain.Record) []domain.Record {
	out := turns
	var f, liveFinder *Finder
	stored := false // nothing but what is stored
	showShared := true
	initShared := func() {
		if f != nil {
			return
		}
		f = NewFinder(ctx, st, 0)
		stored = f.blind() || ScreenOnly(ctx, st)
		showShared = ShowSharedAnswer(ctx, st)
		out = append([]domain.Record(nil), turns...)
	}
	for i, turn := range turns {
		missing := Missing(turn)
		live := !missing && Live(turn)
		if !missing && !live {
			continue
		}
		initShared()
		if live {
			if stored {
				continue
			}
			if liveFinder == nil {
				liveFinder = NewFinder(ctx, st, transcript.Tail)
				liveFinder.AtRest()
			}
			out[i] = liveFinder.liveResponse(turn)
			continue
		}
		id, own := turn.StringProp(domain.AnsweredWithProp), false
		if !stored && (id == "" || !domain.PromptFromAgent(turn)) {
			out[i], own = f.whole(turn)
		}
		// own: the agent went on with this message later, and no hook told Mabuchii.
		if id != "" && !own {
			if with, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: id}); err == nil {
				if showShared && !stored && Missing(with) {
					with, _ = f.whole(with)
				}
				out[i] = shared(out[i], with, showShared)
			}
		}
	}
	return out
}

// ShowSharedAnswer reports whether turns answered together with another turn should display
// the shared answer on both turns (default true; opt-out via turns.show_shared_answer=false).
func ShowSharedAnswer(ctx context.Context, st *store.Store) bool {
	return st.SettingBool(ctx, domain.ShowSharedAnswerSetting, true)
}

// shared is the copy of a message that was answered together with another one. When showAnswer
// is true (default), it copies the shared answer onto this turn so the reader sees the answer
// in both places; when false, it leaves response empty with a pointer note.
func shared(turn, with domain.Record, showAnswer bool) domain.Record {
	copied := turn.Clone()
	if showAnswer {
		if ans := with.StringProp("response"); ans != "" {
			copied.Props["response"] = ans
			if src := with.StringProp("captureSource"); src != "" {
				copied.Props["captureSource"] = src
			}
			copied.Props[NoteProp] = "Answered together with “" + title(domain.SaidText(with)) + "”."
			return copied
		}
	}
	copied.Props["response"] = ""
	copied.Props[NoteProp] = "Answered together with “" + title(domain.SaidText(with)) + "”. The answer is there."
	return copied
}

func title(text string) string {
	line := []rune(domain.FirstLine(text))
	if len(line) > 60 {
		return string(line[:59]) + "…"
	}
	return string(line)
}

// whole is the turn with the texts of the agent's file. own reports an answer to this message
// only.
func (f *Finder) whole(turn domain.Record) (copied domain.Record, own bool) {
	copied = turn.Clone()
	found, err := f.Find(turn)
	if err != nil {
		copied.Props[NoteProp] = err.Error()
		if turn.StringProp("response") != "" {
			copied.Props[NoteProp] = err.Error() + " This is what Mabuchii stored."
		}
		return copied, false
	}
	x := found.Exchange()
	copied.Props["prompt"], copied.Props["promptSource"] = x.Prompt(), domain.FromTranscript
	answer := latestExchangeText(x)
	if domain.TurnPhase(turn) == domain.TurnPhaseStart {
		if replies := domain.Replies(answer); len(replies) > 0 {
			answer = replies[0]
		}
	}
	switch {
	case answer != "":
		copied.Props["response"], copied.Props["captureSource"] = answer, domain.FromTranscript
	case !domain.AnswerFromAgent(turn) && turn.StringProp("response") != "":
		copied.Props[NoteProp] = "The agent saved no answer to this. This is what Mabuchii stored."
	}
	return copied, x.With() == "" && x.Answer() != ""
}

// liveResponse reads the latest non-final assistant text for an in-progress turn without
// attaching error notes when the agent has not written to its file yet.
func (f *Finder) liveResponse(turn domain.Record) domain.Record {
	copied := turn.Clone()
	found, err := f.Find(turn)
	if err != nil {
		return copied
	}
	x := found.Exchange()
	if p := strings.TrimSpace(x.Prompt()); p != "" && !domain.PromptFromAgent(turn) {
		copied.Props["prompt"], copied.Props["promptSource"] = x.Prompt(), domain.FromTranscript
	}
	if answer := latestExchangeText(x); answer != "" {
		copied.Props["response"], copied.Props["captureSource"] = answer, domain.FromTranscript
	}
	return copied
}

func latestExchangeText(x transcript.Exchange) string {
	if answer := strings.TrimSpace(x.Answer()); answer != "" {
		return answer
	}
	if said := x.Said(); len(said) > 0 {
		for i := len(said) - 1; i >= 0; i-- {
			if s := strings.TrimSpace(said[i]); s != "" {
				return s
			}
		}
	}
	return ""
}

// ScreenOnly reads the setting that keeps turns to what the screen shows.
func ScreenOnly(ctx context.Context, st *store.Store) bool {
	return strings.EqualFold(st.SettingString(ctx, domain.TurnTextSetting, ""), domain.TurnTextScreen)
}

// homeOf is the home directory whose conversations belong to a database: the one the
// database lies in, so that a trial with a database elsewhere reads nobody's work.
func homeOf(dbPath string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if rel, err := filepath.Rel(home, dbPath); err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return home
}
