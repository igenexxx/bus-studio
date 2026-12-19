package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busstore"
)

const (
	defaultLogicDurMs = 100
	maxLogicDurMs     = 5000
	numLogicChannels  = 4
)

func (s *Server) registerLogicTools() {
	s.handlers["bus_logic_capture"] = s.toolLogicCapture
	s.handlers["bus_logic_decode"] = s.toolLogicDecode
	s.handlers["bus_logic_fingerprint"] = s.toolLogicFingerprint
	s.handlers["bus_logic_export_vcd"] = s.toolLogicExportVCD
}

func (s *Server) toolLogicCapture(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Lines      []int `json:"lines"`
		DurationMs int   `json:"duration_ms"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.DurationMs < 0 {
		return nil, fmt.Errorf("duration_ms %d must be >= 0", args.DurationMs)
	}
	durMs := args.DurationMs
	if durMs == 0 {
		durMs = defaultLogicDurMs
	}
	durMs = min(durMs, maxLogicDurMs)
	for _, line := range args.Lines {
		if line < 0 || line >= busdrv.NumBCMUserBankLines {
			return nil, fmt.Errorf("invalid GPIO line %d (must be 0..%d)", line, busdrv.NumBCMUserBankLines-1)
		}
	}
	snap, err := s.engine.CaptureLogic(args.Lines, time.Duration(durMs)*time.Millisecond)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"channels":            snap.Channels,
		"duration_ms":         snap.DurationMs,
		"requested_ms":        durMs,
		"edge_count":          snap.EdgeCount,
		"active_channel":      snap.ActiveChannel,
		"channel_metrics":     snap.ChannelMetrics,
		"decoded_tokens":      nonNilSlice(snap.DecodedTokens),
		"signal_ml":           snap.SignalML,
		"matched_fingerprint": snap.MatchedFingerprint,
		"matched_sim":         snap.MatchedSim,
	}, nil
}

func (s *Server) toolLogicDecode(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Channel *int `json:"channel"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot()
	if snap.Logic.EdgeCount == 0 && snap.SimMode {
		_, _ = s.engine.CaptureLogic(nil, defaultLogicDurMs*time.Millisecond)
		snap = s.engine.Snapshot()
	}
	ch := snap.Logic.ActiveChannel
	filterCh := false
	if args.Channel != nil {
		if *args.Channel < 0 || *args.Channel >= numLogicChannels {
			return nil, fmt.Errorf("invalid logic channel %d (must be 0..3)", *args.Channel)
		}
		ch = *args.Channel
		filterCh = true
	}
	tokens := filterLogicTokens(snap.Logic.DecodedTokens, ch, filterCh)
	return map[string]any{
		"channel":          ch,
		"pin":              snap.Logic.Channels[ch],
		"edge_count":       snap.Logic.EdgeCount,
		"metrics":          snap.Logic.ChannelMetrics[ch],
		"signal_ml":        snap.Logic.SignalML[ch],
		"decoded_tokens":   tokens,
		"all_tokens_count": len(snap.Logic.DecodedTokens),
	}, nil
}

func filterLogicTokens(tokens []busengine.DecodedToken, ch int, filterCh bool) []busengine.DecodedToken {
	if !filterCh {
		return nonNilSlice(tokens)
	}
	out := make([]busengine.DecodedToken, 0, len(tokens))
	for _, t := range tokens {
		if t.Channel == ch {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) toolLogicFingerprint(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		Channel *int   `json:"channel"`
		Confirm bool   `json:"confirm"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	switch normalizeAction(args.Action, "list") {
	case "list":
		snap := s.engine.Snapshot().Logic
		fps := nonNilSlice(snap.Fingerprints)
		return map[string]any{
			"action":              "list",
			"count":               len(fps),
			"fingerprints":        fps,
			"active_channel":      snap.ActiveChannel,
			"matched_fingerprint": snap.MatchedFingerprint,
			"matched_sim":         snap.MatchedSim,
			"signal_ml":           snap.SignalML[snap.ActiveChannel],
		}, nil
	case "enroll":
		return s.enrollLogicFingerprint(args.Name, args.Channel)
	case "clear":
		if !args.Confirm {
			return nil, errors.New("confirm=true is required to clear enrolled signal fingerprints")
		}
		if err := s.engine.ClearSignalFingerprints(); err != nil {
			return nil, err
		}
		return map[string]any{"action": "clear", "cleared": true, "count": 0}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q: expected list | enroll | clear", args.Action)
	}
}

func (s *Server) enrollLogicFingerprint(name string, chArg *int) (any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("name is required when action=enroll")
	}
	ch := s.engine.Snapshot().Logic.ActiveChannel
	if chArg != nil {
		ch = *chArg
	}
	fp, err := s.engine.EnrollSignalFingerprint(name, ch)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"action":      "enroll",
		"channel":     ch,
		"fingerprint": fp,
		"count":       len(s.engine.Snapshot().Logic.Fingerprints),
	}, nil
}

func (s *Server) toolLogicExportVCD(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Format   string `json:"format"`
		Filename string `json:"filename"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	format := normalizeAction(args.Format, "vcd")
	if format != "vcd" && format != "csv" {
		return nil, fmt.Errorf("unsupported format %q: expected vcd | csv", args.Format)
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		filename = fmt.Sprintf("logic_%s.%s", time.Now().UTC().Format("20060102_150405"), format)
	} else if _, err := busstore.SanitizeFilename(filename); err != nil {
		return nil, err
	}
	var (
		dst string
		err error
	)
	if format == "csv" {
		dst, err = s.engine.ExportLogicCSV(filename)
	} else {
		dst, err = s.engine.ExportLogicVCD(filename)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"format":     format,
		"filename":   filename,
		"path":       dst,
		"edge_count": s.engine.Snapshot().Logic.EdgeCount,
	}, nil
}
