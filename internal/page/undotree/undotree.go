// Package undotree implements the Compare-style horizontal branching Undo Tree page.
package undotree

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

const (
	minW, minH = 56, 16
)

// Page holds the strictly encapsulated state for the horizontal Compare-style Undo tree page.
type Page struct {
	host      *declarative.Host
	drawArea  render.Rect
	drawLive  bool
	filter    int
	mirrored  bool
	tree      domain.UndoTreeSnapshot
	idx       undoIndex
	walk      *branches.Walker
	builtKey  string
	lastW     int
	lastH     int
	scrolloff int
	noFold    bool
}

// Spec registers the Undo tree page. Keys that a focused noun, a chord prefix, or shell word-jumps
// also claim stay here; the graph motions and other keys are in minor.page.undo_tree.
func Spec() page.Spec {
	var keys []page.Key
	for _, k := range []struct {
		name, cmd string
		n         int
	}{
		{"w", "next large", 0},
		{"space", "pin", 0}, {"z", "fold", 0}, {"Z", "all", 0},
		{"x", "undo_node", 0}, {"a", "redo_node", 0}, {"o", "open_record", 0},
		{"f", "filter", 1}, {"F", "filter", -1},
	} {
		keys = append(keys, page.Key{Name: k.name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: k.cmd, N: k.n}})
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.View, "filter")),
		Keys:   keys,
	}
}

func newPage() *Page {
	p := &Page{filter: filterAll, scrolloff: 3, noFold: true}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList, MinW: minW, MinH: minH,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"workspace": p.drawWorkspace},
	})
	return p
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if s != nil {
		p.syncGraph(s)
	}
	return p.host.Do(in, s)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.drawArea, p.drawLive = c.Area, c.Live
	p.lastW, p.lastH = c.Area.W, c.Area.H
	if s != nil {
		p.syncGraph(s)
	}
	p.resizeWalker(c.Area)
	p.host.Draw(c, s)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	if s != nil {
		p.syncGraph(s)
	}
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "⎇ Undo tree", Color: "violet"}
	f.ModeFor = "*"
	f.Extra = map[string]string{"filter": filterKeys[p.filter], "graph": "true"}
	f.Guards = map[string]string{"graph": "true"}
	if node, isRoot, ok := p.focusedNode(); ok {
		if !isRoot {
			f.Extra["nodeId"] = node.ID
			if !node.Ref.IsZero() && s != nil {
				if rec, found := s.Record(node.Ref); found {
					f.Focused, f.HasFocused = rec, true
				}
			}
		}
		if p.walk != nil {
			f.SetAcross(p.walk.Line())
		}
	}
	return f
}

func (p *Page) syncGraph(s page.Snapshot) {
	tree := page.UndoTreeOf(s)
	noFold := s == nil || !s.Flag("ui.timeline_fold", false)
	if noFold != p.noFold {
		p.noFold = noFold
		p.builtKey = ""
	}
	query := strings.TrimSpace(s.Search())
	mode := searchbox.Mode(s, "*")
	key := buildSyncKey(tree, p.filter, query, mode.ID)
	if key == p.builtKey && (p.walk != nil || len(tree.Nodes) == 0) {
		return
	}
	p.tree = tree
	p.builtKey = key
	prevHash := p.focusedHash()
	p.idx = buildUndoGraphSearch(tree, p.filter, domain.CompileFilterMode(mode, query), query)
	graph := p.idx.commits()
	if graph == nil {
		p.walk = nil
		return
	}
	opts := branches.Options{
		Folder: "now", Lines: 12, NewestLeft: p.mirrored,
		NoFold: p.noFold, Scrolloff: p.scrolloff, HasScrolloff: true,
	}
	if p.walk == nil {
		p.walk = branches.NewWalker(graph, opts)
	} else {
		p.walk.SetOptions(opts)
		p.walk.SetGraph(graph)
	}
	if prevHash != "" {
		if at := graph.Find(prevHash); at != domain.NoCommit {
			p.walk.GoTo(at)
		}
	} else if cur := graph.Find(p.idx.current()); cur != domain.NoCommit {
		p.walk.GoTo(cur)
	}
	if p.lastW > 0 && p.lastH > 0 {
		p.resizeWalker(render.Rect{W: p.lastW, H: p.lastH})
	}
}

func buildSyncKey(tree domain.UndoTreeSnapshot, filter int, query, modeID string) string {
	lastID := ""
	if n := len(tree.Nodes); n > 0 {
		lastID = tree.Nodes[n-1].ID
	}
	return tree.CurrentID + "|" + lastID + "|" + strconv.Itoa(filter) + "|" + strconv.Itoa(tree.Total) + "|" + strconv.Itoa(len(tree.Nodes)) + "|" + strconv.FormatBool(tree.Loading) + "|" + modeID + "|" + query
}

func (p *Page) resizeWalker(r render.Rect) {
	if p.walk == nil || r.W < minW || r.H < minH {
		return
	}
	w := r.W - 4
	namesW := branches.NamesWidth(p.walk, w)
	treeH := max(5, (r.H-5)*55/100)
	p.walk.Resize(max(20, w-namesW-3), max(3, treeH-1))
}

func (p *Page) focusedHash() string {
	if p.walk == nil || p.idx.commits() == nil {
		return ""
	}
	return p.walk.Commit(p.walk.Cursor()).Hash
}

func (p *Page) focusedNode() (node domain.UndoNode, isRoot bool, ok bool) {
	hash := p.focusedHash()
	if hash == "" {
		return domain.UndoNode{}, false, false
	}
	if hash == rootCommitHash {
		return domain.UndoNode{ID: "", Summary: "Origin (initial state)"}, true, true
	}
	n, found := p.idx.node(hash)
	return n, false, found
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
		if p.walk != nil {
			p.walk.SetScrolloff(in.Scrolloff)
		}
		p.resizeWalker(render.Rect{W: in.W, H: in.H})
		return nil, true
	case page.Click:
		return p.click(in, s), true
	case page.Command:
		return p.command(in, s), true
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Action + ": " + in.Err.Error(), IsErr: true}}, true
		}
		p.builtKey = ""
		if s != nil {
			p.syncGraph(s)
		}
		return nil, true
	}
	return nil, false
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "dot":
		if p.walk != nil {
			p.walk.GoTo(in.Index)
			if in.Double {
				p.walk.Pin()
			}
		}
	case "filter":
		if idx := slices.Index(filterKeys[:], strings.ToLower(in.ID)); idx >= 0 {
			p.filter = idx
			p.builtKey = ""
			p.syncGraph(s)
		}
	case "action":
		return p.command(page.Command{Name: in.ID}, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "filter":
		p.filter = ((p.filter+cmp.Or(in.N, 1))%filterCount + filterCount) % filterCount
		p.builtKey = ""
		p.syncGraph(s)
		return nil
	case "walk":
		if node, isRoot, ok := p.focusedNode(); ok {
			target := node.ID
			if isRoot || target == "" {
				target = "root"
			}
			return []page.Effect{page.Run{Action: "record.undo_goto", Args: map[string]any{"nodeId": target}}}
		}
	case "undo_node":
		node, isRoot, ok := p.focusedNode()
		if !ok || isRoot {
			return []page.Effect{page.Status{Text: "Select a change node to undo individually"}}
		}
		return []page.Effect{page.Run{Action: "record.undo_node", Args: map[string]any{"nodeId": node.ID}}}
	case "redo_node":
		node, isRoot, ok := p.focusedNode()
		if !ok || isRoot {
			return []page.Effect{page.Status{Text: "Select a change node to re-apply individually"}}
		}
		return []page.Effect{page.Run{Action: "record.redo_node", Args: map[string]any{"nodeId": node.ID}}}
	case "prune":
		return []page.Effect{page.Ask{Action: "undo.prune"}}
	case "clear":
		return []page.Effect{page.Bound{Action: "undo.clear"}}
	case "step_undo":
		return []page.Effect{page.Run{Action: "record.undo"}}
	case "undo_other":
		return []page.Effect{page.Run{Action: "record.undo_other"}}
	case "step_redo":
		return []page.Effect{page.Run{Action: "record.redo"}}
	case "open_record":
		node, isRoot, ok := p.focusedNode()
		if !ok || isRoot || node.Ref.IsZero() {
			return []page.Effect{page.Status{Text: "No affected record on this node"}}
		}
		return []page.Effect{page.Open{Ref: node.Ref}}
	}

	if p.walk == nil {
		if in.Name == "left" {
			return []page.Effect{page.FocusNav{}}
		}
		return nil
	}
	step := max(1, in.N)
	switch in.Name {
	case "right":
		p.walk.Side(step)
	case "left":
		before := p.walk.Cursor()
		p.walk.Side(-step)
		sx, _ := p.walk.Scroll()
		if p.walk.Cursor() == before && sx == 0 {
			return []page.Effect{page.FocusNav{}}
		}
	case "down":
		p.walk.Down(step)
	case "up":
		p.walk.Down(-step)
	case "next large":
		p.walk.Jump(step)
	case "last large":
		p.walk.Jump(-step)
	case "first":
		p.walk.End(-1)
	case "last":
		p.walk.End(1)
	case "screen right":
		p.walk.Page(1)
	case "screen left":
		p.walk.Page(-1)
	case "half right":
		p.walk.Page(0.5)
	case "half left":
		p.walk.Page(-0.5)
	case "pin":
		p.walk.Pin()
	case "other pin":
		p.walk.OtherPin()
	case "flip":
		p.walk.Flip()
		p.mirrored = p.walk.Mirrored()
	case "fold":
		p.walk.Fold()
	case "all":
		p.walk.All()
	}
	return nil
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s,
		value.Field{Name: "filter", Value: value.TextOf(filterKeys[p.filter])},
		value.Field{Name: "mirrored", Value: value.BoolOf(p.mirrored)},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Filter   string `json:"filter"`
		Mirrored bool   `json:"mirrored"`
	}
	if page.ReadKept(raw, &k) {
		key := strings.ToLower(k.Filter)
		if key == "manual" {
			key = "user"
		}
		if idx := slices.Index(filterKeys[:], key); idx >= 0 {
			p.filter = idx
		}
		p.mirrored = k.Mirrored
	}
	p.host.Resume(raw, s)
}
