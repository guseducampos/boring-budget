// Package mcp implements a Model Context Protocol (MCP) server over stdio for
// boring-budget. It speaks JSON-RPC 2.0 using newline-delimited messages and
// exposes the service layer as typed MCP tools.
//
// The server is local-only and performs no authentication: whoever can start
// the process can read and write the configured database. Hosts that expose it
// to remote agents must add their own authentication and guards.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// LatestProtocolVersion is the newest MCP protocol revision this server speaks.
const LatestProtocolVersion = "2025-11-25"

// SupportedProtocolVersions lists every protocol revision the server accepts,
// newest first. If a client requests a revision not in this list, the server
// answers with LatestProtocolVersion and the client decides whether to proceed.
var SupportedProtocolVersions = []string{
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// ServerName is reported in initialize.serverInfo.name.
const ServerName = "boring-budget"

// Version is reported in initialize.serverInfo.version. Release builds set it
// from the binary version.
var Version = "dev"

const serverInstructions = "boring-budget local budgeting tools. Amounts in tool inputs are major-unit decimal strings " +
	"(for example \"74.25\") plus an ISO currency code. Tool results carry the same JSON envelope as the CLI " +
	"(ok, data, warnings, error, meta). Deletes require confirm: true."

// JSON-RPC 2.0 error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

// Env carries per-process dependencies handed to every tool handler.
type Env struct {
	DB       *sql.DB
	Timezone string
}

// Server is a single-session MCP server. Requests are processed sequentially,
// which also serializes writes against the SQLite database.
type Server struct {
	env      *Env
	registry *Registry

	mu                sync.Mutex
	initialized       bool
	negotiatedVersion string
}

// NewServer builds a server over the given environment and tool registry.
func NewServer(env *Env, registry *Registry) (*Server, error) {
	if env == nil || env.DB == nil {
		return nil, errors.New("mcp server: database is required")
	}
	if registry == nil {
		return nil, errors.New("mcp server: registry is required")
	}
	return &Server{env: env, registry: registry}, nil
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Serve reads newline-delimited JSON-RPC messages from in and writes responses
// to out until in reaches EOF or ctx is cancelled. Nothing but protocol
// messages is ever written to out.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	writer := bufio.NewWriter(out)

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}

		line, tooLong, readErr := readLine(reader, MaxMessageBytes)
		if tooLong {
			resp := errorResponse(json.RawMessage("null"), rpcInvalidRequest, "message too large", map[string]any{"max_bytes": MaxMessageBytes})
			if err := writeMessage(writer, resp); err != nil {
				return fmt.Errorf("mcp write: %w", err)
			}
			line = nil
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			if resp := s.handleMessage(ctx, line); resp != nil {
				if err := writeMessage(writer, resp); err != nil {
					return fmt.Errorf("mcp write: %w", err)
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("mcp read: %w", readErr)
		}
	}
}

// MaxMessageBytes caps one newline-delimited message. Longer lines are
// discarded up to the next newline and answered with -32600.
const MaxMessageBytes = 8 << 20

// readLine reads one line (without enforcing a trailing newline at EOF). When
// the line exceeds max bytes it is consumed up to the newline and tooLong is
// reported with no data.
func readLine(reader *bufio.Reader, max int) ([]byte, bool, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > max {
				tooLong = true
				line = nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, tooLong, err
	}
}

func writeMessage(w *bufio.Writer, resp *rpcResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		raw, _ = json.Marshal(&rpcResponse{
			JSONRPC: "2.0",
			ID:      resp.ID,
			Error:   &rpcError{Code: rpcInternalError, Message: "failed to encode response"},
		})
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.WriteByte('\n'); err != nil {
		return err
	}
	return w.Flush()
}

// handleMessage processes one raw message and returns the response to send,
// or nil for notifications.
func (s *Server) handleMessage(ctx context.Context, raw []byte) *rpcResponse {
	if raw[0] == '[' {
		return errorResponse(json.RawMessage("null"), rpcInvalidRequest, "batch requests are not supported", nil)
	}

	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(json.RawMessage("null"), rpcParseError, "parse error", nil)
	}

	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if req.JSONRPC != "2.0" || req.Method == "" {
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, rpcInvalidRequest, "invalid request", nil)
	}

	if isNotification {
		s.handleNotification(req)
		return nil
	}

	result, rpcErr := s.dispatch(ctx, req)
	if rpcErr != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
	}
	return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
}

func (s *Server) handleNotification(req rpcRequest) {
	switch req.Method {
	case "notifications/initialized":
		s.mu.Lock()
		s.initialized = true
		s.mu.Unlock()
	default:
		// notifications/cancelled and others are ignored: requests run
		// sequentially and complete quickly.
	}
}

func (s *Server) dispatch(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.handleToolsList(req.Params)
	case "tools/call":
		return s.handleToolsCall(ctx, req.Params)
	default:
		return nil, &rpcError{Code: rpcMethodNotFound, Message: "method not found", Data: map[string]any{"method": req.Method}}
	}
}

type initializeParams struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ClientInfo      map[string]any `json:"clientInfo"`
}

// NegotiateProtocolVersion returns the requested version when supported and
// LatestProtocolVersion otherwise.
func NegotiateProtocolVersion(requested string) string {
	for _, version := range SupportedProtocolVersions {
		if version == requested {
			return version
		}
	}
	return LatestProtocolVersion
}

func (s *Server) handleInitialize(raw json.RawMessage) (any, *rpcError) {
	var params initializeParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid initialize params"}
		}
	}

	version := NegotiateProtocolVersion(params.ProtocolVersion)
	s.mu.Lock()
	s.negotiatedVersion = version
	s.mu.Unlock()

	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    ServerName,
			"title":   "boring-budget",
			"version": Version,
		},
		"instructions": serverInstructions,
	}, nil
}

func (s *Server) handleToolsList(_ json.RawMessage) (any, *rpcError) {
	// Pagination is not needed for the tool count; any cursor is ignored and
	// the full list is returned without nextCursor.
	return map[string]any{"tools": s.registry.Descriptors()}, nil
}

type toolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) handleToolsCall(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	var params toolsCallParams
	if len(raw) == 0 {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "tools/call requires params"}
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid tools/call params"}
	}

	tool, ok := s.registry.Lookup(params.Name)
	if !ok {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown tool", Data: map[string]any{"name": params.Name}}
	}

	return callTool(ctx, s.env, tool, params.Arguments), nil
}

func errorResponse(id json.RawMessage, code int, message string, data any) *rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message, Data: data}}
}
