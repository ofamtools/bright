// Package logfeed is the made-up daemon log: immutable lines in a fixed order.
package logfeed

import "fmt"

// Level is how much a line matters.
type Level int

const (
	Debug Level = iota
	Info
	Warn
	Error
)

// Entry is one line of the log.
type Entry struct {
	Seq    int
	Level  Level
	Source string
	Text   string
	Detail []string
}

// Clock is the line's time of day.
func (e Entry) Clock() string {
	ms := 37_800_000 + e.Seq*437
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
}

var shapes = []Entry{
	{Level: Info, Source: "daemon.attach", Text: "client attached on unix socket", Detail: []string{"client  tui-7", "frames  replayed 214"}},
	{Level: Debug, Source: "mux.resize", Text: "pane p-41 resized to 212x58"},
	{Level: Info, Source: "signals.turn", Text: "p-43 finished a turn: backfill 812/1204"},
	{Level: Info, Source: "pipeline.stage", Text: "release-0.4 · test started"},
	{Level: Warn, Source: "store.busy", Text: "write waited 420 ms for the lock", Detail: []string{"holder  backfill lane.project", "retry   succeeded on the second try"}},
	{Level: Debug, Source: "scheduler.tick", Text: "worktree-gc next run in 52 min"},
	{Level: Info, Source: "question.ask", Text: "Q-31 from pr-babysit: merge #318?"},
	{Level: Error, Source: "pipeline.stage", Text: "pr-318-babysit · ci watch failed after 6m52s", Detail: []string{"check   lint (optional)", "file    internal/daemon/server.go:88", "cause   err shadowed inside the retry loop", "next    push a fix to lane/daemon-mux"}},
	{Level: Info, Source: "notify.send", Text: "title set: 修复 daemon 握手重试"},
	{Level: Debug, Source: "daemon.ping", Text: "round trip 2 ms"},
}

// At is line number seq.
func At(seq int) Entry {
	e := shapes[(seq*7+seq/len(shapes))%len(shapes)]
	e.Seq = seq
	return e
}
