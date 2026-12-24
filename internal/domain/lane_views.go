package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Lane grouping view modes for Tasks > Lanes.
const (
	LaneGroupAuto    = "auto"
	LaneGroupWave    = "wave"
	LaneGroupFeature = "feature"
	LaneGroupBoth    = "both"
	LaneGroupTree    = "tree"
)

// LaneParentGroup is a pure value object representing one Wave, Feature, Dual-Parent,
// or Tree group of lanes along with live progress totals.
type LaneParentGroup struct {
	Dimension string
	Key       string
	Label     string
	Wave      string
	Feature   string
	Lanes     []Record
	Total     int
	Done      int
	Running   int
	Blocked   int
}

// LaneGroupingModes returns the 4 concrete display modes cycled on Tasks > Lanes.
func LaneGroupingModes() []string {
	return []string{LaneGroupWave, LaneGroupFeature, LaneGroupBoth, LaneGroupTree}
}

// NormalizeLaneGrouping normalizes a configured lane grouping mode.
func NormalizeLaneGrouping(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case LaneGroupWave:
		return LaneGroupWave
	case LaneGroupFeature:
		return LaneGroupFeature
	case LaneGroupBoth:
		return LaneGroupBoth
	case LaneGroupTree:
		return LaneGroupTree
	default:
		return LaneGroupAuto
	}
}

// IsLaneRunning reports whether a lane or run status indicates active execution.
func IsLaneRunning(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "working", "active":
		return true
	default:
		return false
	}
}

// IsLaneDone reports whether a lane or run status represents completed work.
func IsLaneDone(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "merged", "passed":
		return true
	default:
		return false
	}
}

// IsLaneBlocked reports whether a lane or run status needs attention.
func IsLaneBlocked(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "blocked", "failed", "review":
		return true
	default:
		return false
	}
}

// HasRunningLane reports whether any lane or run in lanes is currently running.
func HasRunningLane(lanes []Record) bool {
	for _, r := range lanes {
		if IsLaneRunning(LaneStatus(r)) {
			return true
		}
	}
	return false
}

// ResolveLaneGrouping resolves "auto" into "wave" whenever any lane is running,
// falling back to "tree" otherwise. Explicit modes pass through unchanged.
func ResolveLaneGrouping(configured string, lanes []Record) string {
	mode := NormalizeLaneGrouping(configured)
	if mode != LaneGroupAuto {
		return mode
	}
	if HasRunningLane(lanes) {
		return LaneGroupWave
	}
	return LaneGroupTree
}

// NormalizeWaveName canonicalizes a wave identifier into "wave:<slug>".
func NormalizeWaveName(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "wave:") {
		slug := strings.TrimSpace(s[len("wave:"):])
		if slug == "" {
			return ""
		}
		return "wave:" + slug
	}
	return "wave:" + s
}

func directLaneWave(rec Record) string {
	if w := NormalizeWaveName(rec.StringProp("wave")); w != "" {
		return w
	}
	for _, tg := range rec.Tags() {
		if strings.HasPrefix(strings.ToLower(tg), "wave:") {
			if w := NormalizeWaveName(tg); w != "" {
				return w
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(rec.StringProp("laneKind")), "wave") {
		if w := NormalizeWaveName(cmp.Or(rec.Title(), rec.ID)); w != "" {
			return w
		}
	}
	return ""
}

// LaneWaveParent resolves a lane's Wave parent from its `wave` property, a `wave:*` tag,
// or an ancestor wave parent lane in byID (cycle-safe).
func LaneWaveParent(rec Record, byID map[string]Record) string {
	if w := directLaneWave(rec); w != "" {
		return w
	}
	if len(byID) == 0 {
		return ""
	}
	seen := map[string]bool{rec.ID: true}
	for pid := strings.TrimSpace(rec.StringProp("parentId")); pid != "" && !seen[pid]; {
		seen[pid] = true
		parent, ok := byID[pid]
		if !ok {
			break
		}
		if w := directLaneWave(parent); w != "" {
			return w
		}
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	return ""
}

func isFeatureTag(tag string) bool {
	norm := strings.ToLower(NormalizeTagName(tag))
	if norm == "" || norm == "lane" || strings.HasPrefix(norm, "wave:") {
		return false
	}
	return true
}

func directLaneFeatures(rec Record) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		norm := NormalizeTagName(raw)
		if !isFeatureTag(norm) {
			return
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	if feat := strings.TrimSpace(rec.StringProp("feature")); feat != "" {
		for _, part := range strings.Split(feat, ",") {
			add(part)
		}
	}
	for _, tg := range rec.Tags() {
		add(tg)
	}
	return out
}

// LaneFeatureTags resolves a lane's Feature parent tags (from its `feature` prop and
// non-wave, non-"lane" tags, falling back to its nearest ancestor lane with feature tags).
func LaneFeatureTags(rec Record, byID map[string]Record) []string {
	if feats := directLaneFeatures(rec); len(feats) > 0 {
		return feats
	}
	if len(byID) == 0 {
		return nil
	}
	seen := map[string]bool{rec.ID: true}
	for pid := strings.TrimSpace(rec.StringProp("parentId")); pid != "" && !seen[pid]; {
		seen[pid] = true
		parent, ok := byID[pid]
		if !ok {
			break
		}
		if feats := directLaneFeatures(parent); len(feats) > 0 {
			return feats
		}
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	return nil
}

// CollectLaneTags returns all distinct filterable tags across lanes (feature tags first,
// then wave:* tags), excluding the boilerplate "lane" tag.
func CollectLaneTags(lanes []Record) []string {
	if len(lanes) == 0 {
		return nil
	}
	byID := laneMapByID(lanes)
	featSeen := map[string]string{}
	waveSeen := map[string]string{}
	for _, r := range lanes {
		if w := LaneWaveParent(r, byID); w != "" {
			waveSeen[strings.ToLower(w)] = w
		}
		for _, ft := range LaneFeatureTags(r, byID) {
			featSeen[strings.ToLower(ft)] = ft
		}
		for _, tg := range r.Tags() {
			if isFeatureTag(tg) {
				featSeen[strings.ToLower(tg)] = tg
			} else if strings.HasPrefix(strings.ToLower(tg), "wave:") {
				if w := NormalizeWaveName(tg); w != "" {
					waveSeen[strings.ToLower(w)] = w
				}
			}
		}
	}
	feats := make([]string, 0, len(featSeen))
	for _, v := range featSeen {
		feats = append(feats, v)
	}
	slices.SortFunc(feats, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	waves := make([]string, 0, len(waveSeen))
	for _, v := range waveSeen {
		waves = append(waves, v)
	}
	slices.SortFunc(waves, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return append(feats, waves...)
}

// FilterLanesByTag narrows lanes to those matching tag (either a direct tag, a resolved
// feature tag, or a wave:* parent). Empty or "all" returns lanes unchanged.
func FilterLanesByTag(lanes []Record, tag string) []Record {
	norm := NormalizeTagName(tag)
	if norm == "" || strings.EqualFold(norm, "all") {
		return lanes
	}
	byID := laneMapByID(lanes)
	wantWave := ""
	if strings.HasPrefix(strings.ToLower(norm), "wave:") {
		wantWave = NormalizeWaveName(norm)
	}
	out := make([]Record, 0, len(lanes))
	for _, r := range lanes {
		if r.HasTag(norm) {
			out = append(out, r)
			continue
		}
		if wantWave != "" && strings.EqualFold(LaneWaveParent(r, byID), wantWave) {
			out = append(out, r)
			continue
		}
		if slices.ContainsFunc(LaneFeatureTags(r, byID), func(ft string) bool { return strings.EqualFold(ft, norm) }) {
			out = append(out, r)
		}
	}
	return out
}

// GroupLanes groups lanes according to mode ("auto", "wave", "feature", "both", "tree").
// Multi-tag lanes appear cleanly under each of their feature tag parents in "feature" and "both" modes.
func GroupLanes(lanes []Record, mode string) []LaneParentGroup {
	if len(lanes) == 0 {
		return nil
	}
	resolved := ResolveLaneGrouping(mode, lanes)
	if resolved == LaneGroupTree {
		return []LaneParentGroup{buildLaneParentGroup(LaneGroupTree, "", "Tree", "", "", lanes)}
	}

	byID := laneMapByID(lanes)
	switch resolved {
	case LaneGroupWave:
		return groupLanesByWave(lanes, byID)
	case LaneGroupFeature:
		return groupLanesByFeature(lanes, byID)
	case LaneGroupBoth:
		return groupLanesByBoth(lanes, byID)
	default:
		return []LaneParentGroup{buildLaneParentGroup(LaneGroupTree, "", "Tree", "", "", lanes)}
	}
}

// LaneGroupProgressLabel formats concise live progress stats for a parent group header.
func LaneGroupProgressLabel(g LaneParentGroup) string {
	if g.Total == 0 {
		return "0/0"
	}
	base := fmt.Sprintf("%d/%d", g.Done, g.Total)
	if g.Running > 0 {
		return fmt.Sprintf("%s · %d running", base, g.Running)
	}
	if g.Done == g.Total {
		return base + " done"
	}
	if g.Blocked > 0 {
		return fmt.Sprintf("%s · %d attention", base, g.Blocked)
	}
	return base
}

func laneMapByID(lanes []Record) map[string]Record {
	m := make(map[string]Record, len(lanes))
	for _, r := range lanes {
		if r.ID != "" {
			m[r.ID] = r
		}
	}
	return m
}

func buildLaneParentGroup(dim, key, label, wave, feature string, rows []Record) LaneParentGroup {
	g := LaneParentGroup{
		Dimension: dim,
		Key:       key,
		Label:     label,
		Wave:      wave,
		Feature:   feature,
		Lanes:     rows,
		Total:     len(rows),
	}
	for _, r := range rows {
		st := LaneStatus(r)
		switch {
		case IsLaneDone(st):
			g.Done++
		case IsLaneRunning(st):
			g.Running++
		case IsLaneBlocked(st):
			g.Blocked++
		}
	}
	return g
}

func groupLanesByWave(lanes []Record, byID map[string]Record) []LaneParentGroup {
	order := []string{}
	buckets := map[string][]Record{}
	labels := map[string]string{}
	for _, r := range lanes {
		w := LaneWaveParent(r, byID)
		key := strings.ToLower(w)
		if _, exists := buckets[key]; !exists {
			order = append(order, key)
			labels[key] = w
		}
		buckets[key] = append(buckets[key], r)
	}
	groups := make([]LaneParentGroup, 0, len(order))
	for _, key := range order {
		w := labels[key]
		lbl := w
		if lbl == "" {
			lbl = "No Wave"
		}
		groups = append(groups, buildLaneParentGroup(LaneGroupWave, w, lbl, w, "", buckets[key]))
	}
	sortLaneGroups(groups)
	return groups
}

func groupLanesByFeature(lanes []Record, byID map[string]Record) []LaneParentGroup {
	order := []string{}
	buckets := map[string][]Record{}
	labels := map[string]string{}
	for _, r := range lanes {
		feats := LaneFeatureTags(r, byID)
		if len(feats) == 0 {
			feats = []string{""}
		}
		for _, ft := range feats {
			key := strings.ToLower(ft)
			if _, exists := buckets[key]; !exists {
				order = append(order, key)
				labels[key] = ft
			}
			buckets[key] = append(buckets[key], r)
		}
	}
	groups := make([]LaneParentGroup, 0, len(order))
	for _, key := range order {
		ft := labels[key]
		lbl := "#" + ft
		if ft == "" {
			lbl = "Untagged"
		}
		groups = append(groups, buildLaneParentGroup(LaneGroupFeature, ft, lbl, "", ft, buckets[key]))
	}
	sortLaneGroups(groups)
	return groups
}

func groupLanesByBoth(lanes []Record, byID map[string]Record) []LaneParentGroup {
	waves := groupLanesByWave(lanes, byID)
	var out []LaneParentGroup
	for _, wg := range waves {
		subFeats := groupLanesByFeature(wg.Lanes, byID)
		for _, fg := range subFeats {
			key := wg.Wave + "|" + fg.Feature
			if wg.Wave == "" && fg.Feature == "" {
				key = ""
			}
			lbl := dualParentLabel(wg.Wave, fg.Feature)
			out = append(out, buildLaneParentGroup(LaneGroupBoth, key, lbl, wg.Wave, fg.Feature, fg.Lanes))
		}
	}
	return out
}

func dualParentLabel(wave, feature string) string {
	switch {
	case wave != "" && feature != "":
		return wave + " · #" + feature
	case wave != "":
		return wave + " · Untagged"
	case feature != "":
		return "No Wave · #" + feature
	default:
		return "Ungrouped"
	}
}

// sortLaneGroups puts running named groups first, then remaining named groups in their
// existing order, and unassigned groups (Key == "") last.
func sortLaneGroups(groups []LaneParentGroup) {
	slices.SortStableFunc(groups, func(a, b LaneParentGroup) int {
		aUn := a.Key == ""
		bUn := b.Key == ""
		if aUn != bUn {
			if aUn {
				return 1
			}
			return -1
		}
		aRun := a.Running > 0
		bRun := b.Running > 0
		if aRun != bRun {
			if aRun {
				return -1
			}
			return 1
		}
		return 0
	})
}
