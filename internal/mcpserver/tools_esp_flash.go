package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

const (
	defaultESPBackupBytes = 4096
	defaultESPAppOffset   = 0x10000
)

func (s *Server) toolESPPowerProfile(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		Confirm bool   `json:"confirm"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	switch normalizeAction(args.Action, "status") {
	case "status":
		snap := s.ensureTicked().ESP
		profiles := nonNilSlice(snap.GoldenProfiles)
		return map[string]any{
			"action":            "status",
			"port":              snap.Port,
			"connected":         snap.Connected,
			"power_ml":          snap.PowerML,
			"golden_count":      len(profiles),
			"golden_profiles":   profiles,
			"golden_match_name": snap.GoldenMatchName,
			"golden_match_sim":  snap.GoldenMatchSim,
			"golden_delta_pct":  snap.GoldenDeltaPct,
		}, nil
	case "enroll_golden":
		return s.enrollESPGoldenPower(args.Name)
	case "clear_golden":
		if !args.Confirm {
			return nil, errors.New("confirm=true is required to clear enrolled ESP golden power profiles")
		}
		if err := s.engine.ClearESPGoldenPower(); err != nil {
			return nil, err
		}
		return map[string]any{
			"action":       "clear_golden",
			"cleared":      true,
			"golden_count": 0,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q: expected status | enroll_golden | clear_golden", args.Action)
	}
}

func (s *Server) enrollESPGoldenPower(rawName string) (any, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return nil, errors.New("name is required when action=enroll_golden")
	}
	s.ensureTicked()
	prof, err := s.engine.EnrollESPGoldenPower(name)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().ESP
	return map[string]any{
		"action":            "enroll_golden",
		"profile":           prof,
		"golden_count":      len(snap.GoldenProfiles),
		"golden_match_name": snap.GoldenMatchName,
		"golden_match_sim":  snap.GoldenMatchSim,
		"golden_delta_pct":  snap.GoldenDeltaPct,
	}, nil
}

func (s *Server) toolESPFlashBackup(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port     string `json:"port"`
		Offset   *int64 `json:"offset"`
		Length   *int64 `json:"length"`
		Filename string `json:"filename"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	offset, length, err := validateESPBackupRange(args.Offset, args.Length)
	if err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(args.Filename)
	if filename != "" {
		if _, err := busstore.SanitizeFilename(filename); err != nil {
			return nil, err
		}
	}
	dst, shaHex, err := s.engine.BackupESPFlash(args.Port, offset, length, filename)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().ESP
	return map[string]any{
		"port":       snap.Port,
		"offset":     offset,
		"offset_hex": fmt.Sprintf("0x%x", offset),
		"length":     length,
		"filename":   filepath.Base(dst),
		"path":       dst,
		"sha256_hex": shaHex,
		"read_only":  true,
	}, nil
}

func validateESPBackupRange(offArg, lenArg *int64) (uint32, uint32, error) {
	var offset int64
	if offArg != nil {
		offset = *offArg
	}
	length := int64(defaultESPBackupBytes)
	if lenArg != nil {
		length = *lenArg
	}
	if offset < 0 || length <= 0 || length > esp32.MaxFlashTransferBytes || offset+length > esp32.MaxFlashTransferBytes {
		return 0, 0, fmt.Errorf("%w: offset=%d len=%d (max %d)", esp32.ErrTransferTooLarge, offset, length, esp32.MaxFlashTransferBytes)
	}
	return uint32(offset), uint32(length), nil
}

func (s *Server) toolESPFlashWrite(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Port         string `json:"port"`
		Filename     string `json:"filename"`
		Offset       *int64 `json:"offset"`
		VerifyMD5    *bool  `json:"verify_md5"`
		AllowRaw     bool   `json:"allow_raw"`
		ConfirmHW    bool   `json:"confirm_hw"`
		ConfirmFlash bool   `json:"confirm_flash"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if !args.ConfirmHW {
		return nil, fmt.Errorf("%w: confirm_hw=true is required to authorize ESP32 flash write", esp32.ErrSafetyGate)
	}
	if !args.ConfirmFlash {
		return nil, fmt.Errorf("%w: confirm_flash=true is required as secondary gate to overwrite ESP32 flash", esp32.ErrSafetyGate)
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		return nil, errors.New("filename is required for esp_flash_write")
	}
	if _, err := busstore.SanitizeFilename(filename); err != nil {
		return nil, err
	}
	offset := int64(defaultESPAppOffset)
	if args.Offset != nil {
		offset = *args.Offset
	}
	if offset < 0 || offset >= esp32.MaxFlashTransferBytes {
		return nil, fmt.Errorf("%w: offset=%d", esp32.ErrTransferTooLarge, offset)
	}
	verifyMD5 := true
	if args.VerifyMD5 != nil {
		verifyMD5 = *args.VerifyMD5
	}
	md5Hex, err := s.engine.WriteESPFlash(args.Port, filename, uint32(offset), verifyMD5, args.AllowRaw, args.ConfirmHW, args.ConfirmFlash)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().ESP
	return map[string]any{
		"port":         snap.Port,
		"filename":     filename,
		"offset":       uint32(offset),
		"offset_hex":   fmt.Sprintf("0x%x", offset),
		"verify_md5":   verifyMD5,
		"allow_raw":    args.AllowRaw,
		"md5_hex":      md5Hex,
		"flashed":      true,
		"efuse_writes": false,
	}, nil
}
