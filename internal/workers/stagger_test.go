package workers

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// synctest supplies both the clock and timers, including for waiting callers.
func TestHelperSpacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newHelperStagger()
		start := func(normal time.Duration, want time.Duration) func() {
			t.Helper()
			before := time.Now()
			finish, err := gate.start(t.Context(), normal, 45*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if got := time.Since(before); got != want {
				t.Fatalf("waited %v, want %v", got, want)
			}
			return finish
		}
		start(time.Minute, 0)()
		time.Sleep(10 * time.Second)
		finish := start(time.Minute, 50*time.Second)
		start(0, 0)()
		start(time.Minute, 45*time.Second)()
		finish()
		start(time.Minute, time.Minute)()
	})
}

func TestHelperQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newHelperStagger()
		before := time.Now()
		started := make(chan time.Duration, 3)
		for range 3 {
			go func() {
				finish, err := gate.start(t.Context(), time.Minute, 45*time.Second)
				if err != nil {
					t.Error(err)
					return
				}
				finish()
				started <- time.Since(before)
			}()
			synctest.Wait()
		}
		for _, want := range []time.Duration{0, time.Minute, time.Minute + 45*time.Second} {
			if got := <-started; got != want {
				t.Fatalf("started at %v, want %v", got, want)
			}
		}
	})
}

func TestHelperWaitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newHelperStagger()
		finish, err := gate.start(t.Context(), time.Minute, 45*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer finish()
		before := time.Now()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := gate.start(ctx, time.Minute, 45*time.Second)
				done <- err
			}()
		}
		synctest.Wait()
		cancel()
		for range 2 {
			if err := <-done; err != context.Canceled || time.Since(before) != 0 {
				t.Fatalf("cancellation after %v: %v", time.Since(before), err)
			}
		}
	})
}
