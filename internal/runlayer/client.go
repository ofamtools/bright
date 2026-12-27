// Package runlayer talks to the owner's Runlayer proxy: one MCP server (Streamable HTTP, JSON-RPC
// 2.0) through which the tools of Slack, Linear and others are found and run. The proxy keeps the
// logins. This package keeps none, and knows no service by name: what to call and how to read the
// answer is data in connector records.
package runlayer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const (
	protocolVersion = "2025-06-18"
	sessionHeader   = "Mcp-Session-Id"
	protocolHeader  = "MCP-Protocol-Version"
	maxAnswer       = 32 << 20
)

// What the proxy lists.
const (
	Tools  = "tools"
	Skills = "skills"
	Agents = "agents"
)

var listers = map[string]string{Tools: "search_tools", Skills: "search_skills", Agents: "list_agents"}

// Endpoint says where the proxy is. Header and Value are one more header for a proxy that wants
// a key; without a Header none is sent.
type Endpoint struct{ URL, Header, Value string }

// check refuses an address that is none, and a key that would go over the network unencrypted.
func (e Endpoint) check() error {
	u, err := url.Parse(e.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("the endpoint is not an http(s) address")
	}
	if ip := net.ParseIP(u.Hostname()); e.Header != "" && u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("a key is only sent over https, or to this machine")
	}
	return nil
}

// Client is one session with the proxy, for one goroutine. The proxy runs only tools that were
// searched for in the same session, so finding and running go through the same Client.
type Client struct {
	url      string
	header   string // one more header, with its value
	value    string
	http     *http.Client
	session  string
	protocol string
	calls    int64
}

// Open begins a session.
func Open(ctx context.Context, at Endpoint) (*Client, error) {
	if err := at.check(); err != nil {
		return nil, err
	}
	c := &Client{url: at.URL, header: at.Header, value: at.Value, http: &http.Client{
		// A redirect could take the key somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	result, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "bright", "version": "1"},
	})
	if err != nil {
		return nil, err
	}
	if c.protocol, _ = result["protocolVersion"].(string); c.protocol == "" {
		c.protocol = protocolVersion
	}
	if _, err := c.send(ctx, http.MethodPost, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, 0); err != nil {
		return nil, err
	}
	return c, nil
}

// Close ends the session. A proxy that does not know how forgets it by itself.
func (c *Client) Close(ctx context.Context) {
	if c.session != "" {
		_, _ = c.send(ctx, http.MethodDelete, nil, 0)
	}
}

// Found is a tool, a skill or an agent of the proxy.
type Found struct {
	ID          string         `json:"id,omitempty"`
	Name        string         `json:"name"`
	Server      string         `json:"server,omitempty"`
	Description string         `json:"description,omitempty"`
	Input       map[string]any `json:"input,omitempty"`
}

// Find searches the tools, skills or agents of the proxy.
func (c *Client) Find(ctx context.Context, what, query string) ([]Found, error) {
	lister, ok := listers[what]
	if !ok {
		return nil, fmt.Errorf("%q is none of tools, skills and agents", what)
	}
	args := map[string]any{}
	if query != "" {
		args["query"] = query
	}
	answer, err := c.tool(ctx, lister, args)
	if err != nil {
		return nil, err
	}
	if answer.Failed || len(answer.Items) == 0 && len(answer.Raw) == 0 && answer.Text != "" {
		return nil, fmt.Errorf("%s: %s", lister, short(answer.Text))
	}
	var out []Found
	for _, item := range named(answer.Items, 0) {
		f := Found{
			ID: pickText(item, "tool_id|skill_id|agent_id|id"), Name: pickText(item, nameFields),
			Server:      pickText(item, "server.name|server|server_name|serverName"),
			Description: pickText(item, "description"),
		}
		if schema, ok := pick(item, "inputSchema|input_schema|schema|parameters"); ok {
			f.Input, _ = schema.(map[string]any)
		}
		out = append(out, f)
	}
	return out, nil
}

// Run runs a tool that Find found in this session.
func (c *Client) Run(ctx context.Context, tool string, args map[string]any) (Answer, error) {
	if args == nil {
		args = map[string]any{}
	}
	return c.tool(ctx, "execute_tool", map[string]any{"name": tool, "arguments": args})
}

func (c *Client) tool(ctx context.Context, name string, args map[string]any) (Answer, error) {
	result, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return Answer{}, fmt.Errorf("%s: %w", name, err)
	}
	return readAnswer(result), nil
}

func (c *Client) call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	c.calls++
	id := c.calls
	msg, err := c.send(ctx, http.MethodPost, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}, id)
	if err != nil {
		return nil, err
	}
	if fault, _ := msg["error"].(map[string]any); fault != nil {
		return nil, fmt.Errorf("the proxy says %s (%s)", short(scalarText(fault["message"])), scalarText(fault["code"]))
	}
	result, ok := msg["result"].(map[string]any)
	if !ok {
		return nil, errors.New("the proxy gave an answer without a result")
	}
	return result, nil
}

// send gives the answer to message want, or only checks that the proxy took it when want is 0.
func (c *Client) send(ctx context.Context, method string, message map[string]any, want int64) (map[string]any, error) {
	var body io.Reader
	if message != nil {
		raw, err := json.Marshal(message)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range map[string]string{c.header: c.value, sessionHeader: c.session, protocolHeader: c.protocol} {
		if name != "" && value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the proxy does not answer: %w", err)
	}
	defer resp.Body.Close()
	answer := io.LimitReader(resp.Body, maxAnswer)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(answer, 512))
		return nil, fmt.Errorf("the proxy answers HTTP %d: %s", resp.StatusCode, short(string(text)))
	}
	if id := resp.Header.Get(sessionHeader); id != "" {
		c.session = id
	}
	if want == 0 {
		return nil, nil
	}
	if kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); kind == "text/event-stream" {
		return readStream(answer, want)
	}
	raw, err := io.ReadAll(answer)
	if err != nil {
		return nil, err
	}
	if msg, ok := answerTo(raw, want); ok {
		return msg, nil
	}
	return nil, errors.New("the proxy gave no answer to the question")
}

// readStream reads server-sent events until one answers message want.
func readStream(r io.Reader, want int64) (map[string]any, error) {
	in := bufio.NewReader(r)
	var data []string
	for {
		text, err := in.ReadString('\n')
		text = strings.TrimRight(text, "\r\n")
		if value, ok := strings.CutPrefix(text, "data:"); ok {
			data = append(data, strings.TrimPrefix(value, " "))
		}
		if text == "" || err != nil {
			if msg, ok := answerTo([]byte(strings.Join(data, "\n")), want); ok {
				return msg, nil
			}
			data = nil
		}
		if err != nil {
			return nil, fmt.Errorf("the proxy stopped before it answered: %w", err)
		}
	}
}

// answerTo finds the answer to message want in one JSON-RPC message or in a list of them.
func answerTo(raw []byte, want int64) (map[string]any, bool) {
	v, err := decode(raw)
	if err != nil {
		return nil, false
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, one := range list {
		msg, _ := one.(map[string]any)
		_, result := msg["result"]
		_, fault := msg["error"]
		if (result || fault) && scalarText(msg["id"]) == fmt.Sprint(want) {
			return msg, true
		}
	}
	return nil, false
}

// decode keeps long numbers, such as IDs, as they are.
func decode(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

func short(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return text
}
