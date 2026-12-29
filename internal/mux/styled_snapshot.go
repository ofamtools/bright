package mux

import (
	"strings"

	"ofam.dev/o-term/vt"
	"ofam.dev/o-term/vt/hyperlink"
)

// StyledPaneHistory holds an atomic copy-mode snapshot of a pane's full scrollback
// and active screen with both styled VT cells and matching plain-text lines.
type StyledPaneHistory struct {
	Styled     [][]vt.Cell
	Lines      []string
	Links      []vt.Link
	Cols       int
	Rows       int
	CurX       int
	CurY       int
	Scrollback int
}

// SnapshotStyledLines returns a deep copy of all scrollback rows followed by the
// pane's active screen rows with full VT cell styling preserved.
func (m *Multiplexer) SnapshotStyledLines(paneID string) ([][]vt.Cell, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return nil, err
	}
	return sess.snapshotStyledLines(), nil
}

// SnapshotStyledHistory returns an atomic styled + plain-text history snapshot
// including cursor coordinates and scrollback count.
func (m *Multiplexer) SnapshotStyledHistory(paneID string) (StyledPaneHistory, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return StyledPaneHistory{}, err
	}
	return sess.snapshotStyledHistory(), nil
}

func (s *paneSession) snapshotStyledLines() [][]vt.Cell {
	return s.term.StyledLines()
}

func (s *paneSession) snapshotStyledHistory() StyledPaneHistory {
	styled, lines, links, cols, rows, curX, curY, sb := s.term.StyledHistoryWithLinks()
	return StyledPaneHistory{
		Styled:     styled,
		Lines:      lines,
		Links:      links,
		Cols:       cols,
		Rows:       rows,
		CurX:       curX,
		CurY:       curY,
		Scrollback: sb,
	}
}

// SnapshotCopyHistory captures the richest available copy-mode history for paneID
// from any Backend via optional capability interfaces, preserving full VT cell styling
// whenever supported (in-process Multiplexer, custom styledSnapshotter, or daemon Client).
func SnapshotCopyHistory(b Backend, paneID string) (StyledPaneHistory, bool) {
	if b == nil || paneID == "" {
		return StyledPaneHistory{}, false
	}
	type styledHistorySnapper interface {
		SnapshotStyledHistory(id string) (StyledPaneHistory, error)
	}
	if sh, ok := b.(styledHistorySnapper); ok {
		if hist, err := sh.SnapshotStyledHistory(paneID); err == nil && len(hist.Lines) > 0 {
			return hist, true
		}
	}
	type historySnapper interface {
		SnapshotHistory(paneID string) (PaneHistory, error)
	}
	type styledSnapshotter interface {
		SnapshotStyledLines(id string) ([][]vt.Cell, error)
	}
	if ss, ok := b.(styledSnapshotter); ok {
		if rows, err := ss.SnapshotStyledLines(paneID); err == nil && len(rows) > 0 {
			ls := make([]string, len(rows))
			for i, r := range rows {
				ls[i] = vt.RowPlainText(r)
			}
			cx, cy, sb := 0, len(ls)-1, 0
			if hs, hasH := b.(historySnapper); hasH {
				if hist, err := hs.SnapshotHistory(paneID); err == nil && len(hist.Lines) == len(ls) {
					cx, cy, sb = hist.CurX, hist.CurY, hist.Scrollback
				}
			}
			return StyledPaneHistory{Styled: rows, Lines: ls, CurX: cx, CurY: cy, Scrollback: sb}, true
		}
	}
	type scrollbackSnapper interface {
		SnapshotCellsAt(paneID string, scrollOffset int, dst []vt.Cell) (vt.Snapshot, error)
	}
	if sbSnap, ok := b.(scrollbackSnapper); ok {
		if hist, ok := snapshotStyledFromCellsAt(sbSnap, paneID); ok {
			return hist, true
		}
	}
	if hs, ok := b.(historySnapper); ok {
		if hist, err := hs.SnapshotHistory(paneID); err == nil && len(hist.Lines) > 0 {
			return StyledPaneHistory{
				Lines:      hist.Lines,
				Cols:       hist.Cols,
				Rows:       hist.Rows,
				CurX:       hist.CurX,
				CurY:       hist.CurY,
				Scrollback: hist.Scrollback,
			}, true
		}
	}
	if snap, err := b.SnapshotCells(paneID, nil); err == nil {
		if st, ls := vt.SnapshotRows(snap, snap.Rows); len(ls) > 0 {
			return StyledPaneHistory{
				Styled: st,
				Lines:  ls,
				Links:  snap.Links,
				Cols:   snap.Cols,
				Rows:   snap.Rows,
				CurX:   snap.CursorX,
				CurY:   snap.CursorY,
			}, true
		}
	}
	if txt, err := b.SnapshotText(paneID); err == nil && txt != "" {
		ls := strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n")
		return StyledPaneHistory{Lines: ls, CurY: len(ls) - 1}, true
	}
	return StyledPaneHistory{}, false
}

func snapshotStyledFromCellsAt(sbSnap interface {
	SnapshotCellsAt(paneID string, scrollOffset int, dst []vt.Cell) (vt.Snapshot, error)
}, paneID string) (StyledPaneHistory, bool) {
	snap0, err := sbSnap.SnapshotCellsAt(paneID, 0, nil)
	if err != nil || snap0.Cols <= 0 || snap0.Rows <= 0 || len(snap0.Cells) < snap0.Cols*snap0.Rows {
		return StyledPaneHistory{}, false
	}
	sbLen := snap0.Scrollback
	startVirt := max(0, sbLen-2000)
	sbCount := sbLen - startVirt
	allStyled := make([][]vt.Cell, 0, sbCount+snap0.Rows)
	allLines := make([]string, 0, sbCount+snap0.Rows)
	var linkTable hyperlink.Table
	var remap []uint32
	remapRows := func(rows [][]vt.Cell, src []vt.Link) {
		if len(src) == 0 {
			return
		}
		remap = linkTable.RemapInto(remap, src)
		for _, row := range rows {
			for i := range row {
				if id := row[i].Link; id != 0 && int(id) < len(remap) {
					row[i].Link = remap[id]
				} else {
					row[i].Link = 0
				}
			}
		}
	}
	for virt := startVirt; virt < sbLen; virt += snap0.Rows {
		pageSnap, err := sbSnap.SnapshotCellsAt(paneID, sbLen-virt, nil)
		st, ls := vt.SnapshotRows(pageSnap, sbLen-virt)
		if err != nil || len(ls) == 0 {
			return StyledPaneHistory{}, false
		}
		remapRows(st, pageSnap.Links)
		allStyled = append(allStyled, st...)
		allLines = append(allLines, ls...)
	}
	st0, ls0 := vt.SnapshotRows(snap0, snap0.Rows)
	remapRows(st0, snap0.Links)
	allStyled = append(allStyled, st0...)
	allLines = append(allLines, ls0...)
	if len(allLines) == 0 {
		return StyledPaneHistory{}, false
	}
	return StyledPaneHistory{
		Styled: allStyled, Lines: allLines, Links: linkTable.All(),
		Cols: snap0.Cols, Rows: snap0.Rows,
		CurX: snap0.CursorX, CurY: sbCount + snap0.CursorY, Scrollback: sbCount,
	}, true
}
