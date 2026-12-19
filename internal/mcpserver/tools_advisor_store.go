package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busstore"
)

func (s *Server) registerAdvisorStoreTools() {
	s.handlers["bus_status"] = s.toolStatus
	s.handlers["bus_advisor_diagnose"] = s.toolAdvisorDiagnose
	s.handlers["bus_neural_suite"] = s.toolNeuralSuite
	s.handlers["bus_events_poll"] = s.toolEventsPoll
	s.handlers["bus_blackbox_control"] = s.toolBlackBoxControl
	s.handlers["bus_captures_manage"] = s.toolCapturesManage
}

func (s *Server) toolStatus(_ context.Context, _ json.RawMessage) (any, error) {
	snap := s.ensureTicked()
	models := nonNilSlice(snap.Models)
	return map[string]any{
		"server":            serverName,
		"version":           serverVersion,
		"sim_mode":          snap.SimMode,
		"sim_scene":         snap.SimScene,
		"verdict":           snap.Verdict,
		"advisor":           snap.Advisor,
		"rails":             snap.Rails,
		"auto_rail_off":     snap.Settings.AutoRailOffOnExit,
		"safe_gpio_lines":   busdrv.SafeUserGPIOLines,
		"i2c_bus":           snap.I2C.BusNum,
		"i2c_device_count":  len(snap.I2C.Entries),
		"uart_port":         snap.UART.Port,
		"uart_baud":         snap.UART.Baud,
		"uart_open":         snap.UART.Open,
		"spi_dev":           snap.SPI.Dev,
		"esp":               snap.ESP,
		"model_count":       len(models),
		"models":            models,
		"blackbox":          snap.BlackBox,
		"settings":          snap.Settings,
		"latest_event_id":   s.engine.Events().LatestID(),
	}, nil
}

func (s *Server) toolAdvisorDiagnose(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Focus string `json:"focus"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	focus := normalizeAction(args.Focus, "all")
	if !isValidAdvisorFocus(focus) {
		return nil, fmt.Errorf("unsupported focus %q: expected all | i2c | spi | uart | logic | power | esp", args.Focus)
	}
	snap := s.ensureTicked()
	hints := filterAdvisorHints(snap.Advisor.Hints, focus)
	return map[string]any{
		"focus":       focus,
		"risk_level":  snap.Advisor.RiskLevel,
		"summary":     snap.Advisor.Summary,
		"next_action": snap.Advisor.NextAction,
		"hint_count":  len(hints),
		"hints":       hints,
		"verdict":     snap.Verdict,
	}, nil
}

func isValidAdvisorFocus(f string) bool {
	switch f {
	case "all", "i2c", "spi", "uart", "logic", "power", "esp":
		return true
	default:
		return false
	}
}

func filterAdvisorHints(hints []busengine.AdvisorHint, focus string) []busengine.AdvisorHint {
	if focus == "all" {
		return nonNilSlice(hints)
	}
	out := make([]busengine.AdvisorHint, 0, len(hints))
	for _, h := range hints {
		if strings.EqualFold(h.Category, focus) {
			out = append(out, h)
		}
	}
	return out
}

func (s *Server) toolNeuralSuite(_ context.Context, _ json.RawMessage) (any, error) {
	snap := s.engine.Snapshot()
	models := nonNilSlice(snap.Models)
	totalBytes := 0
	domains := make([]uint16, 0, len(models))
	for _, m := range models {
		totalBytes += m.ByteSize
		domains = append(domains, m.Domain)
	}
	return map[string]any{
		"model_count":     len(models),
		"total_byte_size": totalBytes,
		"override_dir":    s.overrideDir,
		"domains":         domains,
		"models":          models,
	}, nil
}

func (s *Server) toolEventsPoll(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		SinceID uint64 `json:"since_id"`
		Limit   int    `json:"limit"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit < 0 {
		return nil, errors.New("limit must be >= 0")
	}
	events := nonNilSlice(s.engine.PollEvents(args.SinceID, args.Limit))
	return map[string]any{
		"since_id":  args.SinceID,
		"latest_id": s.engine.Events().LatestID(),
		"count":     len(events),
		"events":    events,
	}, nil
}

func (s *Server) toolBlackBoxControl(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
		Reason  string `json:"reason"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	switch normalizeAction(args.Action, "status") {
	case "status":
		snap := s.ensureTicked()
		return map[string]any{"action": "status", "blackbox": snap.BlackBox}, nil
	case "dump_now":
		saved, err := s.engine.TriggerBlackBoxDump(args.Reason)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"action":     "dump_now",
			"saved_file": saved,
			"blackbox":   s.engine.Snapshot().BlackBox,
		}, nil
	case "set_auto":
		cfg := s.engine.Snapshot().Settings
		cfg.BlackBoxAuto = args.Enabled
		if err := s.engine.UpdateSettings(cfg); err != nil {
			return nil, err
		}
		return map[string]any{
			"action":       "set_auto",
			"auto_enabled": args.Enabled,
			"blackbox":     s.engine.Snapshot().BlackBox,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q: expected status | dump_now | set_auto", args.Action)
	}
}

func (s *Server) toolCapturesManage(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action   string `json:"action"`
		Subdir   string `json:"subdir"`
		Filename string `json:"filename"`
		Confirm  bool   `json:"confirm"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	store := s.engine.Store()
	if store == nil {
		return nil, errors.New("bus-studio store not configured")
	}
	switch normalizeAction(args.Action, "list") {
	case "list":
		return listStoreFiles(store, args.Subdir)
	case "delete":
		return deleteStoreFile(store, args.Subdir, args.Filename, args.Confirm)
	default:
		return nil, fmt.Errorf("unsupported action %q: expected list | delete", args.Action)
	}
}

func listStoreFiles(store *busstore.Store, rawSubdir string) (any, error) {
	sub := strings.ToLower(strings.TrimSpace(rawSubdir))
	var cats []busstore.Category
	if sub == "" || sub == "all" {
		cats = []busstore.Category{busstore.CategoryCaptures, busstore.CategoryDumps, busstore.CategoryLogs}
		sub = "all"
	} else {
		cat, err := parseStoreCategory(sub)
		if err != nil {
			return nil, err
		}
		cats = []busstore.Category{cat}
	}
	files := make([]busstore.FileEntry, 0)
	for _, cat := range cats {
		entries, err := store.List(cat)
		if err != nil {
			return nil, err
		}
		files = append(files, entries...)
	}
	return map[string]any{"action": "list", "subdir": sub, "count": len(files), "files": files}, nil
}

func deleteStoreFile(store *busstore.Store, rawSubdir, filename string, confirm bool) (any, error) {
	if !confirm {
		return nil, errors.New("confirm=true is required to delete stored capture files")
	}
	sub := normalizeAction(rawSubdir, string(busstore.CategoryCaptures))
	cat, err := parseStoreCategory(sub)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(filename) == "" {
		return nil, errors.New("filename is required when action=delete")
	}
	if err := store.Delete(cat, filename); err != nil {
		return nil, err
	}
	return map[string]any{
		"action":   "delete",
		"subdir":   string(cat),
		"filename": filename,
		"deleted":  true,
	}, nil
}

func parseStoreCategory(sub string) (busstore.Category, error) {
	switch busstore.Category(sub) {
	case busstore.CategoryCaptures, busstore.CategoryDumps, busstore.CategoryLogs:
		return busstore.Category(sub), nil
	default:
		return "", fmt.Errorf("%w: %q (expected captures | dumps | logs)", busstore.ErrInvalidCategory, sub)
	}
}
