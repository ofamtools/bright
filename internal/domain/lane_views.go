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
	Dimension, Key, Label, Wave, Feature string
	Lanes                                []Record
	Total, Done, Running, Blocked        int
}

// LaneGroupingModes returns the 4 concrete display modes cycled on Tasks > Lanes.
func LaneGroupingModes() []string {
	return []string{LaneGroupWave, LaneGroupFeature, LaneGroupBoth, LaneGroupTree}
}

// NormalizeLaneGrouping normalizes a configured lane grouping mode.
func NormalizeLaneGrouping(raw string) string {
	switch s := strings.ToLower(strings.TrimSpace(raw)); s {
	case LaneGroupWave, LaneGroupFeature, LaneGroupBoth, LaneGroupTree:
		return s
	default:
		return LaneGroupAuto
	}
}

func IsLaneRunning(status string) bool   { return ParseLaneState(status).Running() }
func IsLaneDone(status string) bool      { return ParseLaneState(status).WorkDone() }
func IsLaneBlocked(status string) bool   { return ParseLaneState(status).Attention() }
func HasRunningLane(lanes []Record) bool { return BuildLaneForest(lanes).HasRunning() }

// ResolveLaneGrouping resolves "auto" into "wave" whenever any lane is running, falling back to "tree".
func ResolveLaneGrouping(configured string, lanes []Record) string {
	if mode := NormalizeLaneGrouping(configured); mode != LaneGroupAuto {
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
	if strings.HasPrefix(strings.ToLower(s), "wave:") {
		if slug := strings.TrimSpace(s[len("wave:"):]); slug != "" {
			return "wave:" + slug
		}
		return ""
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
		return NormalizeWaveName(cmp.Or(rec.Title(), rec.ID))
	}
	return ""
}

func isFeatureTag(tag string) bool {
	norm := strings.ToLower(NormalizeTagName(tag))
	return norm != "" && norm != "lane" && !strings.HasPrefix(norm, "wave:")
}

func directLaneFeatures(rec Record) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		norm := NormalizeTagName(raw)
		if !isFeatureTag(norm) {
			return
		}
		if key := strings.ToLower(norm); !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	if feat := strings.TrimSpace(rec.StringProp("feature")); feat != "" {
		for part := range strings.SplitSeq(feat, ",") {
			add(part)
		}
	}
	for _, tg := range rec.Tags() {
		add(tg)
	}
	return out
}

func resolveFromAncestors[T any](rec Record, byID map[string]Record, direct func(Record) (T, bool)) T {
	if v, ok := direct(rec); ok {
		return v
	}
	seen := map[string]bool{rec.ID: true}
	for pid := strings.TrimSpace(rec.StringProp("parentId")); pid != "" && !seen[pid]; {
		seen[pid] = true
		parent, ok := byID[pid]
		if !ok {
			break
		}
		if v, ok := direct(parent); ok {
			return v
		}
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	var zero T
	return zero
}

// LaneWaveParent resolves a lane's Wave parent from its `wave` property, a `wave:*` tag, or an ancestor lane.
func LaneWaveParent(rec Record, byID map[string]Record) string {
	return resolveFromAncestors(rec, byID, func(r Record) (string, bool) { w := directLaneWave(r); return w, w != "" })
}

// LaneFeatureTags resolves a lane's Feature parent tags, falling back to its nearest ancestor with feature tags.
func LaneFeatureTags(rec Record, byID map[string]Record) []string {
	return resolveFromAncestors(rec, byID, func(r Record) ([]string, bool) { f := directLaneFeatures(r); return f, len(f) > 0 })
}

// CollectLaneTags returns all distinct filterable tags across lanes (feature tags first, then wave:* tags).
func CollectLaneTags(lanes []Record) []string {
	if len(lanes) == 0 {
		return nil
	}
	forest := BuildLaneForest(lanes)
	featSeen, waveSeen := map[string]string{}, map[string]string{}
	for _, r := range lanes {
		if w := forest.WaveOf(r.ID); w != "" {
			waveSeen[strings.ToLower(w)] = w
		}
		for _, ft := range forest.FeaturesOf(r.ID) {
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
	sortedVals := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for _, v := range m {
			out = append(out, v)
		}
		slices.SortFunc(out, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
		return out
	}
	return append(sortedVals(featSeen), sortedVals(waveSeen)...)
}

// FilterLanesByTag narrows lanes to those matching tag (direct tag, resolved feature tag, or wave:* parent).
func FilterLanesByTag(lanes []Record, tag string) []Record {
	norm := NormalizeTagName(tag)
	if norm == "" || strings.EqualFold(norm, "all") {
		return lanes
	}
	forest := BuildLaneForest(lanes)
	wantWave := ""
	if strings.HasPrefix(strings.ToLower(norm), "wave:") {
		wantWave = NormalizeWaveName(norm)
	}
	return filterRecords(lanes, func(r Record) bool {
		return r.HasTag(norm) ||
			(wantWave != "" && strings.EqualFold(forest.WaveOf(r.ID), wantWave)) ||
			slices.ContainsFunc(forest.FeaturesOf(r.ID), func(ft string) bool { return strings.EqualFold(ft, norm) })
	})
}

func waveBuckets(forest LaneForest, lanes []Record) []LaneParentGroup {
	return bucketLaneGroups(lanes, LaneGroupWave, func(r Record) []string { return []string{forest.WaveOf(r.ID)} },
		func(w string) (string, string, string) { return cmp.Or(w, "No Wave"), w, "" })
}

func featureBuckets(forest LaneForest, lanes []Record) []LaneParentGroup {
	return bucketLaneGroups(lanes, LaneGroupFeature, func(r Record) []string {
		if feats := forest.FeaturesOf(r.ID); len(feats) > 0 {
			return feats
		}
		return []string{""}
	}, func(ft string) (string, string, string) {
		if ft == "" {
			return "Untagged", "", ""
		}
		return "#" + ft, "", ft
	})
}

// GroupLanes groups lanes according to mode ("auto", "wave", "feature", "both", "tree").
func GroupLanes(lanes []Record, mode string) []LaneParentGroup {
	if len(lanes) == 0 {
		return nil
	}
	forest := BuildLaneForest(lanes)
	resolved := NormalizeLaneGrouping(mode)
	if resolved == LaneGroupAuto {
		if forest.HasRunning() {
			resolved = LaneGroupWave
		} else {
			resolved = LaneGroupTree
		}
	}
	switch resolved {
	case LaneGroupWave:
		return waveBuckets(forest, lanes)
	case LaneGroupFeature:
		return featureBuckets(forest, lanes)
	case LaneGroupBoth:
		var out []LaneParentGroup
		for _, wg := range waveBuckets(forest, lanes) {
			for _, fg := range featureBuckets(forest, wg.Lanes) {
				key := wg.Wave + "|" + fg.Feature
				if wg.Wave == "" && fg.Feature == "" {
					key = ""
				}
				out = append(out, buildLaneParentGroup(LaneGroupBoth, key, dualParentLabel(wg.Wave, fg.Feature), wg.Wave, fg.Feature, fg.Lanes))
			}
		}
		return out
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
	switch {
	case g.Running > 0:
		return fmt.Sprintf("%s · %d running", base, g.Running)
	case g.Done == g.Total:
		return base + " done"
	case g.Blocked > 0:
		return fmt.Sprintf("%s · %d attention", base, g.Blocked)
	default:
		return base
	}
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
	g := LaneParentGroup{Dimension: dim, Key: key, Label: label, Wave: wave, Feature: feature, Lanes: rows, Total: len(rows)}
	for _, r := range rows {
		st := LaneStateOf(r)
		switch {
		case st.WorkDone():
			g.Done++
		case st.Running():
			g.Running++
		case st.Attention():
			g.Blocked++
		}
	}
	return g
}

func bucketLaneGroups(lanes []Record, dim string, keysOf func(Record) []string, describe func(string) (label, wave, feature string)) []LaneParentGroup {
	var order []string
	buckets, rawKey := map[string][]Record{}, map[string]string{}
	for _, r := range lanes {
		for _, k := range keysOf(r) {
			norm := strings.ToLower(k)
			if _, exists := buckets[norm]; !exists {
				order, rawKey[norm] = append(order, norm), k
			}
			buckets[norm] = append(buckets[norm], r)
		}
	}
	groups := make([]LaneParentGroup, 0, len(order))
	for _, norm := range order {
		raw := rawKey[norm]
		lbl, wave, feat := describe(raw)
		groups = append(groups, buildLaneParentGroup(dim, raw, lbl, wave, feat, buckets[norm]))
	}
	slices.SortStableFunc(groups, func(a, b LaneParentGroup) int {
		if (a.Key == "") != (b.Key == "") {
			if a.Key == "" {
				return 1
			}
			return -1
		}
		if (a.Running > 0) != (b.Running > 0) {
			if a.Running > 0 {
				return -1
			}
			return 1
		}
		return 0
	})
	return groups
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
