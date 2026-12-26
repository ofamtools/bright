package domain

import "time"

// Sleep is a time in which the computer slept, so nobody could work or answer.
type Sleep struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Sleeps are in the order in which they came, and none overlaps another.
type Sleeps []Sleep

// SleepsOf are the ones that a check-in has noted.
func SleepsOf(rec Record) (out Sleeps) {
	readProp(rec, "slept", &out)
	return out
}

// wallTime drops any monotonic reading so elapsed time matches the wall clock and sleep intervals.
func wallTime(t time.Time) time.Time { return t.Round(0) }

// Awake is how long the computer was awake between two times.
func (s Sleeps) Awake(from, to time.Time) time.Duration {
	from, to = wallTime(from), wallTime(to)
	long := to.Sub(from)
	for _, one := range s {
		begin, end := wallTime(one.From), wallTime(one.To)
		if begin.Before(from) {
			begin = from
		}
		if end.After(to) {
			end = to
		}
		long -= max(0, end.Sub(begin))
	}
	return long
}

// After is when the computer has been awake for this long since from.
func (s Sleeps) After(from time.Time, long time.Duration) time.Time {
	from = wallTime(from)
	at := from.Add(long)
	for _, one := range s {
		begin, end := wallTime(one.From), wallTime(one.To)
		if begin.Before(at) && end.After(from) {
			if begin.Before(from) {
				begin = from
			}
			at = at.Add(end.Sub(begin))
		}
	}
	return at
}
