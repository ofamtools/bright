package extpage

import (
	"encoding/json"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/extrpc"
	"ofam.dev/mabuchii/internal/page"
)

// A tool that does not answer holds up nothing, and its answers come in with the frames.
func TestSlowToolNeverHoldsUpThePage(t *testing.T) {
	snap := &fakeSnap{records: map[domain.Ref]domain.Record{}, alive: map[string]bool{}, ver: 1}
	answer := make(chan struct{})
	reads := make(chan string, 16)
	cl := makePipeRPC(t, func(req extrpc.RPCRequest) extrpc.RPCResponse {
		<-answer
		switch req.Method {
		case "page.spec":
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.PageSpec{ID: "slow", Title: "Slow"})}
		case "page.read":
			var in extrpc.ReadParams
			_ = json.Unmarshal(req.Params, &in)
			reads <- in.Search
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.ReadResult{Rows: []extrpc.Row{{ID: "r-" + in.Search, Title: "row abc"}}, Total: 1})}
		case "page.do":
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.ActionResult{Status: "done"})}
		}
		return extrpc.RPCResponse{}
	})
	p := Spec().New().(*Page)
	defer p.Close()

	// Each of these would wait for ever if it waited for the tool.
	p.AttachClient(cl, snap)
	p.Do(page.Settle{W: 100, H: 30}, snap)
	if fx := p.DoToolAction("export", nil, snap); len(fx) != 0 || !p.WakeAt().IsZero() || p.Facts(snap).HasFocused {
		t.Fatalf("nothing was answered yet: %+v, wake %v", fx, p.WakeAt())
	}
	close(answer)

	var got []page.Effect
	frames := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if !p.WakeAt().IsZero() { // as the shell does: no frame without a wake
				got = append(got, p.Do(page.Settle{W: 100, H: 30}, snap)...)
			}
			if ok() {
				return
			}
		}
		t.Fatalf("never happened: %s", what)
	}
	frames("rows and the effect of the action", func() bool { return p.Facts(snap).Focused.ID == "r-" && len(got) == 1 })
	if st, ok := got[0].(page.Status); !ok || st.Text != "done" {
		t.Fatalf("effects: %+v", got)
	}

	// Typing asks once, for the last text.
	<-reads
	snap.records[domain.Ref{Kind: "setting", ID: SettingSearchDebounce}] = domain.Record{Kind: "setting", ID: SettingSearchDebounce, Props: map[string]any{"value": 200}}
	for _, text := range []string{"a", "b", "c"} {
		p.Do(page.Search{Paste: text}, snap)
	}
	frames("the rows of the search", func() bool { return p.Facts(snap).Focused.ID == "r-abc" })
	if text := <-reads; text != "abc" || len(reads) != 0 {
		t.Fatalf("asked for %q and %d more", text, len(reads))
	}
}
