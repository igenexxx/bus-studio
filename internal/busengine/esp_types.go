package busengine

import (
	"slices"
	"strings"
	"sync"
	"time"

	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

// ESPSnapshot captures ESP32/ESP32-S3 USB identity, silicon/eFuse audit, partition/NVS inspection,
// live CrashDoctor/Heap diagnostics, 3 ESP INT8 ML verdicts, Golden Power matching, and flash status.
type ESPSnapshot struct {
	Connected       bool                       `json:"connected"`
	Port            string                     `json:"port,omitempty"`
	USBVID          string                     `json:"usb_vid,omitempty"`
	USBPID          string                     `json:"usb_pid,omitempty"`
	IsS3Native      bool                       `json:"is_s3_native"`
	USBHostHint     bool                       `json:"usb_host_hint"`
	Chip            esp32.ChipInfo             `json:"chip"`
	Security        esp32.SecurityAudit        `json:"security"`
	Partitions      []esp32.PartitionEntry     `json:"partitions,omitempty"`
	AppDesc         esp32.AppDesc              `json:"app_desc"`
	NVSRisk         esp32.NVSAudit             `json:"nvs_risk"`
	Crash           esp32.CrashReport          `json:"crash"`
	Heap            esp32.HeapMetrics          `json:"heap"`
	CrashML         busml.ESPCrashResult       `json:"crash_ml"`
	PowerML         busml.ESPPowerResult       `json:"power_ml"`
	AuditML         busml.ESPAuditResult       `json:"audit_ml"`
	GoldenProfiles  []busstore.ESPPowerProfile `json:"golden_profiles,omitempty"`
	GoldenMatchName string                     `json:"golden_match_name,omitempty"`
	GoldenMatchSim  float32                    `json:"golden_match_sim,omitempty"`
	GoldenDeltaPct  float32                    `json:"golden_delta_pct,omitempty"`
	Prescription    string                     `json:"prescription,omitempty"`
	LastBackupFile  string                     `json:"last_backup_file,omitempty"`
	LastBackupSHA   string                     `json:"last_backup_sha,omitempty"`
	LastFlashFile   string                     `json:"last_flash_file,omitempty"`
	LastErr         string                     `json:"last_err,omitempty"`
}

// espState is the cohesive private ESP32 subsystem state composed inside Engine.
type espState struct {
	doctor       *esp32.CrashDoctor
	symbols      *esp32.SymbolTable
	golden       *busstore.ESPPowerProfileStore
	simROMMu     sync.Mutex
	simROM       *esp32.SimROMResponder
	snap         ESPSnapshot
	currWin      []float32
	voltWin      []float32
	crashIn      [busml.ESPCrashChannels * busml.ESPCrashSeqLen]float32
	crashWS      busml.ESPCrashWorkspace
	powerIn      [busml.ESPPowerChannels * busml.ESPPowerSeqLen]float32
	powerWS      busml.ESPPowerWorkspace
	auditIn      [busml.ESPAuditChannels * busml.ESPAuditSeqLen]float32
	auditWS      busml.ESPAuditWorkspace
	lastCrashEvt string
	lastPanicCnt int
	lastPowerEvt string
	lastPowerAt  time.Time
}

func cloneESPSnapshot(s ESPSnapshot) ESPSnapshot {
	s.Partitions = slices.Clone(s.Partitions)
	s.NVSRisk.Namespaces = slices.Clone(s.NVSRisk.Namespaces)
	s.NVSRisk.Findings = slices.Clone(s.NVSRisk.Findings)
	s.Crash.Backtrace = slices.Clone(s.Crash.Backtrace)
	s.Crash.ResolvedSymbols = slices.Clone(s.Crash.ResolvedSymbols)
	s.Heap.History = slices.Clone(s.Heap.History)
	s.GoldenProfiles = slices.Clone(s.GoldenProfiles)
	return s
}

func locateESPPartitionOffsets(entries []esp32.PartitionEntry) (appOff, nvsOff uint32) {
	appOff, nvsOff = espDefaultAppOffset, espDefaultNVSOffset
	foundApp, foundNVS := false, false
	for _, p := range entries {
		if !foundApp && p.Type == 0x00 && (p.SubType == 0x10 || p.SubType == 0x00) {
			appOff, foundApp = p.Offset, true
		}
		if !foundNVS && p.Type == 0x01 && p.SubType == 0x02 {
			nvsOff, foundNVS = p.Offset, true
		}
	}
	return appOff, nvsOff
}

func isNVSActiveHeader(raw []byte) bool {
	return len(raw) >= 16 && raw[0] == 0xFE && raw[1] == 0xFF && raw[2] == 0xFF && raw[3] == 0xFF
}

// sanitizeNVSAudit enforces the ESP-IDF 15-char NVS key invariant so raw secret values
// matching substrings like "secret" can never leak through Findings[].Key.
func sanitizeNVSAudit(a esp32.NVSAudit) esp32.NVSAudit {
	if len(a.Findings) == 0 {
		return a
	}
	clean := make([]esp32.NVSSecretFinding, 0, len(a.Findings))
	for _, f := range a.Findings {
		if !isValidNVSKeyName(f.Key) {
			continue
		}
		if !strings.HasPrefix(f.RedactedValue, "[REDACTED") {
			f.RedactedValue = "[REDACTED]"
		}
		clean = append(clean, f)
	}
	a.Findings = clean
	a.HighRisk = len(clean) > 0
	return a
}

func isValidNVSKeyName(k string) bool {
	if len(k) == 0 || len(k) > 15 {
		return false
	}
	for i := range len(k) {
		c := k[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
