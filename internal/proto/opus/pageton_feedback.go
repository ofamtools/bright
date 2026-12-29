package opus

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

const (
	importReady = iota
	importCounting
	importRunning
	importWaiting
	importDone
	importStopped
)

const importTotal = 248

// importer walks one long job through every state a person can meet.
type importer struct {
	phase   int
	done    int
	left    int // steps until the next retry, or until counting ends
	dropped bool
	skipped []string
	more    bool
	frame   int
	spent   int
	clock   clock
}

func newImporter() proto.Component {
	return newComponent(proto.KindFeedback, "Import from GitHub",
		"One job through all its states: ready, counting, importing, connection lost with a countdown, and a summary. Enter starts it.",
		&importer{done: 104, phase: importRunning, spent: 100, skipped: []string{"#61 has no title"}})
}

func (m *importer) hints() []proto.Hint {
	switch m.phase {
	case importReady:
		return keys("enter", "start")
	case importCounting, importRunning:
		return keys("s", "stop", "d", "drop the connection")
	case importWaiting:
		return keys("r", "retry now", "s", "stop")
	case importStopped:
		return keys("enter", "continue", "n", "start again")
	}
	if m.more {
		return keys("v", "hide skipped", "n", "start again", "esc", "back")
	}
	return keys("v", "show skipped", "n", "start again")
}

func (m *importer) handle(k keymap.Key) bool {
	running := m.phase == importRunning || m.phase == importCounting
	switch {
	case k.Name == "esc" && m.more:
		m.more = false
	case k.Name == "enter" && m.phase == importReady:
		m.phase, m.left = importCounting, 20
	case k.Name == "enter" && m.phase == importStopped:
		m.phase = importRunning
	case k.Name == "s" && (running || m.phase == importWaiting):
		m.phase = importStopped
	case k.Name == "d" && running:
		m.lose()
	case k.Name == "r" && m.phase == importWaiting:
		m.phase = importRunning
	case k.Name == "v" && m.phase == importDone:
		m.more = !m.more
	case k.Name == "n" && (m.phase == importDone || m.phase == importStopped):
		m.phase, m.done, m.spent = importReady, 0, 0
		m.skipped, m.dropped, m.more = nil, false, false
	default:
		return false
	}
	return true
}

func (m *importer) lose() { m.phase, m.left, m.dropped = importWaiting, 62, true }

func (m *importer) tick(now time.Time) bool {
	n := m.clock.steps(now, 80*time.Millisecond)
	if n == 0 || m.phase == importReady || m.phase == importDone || m.phase == importStopped {
		return false
	}
	m.frame += n
	m.spent += n
	switch m.phase {
	case importCounting, importWaiting:
		if m.left = max(m.left-n, 0); m.left == 0 {
			m.phase = importRunning
		}
	case importRunning:
		before := m.done
		m.done = min(m.done+n, importTotal)
		for i, at := range []int{41, 133, 207} {
			if before < at && m.done >= at {
				m.skipped = append(m.skipped, []string{"#61 has no title", "#154 was moved to another repository", "#229 is locked"}[i])
			}
		}
		if m.done >= 160 && !m.dropped {
			m.lose()
		}
		if m.done == importTotal {
			m.phase = importDone
		}
	}
	return true
}

func (m *importer) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	secs := m.spent * 80 / 1000
	state := []span{tx("○ ", p.Muted), tx("Ready", p.TextDim)}
	switch m.phase {
	case importCounting, importRunning:
		state = []span{tx(spinner(m.frame)+" ", p.Blue), tx(fmt.Sprintf("Working, %ds", secs), p.TextDim)}
	case importWaiting:
		state = []span{tx("! ", p.Amber), tx("Offline", p.Text)}
	case importDone:
		state = []span{tx("✓ ", p.Emerald), tx("Finished", p.Text)}
	case importStopped:
		state = []span{tx("■ ", p.TextDim), tx("Stopped", p.Text)}
	}
	body := screenFrame(c, []span{tx("Settings", p.TextDim), tx("  ›  ", p.Muted), bo("Import from GitHub", p.Text)}, "unixsuperhero/bright", state, nil, m.hints(), p)
	w := min(body.w(), 76)
	page := body.sub((body.w()-w)/2, 0, w, body.h())
	if m.phase == importReady {
		blank(page, "Bring your GitHub issues into bright", "Each open issue becomes a task. Press Enter to count them.", p)
		return
	}
	if page.h() > 22 {
		page = page.sub(0, 2, w, page.h()-2)
	}
	m.drawHead(page, secs, p)
	list := page.sub(0, 7, w, page.h()-7)
	if m.phase == importDone {
		m.drawSummary(list, p)
		return
	}
	m.drawLatest(list, p)
}

func (m *importer) drawHead(c canvas, secs int, p render.Palette) {
	big, note := "Importing issues", fmt.Sprintf("about %d seconds left", (importTotal-m.done)*80/1000+1)
	fg := p.Blue
	switch m.phase {
	case importCounting:
		big, note = "Counting issues", "GitHub sends 100 at a time"
	case importWaiting:
		big = "The connection was lost"
		note = fmt.Sprintf("Trying again in %d seconds. Nothing already imported is lost.", m.left*80/1000+1)
		fg = p.Amber
	case importStopped:
		big, note = "Stopped", fmt.Sprintf("The first %d issues are in bright. Enter continues from there.", m.done)
		fg = p.Muted
	case importDone:
		big, note = fmt.Sprintf("%d tasks are ready", importTotal-len(m.skipped)), fmt.Sprintf("It took %d seconds.", secs)
		fg = p.Emerald
	}
	c.bold(0, 0, big, p.Text)
	c.put(0, 1, c.w(), note, p.TextDim, 0)
	if m.phase == importCounting {
		x := m.frame % max(c.w()-12, 1)
		c.wash(0, 3, c.w(), 1, p.SurfaceHi)
		c.wash(x, 3, 12, 1, mix(p.SurfaceHi, p.Blue, 70))
		return
	}
	frac := float64(m.done) / importTotal
	c.meter(0, 3, c.w(), frac, fg, p.SurfaceHi)
	c.spans(0, 4, c.w(), bo(fmt.Sprintf("%.0f%%", frac*100), p.Text), tx(fmt.Sprintf("   %d of %d", m.done, importTotal), p.TextDim))
	if n := len(m.skipped); n > 0 {
		c.right(c.w(), 4, tx(fmt.Sprintf("! %d skipped", n), p.Amber))
	}
}

func issueTitle(i int) string {
	return []string{"Pane title is cut in half", "Hook runs twice after a retry", "Scheduler skips a missed run", "Paste into a stopped pane", "Show the branch in the header", "Socket stays after a crash", "Search ignores accents", "Costs round to zero"}[i*5%8]
}

// drawLatest shows the newest issues, with outlines for those still to come.
func (m *importer) drawLatest(c canvas, p render.Palette) {
	c.text(0, 0, "ISSUE", p.Muted)
	c.right(c.w(), 0, tx("STATE", p.Muted))
	rows := min(c.h()-1, 14)
	ghost := mix(p.SurfaceHi, p.Muted, 45)
	for y := range rows {
		i := m.done - y + 2
		row := c.sub(0, 1+y, c.w(), 1)
		switch {
		case m.phase == importCounting || i > m.done:
			if i > importTotal {
				continue
			}
			row.text(0, 0, "░░░░", ghost)
			row.text(7, 0, "░░░░░░░░░░░░░░░░░░░░░░░░░░", ghost)
			row.right(row.w(), 0, tx("░░░░░░░░", ghost))
		case i > 0:
			row.put(0, 0, 6, fmt.Sprintf("#%d", i+20), p.Muted, 0)
			row.put(7, 0, row.w()-20, issueTitle(i), p.TextDim, 0)
			if i == 41 || i == 133 || i == 207 {
				row.right(row.w(), 0, tx("! skipped", p.Amber))
			} else {
				row.right(row.w(), 0, tx("✓ ", p.Emerald), tx("imported", p.Muted))
			}
		}
	}
}

func (m *importer) drawSummary(c canvas, p render.Palette) {
	c.spans(0, 0, c.w(), tx("✓ ", p.Emerald), tx(fmt.Sprintf("%d issues became tasks", importTotal-len(m.skipped)), p.TextDim))
	c.spans(0, 1, c.w(), tx("✓ ", p.Emerald), tx("31 labels were matched", p.TextDim))
	c.spans(0, 2, c.w(), tx("! ", p.Amber), tx(fmt.Sprintf("%d issues were skipped", len(m.skipped)), p.Text))
	if !m.more {
		return
	}
	for i, s := range m.skipped {
		c.text(4, 3+i, s, p.TextDim)
	}
	c.text(4, 4+len(m.skipped), "Fix them on GitHub, then start again; the others are not copied twice.", p.Muted)
}
