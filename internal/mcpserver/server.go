package mcpserver

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/config"
)

const (
	serverName      = "bus-studio"
	serverVersion   = "0.2.1"
	protocolVersion = "2024-11-05"

	i2cMinAddr = 0x03
	i2cMaxAddr = 0x77
)

// ErrMCPDisabled is returned when --mcp is invoked while mcp_enabled is false in Settings.
var ErrMCPDisabled = errors.New("bus-studio: MCP server is disabled: enable 'MCP Server (--mcp)' in Bus Studio Settings first")

// CheckOptIn enforces the Default-Deny Opt-In Invariant for MCP execution.
func CheckOptIn(enabled bool) error {
	if !enabled {
		return ErrMCPDisabled
	}
	return nil
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type toolHandler func(ctx context.Context, args json.RawMessage) (any, error)

// Server implements a zero-dependency JSON-RPC 2.0 stdio MCP server for bus-studio.
type Server struct {
	engine      *busengine.Engine
	overrideDir string
	mu          sync.Mutex
	handlers    map[string]toolHandler
}

// NewServer creates a mutex-serialized 38-tool MCP server wrapping engine.
func NewServer(engine *busengine.Engine, overrideDir ...string) *Server {
	dir := ""
	if len(overrideDir) > 0 {
		dir = strings.TrimSpace(overrideDir[0])
	} else {
		dir, _ = config.DefaultModelOverrideDir()
	}
	s := &Server{
		engine:      engine,
		overrideDir: dir,
		handlers:    make(map[string]toolHandler, 38),
	}
	s.registerAdvisorStoreTools()
	s.registerI2CTools()
	s.registerSPITools()
	s.registerUARTTools()
	s.registerLogicTools()
	s.registerGPIOPWMPowerTools()
	s.registerESPTools()
	return s
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from r and writes responses to w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		resp, notify := s.handleLine(ctx, []byte(line))
		if notify {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) handleLine(ctx context.Context, raw []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}}, false
	}
	if len(req.ID) == 0 && strings.HasPrefix(req.Method, "notifications/") {
		return rpcResponse{}, true
	}
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0", ID: req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": serverName, "version": serverVersion},
			},
		}, false
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, false
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0", ID: req.ID,
			Result: map[string]any{"tools": ToolSchemas()},
		}, false
	case "tools/call":
		return s.handleToolCall(ctx, req), false
	default:
		return rpcResponse{
			JSONRPC: "2.0", ID: req.ID,
			Error: &rpcError{Code: -32601, Message: fmt.Sprintf("unsupported method %q", req.Method)},
		}, false
	}
}

func (s *Server) handleToolCall(ctx context.Context, req rpcRequest) rpcResponse {
	var p toolCallParams
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
	}
	fn, ok := s.handlers[p.Name]
	if !ok {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "unknown tool: " + p.Name}}
	}
	if s.engine == nil {
		return toolErrorResponse(req.ID, errors.New("bus-studio engine unavailable"))
	}
	s.mu.Lock()
	res, err := fn(ctx, p.Arguments)
	s.mu.Unlock()
	if err != nil {
		return toolErrorResponse(req.ID, err)
	}
	blob, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return toolErrorResponse(req.ID, fmt.Errorf("encode response: %w", err))
	}
	return rpcResponse{
		JSONRPC: "2.0", ID: req.ID,
		Result: map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(blob)}},
		},
	}
}

func toolErrorResponse(id json.RawMessage, err error) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0", ID: id,
		Result: map[string]any{
			"isError": true,
			"content": []map[string]any{{"type": "text", "text": err.Error()}},
		},
	}
}

func unmarshalArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (s *Server) ensureTicked() busengine.EngineSnapshot {
	snap := s.engine.Snapshot()
	if snap.Power.SampleCount == 0 {
		s.engine.TickOnce(time.Now().UTC())
		snap = s.engine.Snapshot()
	}
	return snap
}

func parseI2CAddr(raw json.RawMessage) (uint8, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, errors.New("addr is required (7-bit I2C address 0x03..0x77)")
	}
	var num int
	if err := json.Unmarshal(trimmed, &num); err == nil {
		return validateI2CAddr(num)
	}
	var str string
	if err := json.Unmarshal(trimmed, &str); err != nil {
		return 0, fmt.Errorf("invalid addr: expected integer or hex string")
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return 0, errors.New("addr is required (7-bit I2C address 0x03..0x77)")
	}
	val, err := strconv.ParseInt(str, 0, 32)
	if err != nil {
		if v2, err2 := strconv.ParseInt(str, 16, 32); err2 == nil {
			val = v2
		} else {
			return 0, fmt.Errorf("invalid addr %q: %w", str, err)
		}
	}
	return validateI2CAddr(int(val))
}

func validateI2CAddr(v int) (uint8, error) {
	if v < i2cMinAddr || v > i2cMaxAddr {
		return 0, fmt.Errorf("%w: 0x%02x (must be 0x03..0x77)", busdrv.ErrInvalidI2CAddr, v)
	}
	return uint8(v), nil
}

func normalizeAction(raw, def string) string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(raw)), def)
}
