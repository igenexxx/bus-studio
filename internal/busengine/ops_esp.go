package busengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

const (
	espDefaultBaud      = 115200
	espPartTableOffset  = 0x8000
	espDefaultNVSOffset = 0x9000
	espDefaultAppOffset = 0x10000
	espInspectPageBytes = 0x1000
	espDiagnoseDrainMax = 6
)

type espPortChoice struct {
	path       string
	usbVID     string
	usbPID     string
	isS3Native bool
}

// ProbeESPChip enters ROM bootloader mode via DTR/RTS and reads chip identity & eFuses read-only.
func (e *Engine) ProbeESPChip(port string, resetMode esp32.ResetMode) (ESPSnapshot, error) {
	if e.deps.tr == nil {
		return ESPSnapshot{}, errors.New("busengine: nil transport")
	}
	choice := e.resolveESPPort(port)

	var (
		chip esp32.ChipInfo
		sec  esp32.SecurityAudit
	)
	err := e.withESPBootloaderHW(choice, resetMode, func() error {
		var pErr error
		chip, sec, pErr = esp32.ProbeChipROM(e.deps.tr, choice.isS3Native)
		return pErr
	})

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.esp.snap.LastErr = err.Error()
		return cloneESPSnapshot(e.esp.snap), err
	}
	e.applyESPProbeLocked(choice, chip, sec)
	return cloneESPSnapshot(e.esp.snap), nil
}

// AuditESPEFuses performs a strictly read-only eFuse security posture audit and emits EventESPSecurityRisk on Grade D/F.
func (e *Engine) AuditESPEFuses(port string) (esp32.SecurityAudit, esp32.ChipInfo, error) {
	snap, err := e.ProbeESPChip(port, esp32.ResetAuto)
	if err != nil {
		return esp32.SecurityAudit{}, esp32.ChipInfo{}, err
	}
	if snap.Security.Grade == "D" || snap.Security.Grade == "F" {
		e.deps.events.Emit(BusEvent{
			Kind:     EventESPSecurityRisk,
			Severity: espSecurityGradeSeverity(snap.Security.Grade),
			Detail:   fmt.Sprintf("ESP32 eFuse security Grade %s: %s", snap.Security.Grade, snap.Security.Summary),
		})
	}
	return snap.Security, snap.Chip, nil
}

// InspectESPPartitions reads partition table (0x8000), primary 0xE9 app header, optional redacted NVS page,
// runs ESPFirmwareAuditNet-1D, updates security grade, and emits EventESPSecurityRisk if plaintext secrets exist.
func (e *Engine) InspectESPPartitions(port string, scanNVS bool) (ESPSnapshot, error) {
	if e.deps.tr == nil {
		return ESPSnapshot{}, errors.New("busengine: nil transport")
	}
	choice := e.resolveESPPort(port)

	var (
		chip     esp32.ChipInfo
		sec      esp32.SecurityAudit
		entries  []esp32.PartitionEntry
		appDesc  esp32.AppDesc
		nvsAudit esp32.NVSAudit
		auditBuf []byte
	)
	err := e.withESPBootloaderHW(choice, esp32.ResetAuto, func() error {
		var pErr error
		chip, sec, pErr = esp32.ProbeChipROM(e.deps.tr, choice.isS3Native)
		if pErr != nil {
			return pErr
		}
		ptRes, pErr := esp32.BackupFlash(e.deps.tr, espPartTableOffset, espInspectPageBytes, nil)
		if pErr != nil {
			return pErr
		}
		entries, _ = esp32.ParsePartitionTable(ptRes.Data)
		appOff, nvsOff := locateESPPartitionOffsets(entries)

		appRes, pErr := esp32.BackupFlash(e.deps.tr, appOff, espInspectPageBytes, nil)
		if pErr != nil {
			return pErr
		}
		appDesc = esp32.ParseESPImageHeader(appRes.Data)
		auditBuf = appRes.Data

		if scanNVS {
			nvsRes, nErr := esp32.BackupFlash(e.deps.tr, nvsOff, espInspectPageBytes, nil)
			if nErr != nil {
				return nErr
			}
			nvsAudit = sanitizeNVSAudit(esp32.ScanNVSPlaintextRisk(nvsRes.Data))
			if nvsAudit.HighRisk || isNVSActiveHeader(nvsRes.Data) {
				auditBuf = nvsRes.Data
			}
		}
		return nil
	})

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.esp.snap.LastErr = err.Error()
		return cloneESPSnapshot(e.esp.snap), err
	}

	e.applyESPProbeLocked(choice, chip, sec)
	e.esp.snap.Partitions = entries
	e.esp.snap.AppDesc = appDesc
	if scanNVS {
		e.esp.snap.NVSRisk = nvsAudit
	}
	e.esp.snap.Security = esp32.EvaluateESPSecurityGrade(sec, e.esp.snap.NVSRisk)

	esp32.ExtractAuditTensor(auditBuf, &e.esp.auditIn)
	var auditRes busml.ESPAuditResult
	if e.deps.suite != nil && e.deps.suite.ESPAuditNet != nil {
		auditRes = busml.InferESPAudit(e.deps.suite.ESPAuditNet, &e.esp.auditWS, &e.esp.auditIn)
	} else {
		auditRes = fallbackESPAuditInfer(auditBuf, e.esp.snap.NVSRisk, &e.esp.auditIn)
	}
	e.esp.snap.AuditML = auditRes

	if e.esp.snap.NVSRisk.HighRisk || auditRes.Label == "NVS_Plaintext_Secrets_Risk" || auditRes.SecretRisk >= 0.70 {
		e.deps.events.Emit(BusEvent{
			Kind:     EventESPSecurityRisk,
			Severity: SevCritical,
			Detail: fmt.Sprintf("ESP32 plaintext NVS secret risk (%d redacted finding(s), Grade %s)",
				len(e.esp.snap.NVSRisk.Findings), e.esp.snap.Security.Grade),
			Value: auditRes.SecretRisk,
		})
	}
	return cloneESPSnapshot(e.esp.snap), nil
}

// DiagnoseESPCrash optionally loads a sandboxed linker .map symbol table, drains pending UART lines
// into CrashDoctor, and runs ESPBootCrashNet-1D + PrescriptionForClass.
func (e *Engine) DiagnoseESPCrash(port string, symbolMapFile string) (ESPSnapshot, error) {
	if strings.TrimSpace(symbolMapFile) != "" {
		if err := e.loadESPSymbolMap(symbolMapFile); err != nil {
			return ESPSnapshot{}, err
		}
	}

	drained, err := e.drainESPUART(port)
	if err != nil {
		return ESPSnapshot{}, err
	}

	now := time.Now().UTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(drained) > 0 {
		e.ingestUARTBytesLocked(drained, now)
	}
	e.runESPCrashInferLocked(now)
	return cloneESPSnapshot(e.esp.snap), nil
}

// ResetESPHeapWatch resets CrashDoctor heap telemetry, panic counters, and cached crash verdict.
func (e *Engine) ResetESPHeapWatch() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.esp.doctor != nil {
		e.esp.doctor.Reset()
	}
	e.esp.snap.Crash = esp32.CrashReport{Core: -1}
	e.esp.snap.Heap = esp32.HeapMetrics{}
	e.esp.snap.CrashML = busml.ESPCrashResult{}
	e.esp.snap.Prescription = ""
	e.esp.lastCrashEvt = ""
	e.esp.lastPanicCnt = 0
}

func (e *Engine) loadESPSymbolMap(symbolMapFile string) error {
	if e.deps.store == nil {
		return errors.New("busengine: store not configured")
	}
	mapPath, err := e.deps.store.ResolveESPPath(busstore.CategorySymbols, symbolMapFile)
	if err != nil {
		return err
	}
	st, err := esp32.LoadMapFile(mapPath)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.esp.symbols = st
	if e.esp.doctor == nil {
		e.esp.doctor = esp32.NewCrashDoctor()
	}
	e.esp.doctor.SetSymbols(st)
	e.mu.Unlock()
	return nil
}

func (e *Engine) drainESPUART(port string) ([]byte, error) {
	if e.deps.tr == nil {
		return nil, nil
	}
	e.mu.Lock()
	isOpen := e.uart.snap.Open
	e.mu.Unlock()
	if !isOpen || strings.TrimSpace(port) != "" {
		choice := e.resolveESPPort(port)
		if err := e.OpenUART(choice.path, espDefaultBaud); err != nil {
			return nil, err
		}
	}
	var drained []byte
	e.hwMu.Lock()
	for range espDiagnoseDrainMax {
		chunk, err := e.deps.tr.ReadUART(512)
		if err != nil || len(chunk) == 0 {
			break
		}
		drained = append(drained, chunk...)
	}
	e.hwMu.Unlock()
	return drained, nil
}

func (e *Engine) resolveESPPort(port string) espPortChoice {
	e.mu.Lock()
	ports := slices.Clone(e.uart.snap.Ports)
	fallbackPort := e.uart.snap.Port
	if fallbackPort == "" {
		fallbackPort = e.life.settings.DefaultUARTPort
	}
	e.mu.Unlock()

	if len(ports) == 0 && e.deps.tr != nil {
		if refreshed, err := e.RefreshUARTPorts(); err == nil {
			ports = refreshed
		}
	}
	port = strings.TrimSpace(port)
	if port != "" {
		for _, p := range ports {
			if p.Path == port {
				return espPortChoice{path: p.Path, usbVID: p.USBVID, usbPID: p.USBPID, isS3Native: p.IsESP32S3Native}
			}
		}
		return espPortChoice{path: port, isS3Native: strings.Contains(port, "ttyACM")}
	}
	for _, p := range ports {
		if p.IsESP32S3Native {
			return espPortChoice{path: p.Path, usbVID: p.USBVID, usbPID: p.USBPID, isS3Native: true}
		}
	}
	for _, p := range ports {
		if isESPUSBPort(p) {
			return espPortChoice{path: p.Path, usbVID: p.USBVID, usbPID: p.USBPID, isS3Native: p.IsESP32S3Native}
		}
	}
	if fallbackPort == "" {
		fallbackPort = "/dev/ttyS0"
	}
	return espPortChoice{path: fallbackPort}
}

func (e *Engine) withESPBootloaderHW(choice espPortChoice, resetMode esp32.ResetMode, fn func() error) error {
	stepDelay := time.Duration(0)
	if e.deps.tr.IsSim() {
		stepDelay = -1
	}
	e.hwMu.Lock()
	defer e.hwMu.Unlock()
	if err := e.deps.tr.OpenUART(choice.path, espDefaultBaud); err != nil {
		return err
	}
	mode := esp32.ResolveResetMode(resetMode, choice.isS3Native)
	if err := esp32.EnterBootloader(e.deps.tr, mode, stepDelay); err != nil {
		return err
	}
	return fn()
}

func (e *Engine) applyESPProbeLocked(choice espPortChoice, chip esp32.ChipInfo, sec esp32.SecurityAudit) {
	e.esp.snap.Connected = true
	e.esp.snap.Port = choice.path
	e.esp.snap.USBVID = choice.usbVID
	e.esp.snap.USBPID = choice.usbPID
	e.esp.snap.IsS3Native = choice.isS3Native
	e.esp.snap.Chip = chip
	e.esp.snap.Security = esp32.EvaluateESPSecurityGrade(sec, e.esp.snap.NVSRisk)
	e.esp.snap.LastErr = ""
	e.uart.snap.Port = choice.path
	e.uart.snap.Baud = espDefaultBaud
	e.uart.snap.Open = true
}

func (e *Engine) setESPLastErr(err error) {
	e.mu.Lock()
	e.esp.snap.LastErr = err.Error()
	e.mu.Unlock()
}
