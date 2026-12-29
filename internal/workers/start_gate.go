package workers

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// BlockedRest is how long a helper waits before it looks again whether its model is still off
// limits.
const BlockedRest = 20 * time.Second

var execAllowed atomic.Bool

// AllowExec lets this process run external OS commands. Only main of cmd/bright calls it, so
// the tests of every package leave the real machine alone.
func AllowExec() { execAllowed.Store(true) }

// NoExec reports whether external OS commands must be suppressed:
// BRIGHT_NO_EXEC decides with 1 or 0, and without it only a process that called AllowExec may.
func NoExec() bool {
	switch strings.TrimSpace(os.Getenv("BRIGHT_NO_EXEC")) {
	case "1":
		return true
	case "0":
		return false
	}
	return !execAllowed.Load()
}

type (
	startGateKey struct{}
	startGate    struct{ rules *store.Store }
)

// WithStartGate lets what runs with the context start programs, as far as the list of what is
// off limits allows it.
func WithStartGate(ctx context.Context, rules *store.Store) context.Context {
	return context.WithValue(ctx, startGateKey{}, startGate{rules})
}

// MayStart is asked right before a program starts. Without a gate nothing starts, so a new way
// to start one cannot get around the list.
func MayStart(ctx context.Context, start domain.ProgramStart) error {
	gate, ok := ctx.Value(startGateKey{}).(startGate)
	if !ok {
		return errors.New("nothing was started: nobody asked whether this program is off limits")
	}
	return gate.mayStart(ctx, start)
}

func (g startGate) mayStart(ctx context.Context, start domain.ProgramStart) error {
	if g.rules == nil {
		return nil // without a store there is no list
	}
	return g.rules.MayStart(ctx, start)
}
