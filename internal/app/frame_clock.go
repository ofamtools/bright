package app

import "time"

// frameClock is the time for everything that one frame draws. Between frames it is the time of day.
type frameClock struct{ at time.Time }

func (c *frameClock) begin(at time.Time) { c.at = at }
func (c *frameClock) end()               { c.at = time.Time{} }
func (c *frameClock) active() bool       { return !c.at.IsZero() }

func (c *frameClock) now() time.Time {
	if c.at.IsZero() {
		return time.Now()
	}
	return c.at
}

func (a *App) frameTime() time.Time { return a.frame.now() }
