package panestage

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

var viewParts = func() map[string]json.RawMessage {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("panestage view.json: " + err.Error())
	}
	return parts
}()

func (s *Shell) initHosts() {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	makeHost := func(part string, fn *func() declarative.Reading) *declarative.Host {
		return declarative.New(declarative.Spec{
			View: viewParts[part], Arrange: presenter.NewList,
			Stamp: func(page.Snapshot) string { return strconv.Itoa(s.seq) },
			Read: func(page.Snapshot) declarative.Reading {
				if *fn != nil {
					return (*fn)()
				}
				return declarative.Reading{}
			},
			Do: noop,
		})
	}
	s.overHost = makeHost("overview", &s.overRead)
	s.artHost = makeHost("artifacts", &s.artRead)
	s.msgHost = makeHost("message", &s.msgRead)
}

// Artifacts collects deduplicated linked records for paneRec and taskID.
func Artifacts(snap page.Snapshot, paneRec domain.Record, taskID string) []domain.Record {
	if snap == nil || paneRec.ID == "" {
		return nil
	}
	var out []domain.Record
	seen := map[domain.Ref]bool{}
	add := func(r domain.Record) {
		if r.ID == "" || seen[r.Ref()] {
			return
		}
		seen[r.Ref()] = true
		out = append(out, r)
	}
	for _, r := range snap.Artifacts(paneRec.ID, taskID) {
		add(r)
	}
	for _, kind := range []string{"document", "pr", "service"} {
		for r := range snap.Records(kind) {
			if r.StringProp("paneId") == paneRec.ID {
				add(r)
			}
		}
	}
	for r := range page.Asks(snap) {
		if r.StringProp("paneId") == paneRec.ID && domain.NeedsAnswer(r) {
			add(r)
		}
	}
	return out
}

// DrawMessage draws a centered/padded muted status message declaratively (zero DrawText).
func (s *Shell) DrawMessage(c page.Canvas, snap page.Snapshot, body render.Rect, msg string) {
	if body.W < 4 || body.H < 2 {
		return
	}
	s.msgRead = func() declarative.Reading {
		return declarative.Reading{Values: func() []value.Field { return []value.Field{declarative.Text("msg", msg)} }}
	}
	s.seq++
	s.msgHost.Refresh(snap)
	sub := c
	sub.Area = body
	s.msgHost.Draw(sub, snap)
	s.msgRead = nil
}

// DrawArtifacts renders the declarative artifacts list inside body.
func (s *Shell) DrawArtifacts(c page.Canvas, snap page.Snapshot, recs []domain.Record, body render.Rect, focused bool) {
	if body.W < 8 || body.H < 3 {
		return
	}
	if len(recs) > 0 {
		s.artIdx = max(0, min(s.artIdx, len(recs)-1))
	} else {
		s.artIdx = 0
	}
	s.artRead = func() declarative.Reading {
		out := declarative.Reading{Values: func() []value.Field {
			return []value.Field{declarative.Text("count", strconv.Itoa(len(recs)))}
		}}
		if len(recs) == 0 {
			out.Lines = []declarative.Line{{Key: "empty", Values: func() []value.Field {
				return []value.Field{declarative.Flag("isEmpty", true)}
			}}}
			return out
		}
		now := snap.Now()
		for i, rec := range recs {
			i, rec := i, rec
			icon, tone := snap.Style(rec.Kind)
			out.Lines = append(out.Lines, declarative.Line{
				Key: rec.Ref().String(), Record: rec,
				Values: func() []value.Field {
					return []value.Field{
						declarative.Flag("isEmpty", false),
						declarative.Flag("sel", focused && i == s.artIdx),
						declarative.Toned("icon", cmp.Or(icon, "·"), cmp.Or(tone, "dim")),
						declarative.Text("kindLabel", strings.ToUpper(rec.Kind)),
						declarative.Text("title", cmp.Or(rec.Title(), rec.ID)),
						declarative.Text("status", strings.ReplaceAll(rec.StringProp("status"), "_", " ")),
						declarative.Text("age", fmt.Sprintf("%4s", domain.AgeSince(rec.UpdatedAt, now))),
					}
				},
			})
		}
		return out
	}
	s.seq++
	s.artHost.Refresh(snap)
	if len(recs) > 0 {
		s.artHost.Focus(recs[s.artIdx].Ref().String())
	}
	sub := c
	sub.Area = body
	sub.Live = c.Live && focused
	s.artHost.Draw(sub, snap)
	s.artRead = nil
}

// DrawOverview renders a declarative pane summary + recent turns/output inside body.
func (s *Shell) DrawOverview(c page.Canvas, snap page.Snapshot, paneRec domain.Record, taskID string, body render.Rect, focused bool) {
	if body.W < 8 || body.H < 3 {
		return
	}
	type rowSpec struct{ kind, text string }
	var rows []rowSpec
	if paneRec.ID == "" {
		rows = append(rows, rowSpec{"muted", "Select a pane from the left rail, or press s to spawn a new pane."})
	} else {
		rows = append(rows, rowSpec{"head", "WORKING ON"})
		if taskID != "" {
			rows = append(rows, rowSpec{"meta", "Task: " + cmp.Or(snap.TaskTitle(taskID), taskID)})
		}
		if lid := strings.TrimSpace(paneRec.StringProp("laneId")); lid != "" {
			label := lid
			if lr, ok := snap.Record(domain.Ref{Kind: "lane", ID: lid}); ok && lr.Title() != "" {
				label = lr.Title()
			}
			rows = append(rows, rowSpec{"meta", "Lane: " + label})
		}
		if cwd := strings.TrimSpace(paneRec.StringProp("cwd")); cwd != "" {
			rows = append(rows, rowSpec{"muted", "Dir:  " + cwd})
		}
		var turns []domain.Record
		for tr := range snap.Records("turn") {
			if tr.StringProp("paneId") == paneRec.ID {
				turns = append(turns, tr)
			}
		}
		slices.SortStableFunc(turns, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
		rows = append(rows, rowSpec{"muted", ""}, rowSpec{"head", fmt.Sprintf("RECENT TURNS (%d)", len(turns))})
		if len(turns) == 0 {
			recent := snap.RecentLines(paneRec.ID, 20)
			if len(recent) == 0 {
				msg := "No turns recorded yet."
				if slices.Contains(s.tabIDs, "live") {
					msg = "No turns recorded yet. Switch to ● Live to interact."
				}
				rows = append(rows, rowSpec{"muted", msg})
			} else {
				for _, ln := range recent {
					rows = append(rows, rowSpec{"body", ln})
				}
			}
		} else {
			for i := range min(len(turns), 12) {
				tr := turns[i]
				if p := strings.TrimSpace(tr.StringProp("prompt")); p != "" {
					rows = append(rows, rowSpec{"prompt", "› " + firstLine(p)})
				}
				if r := strings.TrimSpace(cmp.Or(tr.StringProp("summary"), tr.StringProp("response"))); r != "" {
					for j, ln := range strings.Split(r, "\n") {
						if j >= 4 {
							break
						}
						rows = append(rows, rowSpec{"body", "  " + ln})
					}
				}
				rows = append(rows, rowSpec{"muted", ""})
			}
		}
	}
	if s.overScroll >= len(rows) {
		s.overScroll = max(0, len(rows)-1)
	}
	visible := rows[s.overScroll:]
	s.overRead = func() declarative.Reading {
		var out declarative.Reading
		for i, rw := range visible {
			i, rw := i, rw
			out.Lines = append(out.Lines, declarative.Line{
				Key: strconv.Itoa(i),
				Values: func() []value.Field {
					return []value.Field{
						declarative.Flag("isHead", rw.kind == "head"),
						declarative.Flag("isMeta", rw.kind == "meta"),
						declarative.Flag("isPrompt", rw.kind == "prompt"),
						declarative.Flag("isBody", rw.kind == "body"),
						declarative.Flag("isMuted", rw.kind == "muted"),
						declarative.Text("text", rw.text),
					}
				},
			})
		}
		return out
	}
	s.seq++
	s.overHost.Refresh(snap)
	sub := c
	sub.Area = body
	sub.Live = c.Live && focused
	s.overHost.Draw(sub, snap)
	s.overRead = nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
