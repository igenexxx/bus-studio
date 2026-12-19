package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busstore"
)

const defaultSPIScanBytes = 4096

func (s *Server) registerSPITools() {
	s.handlers["bus_spi_jedec"] = s.toolSPIJedec
	s.handlers["bus_spi_read_dump"] = s.toolSPIReadDump
	s.handlers["bus_spi_entropy_scan"] = s.toolSPIEntropyScan
}

func (s *Server) toolSPIJedec(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Dev     string `json:"dev"`
		SpeedHz int    `json:"speed_hz"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	snap, err := s.engine.ProbeSPI(args.Dev, args.SpeedHz)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"dev":       snap.Dev,
		"speed_hz":  snap.SpeedHz,
		"jedec":     snap.Jedec,
		"decoded":   snap.Decoded,
		"status":    snap.Status,
		"entropy":   snap.Entropy,
		"firmware":  snap.Firmware,
		"stream_ml": snap.StreamML,
	}, nil
}

func (s *Server) toolSPIReadDump(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Dev      string `json:"dev"`
		SpeedHz  int    `json:"speed_hz"`
		Length   int    `json:"length"`
		Filename string `json:"filename"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	length, err := validateSPILength(args.Length)
	if err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		filename = fmt.Sprintf("spi_dump_%s.bin", time.Now().UTC().Format("20060102_150405"))
	} else if _, err := busstore.SanitizeFilename(filename); err != nil {
		return nil, err
	}
	dst, err := s.engine.DumpSPIFlash(args.Dev, args.SpeedHz, length, filename)
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot().SPI
	return map[string]any{
		"dev":       snap.Dev,
		"speed_hz":  snap.SpeedHz,
		"length":    length,
		"filename":  filename,
		"path":      dst,
		"read_only": true,
	}, nil
}

func (s *Server) toolSPIEntropyScan(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Dev     string `json:"dev"`
		SpeedHz int    `json:"speed_hz"`
		Length  int    `json:"length"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	length, err := validateSPILength(args.Length)
	if err != nil {
		return nil, err
	}
	probe, err := s.engine.ProbeSPI(args.Dev, args.SpeedHz)
	if err != nil {
		return nil, err
	}
	data, err := s.engine.Transport().ReadSPIFlash(probe.Dev, probe.SpeedHz, 0, length)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"dev":       probe.Dev,
		"speed_hz":  probe.SpeedHz,
		"length":    len(data),
		"entropy":   busdsp.ShannonEntropy(data),
		"firmware":  busdsp.InspectFirmwareHeader(data),
		"blocks":    computeEntropyBlocks(data),
		"stream_ml": probe.StreamML,
	}, nil
}

func validateSPILength(length int) (int, error) {
	if length == 0 {
		return defaultSPIScanBytes, nil
	}
	if length < 0 {
		return 0, fmt.Errorf("invalid SPI length %d", length)
	}
	if length > busdrv.MaxSPIFlashReadBytes {
		return 0, fmt.Errorf("%w: requested %d bytes (max %d)", busdrv.ErrSPITransferTooLarge, length, busdrv.MaxSPIFlashReadBytes)
	}
	return length, nil
}

func computeEntropyBlocks(data []byte) []map[string]any {
	if len(data) == 0 {
		return []map[string]any{}
	}
	blockSize := max(256, (len(data)+15)/16)
	blocks := make([]map[string]any, 0, 16)
	for off := 0; off < len(data); off += blockSize {
		end := min(off+blockSize, len(data))
		chunk := data[off:end]
		fw := busdsp.InspectFirmwareHeader(chunk)
		blocks = append(blocks, map[string]any{
			"offset":  off,
			"length":  len(chunk),
			"entropy": fw.Entropy,
			"kind":    fw.Kind,
		})
	}
	return blocks
}
