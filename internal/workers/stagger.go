package workers

import (
	"context"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/stagger"
)

func staggerInterval(ctx context.Context, st *store.Store, id string, fallback int64) time.Duration {
	raw := st.SettingString(ctx, id, "")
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
	return stagger.Wait(ctx, delay)
}

var helperStarts = stagger.New()
