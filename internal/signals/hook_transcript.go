package signals

import (
	"cmp"
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/o-agentkit/transcript"
)

// The file of a tool can be a moment behind its event.
const (
	fileTries = 3
	fileWait  = 150 * time.Millisecond
)

// lastTranscriptAnswer reads the final text of the last turn from a tool's own transcript,
// for tools that do not send it with the event.
func lastTranscriptAnswer(tool, path string) string {
	for try := 0; ; try++ {
		if text := transcript.LastAnswer(tool, path); text != "" || try == fileTries {
			return text
		}
		time.Sleep(fileWait)
	}
}

// answerInFile reads what the agent answered to this turn, for a tool that does not say it with
// its Stop event. The person may have sent more messages since, so the last answer of the file
// can belong to one of those; last reports whether this turn is the last. The patch gets the
// place of the turn in the file, by which later messages find it.
func (e *Extractor) answerInFile(ctx context.Context, turns []domain.Record, turn domain.Record, ev HookEvent, patch map[string]any) (answer string, last bool) {
	turn = turn.Clone()
	turn.Props["harness"] = ev.Harness
	turn.Props["transcriptPath"] = cmp.Or(ev.TranscriptPath, turn.StringProp("transcriptPath"))
	for try := 0; ; try++ {
		finder := turntext.NewFinder(ctx, e.store, transcript.Tail)
		if try == fileTries {
			finder.AtRest()
		}
		found, err := finder.Find(turn)
		if err != nil {
			return lastTranscriptAnswer(ev.Harness, turn.StringProp("transcriptPath")), true
		}
		if x := found.Exchange(); try == fileTries || x.Done() && !beforeItWentOn(turn, x) {
			for key, value := range found.Pointer() {
				patch[key] = value
			}
			e.mirrorPaneSession(ctx, turn.StringProp("paneId"), patch)
			if newOwners(finder, turns).of(turn, patch["sessionId"].(string), x) != "" {
				return "", found.Last()
			}
			return x.Answer(), found.Last()
		}
		time.Sleep(fileWait)
	}
}

// beforeItWentOn reports whether an exchange is still as it was when the turn was whole the last
// time. A tool says first that the agent goes on, and writes its text later.
func beforeItWentOn(turn domain.Record, x transcript.Exchange) bool {
	was, err := time.Parse(time.RFC3339Nano, turn.StringProp("wholeAt"))
	return err == nil && turn.BoolProp(domain.HookOpenProp) && !x.End().After(was)
}
