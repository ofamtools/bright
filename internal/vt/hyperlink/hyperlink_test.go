package hyperlink

import (
	"bytes"
	"testing"
)

func TestParseAndWriteOSC8(t *testing.T) {
	l, ok := ParseOSC8("id=abc;https://example.com/path?a=1&b=2")
	if !ok || l.Params != "id=abc" || l.URI != "https://example.com/path?a=1&b=2" {
		t.Fatalf("unexpected parse: %+v ok=%v", l, ok)
	}
	var buf bytes.Buffer
	WriteOSC8(&buf, l)
	if got, want := buf.String(), "\x1b]8;id=abc;https://example.com/path?a=1&b=2\x1b\\"; got != want {
		t.Fatalf("WriteOSC8 = %q, want %q", got, want)
	}

	closeLink, ok := ParseOSC8(";")
	if !ok || !closeLink.Empty() {
		t.Fatalf("expected empty close link, got %+v ok=%v", closeLink, ok)
	}
	buf.Reset()
	WriteOSC8(&buf, closeLink)
	if got := buf.String(); got != "\x1b]8;;\x1b\\" {
		t.Fatalf("close WriteOSC8 = %q", got)
	}

	// Reject malformed payloads and control-character injection (C0, DEL, C1 as UTF-8 and as raw bytes).
	for _, bad := range []string{
		"no-semicolon",
		";https://evil.test/\x1b]0;pwn\x07",
		"id=\n;https://evil.test/",
		";https://evil.test/\u009c",
		";https://evil.test/\x7f",
		";https://evil.test/\x9c\x9b31m",
		"id=\x9b;https://evil.test/",
	} {
		if _, ok := ParseOSC8(bad); ok {
			t.Errorf("expected ParseOSC8(%q) to reject invalid payload", bad)
		}
	}
	for _, bad := range []Link{
		{URI: "https://evil\x1b\\"},
		{URI: "https://evil\x9c"},
		{URI: "https://example.com", Params: "id=\x9b"},
		{URI: "https://example.com", Params: "id=1;https://spoof.test"},
	} {
		buf.Reset()
		WriteOSC8(&buf, bad)
		if got := buf.String(); got != "\x1b]8;;\x1b\\" {
			t.Errorf("invalid link %+v must write close sequence, got %q", bad, got)
		}
	}
}

func TestTableInternCompactAndRuns(t *testing.T) {
	var tbl Table
	a := Link{URI: "https://a.example", Params: "id=1"}
	b := Link{URI: "https://b.example"}
	idA := tbl.Intern(a)
	idB := tbl.Intern(b)
	if idA == 0 || idB == 0 || idA == idB || tbl.Intern(a) != idA {
		t.Fatalf("unexpected IDs: a=%d b=%d", idA, idB)
	}
	if tbl.Intern(Link{}) != 0 {
		t.Fatal("empty link must intern to 0")
	}

	// Compact dropping a, keeping only b.
	cells := []uint32{0, idB, idB, 0}
	tbl.Compact(func(remap func(uint32) uint32) {
		for i := range cells {
			cells[i] = remap(cells[i])
		}
	})
	if tbl.Len() != 1 || cells[1] != 1 || cells[2] != 1 {
		t.Fatalf("compact failed: len=%d cells=%v", tbl.Len(), cells)
	}
	got, ok := tbl.Lookup(cells[1])
	if !ok || got != b {
		t.Fatalf("lookup after compact = %+v ok=%v, want %+v", got, ok, b)
	}

	// Sparse runs encode/decode round-trip.
	enc := EncodeRuns(len(cells), func(i int) uint32 { return cells[i] })
	if enc == "" {
		t.Fatal("expected non-empty encoded runs")
	}
	decoded := make([]uint32, len(cells))
	if err := DecodeRuns(enc, len(decoded), func(i int, id uint32) { decoded[i] = id }); err != nil {
		t.Fatalf("DecodeRuns: %v", err)
	}
	for i := range cells {
		if decoded[i] != cells[i] {
			t.Fatalf("decoded[%d] = %d, want %d", i, decoded[i], cells[i])
		}
	}
	if empty := EncodeRuns(4, func(int) uint32 { return 0 }); empty != "" {
		t.Fatalf("expected empty string when no links, got %q", empty)
	}
}
