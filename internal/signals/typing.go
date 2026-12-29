package signals

import (
	"context"
	"regexp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	// SettingCoalesceSeconds is how long after a capture an edit of it still updates it.
	SettingCoalesceSeconds = "signals.coalesce_seconds"
	// typedWindow is that time for what stood in an input box: the user can think in between.
	typedWindow = 3 * time.Minute
)

// Typing is what the keys tell about the input box of a pane while its screen is read.
type Typing struct {
	unsent string
	unsure bool
}

// NewTyping takes the text that is typed and not sent, and whether nobody can be sure of it, as
// after a completion.
func NewTyping(unsent string, unsure bool) Typing { return Typing{unsent: unsent, unsure: unsure} }

var rePromptLine = regexp.MustCompile(`^[\s│┃|]*[❯›>](?:\s|$)`)

// inBox adds what the screen shows of the input box when the keys are not enough: the last line
// with a prompt sign, and the lines below it.
func (t Typing) inBox(screen string) Typing {
	if !t.unsure {
		return t
	}
	lines := strings.Split(StripANSI(screen), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if rePromptLine.MatchString(lines[i]) {
			t.unsent += "\n" + strings.Join(lines[i:], "\n")
			break
		}
	}
	return t
}

// has reports whether a value is part of what is typed.
func (t Typing) has(value string) bool {
	bare := stripURLScheme(value)
	return bare != "" && strings.Contains(t.unsent, bare)
}

// isHalf reports whether a value is surely still being typed. It is no artifact yet: once the
// text is sent, the whole of it is read.
func (t Typing) isHalf(value string) bool { return !t.unsure && t.has(value) }

// ScanScreen is Scan for the screen of a pane in which the user may be typing.
func (e *Extractor) ScanScreen(ctx context.Context, paneID, taskID, screen string, typing Typing) int {
	return e.scan(ctx, paneID, taskID, screen, scanOptions{typing: typing.inBox(screen)}).Created
}

// windowOf is how long an edit still belongs to a capture, as the setting says it.
func (e *Extractor) windowOf(ctx context.Context) time.Duration {
	win := e.window()
	if win != defaultCoalesceWindow {
		return win // set by the caller
	}
	if rec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: SettingCoalesceSeconds}); err == nil {
		if n := rec.IntProp("value"); n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return win
}

// continues reports whether a new value is an earlier capture that was typed further. What was
// typed in an input box can also be changed in its middle or get a folder in front. A prompt
// only continues such a capture, never what the agent wrote on the screen just before. A record
// that was there before it was typed stays as it is.
func (rc recentCapture) continues(kind, value string, fromPrompt bool) bool {
	if fromPrompt && !rc.Typed || rc.Older && rc.Kind == kind && kind != "pr" {
		return false
	}
	return isContinuation(kind, rc.Value, value) || rc.Typed && isEdit(kind, rc.Value, value)
}

// endTyping says that the input box of a pane was sent and is empty now: what is typed next is
// no edit of what stood in it.
func (e *Extractor) endTyping(paneID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, entries := range e.recent {
		if pane, _, _ := strings.Cut(key, "\x00"); pane != paneID {
			continue
		}
		for i := range entries {
			entries[i].Typed = false
		}
	}
}

// isEdit reports whether two values are the same but for one place, which is a small part of them.
func isEdit(kind, prev, next string) bool {
	switch kind {
	case "link", "service":
		prev, next = stripURLScheme(prev), stripURLScheme(next)
	case "document", domain.CodeFileKind:
		if strings.HasSuffix(next, "/"+prev) {
			return true
		}
	default:
		return false
	}
	short, long := min(len(prev), len(next)), max(len(prev), len(next))
	head := commonPrefixLen(prev, next)
	tail := 0
	for tail < short-head && prev[len(prev)-1-tail] == next[len(next)-1-tail] {
		tail++
	}
	return head >= 5 && tail >= 3 && (head+tail)*4 >= long*3
}
