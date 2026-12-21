package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"bright/internal/catalog"
	"bright/internal/dispatch"
)

// ToolDefinition is an MCP tool projected directly from a catalog.ActionSpec.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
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

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server exposes 100% of the data-driven Catalog as JSON-RPC 2.0 MCP tools.
// Strictly encapsulated: zero exported fields.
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

// Tools projects every ActionSpec in the Catalog into an MCP ToolDefinition.
func (s *Server) Tools() []ToolDefinition {
	specs := s.catalog.All()
	out := make([]ToolDefinition, 0, len(specs))
	for _, spec := range specs {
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
		out = append(out, ToolDefinition{
			Name:        spec.ID,
			Description: fmt.Sprintf("[%s/%s] %s — %s", spec.Tier, spec.Mode, spec.Title, spec.Description),
			InputSchema: schema,
		})
	}
	return out
}

// CallTool invokes a catalog action directly by MCP tool name and JSON argument map.
func (s *Server) CallTool(ctx context.Context, name string, args map[string]any) (dispatch.Result, error) {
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
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "bright",
				"version": "1.0.0",
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.Tools()}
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

// ServeStdio runs the MCP JSON-RPC 2.0 loop over r/w until EOF or context cancellation.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out, ok := s.HandleLine(ctx, scanner.Bytes())
		if ok {
			if _, err := fmt.Fprintln(w, string(out)); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
