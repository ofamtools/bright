package checklists

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	doneDividerLines     = 3 // 1 blank row above + 1 standout divider row + 1 blank row below
	doneDividerRowOffset = 2 // divider sits on the middle row (spans[splitIdx].start - 2)
)

// Fold collapses or expands a checklist item's subtree (toggle, collapse, expand, collapse_all, expand_all).
func Fold(state, itemID string) page.Intent {
	if state == "" {
		state = "toggle"
	}
	return page.Command{Name: "fold:" + state, Arg: itemID}
}

func checklistsFoldingEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_tree_folding", true) && strings.TrimSpace(s.Search()) == ""
}

func checklistsDoneBottomEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_done_bottom", true)
}

func checklistsKeepSpacersEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_keep_spacers", true)
}

// isBlankSpacerItem reports whether it is an intentionally empty blank spacer row.
func isBlankSpacerItem(it domain.Record) bool {
	return strings.TrimSpace(it.StringProp("title")) == "" && strings.TrimSpace(it.StringProp("body")) == ""
}

// itemFoldView is a cycle-safe projection of a checklist's items with collapsed subtrees hidden
// and optional bottom Done-section partitioning (mirroring internal/page/tasks/fold.go).
type itemFoldView struct {
	parentOf       map[string]string
	childrenOf     map[string][]string
	descendants    map[string]int
	hasAnyChildren bool
	visible        []domain.Record
	doneSplitIdx   int
	doneRootCount  int
}

func buildItemFoldView(base []domain.Record, isCollapsed func(string) bool, enabled bool) itemFoldView {
	fv := itemFoldView{
		parentOf:     make(map[string]string, len(base)),
		childrenOf:   map[string][]string{},
		descendants:  map[string]int{},
		doneSplitIdx: -1,
	}
	if len(base) == 0 {
		return fv
	}

	present := make(map[string]bool, len(base))
	for _, it := range base {
		present[it.ID] = true
	}
	for _, it := range base {
		pid := strings.TrimSpace(it.StringProp("parentId"))
		if pid == "" || pid == it.ID || !present[pid] {
			continue
		}
		fv.parentOf[it.ID] = pid
	}

	// Break any parent cycles before computing children and descendant counts.
	state := make(map[string]uint8, len(base))
	for _, it := range base {
		if state[it.ID] != 0 {
			continue
		}
		var path []string
		cur := it.ID
		for cur != "" && state[cur] == 0 {
			path = append(path, cur)
			state[cur] = 1
			cur = fv.parentOf[cur]
		}
		if cur != "" && state[cur] == 1 {
			delete(fv.parentOf, cur)
		}
		for _, id := range path {
			state[id] = 2
		}
	}

	for _, it := range base {
		if pid := fv.parentOf[it.ID]; pid != "" {
			fv.childrenOf[pid] = append(fv.childrenOf[pid], it.ID)
		}
	}
	fv.hasAnyChildren = len(fv.childrenOf) > 0

	var countDesc func(id string) int
	countDesc = func(id string) int {
		if n, ok := fv.descendants[id]; ok {
			return n
		}
		total := 0
		for _, cid := range fv.childrenOf[id] {
			total += 1 + countDesc(cid)
		}
		fv.descendants[id] = total
		return total
	}
	for id := range fv.childrenOf {
		countDesc(id)
	}

	if !enabled || isCollapsed == nil {
		fv.visible = base
		return fv
	}

	fv.visible = make([]domain.Record, 0, len(base))
	for _, it := range base {
		if !fv.hasCollapsedAncestor(it.ID, isCollapsed) {
			fv.visible = append(fv.visible, it)
		}
	}
	return fv
}

func (fv itemFoldView) rootOf(id string) string {
	cur := id
	for {
		pid := fv.parentOf[cur]
		if pid == "" {
			return cur
		}
		cur = pid
	}
}

// withDoneBottom stably partitions visible rows so root item trees where the root
// and every descendant are in the checklist's final state sit at the bottom behind
// a standout Done divider.
func (fv itemFoldView) withDoneBottom(base []domain.Record, states []string) itemFoldView {
	if len(fv.visible) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	doneRoots := fv.fullyDoneRootTrees(base, states)
	if len(doneRoots) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	active := make([]domain.Record, 0, len(fv.visible))
	done := make([]domain.Record, 0, len(fv.visible))
	doneRootSeen := make(map[string]bool, len(doneRoots))
	for _, it := range fv.visible {
		rootID := fv.rootOf(it.ID)
		if doneRoots[rootID] {
			done = append(done, it)
			doneRootSeen[rootID] = true
		} else {
			active = append(active, it)
		}
	}
	if len(done) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	if len(active) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = len(doneRootSeen)
		return fv
	}
	fv.visible = append(active, done...)
	fv.doneSplitIdx = len(active)
	fv.doneRootCount = len(doneRootSeen)
	return fv
}

func (fv itemFoldView) fullyDoneRootTrees(base []domain.Record, states []string) map[string]bool {
	if len(base) == 0 {
		return nil
	}
	byID := make(map[string]domain.Record, len(base))
	for _, it := range base {
		byID[it.ID] = it
	}
	memo := make(map[string]bool, len(base))
	visit := make(map[string]uint8, len(base))
	var subtreeDone func(id string) bool
	subtreeDone = func(id string) bool {
		if visit[id] == 2 {
			return memo[id]
		}
		if visit[id] == 1 {
			return true
		}
		visit[id] = 1
		rec, ok := byID[id]
		okDone := !ok || (!isBlankSpacerItem(rec) && IsFinalState(EffectiveState(rec, states), states))
		if okDone {
			for _, cid := range fv.childrenOf[id] {
				if !subtreeDone(cid) {
					okDone = false
					break
				}
			}
		}
		visit[id] = 2
		memo[id] = okDone
		return okDone
	}
	out := map[string]bool{}
	for _, it := range base {
		if fv.parent(it.ID) != "" {
			continue
		}
		if subtreeDone(it.ID) {
			out[it.ID] = true
		}
	}
	return out
}

func (fv itemFoldView) hasDoneDivider() bool {
	return fv.doneSplitIdx > 0 && fv.doneSplitIdx < len(fv.visible) && fv.doneRootCount > 0
}

func (fv itemFoldView) doneSplitIndex() int {
	if !fv.hasDoneDivider() {
		return -1
	}
	return fv.doneSplitIdx
}

func (fv itemFoldView) doneCount() int { return fv.doneRootCount }

func (fv itemFoldView) isDoneDividerBefore(i int) bool {
	return fv.hasDoneDivider() && i == fv.doneSplitIdx
}

func (fv itemFoldView) hasTree() bool                 { return fv.hasAnyChildren }
func (fv itemFoldView) rows() []domain.Record         { return fv.visible }
func (fv itemFoldView) parent(id string) string       { return fv.parentOf[id] }
func (fv itemFoldView) hasChildren(id string) bool    { return len(fv.childrenOf[id]) > 0 }
func (fv itemFoldView) descendantCount(id string) int { return fv.descendants[id] }

func (fv itemFoldView) hasCollapsedAncestor(id string, isCollapsed func(string) bool) bool {
	cur := fv.parentOf[id]
	for cur != "" {
		if isCollapsed(cur) {
			return true
		}
		cur = fv.parentOf[cur]
	}
	return false
}

func (fv itemFoldView) ancestors(id string) []string {
	var out []string
	cur := fv.parentOf[id]
	for cur != "" {
		out = append(out, cur)
		cur = fv.parentOf[cur]
	}
	return out
}

func (fv itemFoldView) visibleAncestor(id string, isCollapsed func(string) bool) string {
	if id == "" {
		return ""
	}
	top := id
	cur := fv.parentOf[id]
	for cur != "" {
		if isCollapsed(cur) {
			top = cur
		}
		cur = fv.parentOf[cur]
	}
	return top
}

func (fv itemFoldView) parentIDs(base []domain.Record) []string {
	var out []string
	for _, it := range base {
		if fv.hasChildren(it.ID) {
			out = append(out, it.ID)
		}
	}
	return out
}

func (p *Page) isCollapsed(id string) bool {
	return p.collapsed != nil && p.collapsed[id]
}

func (p *Page) setCollapsed(id string, on bool) {
	if p.collapsed == nil {
		p.collapsed = map[string]bool{}
	}
	if on {
		p.collapsed[id] = true
		return
	}
	delete(p.collapsed, id)
}

func (p *Page) expandAncestors(id string, base []domain.Record) {
	if id == "" || len(p.collapsed) == 0 {
		return
	}
	fv := buildItemFoldView(base, p.isCollapsed, true)
	for _, anc := range fv.ancestors(id) {
		delete(p.collapsed, anc)
	}
}

func (p *Page) foldViewFor(active domain.Record, base []domain.Record, s page.Snapshot) itemFoldView {
	fv := buildItemFoldView(base, p.isCollapsed, checklistsFoldingEnabled(s))
	if checklistsDoneBottomEnabled(s) {
		fv = fv.withDoneBottom(base, ParseStates(active))
	}
	return fv
}

func itemByID(items []domain.Record, id string) (domain.Record, bool) {
	for _, it := range items {
		if it.ID == id {
			return it, true
		}
	}
	return domain.Record{}, false
}

func subitemWord(n int) string {
	if n == 1 {
		return "item"
	}
	return "items"
}

func (p *Page) foldAction(state, itemID string, active domain.Record, hasList bool, s page.Snapshot) []page.Effect {
	if !hasList {
		return nil
	}
	if s != nil && !s.Flag("ui.checklists_tree_folding", true) {
		return []page.Effect{page.Status{Text: "Checklist tree folding is disabled (ui.checklists_tree_folding)"}}
	}
	base := p.baseItemsFor(active, s)
	fv := buildItemFoldView(base, p.isCollapsed, true)
	if checklistsDoneBottomEnabled(s) {
		fv = fv.withDoneBottom(base, ParseStates(active))
	}
	cur := domain.Record{}
	if itemID != "" {
		cur, _ = itemByID(base, itemID)
	}
	if cur.ID == "" && len(fv.rows()) > 0 {
		cur = fv.rows()[p.itemCursor.At(len(fv.rows()))]
	}

	selectID := func(id string) {
		vis := p.foldViewFor(active, base, s).rows()
		for i, it := range vis {
			if it.ID == id {
				p.itemCursor.Select(i, len(vis))
				return
			}
		}
	}

	switch state {
	case "collapse_all":
		parents := fv.parentIDs(base)
		if len(parents) == 0 {
			return []page.Effect{page.Status{Text: "No checklist subtrees to collapse"}}
		}
		for _, pid := range parents {
			p.setCollapsed(pid, true)
		}
		if anc := fv.visibleAncestor(cur.ID, p.isCollapsed); anc != "" {
			selectID(anc)
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed all checklist trees (%d)", len(parents))}}

	case "expand_all":
		n := 0
		for _, it := range p.allItemsFor(active, s) {
			if p.isCollapsed(it.ID) {
				p.setCollapsed(it.ID, false)
				n++
			}
		}
		if cur.ID != "" {
			selectID(cur.ID)
		}
		if n == 0 {
			return []page.Effect{page.Status{Text: "All checklist trees already expanded"}}
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded all checklist trees (%d)", n)}}

	case "collapse":
		if cur.ID == "" {
			return nil
		}
		target := cur
		if !fv.hasChildren(cur.ID) || p.isCollapsed(cur.ID) {
			if pid := fv.parent(cur.ID); pid != "" {
				if parent, ok := itemByID(base, pid); ok {
					target = parent
				}
			} else if fv.hasChildren(cur.ID) {
				return []page.Effect{page.Status{Text: fmt.Sprintf("%s already collapsed", ItemTitle(cur))}}
			} else {
				return []page.Effect{page.Status{Text: "No nested items to collapse"}}
			}
		}
		p.setCollapsed(target.ID, true)
		selectID(target.ID)
		n := fv.descendantCount(target.ID)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", ItemTitle(target), n, subitemWord(n))}}

	case "expand":
		if cur.ID == "" {
			return nil
		}
		if !fv.hasChildren(cur.ID) {
			return []page.Effect{page.Status{Text: "No nested items to expand"}}
		}
		if !p.isCollapsed(cur.ID) {
			return []page.Effect{page.Status{Text: fmt.Sprintf("%s already expanded", ItemTitle(cur))}}
		}
		p.setCollapsed(cur.ID, false)
		selectID(cur.ID)
		n := fv.descendantCount(cur.ID)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded %s (%d %s)", ItemTitle(cur), n, subitemWord(n))}}

	default: // "toggle"
		if cur.ID == "" {
			return nil
		}
		if fv.hasChildren(cur.ID) {
			next := !p.isCollapsed(cur.ID)
			p.setCollapsed(cur.ID, next)
			selectID(cur.ID)
			n := fv.descendantCount(cur.ID)
			if next {
				return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", ItemTitle(cur), n, subitemWord(n))}}
			}
			return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded %s (%d %s)", ItemTitle(cur), n, subitemWord(n))}}
		}
		if pid := fv.parent(cur.ID); pid != "" {
			if parent, ok := itemByID(base, pid); ok {
				p.setCollapsed(parent.ID, true)
				selectID(parent.ID)
				n := fv.descendantCount(parent.ID)
				return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", ItemTitle(parent), n, subitemWord(n))}}
			}
		}
		return []page.Effect{page.Status{Text: "No nested items to fold"}}
	}
}

func drawDoneSectionDivider(scr *render.Screen, x, y, w, count int, finalLabel string, bg vt.Color, pal render.Palette) {
	if w <= 0 {
		return
	}
	name := cmp.Or(strings.TrimSpace(finalLabel), "Done")
	first, size := utf8.DecodeRuneInString(name)
	name = string(unicode.ToUpper(first)) + name[size:]
	label := fmt.Sprintf("%s (%d)", name, count)
	labelW := runewidth.StringWidth(label)
	col := nonFocusGutterColor(pal.Cyan, pal)
	if w < labelW+7 {
		scr.DrawTruncated(x, y, w, label, col, bg, vt.AttrBold)
		return
	}
	cx := scr.DrawText(x, y, 4, "─── ", col, bg, 0)
	cx = scr.DrawText(cx, y, labelW, label, col, bg, vt.AttrBold)
	cx = scr.DrawText(cx, y, 1, " ", col, bg, 0)
	if rem := x + w - cx; rem > 0 {
		scr.DrawText(cx, y, rem, strings.Repeat("─", rem), col, bg, 0)
	}
}
