package daemon

import (
	"encoding/json"
	"testing"

	"bright/internal/vt"
)

func TestSnapshotWirePreservesOSC8HyperlinksAndBackwardCompat(t *testing.T) {
	term := vt.New(30, 3)
	_, _ = term.Write([]byte("see \x1b]8;id=w1;https://wire.example\x1b\\link\x1b]8;;\x1b\\ ok"))
	snap := term.Snapshot(nil)

	wire := snapshotWire{
		Cols:          snap.Cols,
		Rows:          snap.Rows,
		CursorX:       snap.CursorX,
		CursorY:       snap.CursorY,
		CursorVisible: snap.CursorVisible,
		Title:         snap.Title,
		Epoch:         snap.Epoch,
		Scrollback:    snap.Scrollback,
		ScrollOffset:  snap.ScrollOffset,
		CellsB64:      EncodeCells(snap.Cells),
		Links:         snap.Links,
		CellLinksB64:  encodeCellLinks(snap.Cells),
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got snapshotWire
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	cells, err := DecodeCells(got.CellsB64, nil)
	if err != nil {
		t.Fatalf("DecodeCells: %v", err)
	}
	if err := vt.DecodeCellLinks(got.CellLinksB64, cells); err != nil {
		t.Fatalf("DecodeCellLinks: %v", err)
	}
	decoded := vt.Snapshot{Cols: got.Cols, Rows: got.Rows, Cells: cells, Links: got.Links}
	if l, ok := decoded.LinkAt(4, 0); !ok || l.URI != "https://wire.example" || l.Params != "id=w1" {
		t.Fatalf("decoded wire link = %+v ok=%v", l, ok)
	}
	if _, ok := decoded.LinkAt(0, 0); ok {
		t.Fatal("expected cell (0,0) to have no link")
	}

	// Older daemon omitting links & cellLinksB64 still decodes cleanly.
	legacy := snapshotWire{Cols: snap.Cols, Rows: snap.Rows, CellsB64: EncodeCells(snap.Cells)}
	if legacyCells, err := DecodeCells(legacy.CellsB64, nil); err != nil || len(legacyCells) != len(snap.Cells) {
		t.Fatalf("legacy DecodeCells failed: len=%d err=%v", len(legacyCells), err)
	}
}
