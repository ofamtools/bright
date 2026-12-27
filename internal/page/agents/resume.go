package agents

import (
	"encoding/json"
	"maps"

	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Task      string            `json:"task,omitempty"`
	Pane      string            `json:"pane,omitempty"`
	At        int               `json:"at,omitempty"`
	Artifact  list.Kept         `json:"artifact"`
	Sidebar   bool              `json:"sidebar,omitempty"`
	Zoomed    bool              `json:"zoomed,omitempty"`
	Stages    map[string]string `json:"stages,omitempty"`
	Order     map[string]int    `json:"order,omitempty"`
	NoiseFree map[string]bool   `json:"noiseFree,omitempty"`
	NoiseAt   map[string]int    `json:"noiseAt,omitempty"`
	Dock      int               `json:"dock,omitempty"`
	DockFocus bool              `json:"dockFocus,omitempty"`
	DockAt    int               `json:"dockAt,omitempty"`
}

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{
		Task: p.task, Pane: p.back, At: p.pane, Sidebar: p.sidebar, Zoomed: p.zoomed,
		Stages: p.pinnedStages, Order: p.paneOrder, NoiseFree: p.noiseFree, NoiseAt: p.noiseFreeScroll,
		Dock: p.sideDockOverride, DockFocus: p.sideDockFocus, DockAt: p.sideDockIdx,
		Artifact: list.Kept{At: p.artifact, Top: p.artifacts.Top()},
	}
	if panes := p.workspacePanes(s); len(panes) > 0 && !p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		on := panes[clamp(p.pane, len(panes))]
		k.Pane = on.Record.ID
		if arts := p.paneArtifacts(on, s); len(arts) > 0 {
			k.Artifact.ID = arts[clamp(p.artifact, len(arts))].Ref().String()
		}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.task, p.pane, p.sidebar, p.zoomed = k.Task, max(0, k.At), k.Sidebar, k.Zoomed
	maps.Copy(p.pinnedStages, k.Stages)
	maps.Copy(p.paneOrder, k.Order)
	maps.Copy(p.noiseFree, k.NoiseFree)
	maps.Copy(p.noiseFreeScroll, k.NoiseAt)
	p.sideDockOverride, p.sideDockFocus, p.sideDockIdx = max(-1, min(k.Dock, 1)), k.DockFocus, max(0, k.DockAt)
	p.artifact = max(0, k.Artifact.At)
	p.back, p.stay = k.Pane, k.Pane
	p.goBack(s)
	if panes := p.workspacePanes(s); k.Pane != "" && p.back == "" && len(panes) > 0 {
		arts := p.paneArtifacts(panes[clamp(p.pane, len(panes))], s)
		p.artifacts.Return(k.Artifact, len(arts), func(i int) string { return arts[i].Ref().String() })
		p.artifact = p.artifacts.At(len(arts))
	}
}

// goBack selects the pane that was selected before an update. The list of panes can be empty
// for a moment then, so the page tries until it has one.
func (p *Page) goBack(s page.Snapshot) {
	if p.back == "" {
		return
	}
	panes := p.workspacePanes(s)
	for i, pane := range panes {
		if pane.Record.ID == p.back {
			p.pane = i
		}
	}
	if len(panes) > 0 {
		p.back = ""
	}
}
