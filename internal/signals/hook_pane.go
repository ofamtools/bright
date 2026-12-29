package signals

import (
	"context"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turntext"
)

// typedLately is how long ago a prompt can have been typed that a tool takes in only now,
// because it was at work.
const typedLately = 10 * time.Minute

// paneOf is the pane that an event is about. That is the pane it names, but Claude Code
// keeps sessions in a daemon of its own: they have the environment of the pane that started
// the daemon, while the person sees and uses them in another one. Such a session belongs to
// the pane where its prompt was typed, and after that to the pane of its last turn.
func (e *Extractor) paneOf(ctx context.Context, ev HookEvent) string {
	named := strings.TrimSpace(ev.PaneID)
	if e.store == nil || !ev.tool || ev.subagent || hookTool(ev.Harness) != "claude" {
		return named
	}
	if !ev.detached {
		pane, err := e.paneRecord(ctx, named)
		if tool := hookTool(pane.StringProp("harness")); err != nil || tool == "" || tool == hookTool(ev.Harness) {
			return named
		}
	}
	if ev.step == stepPrompt {
		if pane := e.paneTypedIn(ctx, hookTool(ev.Harness), typedPrompt(ev.Prompt)); pane != "" {
			return pane
		}
	}
	if pane := e.paneOfSession(ctx, ev.SessionID); pane != "" || ev.detached {
		return pane
	}
	return named
}

// paneTypedIn finds the pane of a tool where a prompt was typed a moment ago.
func (e *Extractor) paneTypedIn(ctx context.Context, tool, prompt string) string {
	if prompt == "" {
		return ""
	}
	for waited := time.Duration(0); ; waited += typedTurnPoll {
		if pane := e.typedPane(ctx, tool, prompt); pane != "" || waited >= typedTurnWait {
			return pane
		}
		time.Sleep(typedTurnPoll)
	}
}

func (e *Extractor) typedPane(ctx context.Context, tool, prompt string) string {
	turns, _ := e.store.List(ctx, domain.Query{Kind: "turn"})
	now, best, bestScore := e.now(), "", 0.6
	for _, tr := range turns {
		if domain.PromptFromAgent(tr) || now.Sub(tr.CreatedAt) > typedLately {
			continue
		}
		pane, err := e.paneRecord(ctx, tr.StringProp("paneId"))
		if err != nil || hookTool(pane.StringProp("harness")) != tool || pane.StringProp("runStatus") == "exited" {
			continue
		}
		if score := turntext.Alike(tr.StringProp("prompt"), prompt); score > bestScore {
			best, bestScore = pane.ID, score
		}
	}
	return best
}

func (e *Extractor) paneOfSession(ctx context.Context, session string) string {
	if session == "" {
		return ""
	}
	turns, _ := e.store.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"sessionId": session}})
	newest := domain.Record{}
	for _, tr := range turns {
		if tr.CreatedAt.After(newest.CreatedAt) {
			newest = tr
		}
	}
	return newest.StringProp("paneId")
}

func (e *Extractor) paneRecord(ctx context.Context, id string) (domain.Record, error) {
	return e.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
}
