package keymap

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"ofam.dev/o-hostkit/termkeys"
)

// TermReservation identifies an OS- or terminal-reserved key chord reported by o-hostkit/termkeys.
type TermReservation = termkeys.Reservation

var (
	reservedTermKeysOnce sync.Once
	reservedTermKeysMap  map[string]TermReservation
)

// ReservedTermKeys returns the cached map of OS- and terminal-reserved super+ keys
// for the active environment. Live probes run at most once per process so frame
// rendering stays fast and side-effect-free. On environments with neither macOS
// nor a detected terminal profile, it falls back to the macOS baseline catalog.
func ReservedTermKeys() map[string]TermReservation {
	reservedTermKeysOnce.Do(func() {
		reservedTermKeysMap = termkeys.Reserved(context.Background(), termkeys.Options{})
		if len(reservedTermKeysMap) == 0 {
			reservedTermKeysMap = termkeys.ReservedForAll("macos")
		}
	})
	return reservedTermKeysMap
}

// CheckTermKey reports whether seq (either as a single chord or any stroke inside a
// multi-key chord sequence) matches a reservation in reserved. Passing a nil or
// empty reserved map cleanly disables checks.
func CheckTermKey(seq string, reserved map[string]TermReservation) (TermReservation, bool) {
	if len(reserved) == 0 {
		return TermReservation{}, false
	}
	if r, ok := termkeys.Check(seq, reserved); ok {
		return r, true
	}
	fields := strings.Fields(seq)
	if len(fields) <= 1 {
		return TermReservation{}, false
	}
	for _, tok := range fields {
		if r, ok := termkeys.Check(tok, reserved); ok {
			return r, true
		}
	}
	return TermReservation{}, false
}

// TermKeyWarning formats a non-blocking conflict warning if seq (or any stroke in
// seq) is reserved in reserved, or returns "" when there is no reservation conflict.
func TermKeyWarning(seq string, reserved map[string]TermReservation) string {
	r, ok := CheckTermKey(seq, reserved)
	if !ok {
		return ""
	}
	return TermKeyWarningFor(seq, r)
}

// TermKeyWarningFor formats a non-blocking conflict warning for a known reservation.
func TermKeyWarningFor(seq string, r TermReservation) string {
	key := r.Key
	if len(strings.Fields(seq)) == 1 {
		key = seq
	}
	return termkeys.WarningMessage(key, r)
}

// TermKeyReason returns a concise "terminal: action" description for inspector summaries.
func TermKeyReason(r TermReservation) string {
	term := strings.TrimSpace(r.Terminal)
	if term == "" {
		term = "terminal"
	}
	action := strings.TrimSpace(r.Action)
	if action == "" {
		return "reserved by " + term
	}
	return fmt.Sprintf("reserved by %s (%s)", term, action)
}
