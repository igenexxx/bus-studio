package mcpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bus-studio/internal/busengine"
)

const defaultUARTLogLimit = 50

func (s *Server) registerUARTTools() {
	s.handlers["bus_uart_ports"] = s.toolUARTPorts
	s.handlers["bus_uart_autobaud"] = s.toolUARTAutoBaud
	s.handlers["bus_uart_read_log"] = s.toolUARTReadLog
	s.handlers["bus_uart_send"] = s.toolUARTSend
}

func (s *Server) toolUARTPorts(_ context.Context, _ json.RawMessage) (any, error) {
	ports, err := s.engine.RefreshUARTPorts()
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().UART
	return map[string]any{
		"ports":       nonNilSlice(ports),
		"count":       len(ports),
		"active_port": snap.Port,
		"active_baud": snap.Baud,
		"open":        snap.Open,
	}, nil
}

func (s *Server) toolUARTAutoBaud(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port string `json:"port"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if p := strings.TrimSpace(args.Port); p != "" {
		if err := s.engine.OpenUART(p, 0); err != nil {
			return nil, err
		}
	}
	baud, streamML, err := s.engine.AutoBaudHunt()
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().UART
	return map[string]any{
		"port":              snap.Port,
		"baud":              baud,
		"tried":             nonNilSlice(snap.AutoBaudTried),
		"stream_ml":         streamML,
		"detected_keywords": nonNilSlice(snap.DetectedKeywords),
	}, nil
}

func (s *Server) toolUARTReadLog(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port  string `json:"port"`
		Baud  int    `json:"baud"`
		Limit int    `json:"limit"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot()
	if strings.TrimSpace(args.Port) != "" || args.Baud > 0 || !snap.UART.Open {
		if err := s.engine.OpenUART(args.Port, args.Baud); err != nil {
			return nil, err
		}
	}
	s.engine.TickOnce(time.Now().UTC())
	u := s.engine.Snapshot().UART
	limit := args.Limit
	if limit <= 0 {
		limit = defaultUARTLogLimit
	}
	limit = min(limit, busengine.MaxUARTLines)
	lines := u.Lines
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return map[string]any{
		"port":              u.Port,
		"baud":              u.Baud,
		"open":              u.Open,
		"count":             len(lines),
		"lines":             nonNilSlice(lines),
		"total_rx_bytes":    u.TotalRxBytes,
		"total_tx_bytes":    u.TotalTxBytes,
		"framing_errors":    u.FramingErrors,
		"stream_ml":         u.StreamML,
		"detected_keywords": nonNilSlice(u.DetectedKeywords),
	}, nil
}

func (s *Server) toolUARTSend(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port      string `json:"port"`
		Baud      int    `json:"baud"`
		Data      string `json:"data"`
		Hex       bool   `json:"hex"`
		ConfirmHW bool   `json:"confirm_hw"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if !args.ConfirmHW {
		return nil, errors.New("confirm_hw=true is required to transmit bytes on UART")
	}
	payload, err := decodeUARTPayload(args.Data, args.Hex)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot()
	if strings.TrimSpace(args.Port) != "" || args.Baud > 0 || !snap.UART.Open {
		if err := s.engine.OpenUART(args.Port, args.Baud); err != nil {
			return nil, err
		}
	}
	n, err := s.engine.SendUART(payload)
	if err != nil {
		return nil, err
	}
	u := s.engine.Snapshot().UART
	return map[string]any{
		"port":       u.Port,
		"baud":       u.Baud,
		"bytes_sent": n,
		"hex":        hex.EncodeToString(payload[:n]),
	}, nil
}

func decodeUARTPayload(data string, isHex bool) ([]byte, error) {
	if data == "" {
		return nil, errors.New("data is required for UART transmit")
	}
	var payload []byte
	if isHex {
		cleaned := strings.Join(strings.Fields(data), "")
		var err error
		payload, err = hex.DecodeString(cleaned)
		if err != nil {
			return nil, fmt.Errorf("invalid hex payload: %w", err)
		}
	} else {
		payload = []byte(data)
	}
	if len(payload) == 0 {
		return nil, errors.New("UART payload is empty")
	}
	if len(payload) > busengine.MaxUARTSendBytes {
		return nil, fmt.Errorf("UART payload %d bytes exceeds %d-byte safety cap", len(payload), busengine.MaxUARTSendBytes)
	}
	return payload, nil
}
