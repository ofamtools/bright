package render

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
)

// RenderedIndicator captures one indicator drawn into the current Screen frame,
// along with both its own badge rectangle and the screen rectangle / identity of
// the owning record or widget.
type RenderedIndicator struct {
	Key        string
	Label      string
	Glyph      string
	ColorToken string
	Category   string
	Meaning    string
	BadgeRect  Rect
	OwnerRect  Rect
	OwnerRef   domain.Ref
	OwnerLabel string
}

// IndicatorOwner identifies one rendered owner tied to an indicator on screen.
type IndicatorOwner struct {
	Ref       domain.Ref
	Label     string
	OwnerRect Rect
	BadgeRect Rect
}

// IndicatorGroup aggregates all rendered instances of one indicator key on screen.
type IndicatorGroup struct {
	Spec       domain.IndicatorSpec
	Count      int
	OwnerRects []Rect
	BadgeRects []Rect
	OwnerRefs  []domain.Ref
	Owners     []IndicatorOwner
}

type indicatorScope struct {
	ref   domain.Ref
	label string
	rect  Rect
}

func newIndicatorScope(ref domain.Ref, label string, rect Rect) indicatorScope {
	return indicatorScope{ref: ref, label: label, rect: rect}
}

func (o indicatorScope) ownerRef() domain.Ref { return o.ref }
func (o indicatorScope) ownerLabel() string   { return o.label }
func (o indicatorScope) ownerRect() Rect      { return o.rect }

func (s *Screen) beginComposite() { s.compositeDepth++ }
func (s *Screen) endComposite() {
	if s.compositeDepth > 0 {
		s.compositeDepth--
	}
}

// SetIndicatorRecording enables or pauses frame-local indicator capture (e.g. while drawing modals).
func (s *Screen) SetIndicatorRecording(enabled bool) {
	s.recordingPaused = !enabled
}

// ClearIndicators clears the current frame's recorded indicators without touching the cell buffer.
func (s *Screen) ClearIndicators() {
	s.indicators = s.indicators[:0]
	s.ownerStack = s.ownerStack[:0]
}

// PushOwner pushes an owning record/widget scope onto the frame-local stack so any
// indicator rendered inside this scope inherits its OwnerRect, OwnerRef, and OwnerLabel.
func (s *Screen) PushOwner(ref domain.Ref, label string, rect Rect) {
	s.ownerStack = append(s.ownerStack, newIndicatorScope(ref, label, rect))
}

// PopOwner pops the most recent owning record/widget scope.
func (s *Screen) PopOwner() {
	if n := len(s.ownerStack); n > 0 {
		s.ownerStack = s.ownerStack[:n-1]
	}
}

// RecordIndicator records a rendered indicator for the current frame, inheriting
// any active PushOwner scope when OwnerRect/OwnerRef/OwnerLabel are unset.
func (s *Screen) RecordIndicator(ind RenderedIndicator) {
	if !s.shouldRecordIndicators() || ind.Key == "" {
		return
	}
	if n := len(s.ownerStack); n > 0 {
		top := s.ownerStack[n-1]
		if ind.OwnerRect.W <= 0 || ind.OwnerRect.H <= 0 {
			ind.OwnerRect = top.ownerRect()
		}
		if ind.OwnerRef.IsZero() {
			ind.OwnerRef = top.ownerRef()
		}
		if ind.OwnerLabel == "" {
			ind.OwnerLabel = top.ownerLabel()
		}
	}
	if ind.OwnerRect.W <= 0 || ind.OwnerRect.H <= 0 {
		ind.OwnerRect = ind.BadgeRect
	}
	if ind.BadgeRect.W <= 0 || ind.BadgeRect.H <= 0 {
		ind.BadgeRect = ind.OwnerRect
	}
	// Ignore indicators drawn entirely outside screen bounds.
	w, h := s.Size()
	if ind.BadgeRect.W <= 0 || ind.BadgeRect.H <= 0 ||
		ind.BadgeRect.X >= w || ind.BadgeRect.Y >= h ||
		ind.BadgeRect.X+ind.BadgeRect.W <= 0 || ind.BadgeRect.Y+ind.BadgeRect.H <= 0 {
		return
	}
	s.indicators = append(s.indicators, ind)
}

func indicatorFromSpec(spec domain.IndicatorSpec, badgeRect Rect) RenderedIndicator {
	return RenderedIndicator{
		Key:        spec.Key,
		Label:      spec.Label,
		Glyph:      spec.Glyph,
		ColorToken: spec.ColorToken,
		Category:   spec.Category,
		Meaning:    spec.Meaning,
		BadgeRect:  badgeRect,
	}
}

// DrawStatusChip draws a canonical status pill with its unique semantic color and
// records the indicator automatically on the current frame.
func (s *Screen) DrawStatusChip(x, y, maxX int, status string, pal Palette) int {
	spec, ok := domain.LookupStatusIndicator(status)
	if !ok {
		return s.DrawBadge(x, y, maxX, status, pal.Bg, pal.SemanticColor(status), true)
	}
	bg := ResolveIndicatorColor(spec.ColorToken, pal)
	text := spec.Glyph + " " + spec.Status
	if spec.Status == "" {
		text = spec.Glyph + " " + spec.Label
	}
	s.beginComposite()
	endX := s.DrawBadge(x, y, maxX, text, pal.Bg, bg, true)
	s.endComposite()
	if endX > x {
		s.RecordIndicator(indicatorFromSpec(spec, Rect{X: x, Y: y, W: endX - x, H: 1}))
	}
	return endX
}

func (s *Screen) maybeRecordBadgeIndicator(x, y, w int, label string) {
	if !s.shouldRecordIndicators() || w <= 0 {
		return
	}
	spec, ok := domain.LookupIndicatorLabel(label)
	if !ok {
		return
	}
	s.RecordIndicator(indicatorFromSpec(spec, Rect{X: x, Y: y, W: w, H: 1}))
}

func (s *Screen) maybeRecordTextIndicator(x, y, w int, text string) {
	if !s.shouldRecordIndicators() || w <= 0 {
		return
	}
	spec, ok := domain.LookupExactStatusText(text)
	if !ok {
		return
	}
	s.RecordIndicator(indicatorFromSpec(spec, Rect{X: x, Y: y, W: w, H: 1}))
}

func (s *Screen) recordStarIndicator(rect Rect) {
	if !s.shouldRecordIndicators() {
		return
	}
	if spec, ok := domain.LookupIndicatorByKey("badge:star"); ok {
		s.RecordIndicator(indicatorFromSpec(spec, rect))
	}
}

func (s *Screen) recordDotIndicator(dot domain.DotSpec, rect Rect) {
	if !s.shouldRecordIndicators() {
		return
	}
	dotSpec := domain.DotIndicatorSpec(dot.Kind, dot.Glyph, dot.Color, dot.Status)
	ind := indicatorFromSpec(dotSpec, rect)
	ind.OwnerRef = dot.Ref
	ind.OwnerLabel = dot.Label
	s.RecordIndicator(ind)

	if stSpec, ok := domain.LookupStatusIndicator(dot.Status); ok {
		stInd := indicatorFromSpec(stSpec, rect)
		stInd.OwnerRef = dot.Ref
		stInd.OwnerLabel = dot.Label
		s.RecordIndicator(stInd)
	}
}

// SnapshotIndicators returns an independent copy of every indicator rendered so far in this frame.
func (s *Screen) SnapshotIndicators() []RenderedIndicator {
	if len(s.indicators) == 0 {
		return nil
	}
	return slices.Clone(s.indicators)
}

// CaptureIndicatorsInPlace snapshots the current frame's rendered indicators into the screen's
// reusable buffer without cloning a return slice.
func (s *Screen) CaptureIndicatorsInPlace() {
	s.capturedIndicators = append(s.capturedIndicators[:0], s.indicators...)
}

// CaptureIndicators snapshots the current frame's rendered indicators (typically right before
// overlays/modals draw so covered items remain included) and returns a copy.
func (s *Screen) CaptureIndicators() []RenderedIndicator {
	s.CaptureIndicatorsInPlace()
	if len(s.capturedIndicators) == 0 {
		return nil
	}
	return slices.Clone(s.capturedIndicators)
}

// CapturedIndicators returns the last captured frame's indicators (or current frame's if none captured yet).
func (s *Screen) CapturedIndicators() []RenderedIndicator {
	if len(s.capturedIndicators) > 0 {
		return slices.Clone(s.capturedIndicators)
	}
	return s.SnapshotIndicators()
}

// AggregateIndicators groups the current frame's rendered indicators by Key with exact counts and owners.
func (s *Screen) AggregateIndicators() []IndicatorGroup {
	return AggregateIndicatorList(s.indicators)
}

// AggregateCapturedIndicators groups the last captured frame's indicators (including items later covered by modals).
func (s *Screen) AggregateCapturedIndicators() []IndicatorGroup {
	if len(s.capturedIndicators) > 0 {
		return AggregateIndicatorList(s.capturedIndicators)
	}
	return AggregateIndicatorList(s.indicators)
}

// AggregateIndicatorList groups any slice of RenderedIndicators by Key with deterministic ordering.
func AggregateIndicatorList(items []RenderedIndicator) []IndicatorGroup {
	if len(items) == 0 {
		return nil
	}
	byKey := make(map[string]*IndicatorGroup, len(items))
	order := make([]string, 0, len(items))
	seenRefByKey := make(map[string]map[domain.Ref]bool, len(items))
	for _, it := range items {
		g, ok := byKey[it.Key]
		if !ok {
			spec, known := domain.LookupIndicatorByKey(it.Key)
			if !known {
				spec = domain.IndicatorSpec{
					Key:        it.Key,
					Label:      cmp.Or(it.Label, it.Key),
					Glyph:      cmp.Or(it.Glyph, "◆"),
					Category:   cmp.Or(it.Category, "badge"),
					ColorToken: cmp.Or(it.ColorToken, "cyan"),
					Meaning:    it.Meaning,
				}
			} else {
				if it.Meaning != "" {
					spec.Meaning = it.Meaning
				}
				if it.ColorToken != "" {
					spec.ColorToken = it.ColorToken
				}
			}
			g = &IndicatorGroup{Spec: spec}
			byKey[it.Key] = g
			order = append(order, it.Key)
			seenRefByKey[it.Key] = map[domain.Ref]bool{}
		}
		g.Count++
		g.OwnerRects = append(g.OwnerRects, it.OwnerRect)
		g.BadgeRects = append(g.BadgeRects, it.BadgeRect)
		if !it.OwnerRef.IsZero() && !seenRefByKey[it.Key][it.OwnerRef] {
			seenRefByKey[it.Key][it.OwnerRef] = true
			g.OwnerRefs = append(g.OwnerRefs, it.OwnerRef)
		}
		g.Owners = append(g.Owners, IndicatorOwner{
			Ref:       it.OwnerRef,
			Label:     it.OwnerLabel,
			OwnerRect: it.OwnerRect,
			BadgeRect: it.BadgeRect,
		})
	}
	out := make([]IndicatorGroup, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	slices.SortFunc(out, func(a, b IndicatorGroup) int {
		return cmp.Or(
			cmp.Compare(indicatorCategoryRank(a.Spec.Category), indicatorCategoryRank(b.Spec.Category)),
			cmp.Compare(b.Count, a.Count),
			cmp.Compare(strings.ToLower(a.Spec.Label), strings.ToLower(b.Spec.Label)),
			cmp.Compare(a.Spec.Key, b.Spec.Key),
		)
	})
	return out
}

func indicatorCategoryRank(cat string) int {
	switch cat {
	case "lane", "task", "pane", "run", "pr", "question", "decision", "worktree":
		return 0
	case "priority":
		return 1
	case "signal", "badge":
		return 2
	case "dot":
		return 3
	default:
		return 4
	}
}

// SetHighlightIndicator sets the active indicator key to highlight on screen ("" clears).
func (s *Screen) SetHighlightIndicator(key string) {
	s.highlightIndicatorKey = strings.TrimSpace(key)
}

// ToggleHighlightIndicator toggles highlighting for key and returns whether it is now active.
func (s *Screen) ToggleHighlightIndicator(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" || s.highlightIndicatorKey == key {
		s.highlightIndicatorKey = ""
		return false
	}
	s.highlightIndicatorKey = key
	return true
}

// ClearHighlightIndicator disables active indicator highlighting.
func (s *Screen) ClearHighlightIndicator() {
	s.highlightIndicatorKey = ""
}

// HighlightIndicatorKey returns the currently highlighted indicator key, or "".
func (s *Screen) HighlightIndicatorKey() string {
	return s.highlightIndicatorKey
}

// HighlightIndicator paints a clear, unmistakable non-Focus highlight wash and badge accent
// over EVERY OwnerRect and BadgeRect matching key in the current frame.
// It NEVER paints pal.Focus or pal.FocusBg. Returns the count of highlighted matches.
func (s *Screen) HighlightIndicator(key string, pal Palette) int {
	key = strings.TrimSpace(key)
	if key == "" {
		return 0
	}
	source := s.indicators
	if len(source) == 0 {
		source = s.capturedIndicators
	}
	var matches []RenderedIndicator
	for _, ind := range source {
		if ind.Key == key {
			matches = append(matches, ind)
		}
	}
	if len(matches) == 0 {
		return 0
	}

	accent := pickHighlightAccent(matches[0].ColorToken, pal)
	washBG := pickHighlightWashBG(pal)
	badgeFG := pickHighlightBadgeFG(accent, pal)

	for _, ind := range matches {
		s.highlightOwnerRect(ind.OwnerRect, accent, washBG, pal)
		s.highlightBadgeRect(ind.BadgeRect, badgeFG, accent, pal)
	}
	return len(matches)
}

func pickHighlightAccent(token string, pal Palette) vt.Color {
	if token != "" {
		if c := ResolveIndicatorColor(token, pal); c != vt.ColorDefault && c != pal.TextDim && c != pal.Focus && c != pal.FocusBg && c != pal.Bg && c != pal.Surface {
			return c
		}
	}
	for _, c := range []vt.Color{pal.Cyan, pal.Amber, pal.Emerald, pal.Blue, pal.Violet, Hex("#38BDF8"), Hex("#F59E0B")} {
		if c != vt.ColorDefault && c != pal.Focus && c != pal.FocusBg {
			return c
		}
	}
	return Hex("#38BDF8")
}

func pickHighlightWashBG(pal Palette) vt.Color {
	for _, c := range []vt.Color{Hex("#1E2C42"), Hex("#243044"), Hex("#1B2A38"), pal.SurfaceHi} {
		if c != vt.ColorDefault && c != pal.Focus && c != pal.FocusBg && c != pal.Bg {
			return c
		}
	}
	return Hex("#1E2C42")
}

func pickHighlightBadgeFG(accent vt.Color, pal Palette) vt.Color {
	for _, c := range []vt.Color{pal.Bg, Hex("#11111B"), pal.Surface, pal.Text} {
		if c != vt.ColorDefault && c != accent && c != pal.Focus && c != pal.FocusBg {
			return c
		}
	}
	return Hex("#11111B")
}

func (s *Screen) highlightOwnerRect(r Rect, accent, washBG vt.Color, pal Palette) {
	w, h := s.Size()
	x0 := max(r.X, 0)
	y0 := max(r.Y, 0)
	x1 := min(r.X+r.W, w)
	y1 := min(r.Y+r.H, h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	isBox := (x1-x0) >= 4 && (y1-y0) >= 3
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := s.CellAt(x, y)
			onBorder := isBox && (x == x0 || x == x1-1 || y == y0 || y == y1-1)
			if onBorder {
				if isBoxRune(c.Rune) {
					c.FG = accent
					c.BG = washBG
					c.Attrs |= vt.AttrBold
				} else {
					c.BG = washBG
					if c.FG == vt.ColorDefault || c.FG == washBG || c.FG == pal.Focus {
						c.FG = accent
					}
					c.Attrs |= vt.AttrBold
				}
			} else {
				c.BG = washBG
				if c.FG == washBG {
					c.FG = pal.Text
				}
				c.Attrs |= vt.AttrBold
				if x == x0 && !isBox && (c.Rune == 0 || c.Rune == ' ') {
					c.Rune = '▎'
					c.FG = accent
					c.Width = 1
				}
			}
			// Hard guarantee: highlight NEVER emits pal.Focus or pal.FocusBg.
			if c.FG == pal.Focus || c.FG == pal.FocusBg {
				c.FG = accent
			}
			if c.BG == pal.Focus || c.BG == pal.FocusBg {
				c.BG = washBG
			}
			s.SetCell(x, y, c)
		}
	}
}

func (s *Screen) highlightBadgeRect(r Rect, badgeFG, accent vt.Color, pal Palette) {
	w, h := s.Size()
	x0 := max(r.X, 0)
	y0 := max(r.Y, 0)
	x1 := min(r.X+r.W, w)
	y1 := min(r.Y+r.H, h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := s.CellAt(x, y)
			c.FG = badgeFG
			c.BG = accent
			c.Attrs |= vt.AttrBold | vt.AttrUnderline
			if c.FG == pal.Focus || c.FG == pal.FocusBg {
				c.FG = Hex("#11111B")
			}
			if c.BG == pal.Focus || c.BG == pal.FocusBg {
				c.BG = Hex("#38BDF8")
			}
			s.SetCell(x, y, c)
		}
	}
}

func isBoxRune(r rune) bool {
	switch r {
	case '╭', '╮', '╰', '╯', '─', '│', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴', '┼':
		return true
	}
	return false
}
