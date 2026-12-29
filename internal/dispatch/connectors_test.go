package dispatch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/runlayer"
)

// fakeProxy answers like Runlayer: it runs only tools that were searched for in the session.
type fakeProxy struct {
	text     string // of the message in #ops
	searched bool
	sent     map[string]any
}

func (p *fakeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		ID     int64
		Method string
		Params struct {
			Name      string
			Arguments map[string]any
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&msg)
	if msg.ID == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var data any
	switch args := msg.Params.Arguments; {
	case msg.Method == "initialize":
		p.searched = false
	case msg.Params.Name == "search_tools":
		p.searched = true
		data = map[string]any{"tools": []any{
			map[string]any{"name": "slack_send_message", "server": "slack"},
			map[string]any{"name": "slack_search_messages", "server": "slack"},
		}}
	case !p.searched:
		data = "search first"
	case args["name"] == "slack_search_messages":
		data = map[string]any{"messages": []any{
			map[string]any{"ts": "1798300000.0001", "permalink": "p1", "text": p.text, "channel": map[string]any{"id": "C1", "name": "ops"}},
			map[string]any{"ts": "1798300001.0001", "permalink": "p2", "text": "elsewhere", "channel": map[string]any{"id": "C2", "name": "random"}},
		}}
	case args["name"] == "slack_send_message":
		p.sent, _ = args["arguments"].(map[string]any)
		data = map[string]any{"ok": true}
	}
	text, _ := json.Marshal(data)
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
		"protocolVersion": "2025-06-18", "content": []any{map[string]any{"type": "text", "text": string(text)}},
	}})
}

func TestSlackComesInAndGoesOutThroughAConnector(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	proxy := &fakeProxy{text: "Look at the deploy"}
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	d := New(st, catalog.NewDefault(), nil, nil)
	run := func(id string, args map[string]any) (string, error) {
		res, err := d.Execute(t.Context(), id, args)
		return res.Message, err
	}
	set := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Patch(t.Context(), domain.Ref{Kind: kind, ID: id}, props); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(want string, id string, args map[string]any) {
		t.Helper()
		if _, err := run(id, args); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s should say %q: %v", id, want, err)
		}
	}
	synced := func(want string) {
		t.Helper()
		if msg, err := run("connector.sync", nil); err != nil || msg != want {
			t.Fatalf("sync says %q, %v; want %q", msg, err, want)
		}
	}

	synced("No connector is on, so nothing was read")
	refused("is off", "runlayer.find", map[string]any{"query": "slack"})
	set("integration", "int-runlayer", map[string]any{"enabled": true, "endpoint": srv.URL})
	set("connector", "slack", map[string]any{"enabled": true})
	refused("name the channels", "connector.sync", nil)
	set("connector", "slack", map[string]any{"channels": "#Ops"})
	synced("1 new, 0 changed")
	synced("0 new, 0 changed")

	msgs, err := st.List(t.Context(), domain.Query{Kind: "slack_message"})
	if err != nil || len(msgs) != 1 || msgs[0].StringProp("channelId") != "C1" || msgs[0].StringProp("status") != "open" {
		t.Fatalf("only the message in the watched channel comes in: %v %v", msgs, err)
	}
	reply := map[string]any{"id": msgs[0].ID, "text": "On it"}
	refused("only the owner", "slack.send_reply", reply)
	refused("only the owner", "runlayer.run", map[string]any{"tool": "slack_send_message"})
	d.SetOwner(func() bool { return true })
	refused("no reply tool", "slack.send_reply", reply)
	set("connector", "slack", map[string]any{"replyTool": "slack_send_message"})
	if _, err := run("slack.send_reply", reply); err != nil || proxy.sent["text"] != "On it" || proxy.sent["channel"] != "C1" {
		t.Fatalf("the reply goes to the channel of the message: %v %v", proxy.sent, err)
	}

	proxy.text = "Look at the deploy, please"
	synced("0 new, 1 changed")
	if rec, _ := st.Get(t.Context(), msgs[0].Ref()); rec.StringProp("status") != "replied" || rec.Title() != proxy.text {
		t.Fatalf("a changed text comes in, and what was done with the message stays: %v", rec.Props)
	}
}

func TestAKeyLeavesThisMachineOnlyEncrypted(t *testing.T) {
	_, err := runlayer.Open(t.Context(), runlayer.Endpoint{URL: "http://proxy.example/mcp", Header: "Authorization", Value: "x"})
	if err == nil || !strings.Contains(err.Error(), "only sent over https") {
		t.Fatalf("a key over plain http: %v", err)
	}
}

func TestARunlayerWithoutAnEndpointIsTheOneOnThisMachine(t *testing.T) {
	for _, c := range []struct{ provider, endpoint, want string }{
		{"runlayer", "", domain.RunlayerEndpoint},
		{"runlayer", "https://proxy.example/mcp", "https://proxy.example/mcp"},
		{"slack", "", ""},
	} {
		rec := domain.Record{Props: map[string]any{"provider": c.provider, "endpoint": c.endpoint}}
		if got := proxyAddress(rec); got != c.want {
			t.Errorf("%s with endpoint %q: %q, want %q", c.provider, c.endpoint, got, c.want)
		}
	}
}
