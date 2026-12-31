package keyboxes

import "ofam.dev/mabuchii/internal/render"

// PlacedPill stores one wrapped keycap pill with its virtual coordinates inside GridLayout.
type PlacedPill struct {
	Pill                      Pill
	CardRow, CardCol, PillRow int
	Rect                      render.Rect
}

// PlacedCard stores one bordered card and all of its wrapped pills in virtual coordinates.
type PlacedCard struct {
	Card                    Card
	CardIdx, Row, Col, Rows int
	Rect                    render.Rect
	Pills                   []PlacedPill
}

// GridLayout holds the responsive multi-column card geometry and flat pill index for 2D navigation.
type GridLayout struct {
	Cols, Width, TotalH int
	Cards               []PlacedCard
	Pills               []PlacedPill
}

// ColumnsForWidth picks the responsive column count matching the 5-column layout.
func ColumnsForWidth(w int) int {
	switch {
	case w >= 148:
		return 5
	case w >= 118:
		return 4
	case w >= 88:
		return 3
	case w >= 58:
		return 2
	default:
		return 1
	}
}

// ComputeLayout arranges cards into an equal-height-per-row responsive grid of wrapped keycap pills.
func ComputeLayout(cards []Card, width int) GridLayout {
	if width <= 0 {
		return GridLayout{}
	}
	cols := ColumnsForWidth(width)
	if len(cards) > 0 && len(cards) < cols {
		cols = len(cards)
	}
	avail := max(cols*4, width-(cols-1))
	base, rem := avail/cols, avail%cols
	colW, colX, x := make([]int, cols), make([]int, cols), 0
	for i := range cols {
		w := base
		if i < rem {
			w++
		}
		colW[i], colX[i], x = w, x, x+w+1
	}

	lay := GridLayout{Cols: cols, Width: width, Cards: make([]PlacedCard, 0, len(cards))}
	curY := 0
	for start := 0; start < len(cards); start += cols {
		end, rowIdx, rowH := min(len(cards), start+cols), start/cols, 5
		rowCards := make([]PlacedCard, 0, end-start)
		for i := start; i < end; i++ {
			col := i - start
			cw, innerW := colW[col], max(4, colW[col]-4)
			placed, rows := wrapPills(cards[i].Pills, colX[col]+2, curY+3, innerW, rowIdx, col)
			natH := 4 + max(1, rows)
			rowH = max(rowH, natH)
			rowCards = append(rowCards, PlacedCard{
				Card: cards[i], CardIdx: i, Row: rowIdx, Col: col, Rows: rows,
				Rect: render.Rect{X: colX[col], Y: curY, W: cw, H: natH}, Pills: placed,
			})
		}
		for j := range rowCards {
			rowCards[j].Rect.H = rowH
			lay.Cards = append(lay.Cards, rowCards[j])
			lay.Pills = append(lay.Pills, rowCards[j].Pills...)
		}
		curY += rowH
		if end < len(cards) {
			curY++
		}
	}
	lay.TotalH = curY
	return lay
}

func wrapPills(pills []Pill, startX, startY, innerW, cardRow, cardCol int) ([]PlacedPill, int) {
	if len(pills) == 0 {
		return nil, 0
	}
	out := make([]PlacedPill, 0, len(pills))
	cx, row := 0, 0
	for _, pl := range pills {
		pw := min(innerW, render.StringWidth(pillBadgeLabel(pl))+2)
		if cx > 0 && cx+pw > innerW {
			cx, row = 0, row+1
		}
		out = append(out, PlacedPill{
			Pill: pl, CardRow: cardRow, CardCol: cardCol, PillRow: row,
			Rect: render.Rect{X: startX + cx, Y: startY + row, W: pw, H: 1},
		})
		cx += pw + 1
	}
	return out, row + 1
}

func (l GridLayout) ClampFocus(idx int) int {
	if len(l.Pills) == 0 {
		return 0
	}
	return max(0, min(idx, len(l.Pills)-1))
}

func (l GridLayout) FocusedPill(idx int) (PlacedPill, bool) {
	if len(l.Pills) == 0 {
		return PlacedPill{}, false
	}
	return l.Pills[l.ClampFocus(idx)], true
}

func (l GridLayout) StepHorizontal(idx, delta int) int {
	return l.ClampFocus(l.ClampFocus(idx) + delta)
}

func (l GridLayout) StepVertical(idx, dir int) int {
	if len(l.Pills) == 0 || dir == 0 {
		return 0
	}
	cur := l.Pills[l.ClampFocus(idx)]
	card, targetX := l.Cards[cur.Pill.CardIdx], cur.Rect.X+cur.Rect.W/2
	if nextRow := cur.PillRow + dir; nextRow >= 0 && nextRow < card.Rows {
		if pick, ok := nearestInRow(card.Pills, nextRow, targetX); ok {
			return pick
		}
	}
	step, maxRow := 1, 0
	if dir < 0 {
		step = -1
	}
	for _, c := range l.Cards {
		maxRow = max(maxRow, c.Row)
	}
	for r := card.Row + step; r >= 0 && r <= maxRow; r += step {
		bestDist, found, target := 1<<30, false, PlacedCard{}
		for _, c := range l.Cards {
			if c.Row == r && len(c.Pills) > 0 {
				if d := max(c.Col-card.Col, card.Col-c.Col); d < bestDist {
					bestDist, found, target = d, true, c
				}
			}
		}
		if found {
			wantRow := 0
			if step < 0 {
				wantRow = target.Rows - 1
			}
			if pick, ok := nearestInRow(target.Pills, wantRow, targetX); ok {
				return pick
			}
		}
	}
	return cur.Pill.FlatIdx
}

func nearestInRow(pills []PlacedPill, row, targetX int) (int, bool) {
	bestDist, bestIdx, found := 1<<30, 0, false
	for _, pp := range pills {
		if pp.PillRow == row {
			cx := pp.Rect.X + pp.Rect.W/2
			if d := max(cx-targetX, targetX-cx); d < bestDist {
				bestDist, bestIdx, found = d, pp.Pill.FlatIdx, true
			}
		}
	}
	return bestIdx, found
}

func (l GridLayout) StepCard(idx, delta int) int {
	if len(l.Pills) == 0 || delta == 0 {
		return 0
	}
	curCard, step := l.Pills[l.ClampFocus(idx)].Pill.CardIdx, 1
	if delta < 0 {
		step = -1
	}
	for ci := curCard + step; ci >= 0 && ci < len(l.Cards); ci += step {
		if len(l.Cards[ci].Pills) > 0 {
			return l.Cards[ci].Pills[0].Pill.FlatIdx
		}
	}
	return l.ClampFocus(idx)
}

func (l GridLayout) CardFirstPill(cardIdx int) (int, bool) {
	if cardIdx < 0 || cardIdx >= len(l.Cards) || len(l.Cards[cardIdx].Pills) == 0 {
		return 0, false
	}
	return l.Cards[cardIdx].Pills[0].Pill.FlatIdx, true
}

func (l GridLayout) FindPillByKey(keySeq string) (int, bool) {
	for _, pp := range l.Pills {
		if pp.Pill.Key == keySeq {
			return pp.Pill.FlatIdx, true
		}
	}
	return 0, false
}

func (l GridLayout) ClampScroll(scrollY, viewH int) int {
	if viewH <= 0 || l.TotalH <= viewH {
		return 0
	}
	return max(0, min(scrollY, l.TotalH-viewH))
}

func (l GridLayout) EnsureVisible(scrollY, viewH, focusIdx int) int {
	if viewH <= 0 || len(l.Pills) == 0 {
		return 0
	}
	pp := l.Pills[l.ClampFocus(focusIdx)]
	card := l.Cards[pp.Pill.CardIdx]
	topNeed, botNeed := pp.Rect.Y, pp.Rect.Y+1
	if pp.PillRow == 0 {
		topNeed = card.Rect.Y
	}
	if pp.PillRow == card.Rows-1 {
		botNeed = card.Rect.Y + card.Rect.H
	}
	if topNeed < scrollY {
		scrollY = topNeed
	} else if botNeed > scrollY+viewH {
		scrollY = botNeed - viewH
	}
	return l.ClampScroll(scrollY, viewH)
}
