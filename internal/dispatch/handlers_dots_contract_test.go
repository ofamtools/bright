package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/cli"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/store"
)

// Contract for task-9134db53 (AC-1, AC-3, AC-4, AC-7, AC-10). Locked in step 2: do not edit.
//
// Every dot.* action runs without a TUI. Results are read through their JSON contract, so
// this file compiles before the component exists.

type dotJSON struct {
	Ref                                     domain.Ref
	Kind, Glyph, Color, Status, Label, Edge string
}

type dotListJSON struct {
	Owner domain.Ref
	Style string
	Count int
	Dots  []dotJSON
}

func decodeData(t *testing.T, res dispatch.Result, into any) {
	t.Helper()
	raw, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func listDots(t *testing.T, d *dispatch.Dispatcher, ref domain.Ref) dotListJSON {
	t.Helper()
	res, err := d.Execute(context.Background(), "dot.list", map[string]any{"kind": ref.Kind, "id": ref.ID})
	if err != nil {
		t.Fatalf("dot.list %s: %v", ref, err)
	}
	var out dotListJSON
	decodeData(t, res, &out)
	if out.Owner != ref || out.Count != len(out.Dots) {
		t.Errorf("owner=%s count=%d with %d dots, want owner %s", out.Owner, out.Count, len(out.Dots), ref)
	}
	return out
}

func (l dotListJSON) refs() []domain.Ref {
	out := make([]domain.Ref, len(l.Dots))
	for i, d := range l.Dots {
		out[i] = d.Ref
	}
	return out
}

func mustCreate(t *testing.T, st *store.Store, kind, id string, props map[string]any) domain.Ref {
	t.Helper()
	rec, err := st.Create(context.Background(), kind, id, props)
	if err != nil {
		t.Fatalf("create %s:%s: %v", kind, id, err)
	}
	return rec.Ref()
}

func mustRelate(t *testing.T, st *store.Store, from domain.Ref, edge string, to domain.Ref) {
	t.Helper()
	if _, err := st.Relate(context.Background(), from, edge, to, nil); err != nil {
		t.Fatalf("relate %s to %s: %v", from, to, err)
	}
}

// --- AC-1: one catalog, every surface ---

func TestDotActionsReachEverySurface(t *testing.T) {
	_, cat, disp := newGateway(t, nil)
	tools := map[string]bool{}
	for _, tool := range mcp.NewServer(cat, disp).Tools() {
		tools[tool.Name] = true
	}
	for _, verb := range []string{"list", "next", "prev", "open", "clear", "cycle_style"} {
		id := "dot." + verb
		spec, ok := cat.FindByNounVerb("dot", verb)
		if !ok || spec.ID != id || !tools[id] {
			t.Errorf("%s: CLI lookup=%q, MCP tool=%v", id, spec.ID, tools[id])
		}
		if spec.Title == "" || spec.Description == "" {
			t.Errorf("%s needs a title and a description for help and the palette", id)
		}
	}
	param := func(action, name string) catalog.ParamSpec {
		spec, _ := cat.Get(action)
		for _, p := range spec.Params {
			if p.Name == name {
				return p
			}
		}
		t.Errorf("%s has no parameter %q", action, name)
		return catalog.ParamSpec{}
	}
	for action, required := range map[string]bool{"dot.list": true, "dot.open": false} {
		if p := param(action, "kind"); p.Type != "ref" || p.TargetKind != "noun" || p.Required != required {
			t.Errorf("%s.kind = %+v", action, p)
		}
		if p := param(action, "id"); p.Type != "ref" || p.TargetKindFrom != "kind" || p.Required != required {
			t.Errorf("%s.id = %+v", action, p)
		}
	}
	if p := param("dot.cycle_style", "style"); p.Required || !slices.Equal(p.Enum, []string{"blocks", "labels", "off"}) {
		t.Errorf("dot.cycle_style.style = %+v", p)
	}
}

func TestDotListThroughCLIAndMCP(t *testing.T) {
	ctx := context.Background()
	st, cat, disp := newGateway(t, nil)
	pr := mustCreate(t, st, "pr", "dots-pr", map[string]any{"title": "Linked change"})
	mustCreate(t, st, "task", "dots-owner", map[string]any{"title": "Dots gateway owner", "prId": pr.ID})
	srv := mcp.NewServer(cat, disp)

	var out bytes.Buffer
	args := []string{"dot", "list", "--kind", "task", "--id", "gateway owner", "--json"}
	if err := cli.NewRunner(cat, disp, srv).Execute(ctx, args, nil, &out); err != nil {
		t.Errorf("mabu %s: %v", strings.Join(args, " "), err)
	} else if !strings.Contains(out.String(), "Linked change") {
		t.Errorf("CLI output has no Dot label:\n%s", out.String())
	}

	raw, _ := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"dot.list","arguments":{"kind":"task","id":"gateway owner"}}}`))
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Result.IsError || len(resp.Result.Content) == 0 || !strings.Contains(resp.Result.Content[0].Text, "Linked change") {
		t.Errorf("MCP dot.list = %s", raw)
	}
}

// --- AC-3: settings ---

func TestDotSettingsAreSeededRecords(t *testing.T) {
	st, _, disp := newGateway(t, nil)
	for id, want := range map[string]struct{ value, valueType string }{
		"ui.dot_style": {"blocks", "enum"},
		"ui.dot_props": {"paneId,taskId,runId,pipelineId,worktreeId,repoId,prId,documentId,questionId,parentId", "string"},
		"ui.dot_max":   {"8", "int"},
	} {
		rec, err := st.Get(context.Background(), domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			t.Errorf("setting %s is not seeded: %v", id, err)
			continue
		}
		value, _ := rec.Prop("value")
		if domain.FormatValue(value) != want.value || rec.StringProp("valueType") != want.valueType || rec.StringProp("category") != "appearance" {
			t.Errorf("setting %s = %+v", id, rec.Props)
		}
		if rec.StringProp("title") == "" || rec.StringProp("description") == "" {
			t.Errorf("setting %s needs a title and a description", id)
		}
		if id == "ui.dot_style" {
			raw, _ := json.Marshal(rec.Props["options"])
			if string(raw) != `["blocks","labels","off"]` {
				t.Errorf("ui.dot_style options = %s", raw)
			}
		}
	}
	// Settings are ordinary records: the generic action edits them too.
	if _, err := disp.Execute(context.Background(), "record.set", map[string]any{"kind": "setting", "id": "ui.dot_max", "key": "value", "value": "3"}); err != nil {
		t.Errorf("edit ui.dot_max: %v", err)
	}
}

func TestDotCycleStylePersistsAndUndoes(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	disp.SetOwner(func() bool { return true })
	style := func() string { return prop(t, st, "setting", "ui.dot_style", "value") }
	cycle := func(args map[string]any, want string) {
		t.Helper()
		res, err := disp.Execute(ctx, "dot.cycle_style", args)
		if err != nil {
			t.Fatalf("dot.cycle_style %v: %v", args, err)
		}
		var data struct{ Style string }
		decodeData(t, res, &data)
		if data.Style != want || style() != want || !strings.Contains(res.Message, want) {
			t.Fatalf("dot.cycle_style %v: data=%q stored=%q message=%q, want %q", args, data.Style, style(), res.Message, want)
		}
	}
	undo := func(want string) {
		t.Helper()
		if _, err := disp.Execute(ctx, "record.undo", nil); err != nil {
			t.Fatal(err)
		}
		if style() != want {
			t.Fatalf("undo left the style at %q, want %q", style(), want)
		}
	}
	cycle(nil, "labels")
	cycle(nil, "off")
	cycle(nil, "blocks")
	undo("off")
	cycle(map[string]any{"style": "labels"}, "labels")
	undo("off")

	// A style nobody can render is never stored, whether it is refused or normalized.
	_, _ = disp.Execute(ctx, "dot.cycle_style", map[string]any{"style": "bogus"})
	if got := style(); !slices.Contains([]string{"blocks", "labels", "off"}, got) {
		t.Errorf("dot.cycle_style stored %q", got)
	}
}

// --- AC-4: resolution ---

func TestDotListResolvesTheNeighborhood(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	parent := mustCreate(t, st, "task", "dots-parent", map[string]any{"title": "Parent", "status": "review"})
	doc := mustCreate(t, st, "document", "dots-doc", map[string]any{"title": "Guide"})
	gone := mustCreate(t, st, "question", "dots-gone", map[string]any{"title": "Deleted"})
	owner := mustCreate(t, st, "task", "dots-owner", map[string]any{
		"title": "Owner", "parentId": parent.ID, "documentId": doc.ID,
		"questionId": gone.ID, "prId": "never-existed", "harness": "claude",
	})
	if err := st.Delete(ctx, gone); err != nil {
		t.Fatal(err)
	}
	zeta := mustCreate(t, st, "pr", "dots-pr-1", map[string]any{"title": "Zeta change", "status": "open"})
	alpha := mustCreate(t, st, "pr", "dots-pr-2", map[string]any{"title": "alpha change"})
	pane := mustCreate(t, st, "pane", "dots-pane", map[string]any{"title": "Linked pane", "runStatus": "exited"})
	turn := mustCreate(t, st, "turn", "dots-turn", map[string]any{"title": "Incoming turn", "taskId": owner.ID})
	gadget := mustCreate(t, st, "gadget", "dots-gadget", map[string]any{"title": "Schemaless gadget"})
	for _, to := range []domain.Ref{zeta, alpha, pane, gadget, owner, doc} { // owner: self, doc: duplicate
		mustRelate(t, st, owner, "references", to)
	}
	mustRelate(t, st, doc, "describes", owner) // the same neighbor again, incoming
	mustRelate(t, st, owner, "references", domain.Ref{Kind: "document", ID: "never-existed"})

	got := listDots(t, disp, owner)
	refs := got.refs()
	harness := domain.Ref{Kind: "harness", ID: "claude"}
	want := []domain.Ref{parent, doc, zeta, alpha, pane, turn, gadget, harness}
	sorted := func(in []domain.Ref) []string {
		var out []string
		for _, r := range in {
			out = append(out, r.String())
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(sorted(refs), sorted(want)) {
		t.Fatalf("dots = %v\nwant exactly %v", sorted(refs), sorted(want))
	}
	// Properties lead in setting order; then work comes before shared hubs, by label within a kind.
	at := func(r domain.Ref) int { return slices.Index(refs, r) }
	if at(doc) != 0 || at(parent) != 1 {
		t.Errorf("documentId then parentId must lead, got %v", refs)
	}
	if at(alpha) > at(zeta) {
		t.Errorf("pull requests must sort by label ignoring case, got %v", refs)
	}
	for _, r := range []domain.Ref{zeta, alpha, pane, turn} {
		if at(r) > at(harness) {
			t.Errorf("%s must come before the shared harness, got %v", r, refs)
		}
	}

	byRef := map[domain.Ref]dotJSON{}
	for _, d := range got.Dots {
		byRef[d.Ref] = d
		rec, err := st.Get(ctx, d.Ref)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind != d.Ref.Kind || d.Glyph == "" || d.Color == "" || d.Label != rec.Title() || d.Label == d.Ref.ID || d.Edge == "" {
			t.Errorf("incomplete Dot %+v for %q", d, rec.Title())
		}
	}
	for ref, wantStatus := range map[domain.Ref]string{parent: "review", zeta: "open", pane: "exited", doc: ""} {
		if byRef[ref].Status != wantStatus {
			t.Errorf("%s status = %q, want %q", ref, byRef[ref].Status, wantStatus)
		}
	}
	if d := byRef[doc]; d.Edge != "documentId" {
		t.Errorf("a property link keeps its property name, got %q", d.Edge)
	}
	noun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "pr"})
	if err != nil {
		t.Fatal(err)
	}
	if schema := store.RecordToNounSchema(noun); byRef[zeta].Glyph != schema.Icon || byRef[zeta].Color != schema.Color {
		t.Errorf("Dot %+v must use the noun's icon %q and colour %q", byRef[zeta], schema.Icon, schema.Color)
	}
	if d := byRef[gadget]; d.Glyph != "◆" || d.Color != "cyan" {
		t.Errorf("a noun without a schema falls back to a cyan ◆, got %+v", d)
	}
}

func TestDotListHonoursDotPropsAndMultipleValues(t *testing.T) {
	st, _, disp := newGateway(t, nil)
	doc := mustCreate(t, st, "document", "dots-doc", map[string]any{"title": "Guide"})
	first := mustCreate(t, st, "pr", "dots-pr-1", map[string]any{"title": "Zeta"})
	second := mustCreate(t, st, "pr", "dots-pr-2", map[string]any{"title": "Alpha"})
	owner := mustCreate(t, st, "task", "dots-owner", map[string]any{"title": "Owner", "documentId": doc.ID, "prId": []string{first.ID, second.ID}})
	if got := listDots(t, disp, owner).refs(); !slices.Equal(got, []domain.Ref{first, second, doc}) {
		t.Errorf("default order = %v", got)
	}
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.dot_props"}, "value", " documentId prId"); err != nil {
		t.Fatal(err)
	}
	if got := listDots(t, disp, owner).refs(); !slices.Equal(got, []domain.Ref{doc, first, second}) {
		t.Errorf("configured order = %v", got)
	}
}

func TestDotListOfAnUnlinkedRecord(t *testing.T) {
	st, _, disp := newGateway(t, nil)
	owner := mustCreate(t, st, "task", "dots-alone", map[string]any{"title": "Alone"})
	got := listDots(t, disp, owner)
	if got.Count != 0 || got.Style != "blocks" {
		t.Errorf("dot.list = %+v, want no Dots in style blocks", got)
	}
	if _, err := disp.Execute(context.Background(), "dot.list", map[string]any{"kind": "task", "id": "zzqqxx"}); err == nil || !strings.Contains(err.Error(), "zzqqxx") {
		t.Errorf("an unknown owner must fail and be named, got %v", err)
	}
}

// --- AC-7, AC-10: headless focus actions ---

func TestDotOpenHeadless(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	doc := mustCreate(t, st, "document", "dots-doc", map[string]any{"title": "Guide to open"})
	res, err := disp.Execute(ctx, "dot.open", map[string]any{"kind": "document", "id": "Guide to open"})
	if err != nil {
		t.Fatalf("dot.open: %v", err)
	}
	var data struct {
		Opened domain.Ref
		Record domain.Record
	}
	decodeData(t, res, &data)
	if data.Opened != doc || data.Record.Ref() != doc {
		t.Errorf("dot.open returned %+v", data)
	}
	if _, err := disp.Execute(ctx, "dot.open", nil); err == nil {
		t.Error("without a TUI, dot.open needs a target")
	}
	if err := st.Delete(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "dot.open", map[string]any{"kind": "document", "id": doc.ID}); err == nil || !strings.Contains(err.Error(), doc.ID) {
		t.Errorf("a deleted target must fail and be named, got %v", err)
	}
}

func TestDotFocusActionsExplainThemselvesHeadless(t *testing.T) {
	st, _, disp := newGateway(t, nil)
	before := st.Epoch()
	for _, id := range []string{"dot.next", "dot.prev", "dot.clear"} {
		res, err := disp.Execute(context.Background(), id, nil)
		if err != nil || !strings.Contains(res.Message, "interactive") {
			t.Errorf("%s = %q, %v; want a message that it is interactive", id, res.Message, err)
		}
	}
	if st.Epoch() != before {
		t.Error("focus actions changed the store")
	}
}
