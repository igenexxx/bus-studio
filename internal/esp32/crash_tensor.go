package esp32

import (
	"strconv"
	"strings"
)

func (d *CrashDoctor) parseFaultMarkers(line string) {
	low := strings.ToLower(line)
	if strings.Contains(low, "brownout detector") {
		d.flags.brownout = true
		d.report.HasCrash = true
	}
	if strings.Contains(low, "stack overflow in task ") || strings.Contains(low, "stack canary watchpoint") {
		d.flags.stackCanary = true
		d.report.HasCrash = true
		d.report.TaskName = extractTaskName(line)
	}
	if strings.Contains(low, "task_wdt") || strings.Contains(low, "interrupt wdt") || strings.Contains(low, "watchdog got triggered") {
		d.flags.wdt = true
		d.report.HasCrash = true
	}
	if (strings.Contains(low, "octal_psram") || strings.Contains(low, "quad_psram")) && strings.Contains(low, "error") ||
		strings.Contains(low, "psram id read error") || strings.Contains(low, "failed to init external ram") {
		d.flags.psramErr = true
		d.report.HasCrash = true
	}
	d.parsePeripheralAndBootMarkers(low)
}

func (d *CrashDoctor) parsePeripheralAndBootMarkers(low string) {
	if strings.Contains(low, "corrupt heap") || strings.Contains(low, "out of memory") {
		d.report.HasCrash = true
	}
	if strings.Contains(low, "invalid header:") || strings.Contains(low, "flash read err") {
		d.flags.flashModeErr = true
		d.report.HasCrash = true
	}
	if (strings.Contains(low, "i2c") || strings.Contains(low, "spi_master")) &&
		(strings.Contains(low, "timeout") || strings.Contains(low, "nack") || strings.Contains(low, "stuck low")) {
		d.flags.i2cSpiErr = true
	}
	if strings.Contains(low, "rf calibration") || strings.Contains(low, "esp_wifi_init failed") || strings.Contains(low, "rf cal invalid") {
		d.flags.wifiRFErr = true
	}
	if strings.Contains(low, "waiting for download") {
		d.flags.downloadBoot = true
	}
	if strings.Contains(low, "checksum failed") || strings.Contains(low, "not bootable") || strings.Contains(low, "invalid magic byte") {
		d.flags.otaCorrupt = true
		d.report.HasCrash = true
	}
}

func (d *CrashDoctor) parseHeapTelemetry(line string) {
	if v, ok := extractIntField(line, "psram_free=", `"psram_free":`, "psram:"); ok {
		d.heap.PSRAMFreeB = v
	}
	freeB, ok := extractIntField(line, "free_heap=", `"free_heap":`, `"heap":`, "heap=", "free=")
	if !ok || freeB <= 0 {
		return
	}
	d.heap.FreeHeapB = freeB
	if d.heap.MinFreeHeapB == 0 || freeB < d.heap.MinFreeHeapB {
		d.heap.MinFreeHeapB = freeB
	}
	if d.initialHeap == 0 {
		d.initialHeap = float32(freeB)
	}
	d.heap.SampleCount++
	d.heap.History = append(d.heap.History, float32(freeB))
	if len(d.heap.History) > crashTimelineLen {
		d.heap.History = d.heap.History[len(d.heap.History)-crashTimelineLen:]
	}
	tMin := extractTimestampMin(line, d.heap.SampleCount)
	d.points = append(d.points, heapPoint{timeMin: tMin, heapKB: float64(freeB) / 1024.0})
	if len(d.points) > crashTimelineLen {
		d.points = d.points[len(d.points)-crashTimelineLen:]
	}
	d.recomputeHeapSlope()
	d.pushTimeline(float32(freeB) / max(d.initialHeap, defaultNominalHP))
}

func (d *CrashDoctor) recomputeHeapSlope() {
	n := len(d.points)
	if n < 2 {
		return
	}
	var sumX, sumY, sumXX, sumXY float64
	for _, p := range d.points {
		sumX += p.timeMin
		sumY += p.heapKB
		sumXX += p.timeMin * p.timeMin
		sumXY += p.timeMin * p.heapKB
	}
	nf := float64(n)
	den := nf*sumXX - sumX*sumX
	if den <= 1e-9 {
		return
	}
	slope := float32((nf*sumXY - sumX*sumY) / den)
	d.heap.LeakSlopeKBMin = slope
	if slope < -0.1 && d.heap.FreeHeapB > 0 {
		d.heap.EstOOMMin = (float32(d.heap.FreeHeapB) / 1024.0) / (-slope)
	} else {
		d.heap.EstOOMMin = 0
	}
}

func (d *CrashDoctor) updateRootCauseHint() {
	cls := d.inferredFaultClass()
	d.report.RootCauseHint = cls
	d.report.FixPrescription = PrescriptionForClass(cls)
}

func (d *CrashDoctor) inferredFaultClass() string {
	switch {
	case d.flags.psramErr:
		return "Bootloop_PSRAM_Octal_Mismatch"
	case d.flags.brownout:
		return "Bootloop_Brownout_PowerSag"
	case d.flags.flashModeErr:
		return "Bootloop_Flash_Mode_Mismatch"
	case d.flags.stackCanary:
		return "Stack_Overflow_Canary_Trip"
	case d.flags.wdt:
		return "Task_Or_Interrupt_WDT"
	case d.flags.loadStore:
		return "Null_Or_Dangling_Ptr_Panic"
	case d.flags.otaCorrupt:
		return "Corrupt_OTA_Partition"
	case d.flags.downloadBoot:
		return "Strapping_Download_Trap"
	case d.flags.i2cSpiErr:
		return "I2C_SPI_Peripheral_Hang"
	case d.flags.wifiRFErr:
		return "WiFi_BLE_RF_Cal_Fail"
	case d.heap.LeakSlopeKBMin <= -1.0:
		return "Memory_Leak_Heap_Exhaustion"
	default:
		return "Healthy_Running_App"
	}
}

// ExtractCrashTensor fills the exact Domain 26 [2, 64] float32 input tensor with 0 heap allocations.
func ExtractCrashTensor(doc *CrashDoctor, out *[2 * 64]float32) {
	if out == nil {
		return
	}
	clear(out[:])
	if doc == nil {
		return
	}
	copy(out[:crashTimelineLen], doc.timeline[:])

	freeRatio := float32(0.85)
	if doc.heap.FreeHeapB > 0 {
		freeRatio = clampUnit(float32(doc.heap.FreeHeapB) / max(doc.initialHeap, defaultNominalHP))
	}
	nullPtr := doc.report.HasCrash && doc.flags.loadStore && doc.report.ExcVAddr < 0x1000
	freedA5 := doc.report.HasCrash && isPoisonedAddr(doc.report.ExcVAddr)

	sc := out[64:80]
	sc[0] = clampUnit(float32(doc.flags.resetCount) / 10.0)
	sc[1], sc[2], sc[3] = boolFloat(doc.flags.brownout), boolFloat(doc.flags.wdt), boolFloat(doc.flags.stackCanary)
	sc[4], sc[5], sc[6] = boolFloat(doc.flags.loadStore), boolFloat(nullPtr), boolFloat(freedA5)
	sc[7], sc[8], sc[9] = boolFloat(doc.flags.psramErr), boolFloat(doc.flags.flashModeErr), boolFloat(doc.flags.i2cSpiErr)
	sc[10], sc[11], sc[12] = boolFloat(doc.flags.wifiRFErr), boolFloat(doc.flags.downloadBoot), boolFloat(doc.flags.otaCorrupt)
	sc[13] = clampUnit(-doc.heap.LeakSlopeKBMin / 20.0)
	sc[14] = clampUnit(1.0 - freeRatio)
	sc[15] = clampUnit(float32(doc.report.PanicCount) / 5.0)

	if doc.logBytes > 0 {
		inv := float32(1.0 / float64(doc.logBytes))
		for i := range crashSummaryBins {
			out[80+i] = float32(doc.logBins[i]) * inv
		}
	}
}

func isPoisonedAddr(addr uint32) bool {
	hi := addr >> 16
	return hi == 0xA5A5 || hi == 0xCECE || hi == 0xFEFE || hi == 0xBAAD
}

func extractParenthesizedOrToken(s string) string {
	if l := strings.IndexByte(s, '('); l >= 0 {
		if r := strings.IndexByte(s[l+1:], ')'); r > 0 {
			return s[:l+1+r+1]
		}
	}
	tok, _, _ := strings.Cut(s, ",")
	return strings.TrimSpace(tok)
}

func extractHexAfter(line, marker string) (uint32, bool) {
	idx := strings.Index(line, marker)
	if idx < 0 {
		return 0, false
	}
	fields := strings.Fields(line[idx+len(marker):])
	if len(fields) == 0 {
		return 0, false
	}
	tok := strings.TrimRight(fields[0], ",;)")
	if !strings.HasPrefix(tok, "0x") && !strings.HasPrefix(tok, "0X") {
		return 0, false
	}
	v, err := strconv.ParseUint(tok[2:], 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func extractTaskName(line string) string {
	if idx := strings.Index(strings.ToLower(line), "in task "); idx >= 0 {
		fields := strings.Fields(line[idx+len("in task "):])
		if len(fields) > 0 {
			return strings.Trim(fields[0], ".,;:()")
		}
	}
	if l := strings.IndexByte(line, '('); l >= 0 {
		if r := strings.IndexByte(line[l+1:], ')'); r > 0 {
			return strings.TrimSpace(line[l+1 : l+1+r])
		}
	}
	return ""
}

func extractIntField(line string, keys ...string) (int, bool) {
	for _, key := range keys {
		idx := strings.Index(line, key)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len(key):])
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end > 0 {
			if v, err := strconv.Atoi(rest[:end]); err == nil {
				return v, true
			}
		}
	}
	return 0, false
}

func extractTimestampMin(line string, sampleNum int) float64 {
	if l := strings.IndexByte(line, '('); l >= 0 && l < 6 {
		if r := strings.IndexByte(line[l+1:], ')'); r > 0 {
			if ms, err := strconv.ParseFloat(line[l+1:l+1+r], 64); err == nil {
				return ms / 60000.0
			}
		}
	}
	if ts, ok := extractIntField(line, `"ts":`, "ms="); ok {
		return float64(ts) / 60000.0
	}
	return float64(sampleNum) / 6.0
}
