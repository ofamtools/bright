package talk

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

func TestBodyRendersPromptAndResponseMarkdownWithDistinctLabelsAndIndent(t *testing.T) {
	now := time.Now()
	turn := domain.Record{
		Kind:      "turn",
		ID:        "turn-md-1",
		CreatedAt: now.Add(-5 * time.Minute),
		Props: map[string]any{
			"prompt":   "Check **bold prompt** and `code_sym`",
			"response": "Here is **bold reply**:\n- item one",
			"status":   "done",
		},
	}
	pal := render.DefaultPalette()
	lines := Body(Exchange{turn: turn}, Look{Now: now, Style: view.WithComponents}, 80, pal)

	scr := render.NewScreen(80, len(lines)+2)
	scr.BeginFrame(pal.Bg)
	for i, l := range lines {
		l.Draw(scr, 2, i, 76, pal.Cyan, pal)
	}
	var rendered []string
	for y := range len(lines) {
		var row strings.Builder
		for x := range 80 {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			row.WriteRune(r)
		}
		rendered = append(rendered, strings.TrimRight(row.String(), " "))
	}
	joined := strings.Join(rendered, "\n")

	// Distinct speaker pills at column 2 (x=2) with blank lines separating body.
	if len(lines) < 6 || lines[0].badge != " You " {
		t.Fatalf("expected distinct You badge header, got %+v", lines)
	}
	if lines[1].text != "" || lines[1].badge != "" || lines[1].md != nil {
		t.Fatalf("expected blank whitespace line after You label, got %+v", lines[1])
	}
	// Prompt rendered via markdown (no raw ** asterisks) and indented by bodyIndent.
	if strings.Contains(joined, "**bold prompt**") || !strings.Contains(joined, "bold prompt") {
		t.Fatalf("expected prompt rendered as markdown without raw **:\n%s", joined)
	}
	// Agent pill present with indented markdown response.
	foundAgent := false
	for i, l := range lines {
		if l.badge == " Agent " {
			foundAgent = true
			if i == 0 || lines[i-1].text != "" || lines[i-1].md != nil {
				t.Fatalf("expected blank whitespace line before Agent label")
			}
			if i+1 >= len(lines) || lines[i+1].text != "" || lines[i+1].md != nil {
				t.Fatalf("expected blank whitespace line after Agent label")
			}
		}
	}
	if !foundAgent {
		t.Fatalf("missing Agent badge pill:\n%s", joined)
	}
	if strings.Contains(joined, "**bold reply**") || !strings.Contains(joined, "bold reply") {
		t.Fatalf("expected agent response rendered as markdown:\n%s", joined)
	}
}

func TestCommandReceiptIsLiteralAndOnlyForSuccess(t *testing.T) {
	for _, status := range []string{"working", "failed", "done"} {
		turn := domain.Record{Kind: "turn", ID: "clear", Props: map[string]any{"prompt": "/clear", "status": status, "harness": "claude"}}
		lines := Body(Exchange{turn: turn}, Look{Now: time.Now(), Style: view.WithComponents}, 80, render.DefaultPalette())
		last := lines[len(lines)-1]
		if last.md != nil || strings.Contains(last.text, "*screen cleared*") != (status == "done") ||
			strings.Contains(last.text, "still working") != (status == "working") {
			t.Fatalf("%s: got %+v", status, last)
		}
	}
}

func TestDrawOnRendersMarkedChipsAndBrightHighlights(t *testing.T) {
	pal := render.DefaultPalette()
	scr := render.NewScreen(60, 4)
	scr.BeginFrame(pal.Surface)

	chipsLine := Line{chips: []chip{
		{text: "◈ Alpha", tone: "cyan", bold: true},
		{text: "◈ Beta", tone: "muted"},
	}}
	chipsLine.DrawOn(scr, 2, 0, 56, pal.Surface, pal.Cyan, pal)

	brightLine := Line{
		text: "hello world", fg: pal.Text, fgTone: "text", indent: bodyIndent,
		dim: true, marked: true,
		bright: []bool{true, true, true, true, true, false, false, false, false, false, false},
	}
	brightLine.DrawOn(scr, 2, 1, 56, pal.Surface, pal.Teal, pal)

	if got := scr.CellAt(3, 1); got.Rune != '▎' || got.BG != pal.Surface {
		t.Fatalf("expected marked bar ▎ on surface at x=3, got %+v", got)
	}
	if got := scr.CellAt(4, 1); got.Rune != 'h' || got.FG != pal.Text {
		t.Fatalf("expected bright 'h' at x=4, got %+v", got)
	}
	if got := scr.CellAt(10, 1); got.Rune != 'w' || got.FG != pal.Muted {
		t.Fatalf("expected muted 'w' at x=10, got %+v", got)
	}
	var row0 strings.Builder
	for x := range 60 {
		r := scr.CellAt(x, 0).Rune
		if r == 0 {
			r = ' '
		}
		row0.WriteRune(r)
	}
	if s := row0.String(); !strings.Contains(s, "◈ Alpha") || !strings.Contains(s, "◈ Beta") {
		t.Fatalf("expected topic chips on row 0, got %q", s)
	}
}

type senderSnap struct {
	page.Snapshot
	msgs   []domain.Record
	titles map[string]string
}

func (s senderSnap) Latest(kind string, limit int) []domain.Record {
	if kind == "message" {
		return s.msgs
	}
	return nil
}

func (s senderSnap) PaneTitle(id string) string { return s.titles[id] }

func TestLoadSendersSkipsQueuedOwnerMessage(t *testing.T) {
	snap := senderSnap{
		msgs: []domain.Record{
			{Kind: "message", ID: "m-owner", Props: map[string]any{"turnId": "t-owner", "from": "You", "fromPaneId": ""}},
			{Kind: "message", ID: "m-peer", Props: map[string]any{"turnId": "t-peer", "from": "Worker", "fromPaneId": "pane-2"}},
		},
		titles: map[string]string{"pane-2": "Sibling Agent"},
	}
	senders := LoadSenders(snap)

	ownerTurn := domain.Record{Kind: "turn", ID: "t-owner", Props: map[string]any{"prompt": "my queued prompt", "response": "ok"}}
	ownerEx := senders.Exchange(snap, ownerTurn)
	if ownerEx.From() != "" {
		t.Fatalf("queued owner message should have empty From, got %q", ownerEx.From())
	}
	lines := Body(ownerEx, Look{Now: time.Now(), Style: view.WithComponents}, 80, render.DefaultPalette())
	if len(lines) == 0 || lines[0].badge != " You " {
		t.Fatalf("queued owner turn badge = %q, want %q", lines[0].badge, " You ")
	}

	peerTurn := domain.Record{Kind: "turn", ID: "t-peer", Props: map[string]any{"prompt": "forwarded", "response": "ok"}}
	peerEx := senders.Exchange(snap, peerTurn)
	if peerEx.From() != "Sibling Agent" {
		t.Fatalf("peer message From = %q, want %q", peerEx.From(), "Sibling Agent")
	}
	peerLines := Body(peerEx, Look{Now: time.Now(), Style: view.WithComponents}, 80, render.DefaultPalette())
	if len(peerLines) == 0 || peerLines[0].badge != " Not you: Sibling Agent " {
		t.Fatalf("peer turn badge = %q, want %q", peerLines[0].badge, " Not you: Sibling Agent ")
	}
}
