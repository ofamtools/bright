package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// taskViewEntry represents one work view in the Tasks view bar:
// indices 0..3 are All, Active, Needs You, Done; indices 4+ are custom tag-based scope views.
type taskViewEntry struct {
	id     string
	label  string
	color  string
	custom bool
	scope  domain.ScopeSpec
	tasks  []domain.Record
}

func customTagViews(s page.Snapshot) []domain.ScopeSpec {
	if s == nil || !s.Flag("ui.custom_tag_views", true) {
		return nil
	}
	var out []domain.ScopeSpec
	for _, rec := range s.Latest("scope", 200) {
		if rec.BoolProp("archived") {
			continue
		}
		spec := domain.ParseScope(rec)
		if domain.ScopeIsTagView(spec) {
			out = append(out, spec)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.ScopeSpec) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func taskMatchesTagView(spec domain.ScopeSpec, t domain.Record, s page.Snapshot) bool {
	active := spec
	active.Active = true
	var linkedProjs []string
	if s != nil {
		for _, pr := range s.Projects(t.Ref()) {
			if pr.ID != "" {
				linkedProjs = append(linkedProjs, pr.ID)
			}
		}
		return domain.ScopeMatchesRecord(active, t, linkedProjs, s.LinkedTasks(t.Ref()))
	}
	return domain.ScopeMatchesRecord(active, t, nil, nil)
}

func allTaskViews(all []domain.Record, idx map[string]hubGroups, s page.Snapshot, active func(domain.Record) bool) []taskViewEntry {
	built := taskViews(all, idx, s, active)
	customs := customTagViews(s)
	out := make([]taskViewEntry, 0, len(built)+len(customs))
	for i := range built {
		out = append(out, taskViewEntry{
			id:    workViews[i],
			label: viewLabels[i],
			tasks: built[i],
		})
	}
	for _, sc := range customs {
		matched := filterTasksByMatcher(all, scopeIncludesSubtasks(s), "", nil, func(t domain.Record) bool {
			return taskMatchesTagView(sc, t, s)
		})
		lbl := strings.TrimSpace(sc.Title)
		if lbl == "" {
			lbl = domain.DefaultTagViewTitle(sc.Tags)
		}
		out = append(out, taskViewEntry{
			id:     sc.ID,
			label:  lbl,
			color:  cmp.Or(sc.Color, domain.DefaultScopeColor),
			custom: true,
			scope:  sc,
			tasks:  matched,
		})
	}
	return out
}

// ActiveView returns the active Tasks work view ID and custom tag view scope, if any.
// The ID is empty for an Active view that also shows todo tasks: it asks nothing of a new one.
func (p *Page) ActiveView(s page.Snapshot) (id string, customScope domain.ScopeSpec, isCustom bool) {
	views := allTaskViews(filterTasksByScope(allTasks(s), s, "", nil), p.index.of(s), s, p.active.picker(s))
	if len(views) == 0 {
		return "", domain.ScopeSpec{}, false
	}
	v := views[p.activeViewIndex(views)]
	if v.id == "active" && !activeStrict(s) {
		return "", v.scope, v.custom
	}
	return v.id, v.scope, v.custom
}

func (p *Page) activeViewIndex(views []taskViewEntry) int {
	if len(views) == 0 {
		return 0
	}
	if p.view < 0 || p.view >= len(views) {
		return 0
	}
	return p.view
}

func (p *Page) cycleTaskView(arg string, s page.Snapshot) []page.Effect {
	views := allTaskViews(filterTasksByScope(allTasks(s), s, "", nil), p.index.of(s), s, p.active.picker(s))
	if len(views) == 0 {
		return nil
	}
	arg = strings.TrimSpace(arg)
	next := -1
	if arg != "" {
		for i, v := range views {
			if strings.EqualFold(v.id, arg) || strings.EqualFold(v.label, arg) {
				next = i
				break
			}
		}
	}
	if next < 0 {
		next = cycle(p.activeViewIndex(views), cycles.Step(arg), len(views))
	}
	p.view = next
	vis := p.visible(s)
	p.b.selectAt(p.b.at(len(vis)), len(vis))
	p.oScroll.reset()
	p.focusHubRow(0)
	if views[next].custom {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Tasks view: %s (%s · %d)", views[next].label, views[next].scope.TagMatch, len(views[next].tasks))}}
	}
	return nil
}

func (p *Page) customTagViewAction(arg string, s page.Snapshot) []page.Effect {
	arg = strings.TrimSpace(arg)
	if arg == "__create_tag_view__" {
		return p.createTagViewAction("", s)
	}
	if arg != "" {
		return p.cycleTaskView(arg, s)
	}
	views := allTaskViews(allTasks(s), p.index.of(s), s, p.active.picker(s))
	choices := make([]page.Choice, 0, len(views)+2)
	choices = append(choices, page.Choice{
		ID:     "all",
		Label:  "All Tasks",
		Badge:  fmt.Sprintf("%d", len(views[0].tasks)),
		Detail: "Show all tasks (built-in view)",
		Color:  "cyan",
	})
	for _, v := range views {
		if !v.custom {
			continue
		}
		detail := v.scope.Summary()
		if v.scope.TagMatch == domain.ScopeTagMatchAll {
			detail += " · match all"
		} else {
			detail += " · match any"
		}
		choices = append(choices, page.Choice{
			ID:     v.id,
			Label:  v.label,
			Badge:  fmt.Sprintf("%d tasks", len(v.tasks)),
			Detail: detail,
			Color:  v.color,
		})
	}
	choices = append(choices, page.Choice{
		ID:     "__create_tag_view__",
		Label:  "+ Create new multi-tag view…",
		Badge:  "new",
		Detail: "Pick 1 or more tags to build a reusable ANY-match Tasks view",
		Color:  "emerald",
	})
	return []page.Effect{page.Pick{
		Title:   "Tasks Custom Tag Views",
		Hint:    "Select a saved tag view or create a new multi-tag view",
		Choices: choices,
		Arg:     "task.hub_custom_view",
	}}
}

func (p *Page) createTagViewAction(arg string, s page.Snapshot) []page.Effect {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return p.openCreateTagViewPicker(s)
	}
	var tags []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(arg, ",") {
		norm := domain.NormalizeTagName(raw)
		if norm == "" || strings.EqualFold(norm, everything) {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			tags = append(tags, norm)
		}
	}
	if len(tags) == 0 {
		return []page.Effect{page.Status{Text: "Select at least one tag to create a custom view"}}
	}
	title := domain.DefaultTagViewTitle(tags)
	p.pendingTagView = title
	return []page.Effect{page.Run{
		Action: "scope.create",
		Args: map[string]any{
			"title":       title,
			"tags":        tags,
			"tagMatch":    domain.ScopeTagMatchAny,
			"icon":        "#",
			"color":       "pink",
			"defaultPage": "tasks",
		},
	}}
}

func (p *Page) openCreateTagViewPicker(s page.Snapshot) []page.Effect {
	taskCounts := map[string]int{}
	laneCounts := map[string]int{}
	canonical := map[string]string{}
	addTag := func(raw string) string {
		norm := domain.NormalizeTagName(raw)
		if norm == "" {
			return ""
		}
		key := strings.ToLower(norm)
		if _, ok := canonical[key]; !ok {
			canonical[key] = norm
		}
		return key
	}
	for tg := range s.Records("tag") {
		addTag(cmp.Or(tg.StringProp("name"), tg.ID))
	}
	for _, tk := range allTasks(s) {
		for _, tg := range tk.Tags() {
			if k := addTag(tg); k != "" {
				taskCounts[k]++
			}
		}
	}
	for ln := range s.Records("lane") {
		for _, tg := range ln.Tags() {
			if k := addTag(tg); k != "" {
				laneCounts[k]++
			}
		}
	}
	if len(canonical) == 0 {
		return []page.Effect{page.Status{Text: "No tags yet — tag tasks or lanes with # first"}}
	}
	keys := make([]string, 0, len(canonical))
	for k := range canonical {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	choices := make([]page.Choice, 0, len(keys))
	for _, k := range keys {
		name := canonical[k]
		detail := fmt.Sprintf("%d tasks · %d lanes", taskCounts[k], laneCounts[k])
		choices = append(choices, page.Choice{
			ID:     name,
			Label:  "#" + name,
			Detail: detail,
			Color:  "pink",
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Create Custom Multi-Tag View (ANY match)",
		Hint:    "Space toggle tags · Enter create view · Esc cancel",
		Choices: choices,
		Many:    true,
		Arg:     "task.hub_create_tag_view",
	}}
}

func (p *Page) selectPendingTagView(s page.Snapshot) {
	want := strings.TrimSpace(p.pendingTagView)
	p.pendingTagView = ""
	if want == "" {
		return
	}
	views := allTaskViews(allTasks(s), p.index.of(s), s, p.active.picker(s))
	for i, v := range views {
		if v.custom && strings.EqualFold(v.label, want) {
			p.view = i
			p.oScroll.reset()
			p.focusHubRow(0)
			return
		}
	}
}

// --- Dual-Parent Lanes Views (Wave / Feature / Both / Tree) & Tag Cycling ---

func (p *Page) useGroupedLanesHub(s page.Snapshot) bool {
	return p.hubTab == 1 && !classicHub(s)
}

func (p *Page) effectiveLaneGrouping(lanes []domain.Record, s page.Snapshot) string {
	configured := p.laneGrouping
	if configured == "" {
		configured = settingText(s, "ui.tasks_lane_grouping")
	}
	return domain.ResolveLaneGrouping(configured, lanes)
}

func (p *Page) isAutoLaneGrouping(s page.Snapshot) bool {
	if p.laneGrouping != "" && p.laneGrouping != domain.LaneGroupAuto {
		return false
	}
	return domain.NormalizeLaneGrouping(settingText(s, "ui.tasks_lane_grouping")) == domain.LaneGroupAuto
}

func (p *Page) cycleLaneGrouping(arg string, s page.Snapshot) []page.Effect {
	var lanes []domain.Record
	if tk, ok := p.hubTask(s); ok {
		lanes = p.index.lanesFor(tk.ID)
	}
	arg = strings.ToLower(strings.TrimSpace(arg))
	if arg == domain.LaneGroupAuto {
		p.laneGrouping = ""
		resolved := p.effectiveLaneGrouping(lanes, s)
		p.focusHubRow(0)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Lanes grouping: auto (%s)", resolved)}}
	}
	modes := domain.LaneGroupingModes()
	if i := slices.Index(modes, arg); i >= 0 {
		p.laneGrouping = modes[i]
	} else {
		cur := p.effectiveLaneGrouping(lanes, s)
		idx := max(0, slices.Index(modes, cur))
		p.laneGrouping = modes[cycle(idx, 1, len(modes))]
	}
	p.focusHubRow(0)
	return []page.Effect{page.Status{Text: "Lanes view: " + laneGroupModeLabel(p.laneGrouping)}}
}

func (p *Page) cycleLaneTag(arg string, s page.Snapshot) []page.Effect {
	tk, ok := p.hubTask(s)
	if !ok {
		return []page.Effect{page.Status{Text: "Select a task to filter lanes by tag"}}
	}
	if p.laneTagFilter == nil {
		p.laneTagFilter = map[string]string{}
	}
	rawLanes := p.index.lanesFor(tk.ID)
	tags := domain.CollectLaneTags(rawLanes)
	arg = strings.TrimSpace(arg)
	switch strings.ToLower(arg) {
	case everything:
		delete(p.laneTagFilter, tk.ID)
		p.focusHubRow(0)
		return []page.Effect{page.Status{Text: "Lanes tag filter: All"}}
	case "", "next", "prev":
		options := append([]string{""}, tags...)
		if len(options) <= 1 {
			delete(p.laneTagFilter, tk.ID)
			return []page.Effect{page.Status{Text: "No feature or wave tags on this task's lanes"}}
		}
		cur := p.laneTagFilter[tk.ID]
		at := max(0, slices.IndexFunc(options, func(v string) bool { return strings.EqualFold(v, cur) }))
		next := options[cycle(at, cycles.Step(arg), len(options))]
		if next == "" {
			delete(p.laneTagFilter, tk.ID)
			p.focusHubRow(0)
			return []page.Effect{page.Status{Text: "Lanes tag filter: All"}}
		}
		p.laneTagFilter[tk.ID] = next
		p.focusHubRow(0)
		return []page.Effect{page.Status{Text: "Lanes tag filter: #" + next}}
	default:
		norm := domain.NormalizeTagName(arg)
		if norm == "" {
			delete(p.laneTagFilter, tk.ID)
			p.focusHubRow(0)
			return []page.Effect{page.Status{Text: "Lanes tag filter: All"}}
		}
		p.laneTagFilter[tk.ID] = norm
		p.focusHubRow(0)
		return []page.Effect{page.Status{Text: "Lanes tag filter: #" + norm}}
	}
}

func (p *Page) laneSections(taskID string, groups hubGroups, s page.Snapshot) []hubSection {
	rawLanes := p.index.lanesFor(taskID)
	tag := p.laneTagFilter[taskID]
	filtered := domain.FilterLanesByTag(rawLanes, tag)
	filtered = p.filterHubRecords(filtered, "lane", s)
	mode := p.effectiveLaneGrouping(rawLanes, s)
	if mode == domain.LaneGroupTree || len(filtered) == 0 {
		return []hubSection{{group: 0, rows: filtered, total: len(rawLanes)}}
	}
	lgs := domain.GroupLanes(filtered, mode)
	out := make([]hubSection, 0, len(lgs))
	for _, lg := range lgs {
		out = append(out, hubSection{
			group:     0,
			laneGroup: lg,
			hasGroup:  true,
			rows:      lg.Lanes,
			total:     len(rawLanes),
		})
	}
	return out
}

func laneGroupModeLabel(mode string) string {
	switch mode {
	case domain.LaneGroupWave:
		return "Wave"
	case domain.LaneGroupFeature:
		return "Feature"
	case domain.LaneGroupBoth:
		return "Both"
	default:
		return "Tree"
	}
}

func laneGroupHeaderLine(lg domain.LaneParentGroup, pal render.Palette, s page.Snapshot) hubLine {
	progress := domain.LaneGroupProgressLabel(lg)
	progCol := pal.Muted
	if lg.Running > 0 {
		progCol = pal.Amber
	} else if lg.Total > 0 && lg.Done == lg.Total {
		progCol = pal.Emerald
	} else if lg.Blocked > 0 {
		progCol = pal.Rose
	}
	switch lg.Dimension {
	case domain.LaneGroupWave:
		headCol := pal.Violet
		if lg.Running > 0 {
			headCol = pal.Amber
		} else if lg.Total > 0 && lg.Done == lg.Total {
			headCol = pal.Emerald
		} else if lg.Key == "" {
			headCol = pal.Muted
		}
		return hubLine{
			owner: -1,
			spans: []hubSpan{
				{"⚡ ", headCol, vt.AttrBold},
				{lg.Label, headCol, vt.AttrBold},
				{"  (" + progress + ")", progCol, 0},
			},
		}
	case domain.LaneGroupFeature:
		col := pal.Muted
		if lg.Feature != "" {
			col = tagColor(lg.Feature, pal, s)
		}
		return hubLine{
			owner: -1,
			spans: []hubSpan{
				{lg.Label, col, vt.AttrBold},
				{"  (" + progress + ")", progCol, 0},
			},
		}
	case domain.LaneGroupBoth:
		var spans []hubSpan
		if lg.Wave != "" {
			spans = append(spans, hubSpan{"⚡ " + lg.Wave, pal.Violet, vt.AttrBold})
		} else {
			spans = append(spans, hubSpan{"No Wave", pal.Muted, vt.AttrBold})
		}
		spans = append(spans, hubSpan{" · ", pal.Border, 0})
		if lg.Feature != "" {
			spans = append(spans, hubSpan{"#" + lg.Feature, tagColor(lg.Feature, pal, s), vt.AttrBold})
		} else {
			spans = append(spans, hubSpan{"Untagged", pal.Muted, 0})
		}
		spans = append(spans, hubSpan{"  (" + progress + ")", progCol, 0})
		return hubLine{owner: -1, spans: spans}
	default:
		return hubLine{owner: -1, text: lg.Label, textCol: pal.Cyan, textAttr: vt.AttrBold}
	}
}

func (p *Page) buildLanesHubList(taskID string, w, avail int, groups hubGroups, pal render.Palette, s page.Snapshot) hubList {
	rawLanes := p.index.lanesFor(taskID)
	mode := p.effectiveLaneGrouping(rawLanes, s)
	sections := p.laneSections(taskID, groups, s)
	trees := p.index.worktrees()
	byID := make(map[string]domain.Record, len(rawLanes))
	for _, r := range rawLanes {
		if r.ID != "" {
			byID[r.ID] = r
		}
	}
	var lines []hubLine
	add := func(ln hubLine) { lines = append(lines, ln) }
	spaced := avail >= 14
	row := 0
	for _, sec := range sections {
		if len(lines) > 0 && spaced && sec.hasGroup {
			add(hubLine{owner: -1})
		}
		if len(sec.rows) == 0 {
			hint := "No lanes or runs yet"
			if tag := p.laneTagFilter[taskID]; tag != "" && sec.total > 0 {
				hint = "No lanes matching #" + tag + " — t cycle tag"
			}
			add(hubLine{owner: -1, text: hint, textCol: pal.Muted, textAttr: vt.AttrItalic})
			continue
		}
		showHeading := sec.hasGroup && (sec.laneGroup.Key != "" || len(sections) > 1 || p.laneGrouping != "")
		if showHeading {
			add(laneGroupHeaderLine(sec.laneGroup, pal, s))
		}
		depths := laneDepths(sec.rows)
		for _, rec := range sec.rows {
			dimmed := !p.index.ownsLane(taskID, rec)
			view := rowView{
				s: s, pal: pal, w: max(8, w-render.StarGutterWidth), classic: false, detailed: true,
				expanded: p.expanded[rec.Ref()], dimmed: dimmed, depth: depths[rec.ID], trees: trees[rec.Ref()],
			}
			rowLines := view.lines(rec)
			// Annotate secondary parent dimension compactly on non-dimmed rows.
			if !dimmed && len(rowLines) > 0 {
				switch mode {
				case domain.LaneGroupWave:
					if feats := domain.LaneFeatureTags(rec, byID); len(feats) > 0 {
						tags := make([]string, 0, len(feats))
						for _, ft := range feats {
							tags = append(tags, "#"+ft)
						}
						rowLines[0].meta = joinParts(strings.Join(tags, " "), rowLines[0].meta)
					}
				case domain.LaneGroupFeature:
					if wName := domain.LaneWaveParent(rec, byID); wName != "" {
						rowLines[0].meta = joinParts(wName, rowLines[0].meta)
					}
				}
			}
			for li, ln := range rowLines {
				ln.owner = row
				if li == 0 && s.Starred(rec) {
					ln.starred = true
					if !dimmed {
						ln.textCol, ln.textAttr = render.StarredText(true, ln.textCol, ln.textAttr, pal)
					}
				}
				add(ln)
			}
			row++
		}
	}
	return newHubList(sections, lines, clamp(p.hubIdx, row), w-render.StarGutterWidth)
}

func (p *Page) lanesHubMetrics(r render.Rect, t domain.Record, s page.Snapshot) (hubLayout, bool, bool) {
	lay, ok := p.hubMetrics(r, t, 1, s)
	if !ok {
		return lay, false, false
	}
	showBar := !lay.classic && lay.bottom-lay.listY >= 4 && s.Flag("ui.tasks_hub_filter_bar", true)
	if showBar {
		lay.listY++
		lay.avail = max(1, lay.bottom-lay.listY)
	}
	return lay, true, showBar
}

func (p *Page) drawLanesFilterBar(c page.Canvas, x, y, w int, taskID string, rawLanes []domain.Record, s page.Snapshot) {
	line, mode := newBar(w), p.effectiveLaneGrouping(rawLanes, s)
	for _, m := range domain.LaneGroupingModes() {
		label := laneGroupModeLabel(m)
		if m != mode {
			line.text(label, "dim", "").skip(2)
			continue
		}
		if p.isAutoLaneGrouping(s) {
			label += " (auto)"
		}
		line.chip(label, "cyan", "surfaceHi").skip(1)
	}
	if line.room() > 4 {
		line.text("· ", "border", "")
		if tag := p.laneTagFilter[taskID]; tag != "" {
			line.chip("#"+tag, "bg", tagTone(tag, s))
		} else if n := len(domain.CollectLaneTags(rawLanes)); n > 0 {
			line.text(fmt.Sprintf("All tags (%d)", n), "dim", "")
		} else {
			line.text("All tags", "muted", "")
		}
		line.skip(1)
	}
	p.searchChip(line)
	p.drawBar(c, x, y, w, "", line, s)
}

func (p *Page) drawLanesHub(c page.Canvas, r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	if r.W < 6 || r.H < 3 {
		return
	}
	pal := c.Palette
	active := p.hubFocused(s) && c.Live
	border := pal.Border
	if active {
		border = pal.Focus
	}
	p.drawHubEdge(c, r, border, s)

	lay, hasList, showBar := p.lanesHubMetrics(r, t, s)
	p.drawHubHeader(c, lay, r.Y, t, s)
	p.drawHubTabs(c, lay, groups, active && p.composing == "", s)
	target := p.hubTarget(t, s)
	if !hasList {
		p.drawComposer(c, lay.composer, nil, target, s)
		return
	}
	listActive := active && p.composing == ""
	x, w, maxX := lay.x, lay.w, lay.x+lay.w
	list := p.buildLanesHubList(t.ID, lay.w, lay.avail, groups, pal, s)
	p.drawComposer(c, lay.composer, p.hubHints(list, lay.w, s), target, s)
	if showBar {
		p.drawLanesFilterBar(c, x, lay.listY-1, w, t.ID, p.index.lanesFor(t.ID), s)
	}
	focused, _ := list.focused()
	start := list.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
	insetH := c.Inset.Height(focused.Ref(), w-render.StarGutterWidth, lay.avail-2)
	if insetH > 0 {
		list = list.withRoom(insetH)
		start = list.scrollToEnd(start, lay.avail)
	}
	area := render.Rect{X: x, Y: lay.listY, W: w, H: lay.bottom - lay.listY}
	matcher := p.hubSearchMatcher(s, "lane")
	drawn := p.drawHubList(c, list, area, start, insetH, listActive, matcher, s)
	if y := lay.composer.ruleRow(); y >= 0 {
		list.drawBadge(c, maxX, y, start, drawn)
	}
	drawHubDots(c, lay, t, s)
}

func (p *Page) settleLanesHub(r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	p.followHubRow(sectionRows(p.sections(t.ID, groups, s)), s)
	lay, ok, _ := p.lanesHubMetrics(r, t, s)
	if !ok {
		return
	}
	list := p.buildLanesHubList(t.ID, lay.w, lay.avail, groups, render.Palette{}, s)
	p.hubScrolls[p.scrollKey(t.ID)] = list.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
}

func (p *Page) lanesHubViewRange(t domain.Record, groups hubGroups, n int, s page.Snapshot) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	r := p.hubRect
	if r.W < 6 || r.H < 3 {
		w, h, _ := s.MainSize()
		if w >= 88 && h >= 7 {
			left := max(36, w*42/100)
			body := p.mainBody(s)
			r = render.Rect{X: left, Y: body.Y, W: w - left, H: body.H}
		}
	}
	lay, ok, _ := p.lanesHubMetrics(r, t, s)
	if !ok {
		return 0, n - 1
	}
	hl := p.buildLanesHubList(t.ID, lay.w, lay.avail, groups, render.Palette{}, s)
	start := hl.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
	return hl.viewRange(start, lay.avail)
}
