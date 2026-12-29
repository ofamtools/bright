// Package stream is the feedback of the Hyperskills set: a log that follows
// its end until you scroll back, errors that stay where you can find them, and
// one write whose state is always told.
package stream

import (
	"fmt"
	"strings"
)

const (
	levelInfo = iota
	levelWarn
	levelError
)

var levelWords = []string{"INFO", "WARN", "ERROR"}

// event is one line of the log, a value that never changes. seq is its identity: the selection holds on
// to it while lines arrive and old ones leave.
type event struct {
	seq, level int
	src, text  string
}

// clock is the time of an event, counted from the first one.
func clock(e event) string {
	s := 15*3600 + 4*60 + 5 + e.seq*3
	return fmt.Sprintf("%02d:%02d:%02d", s/3600%24, s/60%60, s%60)
}

var script = []event{
	{level: levelInfo, src: "fetch", text: "fetched lane/daemon-mux at 4c1e9a2"},
	{level: levelInfo, src: "ci watch", text: "check gofmt passed in 4s"},
	{level: levelInfo, src: "ci watch", text: "check vet passed in 22s"},
	{level: levelWarn, src: "ci watch", text: "check lint is optional and red: 1 finding in mux/handshake.go"},
	{level: levelInfo, src: "ci watch", text: "check test is running, 148s so far"},
	{level: levelInfo, src: "daemon", text: "socket handshake retried once, then connected"},
	{level: levelInfo, src: "ci watch", text: "polled the checks: 3 passed, 1 running, 1 failed"},
	{level: levelError, src: "ci watch", text: "check archtest failed: cross-receiver access in form.go:212"},
	{level: levelInfo, src: "fix", text: "queued: waits for ci watch to end"},
	{level: levelInfo, src: "store", text: "wrote the run record, 1.2 kB"},
	{level: levelWarn, src: "daemon", text: "heartbeat was 2.1s late"},
	{level: levelInfo, src: "ci watch", text: "polled the checks: nothing new"},
	{level: levelInfo, src: "fetch", text: "no new commits on lane/daemon-mux"},
	{level: levelInfo, src: "ci watch", text: "check test passed in 2m 31s"},
}

// journal is the data layer of the log. It keeps the newest lines up to a
// limit and says how many it let go. Errors are kept apart and outlive that.
type journal struct {
	lines   []event
	errors  []event
	next    int
	dropped int
}

const (
	keepLines  = 200
	keepErrors = 50
)

// add appends one line and returns it with its seq.
func (j *journal) add(level int, src, text string) event {
	e := event{seq: j.next, level: level, src: src, text: text}
	j.next++
	j.lines = append(j.lines, e)
	if over := len(j.lines) - keepLines; over > 0 {
		j.lines = j.lines[over:]
		j.dropped += over
	}
	if level == levelError {
		j.errors = append(j.errors, e)
		if over := len(j.errors) - keepErrors; over > 0 {
			j.errors = j.errors[over:]
		}
	}
	return e
}

// play appends the next line of the script.
func (j *journal) play() event {
	e := script[j.next%len(script)]
	return j.add(e.level, e.src, e.text)
}

// matching lists the lines from a level up that hold the search text.
func (j *journal) matching(level int, search string) []event {
	needle := strings.ToLower(strings.TrimSpace(search))
	var out []event
	for _, e := range j.lines {
		if e.level >= level && strings.Contains(strings.ToLower(e.src+" "+e.text), needle) {
			out = append(out, e)
		}
	}
	return out
}

func (j *journal) kept() (lines, dropped int) { return len(j.lines), j.dropped }
func (j *journal) failures() []event          { return j.errors }
