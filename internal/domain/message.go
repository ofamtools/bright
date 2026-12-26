package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// States of a message to a pane.
const (
	MessageWaiting  = "waiting"  // for the user's okay
	MessageApproved = "approved" // sent once the pane's input box is free
	MessageSent     = "sent"
	MessageDropped  = "dropped"
)

// Values of the setting pane.message_queue, and of messageQueue on a pane.
const (
	QueueAsk  = "ask"
	QueueAway = "when away"
	QueueOff  = "off"
)

// Values of the setting agent.message_checker.
const (
	CheckerOff  = "off"
	CheckerFlag = "flag only" // plain rules, and nothing is held
	CheckerOn   = "on"
)

// HeldNote is what the sender of a held message gets to read.
const HeldNote = "Held for the owner. Carry on with other work"

// SavedDraft is the pane property with the unsent text that Bright took out of the input box.
const SavedDraft = "savedDraft"

const (
	MessageQueueSetting   = "pane.message_queue"
	LetMessagesSetting    = "pane.let_messages_through"
	CheckerSetting        = "agent.message_checker"
	CheckerModelSetting   = "agent.message_checker_model"
	SetDraftAsideSetting  = "pane.set_draft_aside"
	PaneQueueThemeSetting = "ui.pane_queue_theme"
)

// QueueMode is the mode for a pane: its own one, else the setting's. An unknown value must
// not stop agents that work alone.
func QueueMode(setting, pane string) string {
	for _, mode := range []string{pane, setting} {
		switch mode = strings.ToLower(strings.TrimSpace(mode)); mode {
		case QueueAsk, QueueAway, QueueOff:
			return mode
		}
	}
	return QueueAway
}

// ShowControls makes the control characters of a text visible. A text from an agent goes into
// a terminal, so the user has to see what is really in it.
func ShowControls(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20:
			return '␀' + r
		case r == 0x7f:
			return '␡'
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			return '�'
		}
		return r
	}, s)
}

// FirstLine is the first line with text, for places with room for one line.
func FirstLine(s string) string {
	for line := range strings.Lines(ShowControls(s)) {
		if line = strings.TrimSpace(strings.ReplaceAll(line, "\t", " ")); line != "" {
			return line
		}
	}
	return ""
}

// ShortAge is how long ago something was, in at most four cells.
func ShortAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", min(999, int(d.Hours()/24)))
}

// WaitingMark is put before the name of a live pane that messages wait for.
func WaitingMark(pane Record) string {
	if n := pane.IntProp("waitingMessages"); n > 0 {
		return fmt.Sprintf("✉%d ", n)
	}
	return ""
}
