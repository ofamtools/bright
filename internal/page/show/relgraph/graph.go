// Package relgraph implements the generic Show page's interactive traversable
// relationship pill/dot graph card with keyboard traversal and Inspector preview.
package relgraph

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// SettingShowRelGraph controls whether generic Show renders the interactive traversable
// relationship pill/dot graph card (default true).
const SettingShowRelGraph = "ui.show_rel_graph"

const (
	ModePills = "pills"
	ModeDots  = "dots"

	ScopeAll    = "all"
	ScopeDirect = "direct"
	ScopeTwoHop = "2hop"
)

// Node is one neighbor rendered in the traversable relationship pill/dot graph.
type Node struct {
	record                        domain.Record
	icon, kindLabel, color, label string
	edge, direction, viaLabel     string
	hop                           int
}

func (n Node) Record() domain.Record { return n.record }
func (n Node) Icon() string          { return n.icon }
func (n Node) KindLabel() string     { return n.kindLabel }
func (n Node) Color() string         { return n.color }
func (n Node) Label() string         { return n.label }
func (n Node) Edge() string          { return n.edge }
func (n Node) Direction() string     { return n.direction }
func (n Node) Hop() int              { return n.hop }
func (n Node) ViaLabel() string      { return n.viaLabel }

// PillText formats a node as "(ICON NOUN_NAME) Label".
func (n Node) PillText() string {
	return "(" + strings.TrimSpace(n.icon+" "+n.kindLabel) + ") " + n.label
}

// Panel holds cached relationship graph nodes, mode/scope filters, and 2D focus cursor.
type Panel struct {
	allNodes      []Node
	directCount   int
	indirectCount int
	mode          string
	scope         string
	focused       bool
	nodeIdx       int
	enabled       bool
	lastWidth     int
}

func (p *Panel) ensureDefaults() {
	if p.mode == "" {
		p.mode = ModePills
	}
	if p.scope == "" {
		p.scope = ScopeAll
	}
}

func (p *Panel) Reset()               { p.focused, p.nodeIdx, p.scope = false, 0, ScopeAll }
func (p *Panel) Leave()               { p.focused = false }
func (p *Panel) Has() bool            { return p.enabled && len(p.allNodes) > 0 }
func (p *Panel) Active() bool         { return p.focused && len(p.visibleNodes()) > 0 }
func (p *Panel) Mode() string         { p.ensureDefaults(); return p.mode }
func (p *Panel) Scope() string        { p.ensureDefaults(); return p.scope }
func (p *Panel) VisibleNodes() []Node { return append([]Node(nil), p.visibleNodes()...) }

// Refresh rebuilds cached neighbor nodes from g without touching Snapshot during Draw.
func (p *Panel) Refresh(g page.Graph, byKind map[string]domain.NounSchema, styleOf func(string) (string, string), enabled bool) {
	p.ensureDefaults()
	p.enabled, p.allNodes, p.directCount, p.indirectCount = enabled, nil, 0, 0
	if !enabled {
		p.focused, p.nodeIdx = false, 0
		return
	}
	seen := map[domain.Ref]bool{g.Root.Ref(): true}
	add := func(neighbors []page.Neighbor, hop int) {
		for _, nb := range neighbors {
			ref := nb.Record.Ref()
			if ref.Kind == "" || ref.ID == "" || seen[ref] {
				continue
			}
			seen[ref] = true
			icon, color := "◆", "cyan"
			if styleOf != nil {
				i, c := styleOf(ref.Kind)
				icon, color = cmp.Or(strings.TrimSpace(i), icon), cmp.Or(strings.TrimSpace(c), color)
			}
			p.allNodes = append(p.allNodes, Node{
				record: nb.Record, icon: icon, kindLabel: humanKindLabel(ref.Kind, byKind[ref.Kind]),
				color: color, label: cmp.Or(strings.TrimSpace(nb.Record.Title()), ref.ID),
				edge: strings.TrimSpace(nb.Edge), direction: strings.TrimSpace(nb.Direction),
				hop: hop, viaLabel: strings.TrimSpace(nb.ViaLabel),
			})
			if hop == 1 {
				p.directCount++
			} else {
				p.indirectCount++
			}
		}
	}
	add(g.Direct, 1)
	add(g.Indirect, 2)
	p.clamp()
}

func (p *Panel) clamp() {
	vis := p.visibleNodes()
	if len(vis) == 0 {
		p.focused, p.nodeIdx = false, 0
		return
	}
	p.nodeIdx = max(0, min(p.nodeIdx, len(vis)-1))
}

func (p *Panel) visibleNodes() []Node {
	if !p.enabled || len(p.allNodes) == 0 {
		return nil
	}
	switch p.scope {
	case ScopeDirect:
		out := make([]Node, 0, p.directCount)
		for _, n := range p.allNodes {
			if n.Hop() == 1 {
				out = append(out, n)
			}
		}
		return out
	case ScopeTwoHop:
		out := make([]Node, 0, p.indirectCount)
		for _, n := range p.allNodes {
			if n.Hop() == 2 {
				out = append(out, n)
			}
		}
		return out
	default:
		return p.allNodes
	}
}

func (p *Panel) Enter() bool {
	if len(p.visibleNodes()) == 0 {
		return false
	}
	p.focused = true
	p.clamp()
	return true
}

func (p *Panel) ToggleMode() string {
	p.ensureDefaults()
	if p.mode == ModeDots {
		p.mode = ModePills
	} else {
		p.mode = ModeDots
	}
	return p.mode
}

func (p *Panel) SetScope(scope string) {
	switch scope {
	case ScopeAll, ScopeDirect, ScopeTwoHop:
		p.scope = scope
	default:
		p.scope = ScopeAll
	}
	p.nodeIdx = 0
	p.clamp()
}

func (p *Panel) SelectNode(i int) bool {
	vis := p.visibleNodes()
	if i < 0 || i >= len(vis) {
		return false
	}
	p.focused, p.nodeIdx = true, i
	return true
}

func (p *Panel) FocusedNode() (Node, bool) {
	vis := p.visibleNodes()
	if !p.Active() || p.nodeIdx < 0 || p.nodeIdx >= len(vis) {
		return Node{}, false
	}
	return vis[p.nodeIdx], true
}

func (p *Panel) StepHoriz(step int) bool {
	vis := p.visibleNodes()
	if !p.Active() || len(vis) == 0 || step == 0 {
		return false
	}
	n := len(vis)
	p.nodeIdx = ((p.nodeIdx+step)%n + n) % n
	return true
}

// StepVert steps j/k vertically across wrapped rows; crossed is -1 (past top), +1 (past bottom), or 0.
func (p *Panel) StepVert(delta int) (handled bool, crossed int) {
	if !p.Active() || delta == 0 {
		return false, 0
	}
	vis := p.visibleNodes()
	starts, lens := p.layoutRows(vis, max(40, p.lastWidth))
	row, col := 0, 0
	for r, start := range starts {
		if p.nodeIdx >= start && p.nodeIdx < start+lens[r] {
			row, col = r, p.nodeIdx-start
			break
		}
	}
	target := row + delta
	if target < 0 {
		p.focused = false
		return true, -1
	}
	if target >= len(starts) {
		p.focused = false
		return true, 1
	}
	p.nodeIdx = starts[target] + min(col, lens[target]-1)
	return true, 0
}

// ApplyFacts exposes graph state and sets Focused to the active neighbor for live Inspector preview.
func (p *Panel) ApplyFacts(f *page.Facts) bool {
	if p.Has() {
		f.Extra["hasRelGraph"] = "true"
		f.Extra["relGraphMode"] = p.Mode()
	}
	node, ok := p.FocusedNode()
	if !ok {
		return false
	}
	f.Extra["inRelGraph"], f.Extra["hubFocus"] = "true", "true"
	f.Extra["relEdge"], f.Extra["relDirection"] = node.Edge(), node.Direction()
	f.SetAcross(p.nodeIdx)
	f.Focused, f.HasFocused = node.Record(), true
	delete(f.Extra, "property")
	return true
}

func humanKindLabel(kind string, sc domain.NounSchema) string {
	if kind == "" {
		return "Item"
	}
	if kind == "pr" {
		return "PR"
	}
	if sc.Kind != "" && sc.Plural != "" {
		s := strings.ReplaceAll(kind, "_", " ")
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return domain.HumanKind(kind)
}
