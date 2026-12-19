package busengine

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

const (
	espPowerMinSamples   = 8
	espPowerFaultCool    = 10 * time.Second
	espPowerProfilesFile = "esp_power_profiles.json"
)

func espConfigDir(cfgPath string) string {
	if strings.TrimSpace(cfgPath) == "" {
		return ""
	}
	return filepath.Dir(cfgPath)
}

// initESP initializes CrashDoctor, Golden Power Profile storage, and the simulated ESP32-S3 ROM responder.
func (e *Engine) initESP(cfgDir string) {
	e.esp.doctor = esp32.NewCrashDoctor()

	profilePath := ""
	switch {
	case strings.TrimSpace(cfgDir) != "":
		profilePath = filepath.Join(cfgDir, espPowerProfilesFile)
	case e.deps.store != nil && e.deps.store.BaseDir() != "":
		profilePath = filepath.Join(e.deps.store.BaseDir(), espPowerProfilesFile)
	}
	e.esp.golden = busstore.NewESPPowerProfileStore(profilePath)
	e.esp.snap.GoldenProfiles = e.esp.golden.List()

	if e.deps.tr == nil {
		return
	}
	if sim, ok := e.deps.tr.(*busdrv.SimTransport); ok {
		e.setSimROM(esp32.NewSimROMResponder(sim.SceneName()))
		sim.SetESPSLIPHandler(e.handleSimESPSLIP)
	}
	if ports, err := e.deps.tr.ListUARTPorts(); err == nil {
		e.uart.snap.Ports = ports
		e.syncESPPortsLocked()
	}
}

func (e *Engine) setSimROM(rom *esp32.SimROMResponder) {
	e.esp.simROMMu.Lock()
	e.esp.simROM = rom
	e.esp.simROMMu.Unlock()
}

func (e *Engine) handleSimESPSLIP(scene busdrv.SimScene, tx []byte) []byte {
	e.esp.simROMMu.Lock()
	rom := e.esp.simROM
	if rom == nil {
		rom = esp32.NewSimROMResponder(scene.String())
		e.esp.simROM = rom
	}
	e.esp.simROMMu.Unlock()
	return rom.HandleSLIP(tx)
}

func (e *Engine) resetESPForSceneLocked(scene busdrv.SimScene, ports []busdrv.UARTPortInfo) {
	if e.esp.doctor == nil {
		e.esp.doctor = esp32.NewCrashDoctor()
	} else {
		e.esp.doctor.Reset()
	}
	if e.deps.tr != nil && e.deps.tr.IsSim() {
		e.setSimROM(esp32.NewSimROMResponder(scene.String()))
	}
	var profiles []busstore.ESPPowerProfile
	if e.esp.golden != nil {
		profiles = e.esp.golden.List()
	}
	e.esp.snap = ESPSnapshot{GoldenProfiles: profiles}
	e.esp.currWin = nil
	e.esp.voltWin = nil
	e.esp.lastCrashEvt = ""
	e.esp.lastPanicCnt = 0
	e.esp.lastPowerEvt = ""
	e.esp.lastPowerAt = time.Time{}
	if ports != nil {
		e.uart.snap.Ports = ports
	}
	e.syncESPPortsLocked()
}

func (e *Engine) syncESPPortsLocked() {
	ports := e.uart.snap.Ports
	if len(ports) == 0 && e.deps.tr == nil {
		return
	}
	hasUSB := false
	bestIdx := -1
	for i, p := range ports {
		if p.IsUSB {
			hasUSB = true
		}
		if !isESPUSBPort(p) {
			continue
		}
		if bestIdx < 0 || (p.IsESP32S3Native && !ports[bestIdx].IsESP32S3Native) {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		p := ports[bestIdx]
		e.esp.snap.Connected = true
		e.esp.snap.Port = p.Path
		e.esp.snap.USBVID = p.USBVID
		e.esp.snap.USBPID = p.USBPID
		e.esp.snap.IsS3Native = p.IsESP32S3Native
		e.esp.snap.USBHostHint = false
		return
	}
	e.esp.snap.Connected = false
	e.esp.snap.Port = ""
	e.esp.snap.USBVID = ""
	e.esp.snap.USBPID = ""
	e.esp.snap.IsS3Native = false
	e.esp.snap.USBHostHint = !hasUSB
}

func isESPUSBPort(p busdrv.UARTPortInfo) bool {
	if !p.IsUSB {
		return false
	}
	if p.IsESP32S3Native {
		return true
	}
	vid := strings.ToLower(strings.TrimSpace(p.USBVID))
	switch vid {
	case "303a", "10c4", "1a86", "0403":
		return true
	}
	meta := strings.ToLower(p.Name + " " + p.Product)
	return strings.Contains(meta, "esp32") ||
		strings.Contains(meta, "cp210") ||
		strings.Contains(meta, "ch34") ||
		strings.Contains(meta, "ch91") ||
		strings.Contains(meta, "jtag")
}

// observeESPUARTLineLocked feeds one decoded UART line into CrashDoctor, runs ESPBootCrashNet-1D,
// updates Crash/Heap/Prescription, and emits EventESPCrash on panics, bootloops, or heap leaks.
func (e *Engine) observeESPUARTLineLocked(now time.Time, line string) {
	if e.esp.doctor == nil {
		e.esp.doctor = esp32.NewCrashDoctor()
	}
	if e.esp.symbols != nil {
		e.esp.doctor.SetSymbols(e.esp.symbols)
	}
	e.esp.doctor.IngestLine(line)
	e.runESPCrashInferLocked(now)
}

func (e *Engine) runESPCrashInferLocked(_ time.Time) {
	if e.esp.doctor == nil {
		return
	}
	report := e.esp.doctor.Report()
	heap := e.esp.doctor.Heap()
	e.esp.snap.Crash = report
	e.esp.snap.Heap = heap

	// Do not run ESPBootCrashNet-1D on an all-zero empty tensor before any UART telemetry arrives.
	if !e.esp.doctor.HasTelemetry() {
		e.esp.snap.CrashML = busml.ESPCrashResult{}
		e.esp.snap.Prescription = ""
		return
	}

	esp32.ExtractCrashTensor(e.esp.doctor, &e.esp.crashIn)
	var res busml.ESPCrashResult
	if e.deps.suite != nil && e.deps.suite.ESPCrashNet != nil {
		res = busml.InferESPCrash(e.deps.suite.ESPCrashNet, &e.esp.crashWS, &e.esp.crashIn)
	} else {
		res = fallbackESPCrashInfer(report, heap, &e.esp.crashIn)
	}
	// Protocol invariant: a clean SPI_FAST_FLASH_BOOT with zero panics is by definition
	// not trapped in strapping download mode (short ROM-only logs when app prints to USB CDC).
	if !report.HasCrash && report.PanicCount == 0 &&
		strings.Contains(report.BootMode, "SPI_FAST_FLASH_BOOT") &&
		res.Label == "Strapping_Download_Trap" {
		res.ClassIdx = 0
		res.Label = "Healthy_Running_App"
		res.Severity = 0
	}
	e.esp.snap.CrashML = res
	if res.Valid {
		e.esp.snap.Prescription = esp32.PrescriptionForClass(res.Label)
	}
	e.maybeEmitESPCrashEventLocked(report, heap, res)
}

func (e *Engine) maybeEmitESPCrashEventLocked(
	report esp32.CrashReport,
	heap esp32.HeapMetrics,
	res busml.ESPCrashResult,
) {
	faultLabel := ""
	if res.Valid && isESPCrashFaultLabel(res.Label) {
		faultLabel = res.Label
	} else if report.HasCrash && report.RootCauseHint != "" && report.RootCauseHint != "Healthy_Running_App" {
		faultLabel = report.RootCauseHint
	} else if heap.LeakSlopeKBMin <= -1.0 {
		faultLabel = "Memory_Leak_Heap_Exhaustion"
	}
	if faultLabel == "" {
		return
	}
	if faultLabel == e.esp.lastCrashEvt && report.PanicCount <= e.esp.lastPanicCnt {
		return
	}
	e.esp.lastCrashEvt = faultLabel
	e.esp.lastPanicCnt = report.PanicCount
	e.deps.events.Emit(BusEvent{
		Kind:     EventESPCrash,
		Severity: espCrashEventSeverity(faultLabel, res.Severity),
		Detail:   fmt.Sprintf("ESP32 %s (conf=%.0f%%): %s", faultLabel, res.Confidence*100, esp32.PrescriptionForClass(faultLabel)),
		Value:    res.Severity,
		ESPCrash: faultLabel,
	})
}

// observeESPPowerLocked refreshes USB ESP32 port status, runs ESPPowerProfileNet-1D on trailing
// 64 power samples, matches against enrolled Golden Power Profiles, and emits EventESPPowerFault.
func (e *Engine) observeESPPowerLocked(now time.Time) {
	e.syncESPPortsLocked()
	if n := len(e.power.snap.CurrHist); n > 0 {
		e.esp.currWin = appendBoundedF32(e.esp.currWin, e.power.snap.CurrHist[n-1], busml.ESPPowerSeqLen)
	}
	if n := len(e.power.snap.VoltHist); n > 0 {
		e.esp.voltWin = appendBoundedF32(e.esp.voltWin, e.power.snap.VoltHist[n-1], busml.ESPPowerSeqLen)
	}
	curr, volt := e.esp.currWin, e.esp.voltWin
	if len(curr) == 0 {
		return
	}

	busml.ExtractESPPowerTensor(curr, volt, &e.esp.powerIn)
	var res busml.ESPPowerResult
	if len(curr) >= busml.ESPPowerSeqLen && e.deps.suite != nil && e.deps.suite.ESPPowerNet != nil {
		res = busml.InferESPPower(e.deps.suite.ESPPowerNet, &e.esp.powerWS, &e.esp.powerIn)
	} else {
		res = fallbackESPPowerInfer(curr, volt, &e.esp.powerIn)
	}
	e.esp.snap.PowerML = res

	meanMA, _, _ := summarizePowerWindow(curr, volt)
	if e.esp.golden != nil && res.Valid {
		name, sim, delta := e.esp.golden.Match(res.Embedding, meanMA)
		e.esp.snap.GoldenMatchName = name
		e.esp.snap.GoldenMatchSim = sim
		e.esp.snap.GoldenDeltaPct = delta
	}

	if len(curr) < espPowerMinSamples || !res.Valid || !isESPPowerFaultLabel(res.Label) {
		return
	}
	if res.Label == e.esp.lastPowerEvt && !e.esp.lastPowerAt.IsZero() && now.Sub(e.esp.lastPowerAt) < espPowerFaultCool {
		return
	}
	e.esp.lastPowerEvt = res.Label
	e.esp.lastPowerAt = now
	e.deps.events.Emit(BusEvent{
		Kind:          EventESPPowerFault,
		Severity:      espPowerFaultSeverity(res.Label),
		Detail:        fmt.Sprintf("ESP32 power fault %s (avg %.0fmA, conf=%.0f%%)", res.Label, meanMA, res.Confidence*100),
		Value:         meanMA,
		ESPPowerState: res.Label,
	})
}

func trailingFloat32(src []float32, maxLen int) []float32 {
	if len(src) <= maxLen {
		return src
	}
	return src[len(src)-maxLen:]
}

func summarizePowerWindow(curr, volt []float32) (meanMA, peakMA, minMV float32) {
	if len(curr) > 0 {
		var sum float64
		peakMA = curr[0]
		for _, c := range curr {
			sum += float64(c)
			peakMA = max(peakMA, c)
		}
		meanMA = float32(sum / float64(len(curr)))
	}
	if len(volt) > 0 {
		minMV = volt[0]
		for _, v := range volt[1:] {
			minMV = min(minMV, v)
		}
	}
	return meanMA, peakMA, minMV
}
