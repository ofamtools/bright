package workers

import (
	"context"
	"strconv"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

func staggerInterval(ctx context.Context, st *store.Store, id string, fallback int64) time.Duration {
	raw, _ := SettingString(ctx, st, id)
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds < 0 || seconds > (1<<63-1)/int64(time.Second) {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}

func helperSpacing(ctx context.Context, st *store.Store) time.Duration {
	return staggerInterval(ctx, st, "helpers.stagger_sec", 60)
}

// StartHelpers starts the periodic helpers beside the courier. Each owns its
// startup wait, so Stop can cancel and join even a loop that hasn't run yet.
func StartHelpers(ctx context.Context, st *store.Store, helpers ...interface{ startAfter(time.Duration) }) {
	spacing := helperSpacing(ctx, st)
	for i, helper := range helpers {
		helper.startAfter(time.Duration(i) * spacing)
	}
}

func waitForStart(ctx context.Context, delay time.Duration) error {
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	return ctx.Err()
}

// Only the caller at the head of the queue needs a timer. Finishing a
// running call never waits for that timer, and every waiter can cancel.
type helperStagger struct {
	turn          chan struct{}
	mu            sync.Mutex
	lastStartedAt time.Time
	activeCount   int
}

func newHelperStagger() *helperStagger {
	return &helperStagger{turn: make(chan struct{}, 1)}
}

var helperStarts = newHelperStagger()

func (s *helperStagger) start(ctx context.Context, normal, overlap time.Duration) (func(), error) {
	if normal == 0 {
		return func() {}, nil
	}
	queued := false
	select {
	case s.turn <- struct{}{}:
	default:
		queued = true
		select {
		case s.turn <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() { <-s.turn }()

	s.mu.Lock()
	spacing := normal
	if queued || s.activeCount > 0 {
		spacing = overlap
	}
	delay := spacing - time.Since(s.lastStartedAt)
	s.mu.Unlock()
	if err := waitForStart(ctx, delay); err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.lastStartedAt = time.Now()
	s.activeCount++
	s.mu.Unlock()
	return s.finish, nil
}

func (s *helperStagger) finish() {
	s.mu.Lock()
	s.activeCount--
	s.mu.Unlock()
}
