package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/page"

	"github.com/mattn/go-runewidth"
)

// warnings are what actions warned about and nobody has read yet.
type warnings struct {
	texts []string // one for each action, with what it did
	away  bool     // the owner was on another page than Result since
}

func (w *warnings) add(text string) {
	if w.away = false; !slices.Contains(w.texts, text) {
		w.texts = append(w.texts, text)
	}
}

// take gives all of them, and none waits any more.
func (w *warnings) take() string {
	text := strings.Join(w.texts, "\n\n")
	*w = warnings{}
	return text
}

func (w *warnings) isEmpty() bool { return len(w.texts) == 0 }
func (w *warnings) leave()        { w.away = true }
func (w *warnings) stay()         { w.away = false }
func (w *warnings) follow() bool  { return w.away && !w.isEmpty() }

// warn tells the owner what an action warns about that its message does not say. One that fits
// stands behind the message. More of them wait on the Result page, as an answer does that comes
// late: he stays where he is, and the line says which key opens them.
func (a *App) warn(actionID string, res dispatch.Result) {
	if !a.queue.byUser() {
		return
	}
	var more []string
	for _, text := range res.Warnings {
		text = strings.Join(strings.Fields(text), " ")
		if text != "" && !strings.Contains(strings.ToLower(res.Message), strings.ToLower(text)) && !slices.Contains(more, text) {
			more = append(more, text)
		}
	}
	if len(more) == 0 {
		return
	}
	said, isErr := a.ui.status()
	if res.Message == "" {
		said, isErr = a.titleOf(actionID), false // what stands there is older
	}
	room := a.ui.roomForStatus()
	if line := said + " · " + more[0]; len(more) == 1 && runewidth.StringWidth(line) <= room {
		a.ui.setStatus(line, isErr)
		return
	}
	did := res.Message
	if did == "" {
		did = a.titleOf(actionID)
	}
	a.ui.waitingWarnings().add(did + "\n- " + strings.Join(more, "\n- "))
	tail := fmt.Sprintf(" · %d warnings: %s opens them", len(more), a.wayToPage(pageResult))
	if len(more) == 1 {
		tail = " · 1 warning: " + a.wayToPage(pageResult) + " opens it"
	}
	a.ui.setStatus(runewidth.Truncate(said, max(1, room-runewidth.StringWidth(tail)), "…")+tail, isErr)
}

// openWarnings shows the warnings that wait on the Result page. An answer that was there is one
// esc away.
func (a *App) openWarnings() {
	if a.ui.waitingWarnings().isEmpty() || !a.ui.onPage(pageResult) {
		return
	}
	a.tell(pageResult, page.Answered{Answer: page.Answer{
		Title: "Warnings", About: "What actions that you ran have warned about.",
		Data: a.ui.waitingWarnings().take(), At: time.Now(), Shown: true,
	}})
}

func (u *uiState) waitingWarnings() *warnings { return &u.warned }
func (u *uiState) status() (string, bool)     { return u.statusMsg, u.statusIsErr }
func (u *uiState) setStatusRoom(cells int)    { u.statusRoom = cells }
func (u *uiState) roomForStatus() int         { return u.statusRoom }
