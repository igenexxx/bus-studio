package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

func (s *Server) registerESPTools() {
	s.handlers["esp_chip_info"] = s.toolESPChipInfo
	s.handlers["esp_efuse_audit"] = s.toolESPEFuseAudit
	s.handlers["esp_partitions_inspect"] = s.toolESPPartitionsInspect
	s.handlers["esp_crash_diagnose"] = s.toolESPCrashDiagnose
	s.handlers["esp_heap_watch"] = s.toolESPHeapWatch
	s.handlers["esp_power_profile"] = s.toolESPPowerProfile
	s.handlers["esp_flash_backup"] = s.toolESPFlashBackup
	s.handlers["esp_flash_write"] = s.toolESPFlashWrite
}

func (s *Server) toolESPChipInfo(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port      string `json:"port"`
		ResetMode string `json:"reset_mode"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	mode, ok := esp32.ParseResetMode(args.ResetMode)
	if !ok {
		return nil, fmt.Errorf("unsupported reset_mode %q: expected auto | s3_usb_jtag | classic_uart | normal", args.ResetMode)
	}
	snap, err := s.engine.ProbeESPChip(args.Port, mode)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"connected":     snap.Connected,
		"port":          snap.Port,
		"usb_vid":       snap.USBVID,
		"usb_pid":       snap.USBPID,
		"is_s3_native":  snap.IsS3Native,
		"usb_host_hint": snap.USBHostHint,
		"reset_mode":    mode.String(),
		"chip":          snap.Chip,
		"security":      snap.Security,
		"read_only":     true,
	}, nil
}

func (s *Server) toolESPEFuseAudit(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port string `json:"port"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	sec, chip, err := s.engine.AuditESPEFuses(args.Port)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().ESP
	return map[string]any{
		"port":         snap.Port,
		"is_s3_native": snap.IsS3Native,
		"chip":         chip,
		"security":     sec,
		"grade":        sec.Grade,
		"read_only":    true,
		"efuse_writes": false,
	}, nil
}

func (s *Server) toolESPPartitionsInspect(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port    string `json:"port"`
		ScanNVS *bool  `json:"scan_nvs"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	scanNVS := true
	if args.ScanNVS != nil {
		scanNVS = *args.ScanNVS
	}
	snap, err := s.engine.InspectESPPartitions(args.Port, scanNVS)
	if err != nil {
		return nil, err
	}
	parts := nonNilSlice(snap.Partitions)
	nvs := enforceRedactedNVSAudit(snap.NVSRisk)
	return map[string]any{
		"port":            snap.Port,
		"chip":            snap.Chip,
		"scan_nvs":        scanNVS,
		"partition_count": len(parts),
		"partitions":      parts,
		"app_desc":        snap.AppDesc,
		"nvs_risk":        nvs,
		"security":        snap.Security,
		"audit_ml":        snap.AuditML,
		"redacted_nvs":    true,
	}, nil
}

func enforceRedactedNVSAudit(audit esp32.NVSAudit) esp32.NVSAudit {
	audit.Namespaces = nonNilSlice(audit.Namespaces)
	findings := make([]esp32.NVSSecretFinding, len(audit.Findings))
	for i, f := range audit.Findings {
		if !strings.HasPrefix(f.RedactedValue, "[REDACTED") {
			f.RedactedValue = "[REDACTED]"
		}
		findings[i] = f
	}
	audit.Findings = findings
	return audit
}

func (s *Server) toolESPCrashDiagnose(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port      string `json:"port"`
		SymbolMap string `json:"symbol_map"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	symFile := strings.TrimSpace(args.SymbolMap)
	if symFile != "" {
		if _, err := busstore.SanitizeFilename(symFile); err != nil {
			return nil, err
		}
	}
	snap, err := s.engine.DiagnoseESPCrash(args.Port, symFile)
	if err != nil {
		return nil, err
	}
	snap.Crash.Backtrace = nonNilSlice(snap.Crash.Backtrace)
	snap.Crash.ResolvedSymbols = nonNilSlice(snap.Crash.ResolvedSymbols)
	snap.Heap.History = nonNilSlice(snap.Heap.History)
	return map[string]any{
		"port":         snap.Port,
		"connected":    snap.Connected,
		"crash":        snap.Crash,
		"heap":         snap.Heap,
		"crash_ml":     snap.CrashML,
		"prescription": snap.Prescription,
	}, nil
}

func (s *Server) toolESPHeapWatch(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action string `json:"action"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	switch normalizeAction(args.Action, "status") {
	case "status":
		snap := s.engine.Snapshot().ESP
		snap.Heap.History = nonNilSlice(snap.Heap.History)
		return map[string]any{
			"action":       "status",
			"port":         snap.Port,
			"connected":    snap.Connected,
			"heap":         snap.Heap,
			"crash_ml":     snap.CrashML,
			"prescription": snap.Prescription,
		}, nil
	case "reset":
		s.engine.ResetESPHeapWatch()
		snap := s.engine.Snapshot().ESP
		snap.Heap.History = nonNilSlice(snap.Heap.History)
		return map[string]any{
			"action": "reset",
			"reset":  true,
			"heap":   snap.Heap,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q: expected status | reset", args.Action)
	}
}
