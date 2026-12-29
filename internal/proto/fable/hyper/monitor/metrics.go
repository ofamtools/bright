// Package monitor is the page of the Hyperskills set: a widget dashboard for
// measurements that change, with units, freshness and a way to the numbers.
package monitor

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
)

const (
	chartSpark = iota
	chartGauge
	chartCount
)

// metric is one measurement with its unit and its last samples.
// A sample below zero is missing: the source did not answer.
type metric struct {
	name, unit string
	chart      int
	whole      int    // what a gauge is a part of
	highAt     int    // percent from which a gauge needs the reader, or 0
	wave       []int  // the values the fake source gives, in a loop
	down       string // why the source does not answer, or ""
	fine       string // what the value means when all is well
	vals       []int
	age        int // seconds since the last sample that held a value
}

func metrics() []*metric {
	ms := []*metric{
		{name: "Token rate", unit: "tok/s", chart: chartSpark, fine: "all agents together",
			wave: []int{184, 201, 190, 233, 260, 248, 212, 175, 168, 190, 240, 281, 265, 230}},
		{name: "Agents working", unit: "agents", chart: chartGauge, whole: 8, fine: "of 8 panes",
			wave: []int{3, 3, 4, 4, 5, 4, 3}},
		{name: "Queue wait", unit: "s", chart: chartSpark, fine: "median wait for a check slot",
			wave: []int{12, 14, 19, 31, 44, 38, 27, 18, 13, 11, 16}},
		{name: "Disk used", unit: "GiB", chart: chartGauge, whole: 460, highAt: 90, fine: "of 460 GiB",
			wave: []int{423, 423, 424, 424, 425, 424}},
		{name: "Failed checks", unit: "checks", chart: chartCount, fine: "a real zero: 41 checks ran",
			wave: []int{0}},
		{name: "Runner minutes", unit: "min", chart: chartSpark, down: "runner offline",
			wave: []int{-1}},
	}
	for _, m := range ms {
		for n := range 40 {
			m.sample(n)
		}
	}
	// The runner answered until 14 minutes ago; its old samples are kept.
	ms[5].wentDown([]int{31, 34, 36, 41, 40, 44}, 14*60)
	return ms
}

// wentDown puts the samples from before the source stopped in front.
func (m *metric) wentDown(before []int, secsAgo int) {
	m.vals = append(before, m.vals[:len(m.vals)-len(before)]...)
	m.age = secsAgo
}

func (m *metric) label() string   { return m.name }
func (m *metric) meaning() string { return m.fine }
func (m *metric) kind() int       { return m.chart }
func (m *metric) total() int      { return m.whole }
func (m *metric) seconds() int    { return m.age }

// samples are the kept values, oldest first. They are for reading only.
func (m *metric) samples() []int { return m.vals }

// format writes a value with the unit of the metric.
func (m *metric) format(v int) string { return strconv.Itoa(v) + " " + m.unit }

// fresh says how old the value is, which is not the same as what it is.
func (m *metric) fresh() string {
	if _, ok := m.last(); !ok {
		return "no answer for " + look.Secs(m.age) + ": " + m.down
	}
	return "sampled " + look.Secs(m.age) + " ago"
}

func (m *metric) sample(n int) {
	v := m.wave[n%len(m.wave)]
	m.vals = append(m.vals, v)
	if len(m.vals) > 60 {
		m.vals = m.vals[len(m.vals)-60:]
	}
	if v >= 0 {
		m.age = 0
	}
}

func (m *metric) older() { m.age++ }

// last is the newest sample and whether it holds a value.
func (m *metric) last() (int, bool) {
	v := m.vals[len(m.vals)-1]
	return v, v >= 0
}

// value writes the newest sample with its unit, or says that there is none.
func (m *metric) value() string {
	v, ok := m.last()
	if !ok {
		return "no data"
	}
	return m.format(v)
}

// high reports whether a gauge passed the mark from which it needs the reader.
func (m *metric) high() bool {
	v, ok := m.last()
	return ok && m.highAt > 0 && m.whole > 0 && v*100/m.whole >= m.highAt
}

// percent is the newest sample as a part of the whole.
func (m *metric) percent() int {
	v, ok := m.last()
	if !ok || m.whole == 0 {
		return 0
	}
	return v * 100 / m.whole
}
