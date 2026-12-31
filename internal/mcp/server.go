package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

// ToolDefinition is an MCP tool projected directly from a catalog.ActionSpec
// or live dynamic kind="verb" record.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server exposes 100% of the data-driven Catalog plus live dynamic kind="verb" records
// as JSON-RPC 2.0 MCP tools. Strictly encapsulated: zero exported fields.
type Server struct {
	catalog    *catalog.Catalog
	dispatcher *dispatch.Dispatcher
}

// NewServer creates a catalog-driven MCP Server.
func NewServer(cat *catalog.Catalog, disp *dispatch.Dispatcher) *Server {
	return &Server{
		catalog:    cat,
		dispatcher: disp,
	}
}

// Tools projects every ActionSpec in the Catalog plus all active live dynamic verb records
// into MCP ToolDefinitions.
func (s *Server) Tools() []ToolDefinition {
	return s.ToolsContext(context.Background())
}

// ToolsContext dynamically builds the current MCP tools list from the static catalog
// merged with live enabled, non-archived kind="verb" records in the store.
func (s *Server) ToolsContext(ctx context.Context) []ToolDefinition {
	var specs []catalog.ActionSpec
	if s.catalog != nil {
		specs = s.catalog.All()
	}
	seen := make(map[string]bool, len(specs))
	out := make([]ToolDefinition, 0, len(specs))
	for _, spec := range specs {
		seen[spec.ID] = true
		out = append(out, actionSpecToTool(spec))
	}
	if s.dispatcher != nil {
		for _, spec := range s.dispatcher.DynamicActionSpecs(ctx) {
			if spec.ID == "" || seen[spec.ID] {
				continue
			}
			seen[spec.ID] = true
			out = append(out, actionSpecToTool(spec))
		}
	}
	return out
}

func actionSpecToTool(spec catalog.ActionSpec) ToolDefinition {
	props := map[string]any{}
	var req []string
	for _, p := range spec.Params {
		jsonType := "string"
		switch p.Type {
		case "int":
			jsonType = "integer"
		case "bool":
			jsonType = "boolean"
		case "json":
			jsonType = "object"
		}
		field := map[string]any{
			"type":        jsonType,
			"description": p.Description,
		}
		if p.Multiple {
			field["type"] = "array"
			field["items"] = map[string]any{"type": "string"}
		}
		if p.Type == "ref" {
			field["description"] = p.Description + " (accepts exact ID or fuzzy human label)"
			if p.TargetKind != "" {
				field["x-targetKind"] = p.TargetKind
			} else {
				field["x-targetKindFrom"] = p.TargetKindFrom
			}
		}
		if len(p.Enum) > 0 {
			field["enum"] = p.Enum
		}
		props[p.Name] = field
		if p.Required {
			req = append(req, p.Name)
		}
	}
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(req) > 0 {
		schema["required"] = req
	}
	tool := ToolDefinition{
		Name:        spec.ID,
		Description: fmt.Sprintf("[%s/%s] %s — %s", spec.Tier, spec.Mode, spec.Title, spec.Description),
		InputSchema: schema,
	}
	for name, on := range map[string]bool{"single": spec.Single, "sends": spec.Sends} {
		if on && tool.Meta == nil {
			tool.Meta = map[string]any{}
		}
		if on {
			tool.Meta[name] = true
		}
	}
	return tool
}

// CallTool invokes a catalog action or live dynamic composed verb directly by MCP tool name.
func (s *Server) CallTool(ctx context.Context, name string, args map[string]any) (dispatch.Result, error) {
	if actionhistory.SurfaceFromContext(ctx) == "" {
		ctx = actionhistory.WithSurface(ctx, "mcp")
	}
	return s.dispatcher.Execute(ctx, name, args)
}

// HandleLine processes a single NDJSON JSON-RPC 2.0 request line.
// Returns (responseJSON, shouldRespond).
func (s *Server) HandleLine(ctx context.Context, line []byte) ([]byte, bool) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return nil, false
	}
	var req rpcRequest
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		b, _ := json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return b, true
	}
	// Notifications have no ID and receive no response.
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		return nil, false
	}

	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": true},
			},
			"serverInfo": map[string]any{
				"name":    "mabuchii",
				"version": "1.0.0",
			},
			"instructions": "When writing Markdown, write files (.md/.mmd docs, code files, directories) and anything else a browser can show as Markdown links, never as bare backticked filenames. In a Mabuchii record (page, document, decision, Q&A answer, context item, comment) use [label](URL) with the URL that the command `mabu web url <path>` prints for a local path, or an https:// URL. In a .md file on disk use a path relative to that file. Never use file:// or a bare absolute path: mabu web does not open them.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.ToolsContext(ctx)}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			break
		}
		res, err := s.CallTool(ctx, params.Name, params.Arguments)
		if err != nil {
			resp.Result = map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			}
			break
		}
		payload, _ := json.MarshalIndent(res, "", "  ")
		resp.Result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(payload)}},
		}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}

	b, _ := json.Marshal(resp)
	return b, true
}

// ServeStdio runs the MCP JSON-RPC 2.0 loop over r/w until EOF or context cancellation,
// emitting `notifications/tools/list_changed` whenever live verb records change.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	var writeMu sync.Mutex
	closed := false
	writeLine := func(b []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if closed {
			return nil
		}
		_, err := fmt.Fprintln(w, string(b))
		return err
	}
	defer func() {
		writeMu.Lock()
		closed = true
		writeMu.Unlock()
	}()

	if s.dispatcher != nil {
		unsub := s.dispatcher.SubscribeVerbs(func(_ domain.Event) {
			note, err := json.Marshal(rpcNotification{
				JSONRPC: "2.0",
				Method:  "notifications/tools/list_changed",
			})
			if err == nil {
				_ = writeLine(note)
			}
		})
		defer unsub()
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out, ok := s.HandleLine(ctx, scanner.Bytes())
		if ok {
			if err := writeLine(out); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
