package replay

import (
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type stubSnapshot struct {
	page.Snapshot
	settings  []domain.Record
	panes     map[string]domain.Record
	paneAlive map[string]bool
	now       time.Time
	search    string
}

func (s stubSnapshot) Search() string { return s.search }
func (stubSnapshot) FilterMode(string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(nil, "")
}

func (stubSnapshot) Flag(_ string, fallback bool) bool { return fallback }

func (s stubSnapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind == "setting" {
		return slices.Values(s.settings)
	}
	return slices.Values([]domain.Record(nil))
}

func (s stubSnapshot) Current(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "pane" && s.panes != nil {
		rec, ok := s.panes[ref.ID]
		return rec, ok
	}
	return domain.Record{}, false
}

func (s stubSnapshot) PaneAlive(id string) bool {
	if s.paneAlive == nil {
		return true
	}
	return s.paneAlive[id]
}

func (s stubSnapshot) PaneTitle(id string) string {
	if rec, ok := s.panes[id]; ok {
		if t := rec.StringProp("title"); t != "" {
			return t
		}
	}
	return id
}

func (s stubSnapshot) Now() time.Time {
	if s.now.IsZero() {
		return time.Date(2026, 12, 24, 14, 30, 0, 0, time.UTC)
	}
	return s.now
}

func snapWithMargin(margin any) stubSnapshot {
	return stubSnapshot{
		settings: []domain.Record{
			{Kind: "setting", ID: "ui.scrolloff", Props: map[string]any{"value": margin}},
		},
	}
}

func newTestPage(t *testing.T) (*Page, string) {
	t.Helper()
	p := New()
	runDir := filepath.Join(t.TempDir(), "replays")
	p.session.setRunDir(runDir)
	return p, runDir
}

func TestLoadConversationReplayStringAndObjectSaveLossless(t *testing.T) {
	dir := t.TempDir()

	// 1) String-based user turns (matches real 2026-12-24-git-for-rules-conversation-replay.json)
	strPath := filepath.Join(dir, "conv-string.json")
	rawStr := `{
  "schema": "ConversationReplay/1",
  "title": "Git for Rules",
  "replayNotes": {"keep": true},
  "turnCount": 2,
  "turns": [
    {"index": 1, "id": "turn-01", "topic": "Locate", "user": "Where is the engine?", "assistant": "In proj/rules"},
    {"index": 2, "id": "turn-02", "topic": "Design", "user": "Add lock-on-run", "assistant": "Done", "enabled": false}
  ]
}`
	if err := os.WriteFile(strPath, []byte(rawStr), 0o644); err != nil {
		t.Fatal(err)
	}
	var sess replaySession
	sess = newReplaySession()
	if err := sess.loadFile(strPath); err != nil {
		t.Fatalf("loadFile string turns: %v", err)
	}
	if sess.stepCount() != 2 {
		t.Fatalf("got %d steps, want 2", sess.stepCount())
	}
	st0, _ := sess.stepAt(0)
	st1, _ := sess.stepAt(1)
	if st0.Prompt() != "Where is the engine?" || !st0.Enabled() {
		t.Fatalf("step 0 = %q enabled=%v", st0.Prompt(), st0.Enabled())
	}
	if st1.Prompt() != "Add lock-on-run" || st1.Enabled() {
		t.Fatalf("step 1 = %q enabled=%v", st1.Prompt(), st1.Enabled())
	}

	// Edit prompt and toggle enabled, then save back and verify lossless preservation
	sess.setStepPrompt(0, "Where is the updated engine?")
	sess.toggleStepEnabled(1)
	if err := sess.saveChecklist(); err != nil {
		t.Fatalf("saveChecklist: %v", err)
	}
	savedBytes, err := os.ReadFile(strPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(savedBytes, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["replayNotes"] == nil {
		t.Fatal("lost replayNotes on saveChecklist")
	}
	turns := parsed["turns"].([]any)
	t0 := turns[0].(map[string]any)
	t1 := turns[1].(map[string]any)
	if t0["user"] != "Where is the updated engine?" || t0["assistant"] != "In proj/rules" {
		t.Fatalf("turn 0 corrupted: %#v", t0)
	}
	if t1["enabled"] != true || t1["assistant"] != "Done" {
		t.Fatalf("turn 1 corrupted: %#v", t1)
	}

	// 2) Object-based user turns: user: {"text": "..."}
	objPath := filepath.Join(dir, "conv-object.json")
	rawObj := `{
  "schema": "ConversationReplay/1",
  "title": "Object Turns",
  "turns": [
    {"turn": 1, "topic": "Intro", "user": {"text": "Hello agent", "meta": "keep-me"}, "assistant": {"text": "Hi!"}}
  ]
}`
	if err := os.WriteFile(objPath, []byte(rawObj), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sess.loadFile(objPath); err != nil {
		t.Fatalf("loadFile object turns: %v", err)
	}
	st0, _ = sess.stepAt(0)
	if st0.Prompt() != "Hello agent" || !st0.Enabled() {
		t.Fatalf("object step 0 = %q enabled=%v", st0.Prompt(), st0.Enabled())
	}
	sess.setStepPrompt(0, "Hello updated agent")
	sess.toggleStepEnabled(0)
	if err := sess.saveChecklist(); err != nil {
		t.Fatalf("saveChecklist object: %v", err)
	}
	savedBytes, err = os.ReadFile(objPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(savedBytes, &parsed); err != nil {
		t.Fatal(err)
	}
	t0 = parsed["turns"].([]any)[0].(map[string]any)
	uObj := t0["user"].(map[string]any)
	if uObj["text"] != "Hello updated agent" || uObj["meta"] != "keep-me" || t0["enabled"] != false {
		t.Fatalf("object turn not preserved: %#v", t0)
	}
}

func TestLoadStepsMessagesAndPlainTextFormats(t *testing.T) {
	dir := t.TempDir()
	sess := newReplaySession()

	// steps JSON
	stepsPath := filepath.Join(dir, "steps.json")
	if err := os.WriteFile(stepsPath, []byte(`{"title":"My Steps","steps":[{"id":"s1","title":"One","prompt":"First prompt","enabled":true},{"id":"s2","title":"Two","prompt":"Second prompt","enabled":false}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sess.loadFile(stepsPath); err != nil {
		t.Fatal(err)
	}
	if sess.stepCount() != 2 || sess.enabledCount() != 1 {
		t.Fatalf("steps format: count=%d enabled=%d", sess.stepCount(), sess.enabledCount())
	}

	// messages JSON (filters role == "user" only)
	msgsPath := filepath.Join(dir, "messages.json")
	if err := os.WriteFile(msgsPath, []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"User one"},{"role":"assistant","content":"Reply one"},{"role":"user","text":"User two"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sess.loadFile(msgsPath); err != nil {
		t.Fatal(err)
	}
	if sess.stepCount() != 2 {
		t.Fatalf("messages format: got %d steps, want 2", sess.stepCount())
	}
	st0, _ := sess.stepAt(0)
	st1, _ := sess.stepAt(1)
	if st0.Prompt() != "User one" || st1.Prompt() != "User two" {
		t.Fatalf("messages prompts = %q, %q", st0.Prompt(), st1.Prompt())
	}

	// plain text / markdown separated by blank lines or ---
	txtPath := filepath.Join(dir, "prompts.md")
	if err := os.WriteFile(txtPath, []byte("First paragraph\nwith two lines\n\nSecond paragraph\n---\nThird section\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sess.loadFile(txtPath); err != nil {
		t.Fatal(err)
	}
	if sess.stepCount() != 3 {
		t.Fatalf("plain text: got %d steps, want 3", sess.stepCount())
	}
	st0, _ = sess.stepAt(0)
	st1, _ = sess.stepAt(1)
	st2, _ := sess.stepAt(2)
	if st0.Prompt() != "First paragraph\nwith two lines" || st1.Prompt() != "Second paragraph" || st2.Prompt() != "Third section" {
		t.Fatalf("plain text prompts = %q | %q | %q", st0.Prompt(), st1.Prompt(), st2.Prompt())
	}
}

func TestDotStepperScrollOffMarginExactBehavior(t *testing.T) {
	// Default margin = 3 when setting absent
	if got := dotScrollMargin(stubSnapshot{}); got != 3 {
		t.Fatalf("default dotScrollMargin = %d, want 3", got)
	}
	if got := dotScrollMargin(snapWithMargin(0)); got != 0 {
		t.Fatalf("dotScrollMargin(0) = %d, want 0", got)
	}
	if got := dotScrollMargin(snapWithMargin("2")); got != 2 {
		t.Fatalf("dotScrollMargin(\"2\") = %d, want 2", got)
	}
	if got := dotScrollMargin(snapWithMargin(-5)); got != 0 {
		t.Fatalf("dotScrollMargin(-5) = %d, want 0", got)
	}

	// Trace n=15, vis=9, margin=3 across full right traversal then full left traversal
	const n, vis, margin = 15, 9, 3
	var d dotStepper
	d.reconcile(n, vis, margin)

	wantRightOffsets := []int{
		0, // focus 0
		0, // focus 1
		0, // focus 2
		0, // focus 3
		0, // focus 4
		0, // focus 5 (3 visible dots ahead: 6,7,8)
		1, // focus 6 -> shift! window [1..9] (3 ahead: 7,8,9)
		2, // focus 7 -> window [2..10]
		3, // focus 8 -> window [3..11]
		4, // focus 9 -> window [4..12]
		5, // focus 10 -> window [5..13]
		6, // focus 11 -> window [6..14] (right overflow exhausted!)
		6, // focus 12 -> no right ghost, steps freely
		6, // focus 13 -> steps freely
		6, // focus 14 -> reaches last real dot
	}
	for f := 0; f < n; f++ {
		if f > 0 {
			d.step(1, n, vis, margin)
		}
		if d.focusIdx() != f || d.offsetIdx() != wantRightOffsets[f] {
			t.Fatalf("step right focus=%d: got (focus=%d, offset=%d), want (focus=%d, offset=%d)",
				f, d.focusIdx(), d.offsetIdx(), f, wantRightOffsets[f])
		}
	}
	if d.hasRightOverflow(n, vis) {
		t.Fatal("right overflow must be exhausted at focus=14")
	}
	if !d.hasLeftOverflow() {
		t.Fatal("left overflow must exist at offset=6")
	}

	// Step left back from 14 -> 0
	wantLeftOffsets := map[int]int{
		13: 6,
		12: 6,
		11: 6,
		10: 6,
		9:  6, // 3 visible dots behind: 6,7,8
		8:  5, // shift! window [5..13]
		7:  4,
		6:  3,
		5:  2,
		4:  1,
		3:  0, // left overflow exhausted!
		2:  0,
		1:  0,
		0:  0,
	}
	for f := n - 2; f >= 0; f-- {
		d.step(-1, n, vis, margin)
		if d.focusIdx() != f || d.offsetIdx() != wantLeftOffsets[f] {
			t.Fatalf("step left focus=%d: got (focus=%d, offset=%d), want (focus=%d, offset=%d)",
				f, d.focusIdx(), d.offsetIdx(), f, wantLeftOffsets[f])
		}
	}
	if d.hasLeftOverflow() {
		t.Fatal("left overflow must be exhausted at focus=0")
	}

	// Interior motion: place window at offset=3 (visible [3..11]), interior is [6..8].
	// Moving within [6..8] must NEVER change offset.
	d.jump(8, n, vis, margin) // offset becomes 3
	if d.offsetIdx() != 3 {
		t.Fatalf("after jump(8): offset=%d, want 3", d.offsetIdx())
	}
	d.step(-1, n, vis, margin) // focus 7
	d.step(-1, n, vis, margin) // focus 6
	d.step(1, n, vis, margin)  // focus 7
	d.step(1, n, vis, margin)  // focus 8
	if d.offsetIdx() != 3 {
		t.Fatalf("interior motion shifted offset to %d, want 3", d.offsetIdx())
	}
}

func TestDotStripNoHorizontalJitterAndExclusiveFocusColor(t *testing.T) {
	pal := render.DefaultPalette()
	steps := make([]replayStep, 12)
	statuses := []string{statusPending, statusRunning, statusDone, statusNeedsInput, statusError, statusPending}
	for i := range steps {
		st := newReplayStep(fmt.Sprintf("s%d", i+1), "", fmt.Sprintf("Prompt %d", i+1), i != 5)
		switch statuses[i%len(statuses)] {
		case statusRunning:
			st.markRunning(time.Now())
		case statusDone:
			st.markDone(time.Now(), "ok")
		case statusNeedsInput:
			st.markNeedsInput(time.Now(), "question?")
		case statusError:
			st.markError(time.Now(), "", "boom")
		}
		steps[i] = st
	}

	// Width fits 7 real dots + 2-cell left/right ghost slots = 4 + 13 = 17 cells
	const availW = 17
	vis := maxVisibleDots(availW, len(steps))
	if vis != 7 {
		t.Fatalf("maxVisibleDots(%d, %d) = %d, want 7", availW, len(steps), vis)
	}

	renderRow := func(focus int) (*render.Screen, dotStepper) {
		var d dotStepper
		d.jump(focus, len(steps), vis, 2)
		scr := render.NewScreen(availW, 1)
		scr.BeginFrame(pal.Surface)
		d.drawStrip(scr, 0, 0, availW, steps, pal, pal.Surface)
		return scr, d
	}

	// At focus=0: no left ghost (blank at x=0), right ghost at x=16, first real dot at x=2
	scr0, _ := renderRow(0)
	if scr0.CellAt(0, 0).Rune == dotGhostRune {
		t.Fatal("unexpected left ghost at offset=0")
	}
	if scr0.CellAt(16, 0).Rune != dotGhostRune || scr0.CellAt(16, 0).Attrs&vt.AttrDim == 0 {
		t.Fatalf("expected dimmed right ghost at x=16, got %+v", scr0.CellAt(16, 0))
	}
	if scr0.CellAt(2, 0).BG != pal.Focus || scr0.CellAt(2, 0).FG != pal.Bg {
		t.Fatalf("expected focused real dot at x=2, got %+v", scr0.CellAt(2, 0))
	}

	// At focus=6 (middle): BOTH left ghost at x=0 and right ghost at x=16, first real dot STILL at x=2!
	scrMid, dMid := renderRow(6)
	if scrMid.CellAt(0, 0).Rune != dotGhostRune || scrMid.CellAt(16, 0).Rune != dotGhostRune {
		t.Fatalf("expected both ghosts at middle window (offset=%d)", dMid.offsetIdx())
	}
	// Verify NO ghost dot has pal.Focus and ONLY the focused real dot has pal.Focus!
	focusCount := 0
	for x := 0; x < availW; x++ {
		cell := scrMid.CellAt(x, 0)
		if cell.BG == pal.Focus || cell.FG == pal.Focus {
			focusCount++
			if cell.Rune == dotGhostRune {
				t.Fatalf("focus landed on ghost dot at x=%d", x)
			}
		}
	}
	if focusCount != 1 {
		t.Fatalf("expected exactly 1 cell with pal.Focus, got %d", focusCount)
	}
	// Verify real dot grid starts at exact same X (x=2) across all offsets (zero jitter)
	if scrMid.CellAt(2, 0).Rune == ' ' || scrMid.CellAt(2, 0).Rune == dotGhostRune {
		t.Fatalf("real dot grid shifted horizontally: x=2 has %q", scrMid.CellAt(2, 0).Rune)
	}
}

func TestAutoPlaySkipsDisabledPausesOnQuestionAndSavesFullOutput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "replay.json")
	raw := `{"title":"Auto Test","steps":[
		{"id":"s1","title":"One","prompt":"Prompt one","enabled":true},
		{"id":"s2","title":"Two","prompt":"Prompt two","enabled":false},
		{"id":"s3","title":"Three","prompt":"Prompt three","enabled":true},
		{"id":"s4","title":"Four","prompt":"Prompt four","enabled":true}
	]}`
	if err := os.WriteFile(file, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	p, runDir := newTestPage(t)
	snap := stubSnapshot{
		panes:     map[string]domain.Record{"pane-1": {Kind: "pane", ID: "pane-1", Props: map[string]any{"status": "idle", "title": "claude"}}},
		paneAlive: map[string]bool{"pane-1": true},
	}

	// Submit before setup opens ReplaySetup
	effs := p.Do(page.Command{Name: "submit"}, snap)
	if len(effs) != 1 {
		t.Fatalf("submit without pane: got %#v", effs)
	}
	if _, ok := effs[0].(page.ReplaySetup); !ok {
		t.Fatalf("expected ReplaySetup effect, got %T", effs[0])
	}

	// Configure replay
	p.Do(page.Settle{W: 100, H: 30}, snap)
	p.Do(page.ReplayConfigured{File: file, Target: "claude", Harness: "claude", PaneID: "pane-1", Template: "%s\n"}, snap)
	if p.Facts(snap).Extra["hasPane"] != "true" {
		t.Fatalf("expected hasPane=true, got %+v", p.Facts(snap).Extra)
	}

	// Turn Auto-Play ON -> submits step 0 immediately
	effs = p.Do(page.Command{Name: "toggle_auto"}, snap)
	sub, ok := findSubmit(effs)
	if !ok || sub.StepIdx != 0 || sub.Text != "Prompt one" || sub.Template != "%s\n" {
		t.Fatalf("expected auto-play submit step 0, got %#v", effs)
	}

	// Step 0 completes with a large 25KB untruncated output -> skips disabled step 1, auto-submits step 2!
	bigOutput := strings.Repeat("line of full untruncated terminal output 0123456789\n", 500)
	effs = p.Do(page.ReplayPaneEvent{Pane: "pane-1", Status: "idle", Output: bigOutput}, snap)
	sub, ok = findSubmit(effs)
	if !ok || sub.StepIdx != 2 || sub.Text != "Prompt three" {
		t.Fatalf("expected auto-play to skip disabled step 1 and submit step 2, got %#v", effs)
	}
	if p.dots.focusIdx() != 2 {
		t.Fatalf("focus should move to step 2, got %d", p.dots.focusIdx())
	}

	// Step 2 asks a question -> MUST pause auto-play, save full output, mark needs_input
	effs = p.Do(page.ReplayPaneEvent{Pane: "pane-1", Status: "needs_input", AskingQuestion: true, Output: "Which option do you prefer?"}, snap)
	if p.Facts(snap).Extra["autoPlay"] != "false" {
		t.Fatal("autoPlay must pause when agent asks a question")
	}
	st2, _ := p.session.stepAt(2)
	if st2.Status() != statusNeedsInput || st2.Output() != "Which option do you prefer?" {
		t.Fatalf("step 2 state=%q output=%q", st2.Status(), st2.Output())
	}
	if !hasStatusContaining(effs, "asking a question") {
		t.Fatalf("expected pause status message, got %#v", effs)
	}

	// Verify auto-saved ReplayRun/1 JSON on disk contains FULL untruncated output!
	entries, err := os.ReadDir(runDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 saved run file in %s, got %v (err=%v)", runDir, entries, err)
	}
	runBytes, err := os.ReadFile(filepath.Join(runDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var saved runFileDTO
	if err := json.Unmarshal(runBytes, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Schema != "ReplayRun/1" || len(saved.Steps) != 4 {
		t.Fatalf("unexpected run snapshot: schema=%q steps=%d", saved.Schema, len(saved.Steps))
	}
	if saved.Steps[0].Output != bigOutput {
		t.Fatalf("step 0 output truncated! got %d bytes, want %d bytes", len(saved.Steps[0].Output), len(bigOutput))
	}
	if saved.Steps[2].Status != statusNeedsInput || saved.Steps[2].Output != "Which option do you prefer?" {
		t.Fatalf("saved step 2 = %+v", saved.Steps[2])
	}
}

func TestChecklistEditorCrudReorderAndModeSync(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "steps.json")
	if err := os.WriteFile(file, []byte(`{"steps":[{"id":"s1","title":"A","prompt":"Alpha"},{"id":"s2","title":"B","prompt":"Beta"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	p.Do(page.Settle{W: 110, H: 30}, snap)
	p.Do(page.ReplayConfigured{File: file, PaneID: "pane-1"}, snap)

	// Step to index 1 in Player mode, then switch to Editor -> focus preserved!
	p.Do(page.Command{Name: "step_next"}, snap)
	p.Do(page.Command{Name: "toggle_editor"}, snap)
	f := p.Facts(snap)
	if f.Extra["mode"] != modeEditor || f.Cursor.At != 1 || f.Cursor.Size != 2 {
		t.Fatalf("editor facts = %+v", f)
	}

	// Add step -> inserts at index 2 and opens ReplayEditStep
	effs := p.Do(page.Command{Name: "add_step"}, snap)
	editEff, ok := effs[0].(page.ReplayEditStep)
	if !ok || editEff.StepIdx != 2 {
		t.Fatalf("expected ReplayEditStep for idx 2, got %#v", effs)
	}
	p.Do(page.ReplayStepEdited{StepIdx: 2, Prompt: "Gamma"}, snap)

	// Reorder step 2 up to index 1
	p.Do(page.Command{Name: "move_up"}, snap)
	if p.Facts(snap).Cursor.At != 1 {
		t.Fatalf("expected cursor at 1 after move_up, got %d", p.Facts(snap).Cursor.At)
	}
	st1, _ := p.session.stepAt(1)
	if st1.Prompt() != "Gamma" {
		t.Fatalf("expected Gamma at index 1, got %q", st1.Prompt())
	}

	// Navigate via page.Select (j/k) and delete step 0
	p.Do(page.Select{Index: 0}, snap)
	p.Do(page.Command{Name: "delete_step"}, snap)
	if p.session.stepCount() != 2 {
		t.Fatalf("expected 2 steps after delete, got %d", p.session.stepCount())
	}

	// esc returns to player mode preserving focus
	p.Do(page.Command{Name: "esc"}, snap)
	if p.Facts(snap).Extra["mode"] != modePlayer {
		t.Fatal("esc should return to player mode")
	}

	// Manual capture + pin commands
	capEffs := p.Do(page.Command{Name: "capture"}, snap)
	if _, ok := capEffs[0].(page.ReplayCapture); !ok {
		t.Fatalf("expected ReplayCapture, got %#v", capEffs)
	}
	p.Do(page.ReplayPaneEvent{Pane: "pane-1", StepIdx: 0, Output: "Captured snapshot", ManualCapture: true}, snap)
	st0, _ := p.session.stepAt(0)
	if st0.Output() != "Captured snapshot" {
		t.Fatalf("manual capture output = %q", st0.Output())
	}

	pinEffs := p.Do(page.Command{Name: "pin"}, snap)
	runEff, ok := pinEffs[0].(page.Run)
	if !ok || runEff.Action != "ui.page.pin" || runEff.Args["page"] != "replay" {
		t.Fatalf("unexpected pin effect: %#v", pinEffs)
	}
}

func TestDrawPlayerAndEditorModes(t *testing.T) {
	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	pal := render.DefaultPalette()

	// 1) Quick-start render when no pane is configured
	scr := render.NewScreen(100, 26)
	scr.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: 100, H: 26}, snap)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 100, H: 26}, Palette: pal, Live: true}, snap)
	if !screenContains(scr, "Replay Setup") {
		t.Fatal("quick-start panel should mention Replay Setup")
	}

	// 2) Player render with configured pane invokes c.Terminal with Focused: true
	dir := t.TempDir()
	file := filepath.Join(dir, "demo.json")
	_ = os.WriteFile(file, []byte(`{"title":"Demo","steps":[{"id":"s1","title":"Step One","prompt":"Hello world"}]}`), 0o644)
	p.Do(page.ReplayConfigured{File: file, Target: "codex", PaneID: "pane-42"}, snap)
	p.Do(page.Settle{W: 100, H: 26}, snap)

	var termReq page.Terminal
	calledTerm := false
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{
		Screen:  scr,
		Area:    render.Rect{W: 100, H: 26},
		Palette: pal,
		Live:    true,
		Terminal: func(tr page.Terminal) {
			calledTerm = true
			termReq = tr
		},
	}, snap)
	if !calledTerm || termReq.Pane != "pane-42" || !termReq.Focused || termReq.Area.H <= 0 {
		t.Fatalf("expected Terminal callback for pane-42 Focused=true, got called=%v req=%+v", calledTerm, termReq)
	}

	// 3) Toggle output preview & switch to Editor (wide split + narrow stacked)
	p.Do(page.Command{Name: "toggle_view"}, snap)
	p.Do(page.Command{Name: "toggle_editor"}, snap)
	for _, dims := range [][2]int{{110, 26}, {68, 22}} {
		scr = render.NewScreen(dims[0], dims[1])
		scr.BeginFrame(pal.Bg)
		p.Do(page.Settle{W: dims[0], H: dims[1]}, snap)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: dims[0], H: dims[1]}, Palette: pal, Live: true}, snap)
		if !screenContains(scr, "Checklist") || !screenContains(scr, "Hello world") {
			t.Fatalf("editor render %dx%d missing expected text", dims[0], dims[1])
		}
	}
}

func TestHelpersNavigationAttachAndPaneExited(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "three.json")
	_ = os.WriteFile(file, []byte(`{"steps":[{"prompt":"One"},{"prompt":"Two"},{"prompt":"Three"}]}`), 0o644)

	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	p.Do(LoadFile(file), snap)
	p.Do(SetPane("pane-9"), snap)
	p.Do(page.Settle{W: 90, H: 24}, snap)

	p.Do(page.Command{Name: "step_last"}, snap)
	if p.dots.focusIdx() != 2 {
		t.Fatalf("step_last focus=%d, want 2", p.dots.focusIdx())
	}
	p.Do(page.Command{Name: "step_first"}, snap)
	if p.dots.focusIdx() != 0 {
		t.Fatalf("step_first focus=%d, want 0", p.dots.focusIdx())
	}

	att := p.Do(page.Command{Name: "attach"}, snap)
	if a, ok := att[0].(page.Attach); !ok || a.Pane != "pane-9" {
		t.Fatalf("attach effect = %#v", att)
	}

	// Submit step 0 then pane exits -> marked error, output saved, autoPlay paused
	p.Do(page.Command{Name: "submit"}, snap)
	p.Do(page.ReplayPaneEvent{Pane: "pane-9", Status: "exited", Output: "partial output before crash"}, snap)
	st0, _ := p.session.stepAt(0)
	if st0.Status() != statusError || st0.Output() != "partial output before crash" {
		t.Fatalf("exited step 0 = status:%q output:%q", st0.Status(), st0.Output())
	}

	// Player mode guards `d` with a non-destructive hint; editor mode exposes HasViewport
	effs := p.Do(page.Command{Name: "player_delete_hint"}, snap)
	if !hasStatusContaining(effs, "Checklist Editor") {
		t.Fatalf("player d hint effects = %+v", effs)
	}
	p.Do(page.Command{Name: "toggle_editor"}, snap)
	p.Do(page.Settle{W: 100, H: 12}, snap)
	c := p.Facts(snap).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 2 {
		t.Fatalf("editor viewport = [%d,%d] has=%v, want [0,2]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
}

func TestClickDotsTermAndEditorRows(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "steps.json")
	_ = os.WriteFile(file, []byte(`{"steps":[{"prompt":"One"},{"prompt":"Two"},{"prompt":"Three"}]}`), 0o644)

	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	pal := render.DefaultPalette()
	p.Do(LoadFile(file), snap)
	p.Do(SetPane("pane-9"), snap)
	p.Do(page.Settle{W: 100, H: 24}, snap)

	// Draw Player mode and click dot 2 (step #3).
	sc := render.NewScreen(100, 24)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, snap)

	var dot2 render.HitZone
	for x := range 100 {
		if hz, ok := sc.HitAt(x, 1); ok && hz.Kind == "dot" && hz.Index == 2 {
			dot2 = hz
			break
		}
	}
	if dot2.Kind != "dot" {
		t.Fatal("missing dot hit zone for step 2 on player dot strip")
	}
	p.Do(page.Click{Kind: dot2.Kind, ID: dot2.ID, Index: dot2.Index}, snap)
	if p.dots.focusIdx() != 2 || p.Facts(snap).Extra["focus"] != "dots" {
		t.Fatalf("after clicking dot 2: focusIdx=%d focus=%q", p.dots.focusIdx(), p.Facts(snap).Extra["focus"])
	}

	// Clicking Kind:"term" focuses the terminal area.
	p.Do(page.Click{Kind: "term", ID: "pane-9"}, snap)
	if f := p.Facts(snap); f.Extra["mode"] != modePlayer || f.Extra["focus"] != "term" {
		t.Fatalf("after clicking term: extra=%+v, want mode=player focus=term", f.Extra)
	}

	// Switch to Editor mode, draw, and click row 1.
	p.Do(ToggleEditor(), snap)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, snap)
	var row1 render.HitZone
	for y := range 24 {
		if hz, ok := sc.HitAt(10, y); ok && hz.Kind == "row" && hz.Index == 1 {
			row1 = hz
			break
		}
	}
	if row1.Kind != "row" {
		t.Fatal("missing editor row hit zone for step 1")
	}
	p.Do(page.Click{Kind: row1.Kind, ID: row1.ID, Index: row1.Index}, snap)
	if p.dots.focusIdx() != 1 || p.Facts(snap).Cursor.At != 1 {
		t.Fatalf("after clicking editor row 1: focusIdx=%d at=%d", p.dots.focusIdx(), p.Facts(snap).Cursor.At)
	}
}

func TestReplayExposesModeGuardAndHandlesEscInEditor(t *testing.T) {
	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	if f := p.Facts(snap); f.Guards["mode"] != "player" || f.Extra["nestedNav"] != "" {
		t.Fatalf("player facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "toggle_editor"}, snap)
	if f := p.Facts(snap); f.Guards["mode"] != "editor" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("editor facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "esc"}, snap)
	if f := p.Facts(snap); f.Guards["mode"] != "player" || f.Extra["nestedNav"] != "" {
		t.Fatalf("after esc facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
}

func findSubmit(effs []page.Effect) (page.ReplaySubmit, bool) {
	for _, e := range effs {
		if s, ok := e.(page.ReplaySubmit); ok {
			return s, true
		}
	}
	return page.ReplaySubmit{}, false
}

func hasStatusContaining(effs []page.Effect, sub string) bool {
	for _, e := range effs {
		if st, ok := e.(page.Status); ok && strings.Contains(st.Text, sub) {
			return true
		}
	}
	return false
}

func screenContains(scr *render.Screen, needle string) bool {
	w, h := scr.Size()
	for y := 0; y < h; y++ {
		var b strings.Builder
		for x := 0; x < w; x++ {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		if strings.Contains(b.String(), needle) {
			return true
		}
	}
	return false
}

func TestReplayEditorLiveSearchFiltersSteps(t *testing.T) {
	p, _ := newTestPage(t)
	s := stubSnapshot{}
	path := filepath.Join(t.TempDir(), "steps.json")
	raw := `{"schema":"ConversationReplay/1","title":"Demo","turnCount":2,"turns":[{"index":1,"topic":"Setup DB","user":"migrate postgres"},{"index":2,"topic":"Run lint","user":"golangci-lint"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	p.Do(LoadFile(path), s)
	p.Do(ToggleEditor(), s)
	if f := p.Facts(s); f.ModeFor != "*" || f.Cursor.Size != 2 {
		t.Fatalf("editor facts = modeFor:%q size:%d, want * and 2", f.ModeFor, f.Cursor.Size)
	}
	s.search = "postgres"
	if f := p.Facts(s); f.Cursor.Size != 1 {
		t.Fatalf("filtered editor size = %d, want 1", f.Cursor.Size)
	}
	s.search = ""
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "substring"), "lint")
	if rows, ok := p.Found(s, matcher); !ok || len(rows) != 1 || rows[0] != 1 {
		t.Fatalf("Found(lint) = %v, %v; want [1], true", rows, ok)
	}
}
