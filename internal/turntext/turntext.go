// Package turntext gives the whole prompt and answer of a turn. Bright stores what a hook
// reports or what the screen showed. When that is missing or cut, the text is read from the
// conversation that the agent saved, at that moment. Nothing here writes to the database.
package turntext

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/transcript"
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

// Missing reports whether the agent's file has more of a finished turn than is stored.
func Missing(turn domain.Record) bool {
	if !transcript.Saves(turn.StringProp("harness")) || domain.UnfinishedStatus(turn.StringProp("status")) {
		return false
	}
	cut := func(key string) bool { return strings.HasSuffix(turn.StringProp(key), cutMark) }
	return !domain.PromptFromAgent(turn) || !domain.AnswerFromAgent(turn) || cut("prompt") || cut("response")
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
	out := All(ctx, st, turns)
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AllRepliesSetting}); err == nil && rec.BoolProp("value") {
		return out
	}
	for i, turn := range out {
		if domain.SeveralReplies(turn.StringProp("response")) {
			if &out[0] == &turns[0] {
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
	var f *Finder
	for i, turn := range turns {
		if !Missing(turn) {
			continue
		}
		if f == nil {
			if f = NewFinder(ctx, st, 0); f.blind() || ScreenOnly(ctx, st) {
				return turns
			}
			out = append([]domain.Record(nil), turns...)
		}
		out[i] = f.whole(turn)
	}
	return out
}

func (f *Finder) whole(turn domain.Record) domain.Record {
	copied := turn.Clone()
	found, err := f.Find(turn)
	if err != nil {
		copied.Props[NoteProp] = err.Error() + " This is what Bright stored."
		return copied
	}
	x := found.Exchange()
	copied.Props["prompt"], copied.Props["promptSource"] = x.Prompt(), domain.FromTranscript
	switch answer := x.Answer(); {
	case answer != "":
		copied.Props["response"], copied.Props["captureSource"] = answer, domain.FromTranscript
	case !domain.AnswerFromAgent(turn) && turn.StringProp("response") != "":
		copied.Props[NoteProp] = "The agent saved no answer to this. This is what Bright stored."
	}
	return copied
}

// ScreenOnly reads the setting that keeps turns to what the screen shows.
func ScreenOnly(ctx context.Context, st *store.Store) bool {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TurnTextSetting})
	return err == nil && strings.EqualFold(strings.TrimSpace(rec.StringProp("value")), domain.TurnTextScreen)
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
