package busengine

import (
	"math"

	"bus-studio/internal/busml"
	"bus-studio/internal/esp32"
)

var espCrashLabels = [busml.ESPCrashNumClasses]string{
	"Healthy_Running_App",
	"Bootloop_Brownout_PowerSag",
	"Bootloop_Flash_Mode_Mismatch",
	"Bootloop_PSRAM_Octal_Mismatch",
	"Memory_Leak_Heap_Exhaustion",
	"Stack_Overflow_Canary_Trip",
	"Task_Or_Interrupt_WDT",
	"Null_Or_Dangling_Ptr_Panic",
	"I2C_SPI_Peripheral_Hang",
	"WiFi_BLE_RF_Cal_Fail",
	"Strapping_Download_Trap",
	"Corrupt_OTA_Partition",
}

var espPowerLabels = [busml.ESPPowerNumClasses]string{
	"Deep_Sleep_uA",
	"Light_Sleep_Beacon",
	"CPU_Active_Idle",
	"WiFi_TX_Burst",
	"BLE_Advertising",
	"Silent_Bootloop_Sawtooth",
	"Runaway_NoSleep_Bug",
	"Overcurrent_Short_Fault",
}

var espAuditLabels = [busml.ESPAuditNumClasses]string{
	"ESP_IDF_App_Code",
	"Arduino_Sketch",
	"MicroPython_CircuitPython",
	"ESPHome_Tasmota_IoT",
	"NVS_Plaintext_Secrets_Risk",
	"FATFS_LittleFS_SPIFFS",
	"Encrypted_Flash_Ciphertext",
	"Bootloader_Stage2",
	"Empty_Erased_FF",
	"Corrupt_Truncated_Image",
}

// fallbackESPCrashInfer provides deterministic ESPBootCrashNet-1D classification when the .czml model is nil.
func fallbackESPCrashInfer(
	report esp32.CrashReport,
	heap esp32.HeapMetrics,
	feat *[busml.ESPCrashChannels * busml.ESPCrashSeqLen]float32,
) busml.ESPCrashResult {
	cls := resolveESPCrashClass(report, heap, feat)
	sev := espCrashClassSeverity(cls)
	conf := float32(0.93)
	if cls == 0 {
		conf = 0.96
	}
	return busml.ESPCrashResult{
		ClassIdx:   cls,
		Label:      espCrashLabels[cls],
		Confidence: conf,
		Severity:   sev,
		Valid:      true,
	}
}

func resolveESPCrashClass(
	report esp32.CrashReport,
	heap esp32.HeapMetrics,
	feat *[busml.ESPCrashChannels * busml.ESPCrashSeqLen]float32,
) int {
	if report.RootCauseHint != "" && report.RootCauseHint != "Healthy_Running_App" {
		for i, lbl := range espCrashLabels {
			if lbl == report.RootCauseHint {
				return i
			}
		}
	}
	if feat != nil {
		sc := feat[64:80]
		switch {
		case sc[7] > 0.5:
			return 3 // Bootloop_PSRAM_Octal_Mismatch
		case sc[1] > 0.5:
			return 1 // Bootloop_Brownout_PowerSag
		case sc[8] > 0.5:
			return 2 // Bootloop_Flash_Mode_Mismatch
		case sc[3] > 0.5:
			return 5 // Stack_Overflow_Canary_Trip
		case sc[2] > 0.5:
			return 6 // Task_Or_Interrupt_WDT
		case sc[4] > 0.5 || sc[5] > 0.5 || sc[6] > 0.5:
			return 7 // Null_Or_Dangling_Ptr_Panic
		case sc[12] > 0.5:
			return 11 // Corrupt_OTA_Partition
		case sc[11] > 0.5:
			return 10 // Strapping_Download_Trap
		case sc[9] > 0.5:
			return 8 // I2C_SPI_Peripheral_Hang
		case sc[10] > 0.5:
			return 9 // WiFi_BLE_RF_Cal_Fail
		case sc[13] >= 0.05:
			return 4 // Memory_Leak_Heap_Exhaustion
		}
	}
	if heap.LeakSlopeKBMin <= -1.0 {
		return 4
	}
	return 0
}

func espCrashClassSeverity(cls int) float32 {
	switch cls {
	case 0:
		return 0.05
	case 8, 9, 10:
		return 0.65
	case 4:
		return 0.85
	default:
		return 0.94
	}
}

// fallbackESPPowerInfer provides deterministic ESPPowerProfileNet-1D classification and 16D embedding when nil.
func fallbackESPPowerInfer(
	currMA, voltMV []float32,
	feat *[busml.ESPPowerChannels * busml.ESPPowerSeqLen]float32,
) busml.ESPPowerResult {
	cls, conf := classifyESPPowerPhysics(currMA, voltMV)
	emb := synthESPPowerEmbedding(currMA, voltMV, feat)
	return busml.ESPPowerResult{
		ClassIdx:   cls,
		Label:      espPowerLabels[cls],
		Confidence: conf,
		Embedding:  emb,
		Valid:      true,
	}
}

func classifyESPPowerPhysics(currMA, voltMV []float32) (int, float32) {
	if len(currMA) == 0 {
		return 2, 0.70
	}
	meanMA, peakMA, minMV := summarizePowerWindow(currMA, voltMV)
	minMA := currMA[0]
	sharpDrops := 0
	for i, c := range currMA {
		minMA = min(minMA, c)
		if i > 0 && currMA[i-1]-c >= 150.0 {
			sharpDrops++
		}
	}
	spanMA := peakMA - minMA

	switch {
	case peakMA >= 750 || (minMV > 0 && minMV < 3450 && peakMA >= 450):
		return 7, 0.95 // Overcurrent_Short_Fault
	case len(currMA) >= espPowerMinSamples && sharpDrops >= 1 && peakMA >= 320 && spanMA >= 200:
		return 5, 0.94 // Silent_Bootloop_Sawtooth
	case len(currMA) >= espPowerMinSamples && minMA >= 180 && meanMA >= 220 && peakMA >= 260:
		return 6, 0.90 // Runaway_NoSleep_Bug
	case meanMA < 15 && peakMA < 30:
		return 0, 0.95 // Deep_Sleep_uA
	case peakMA >= 85 && peakMA < 170 && minMA < 60 && spanMA >= 50:
		return 4, 0.89 // BLE_Advertising
	case meanMA < 80 && peakMA < 160:
		return 1, 0.91 // Light_Sleep_Beacon
	case peakMA >= 170 && minMA < 100:
		return 3, 0.92 // WiFi_TX_Burst
	default:
		return 2, 0.88 // CPU_Active_Idle
	}
}

func synthESPPowerEmbedding(
	currMA, voltMV []float32,
	feat *[busml.ESPPowerChannels * busml.ESPPowerSeqLen]float32,
) [busml.ESPPowerEmbedDim]float32 {
	var v [busml.ESPPowerEmbedDim]float32
	meanMA, peakMA, minMV := summarizePowerWindow(currMA, voltMV)
	v[0] = meanMA / 500.0
	v[1] = peakMA / 1000.0
	v[2] = float32(math.Max(0, float64(4300.0-minMV))) / 1000.0
	v[3] = 0.25 // non-zero anchor so zero-current sleep traces stay L2-normalizable
	if feat != nil {
		for i := range 12 {
			var acc float32
			base := i * 16
			for j := range 16 {
				acc += feat[base+j]
			}
			v[4+i] = acc / 16.0
		}
	}
	return l2NormEmbed16(v)
}

// fallbackESPAuditInfer provides deterministic ESPFirmwareAuditNet-1D classification when the .czml model is nil.
func fallbackESPAuditInfer(
	raw []byte,
	nvs esp32.NVSAudit,
	feat *[busml.ESPAuditChannels * busml.ESPAuditSeqLen]float32,
) busml.ESPAuditResult {
	if nvs.HighRisk {
		return busml.ESPAuditResult{
			ClassIdx:   4,
			Label:      espAuditLabels[4],
			Confidence: 0.96,
			SecretRisk: 0.95,
			Valid:      true,
		}
	}
	if len(raw) == 0 || feat == nil {
		return busml.ESPAuditResult{
			ClassIdx:   8,
			Label:      espAuditLabels[8],
			Confidence: 0.95,
			SecretRisk: 0.01,
			Valid:      true,
		}
	}
	sc := feat[64:80]
	cls, risk := classifyESPAuditScalars(sc)
	return busml.ESPAuditResult{
		ClassIdx:   cls,
		Label:      espAuditLabels[cls],
		Confidence: 0.91,
		SecretRisk: risk,
		Valid:      true,
	}
}

func classifyESPAuditScalars(sc []float32) (int, float32) {
	zeroR, ffR := sc[2], sc[3]
	e9Valid, appDesc := sc[4] > 0.5, sc[5] > 0.5
	ardu, mpy, iot := sc[7] > 0.5, sc[8] > 0.5, sc[9] > 0.5
	nvsHdr, secretTok := sc[10] > 0.5, sc[11] > 0.5
	fsMagic, boot2 := sc[12] > 0.5, sc[13] > 0.5
	highEnt, truncImg := sc[14] > 0.5, sc[15] > 0.5

	switch {
	case (nvsHdr && secretTok) || secretTok:
		return 4, 0.92 // NVS_Plaintext_Secrets_Risk
	case ffR >= 0.95 || zeroR >= 0.95:
		return 8, 0.01 // Empty_Erased_FF
	case highEnt && !e9Valid && !appDesc && !nvsHdr:
		return 6, 0.02 // Encrypted_Flash_Ciphertext
	case truncImg:
		return 9, 0.05 // Corrupt_Truncated_Image
	case boot2 && !appDesc:
		return 7, 0.03 // Bootloader_Stage2
	case fsMagic:
		return 5, 0.08 // FATFS_LittleFS_SPIFFS
	case mpy:
		return 2, 0.04 // MicroPython_CircuitPython
	case iot:
		return 3, 0.06 // ESPHome_Tasmota_IoT
	case ardu:
		return 1, 0.04 // Arduino_Sketch
	default:
		return 0, 0.03 // ESP_IDF_App_Code
	}
}
