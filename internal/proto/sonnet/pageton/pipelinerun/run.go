// Package pipelinerun is one pipeline run and, one level down, a stage's output.
package pipelinerun

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

const runBeat = 100 * time.Millisecond

var stageLogs = map[string][]string{
	"plan":        {"read task T-212 and 3 linked docs", "wrote plan: 4 files, 2 tests"},
	"implement":   {"edit internal/daemon/server.go", "edit internal/daemon/handshake.go", "add  internal/daemon/handshake_test.go", "commit 4c1e9a2 feat(daemon): retry the handshake"},
	"gofmt + vet": {"$ gofmt -l .", "$ go vet ./...", "ok"},
	"test":        {"$ go test ./internal/daemon ./internal/mux", "ok   internal/mux     4.1s", "running internal/daemon …"},
	"ci watch":    {"$ gh pr checks 318", "test      pass  4m03s", "archtest  pass  0m41s", "lint      fail  1m12s", "server.go:88: declaration of err shadows line 71"},
	"fetch":       {"$ git fetch origin lane/daemon-mux", "ok"},
}

type run struct {
	toast *kit.Toast
	beat  kit.Beat
	all   []sample.Pipeline
	// which is the pipeline on screen; cursors keeps each one's place.
	which   int
	cursors []kit.Cursor
	open    bool
	scroll  int
	frame   int
}

// New is one pipeline run, two levels deep. It opens on the failed one, at the
// stage that failed.
func New() proto.Component {
	all := sample.Pipelines()
	cursors := make([]kit.Cursor, len(all))
	cursors[1].Set(1)
	toast := &kit.Toast{}
	r := &run{toast: toast, all: all, which: 1, cursors: cursors}
	return shell.New(proto.KindRecord, "Pipeline run", "Open a stage, step back to the same row, move between runs, and run a failed one again.", toast, r)
}

func (r *run) pipe() *sample.Pipeline { return &r.all[r.which] }

func (r *run) stage() sample.Stage {
	stages := r.pipe().Stages
	return stages[r.cursors[r.which].At(len(stages))]
}

func (r *run) Crumbs() []string {
	out := []string{"Pipelines", r.pipe().Name}
	if r.open {
		out = append(out, r.stage().Name)
	}
	return out
}

func (r *run) Typing() bool { return false }

func (r *run) State(p kit.Pen) (string, vt.Color) {
	state := r.pipe().State
	word, fg := kit.Word(p, state)
	switch state {
	case "running":
		return kit.Spinner(r.frame) + " " + word, fg
	case "failed":
		return "✗ " + word, fg
	case "done":
		return "✓ " + word, p.Pal().Emerald
	}
	return "○ " + word, fg
}

func (r *run) Context() string {
	done, secs := 0, 0
	for _, s := range r.pipe().Stages {
		if s.State == "done" {
			done++
		}
		secs += s.Secs
	}
	return fmt.Sprintf("run %d of %d · %d of %d stages · %s", r.which+1, len(r.all), done, len(r.pipe().Stages), span(secs))
}

func span(secs int) string {
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
}

func (r *run) Keys() []proto.Hint {
	if r.open {
		return kit.Hints("j/k", "scroll", "esc", "back to stages")
	}
	keys := kit.Hints("j/k", "stage", "enter", "output", "[/]", "run")
	if r.pipe().State != "running" {
		keys = append(keys, proto.Hint{Key: "r", Label: "run again"})
	}
	return keys
}

// restart runs the pipeline again from its first stage that is not done.
func (r *run) restart() {
	p := r.pipe()
	if p.State == "done" {
		for i := range p.Stages {
			p.Stages[i].State, p.Stages[i].Secs = "queued", 0
		}
	}
	for i := range p.Stages {
		if p.Stages[i].State != "done" {
			p.Stages[i].State, p.Stages[i].Secs = "running", 0
			p.State = "running"
			r.cursors[r.which].Set(i)
			r.toast.OK("started " + p.Name + " at " + p.Stages[i].Name)
			return
		}
	}
}

func (r *run) Handle(k keymap.Key) bool {
	if r.open {
		switch k.Name {
		case "esc", "left", "h":
			r.open = false
		case "up", "k":
			r.scroll = max(r.scroll-1, 0)
		case "down", "j":
			r.scroll = min(r.scroll+1, max(len(r.output())-1, 0))
		default:
			return false
		}
		return true
	}
	cur := &r.cursors[r.which]
	switch k.Name {
	case "[", "left":
		r.which = (r.which + len(r.all) - 1) % len(r.all)
	case "]", "right":
		r.which = (r.which + 1) % len(r.all)
	case "enter":
		r.open, r.scroll = true, 0
	case "r":
		if r.pipe().State == "running" {
			return false
		}
		r.restart()
	default:
		return cur.Key(k, len(r.pipe().Stages))
	}
	return true
}

// Tick moves the running stage along, one second a beat, and finishes it.
func (r *run) Tick(now time.Time) bool {
	if !r.beat.Step(now, runBeat) {
		return false
	}
	changed := false
	for i := range r.all {
		p := &r.all[i]
		if p.State != "running" {
			continue
		}
		changed = true
		for j := range p.Stages {
			s := &p.Stages[j]
			if s.State != "running" {
				continue
			}
			if s.Secs++; s.Secs%40 == 0 || (s.Secs > 40 && s.Secs < 140) {
				s.State = "done"
				if j+1 < len(p.Stages) {
					p.Stages[j+1].State = "running"
				} else {
					p.State = "done"
					r.toast.OK(p.Name + " finished")
				}
			}
			break
		}
	}
	if changed {
		r.frame++
	}
	return changed
}

func (r *run) output() []string {
	s := r.stage()
	if s.State == "queued" {
		return nil
	}
	if lines, ok := stageLogs[s.Name]; ok {
		return lines
	}
	return []string{"$ " + s.Name, "ok"}
}

func (r *run) Body(p kit.Pen) {
	c := p.Pal()
	if r.open {
		r.outputBody(p)
		return
	}
	pipe := r.pipe()
	p.Put(0, 0, "trigger", c.Muted)
	p.Put(10, 0, pipe.Trigger, c.Text)
	done := 0
	for _, s := range pipe.Stages {
		if s.State == "done" {
			done++
		}
	}
	p.Put(0, 1, "progress", c.Muted)
	barW := min(p.W()-18, 32)
	fill := barW * done / len(pipe.Stages)
	p.Put(10, 1, strings.Repeat("█", fill), c.Text)
	p.Put(10+fill, 1, strings.Repeat("░", barW-fill), c.Muted)
	p.Put(12+barW, 1, fmt.Sprintf("%d%%", 100*done/len(pipe.Stages)), c.TextDim)

	p.Put(4, 3, "stage", c.Muted)
	p.Put(22, 3, "state", c.Muted)
	p.Put(32, 3, "  time", c.Muted)
	longest := 1
	for _, s := range pipe.Stages {
		longest = max(longest, s.Secs)
	}
	list := p.Sub(0, 4, p.W(), p.H()-4)
	cur := &r.cursors[r.which]
	from, to := cur.Window(len(pipe.Stages), list.H())
	for y, s := range pipe.Stages[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == cur.At(len(pipe.Stages)) {
			row = list.Select(y, true)
			row.Put(0, 0, "▸", p.Focus())
		}
		word, fg := kit.Word(row, s.State)
		mark, nameFG := "○", c.TextDim
		switch s.State {
		case "done":
			mark = "✓"
		case "failed":
			mark, nameFG = "✗", c.Text
		case "running":
			mark, nameFG = kit.Spinner(r.frame), c.Text
		}
		row.Put(2, 0, mark, fg)
		row.Cell(4, 0, 16, s.Name, nameFG)
		row.Cell(22, 0, 8, word, fg)
		if s.Secs > 0 {
			row.Right(32, 0, 6, span(s.Secs), c.TextDim)
			if w := min(row.W()-41, 30); w > 4 {
				row.Put(40, 0, strings.Repeat("━", max(s.Secs*w/longest, 1)), c.Muted)
			}
		}
	}
}

func (r *run) outputBody(p kit.Pen) {
	c := p.Pal()
	s := r.stage()
	word, fg := kit.Word(p, s.State)
	x := p.Bold(0, 0, word, fg)
	p.Put(x+2, 0, span(s.Secs), c.TextDim)
	p.Rule(1)
	lines := r.output()
	if len(lines) == 0 {
		shell.Empty(p.Sub(0, 2, p.W(), p.H()-2), "Nothing has run yet", "esc goes back · r on the stages runs it")
		return
	}
	r.scroll = kit.Clamp(r.scroll, 0, len(lines)-1)
	for y, line := range lines[r.scroll:] {
		p.Put(0, y+2, fmt.Sprintf("%3d", r.scroll+y+1), c.Muted)
		fg := c.TextDim
		if strings.Contains(line, "fail") || strings.Contains(line, "shadows") {
			fg = c.Rose
		}
		p.Put(5, y+2, line, fg)
	}
}
