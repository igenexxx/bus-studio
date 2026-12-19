package busengine

import (
	"fmt"
	"strings"

	"bus-studio/internal/esp32"
)

const usbSWHostHintText = "No USB ESP32 found: flip USB-SW to HOST (use Wi-Fi SSH) or wire 3.3V UART to /dev/ttyS0"

// appendESPHints evaluates ESP32 crash/bootloop ML, power-profile ML, NVS/eFuse security,
// and USB-SW host/device state, merging CRITICAL/WARN ESP diagnostics ahead of lower-severity hints.
func appendESPHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	var espHints []AdvisorHint
	espHints = appendESPCrashHint(espHints, snap.ESP)
	espHints = appendESPPowerHint(espHints, snap.ESP)
	espHints = appendESPSecurityHint(espHints, snap.ESP)
	espHints = appendESPUSBHostHint(espHints, snap.ESP)
	if len(espHints) == 0 {
		return hints
	}
	return mergeHintsBySeverity(hints, espHints)
}

func appendESPCrashHint(hints []AdvisorHint, esp ESPSnapshot) []AdvisorHint {
	if !esp.CrashML.Valid || !isESPCrashFaultLabel(esp.CrashML.Label) {
		return hints
	}
	lbl := esp.CrashML.Label
	fix := esp.Prescription
	if fix == "" {
		fix = esp32.PrescriptionForClass(lbl)
	}
	sev := espCrashEventSeverity(lbl, esp.CrashML.Severity)
	detail := buildESPCrashExplanation(esp, lbl, fix)
	return append(hints, AdvisorHint{
		Category:    "ESP",
		Severity:    sev,
		Title:       espCrashHintTitle(lbl),
		Explanation: detail,
		ActionKey:   "E",
		ActionLabel: "Open ESP Doctor",
	})
}

func buildESPCrashExplanation(esp ESPSnapshot, lbl, fix string) string {
	switch lbl {
	case "Memory_Leak_Heap_Exhaustion":
		if esp.Heap.LeakSlopeKBMin < -0.1 {
			return fmt.Sprintf("ESP32 heap leaking %.1f KB/min (OOM ~%.0f min): %s",
				esp.Heap.LeakSlopeKBMin, esp.Heap.EstOOMMin, fix)
		}
	case "Null_Or_Dangling_Ptr_Panic":
		if len(esp.Crash.ResolvedSymbols) > 0 {
			return fmt.Sprintf("ESP32 panic at %s: %s", esp.Crash.ResolvedSymbols[0], fix)
		}
	case "Stack_Overflow_Canary_Trip":
		if esp.Crash.TaskName != "" {
			return fmt.Sprintf("ESP32 stack overflow in task %q: %s", esp.Crash.TaskName, fix)
		}
	}
	return fmt.Sprintf("ESP32 %s: %s", strings.ReplaceAll(lbl, "_", " "), fix)
}

func espCrashHintTitle(lbl string) string {
	switch lbl {
	case "Bootloop_PSRAM_Octal_Mismatch":
		return "ESP32-S3 Octal PSRAM Bootloop"
	case "Bootloop_Brownout_PowerSag":
		return "ESP32 Brownout Bootloop"
	case "Bootloop_Flash_Mode_Mismatch":
		return "ESP32 Flash Mode Bootloop"
	case "Memory_Leak_Heap_Exhaustion":
		return "ESP32 Heap Memory Leak"
	case "Stack_Overflow_Canary_Trip":
		return "ESP32 Stack Overflow"
	case "Task_Or_Interrupt_WDT":
		return "ESP32 Watchdog Reset"
	case "Null_Or_Dangling_Ptr_Panic":
		return "ESP32 Pointer Panic"
	case "Corrupt_OTA_Partition":
		return "ESP32 Corrupt OTA Image"
	default:
		return "ESP32 " + strings.ReplaceAll(lbl, "_", " ")
	}
}

func appendESPPowerHint(hints []AdvisorHint, esp ESPSnapshot) []AdvisorHint {
	if !esp.PowerML.Valid || !isESPPowerFaultLabel(esp.PowerML.Label) {
		return hints
	}
	lbl := esp.PowerML.Label
	sev := espPowerFaultSeverity(lbl)
	switch lbl {
	case "Silent_Bootloop_Sawtooth":
		return append(hints, AdvisorHint{
			Category:    "ESP",
			Severity:    sev,
			Title:       "ESP32 Silent Bootloop Sawtooth",
			Explanation: "Periodic current sawtooth detected (bootloop without console): check PSRAM/flash config and 3.3V bulk cap",
			ActionKey:   "E",
			ActionLabel: "Diagnose ESP Crash",
		})
	case "Runaway_NoSleep_Bug":
		return append(hints, AdvisorHint{
			Category:    "ESP",
			Severity:    sev,
			Title:       "ESP32 Runaway No-Sleep Draw",
			Explanation: "ESP32 staying awake at continuous high current: verify light/deep sleep entry and Wi-Fi power-save",
			ActionKey:   "E",
			ActionLabel: "Compare Golden Power",
		})
	default:
		return append(hints, AdvisorHint{
			Category:    "ESP",
			Severity:    sev,
			Title:       "ESP32 Overcurrent / Short Fault",
			Explanation: "CRITICAL: ESP32 overcurrent/short signature detected — disconnect USB/3.3V power immediately",
			ActionKey:   "5",
			ActionLabel: "Cut 5V Rails",
		})
	}
}

func appendESPSecurityHint(hints []AdvisorHint, esp ESPSnapshot) []AdvisorHint {
	hasAuditSecret := esp.AuditML.Valid &&
		(esp.AuditML.Label == "NVS_Plaintext_Secrets_Risk" || esp.AuditML.SecretRisk >= 0.70)
	if !esp.NVSRisk.HighRisk && !hasAuditSecret {
		return hints
	}
	sev := SevWarn
	if !esp.Security.FlashEncryption {
		sev = SevCritical
	}
	cnt := max(len(esp.NVSRisk.Findings), esp.Security.PlaintextNVSCount)
	return append(hints, AdvisorHint{
		Category:    "ESP",
		Severity:    sev,
		Title:       "Unencrypted NVS Secrets Exposed",
		Explanation: fmt.Sprintf("Detected %d redacted plaintext NVS credential key(s) — enable ESP32-S3 Flash & NVS Encryption", max(cnt, 1)),
		ActionKey:   "E",
		ActionLabel: "Audit ESP Security",
	})
}

func appendESPUSBHostHint(hints []AdvisorHint, esp ESPSnapshot) []AdvisorHint {
	if !esp.USBHostHint {
		return hints
	}
	return append(hints, AdvisorHint{
		Category:    "ESP",
		Severity:    SevInfo,
		Title:       "USB-SW Host Mode / UART Hint",
		Explanation: usbSWHostHintText,
		ActionKey:   "E",
		ActionLabel: "Refresh ESP Ports",
	})
}

func mergeHintsBySeverity(existing, added []AdvisorHint) []AdvisorHint {
	out := make([]AdvisorHint, 0, len(existing)+len(added))
	for _, sev := range []string{SevCritical, SevWarn, SevInfo} {
		for _, h := range existing {
			if h.Severity == sev {
				out = append(out, h)
			}
		}
		for _, h := range added {
			if h.Severity == sev {
				out = append(out, h)
			}
		}
	}
	return out
}

func isESPCrashFaultLabel(lbl string) bool {
	return lbl != "" && lbl != "Healthy_Running_App"
}

func espCrashEventSeverity(lbl string, score float32) string {
	switch lbl {
	case "I2C_SPI_Peripheral_Hang", "WiFi_BLE_RF_Cal_Fail", "Strapping_Download_Trap":
		return SevWarn
	case "Healthy_Running_App":
		return SevInfo
	default:
		if score > 0 && score < 0.45 {
			return SevWarn
		}
		return SevCritical
	}
}

func isESPPowerFaultLabel(lbl string) bool {
	return lbl == "Silent_Bootloop_Sawtooth" ||
		lbl == "Runaway_NoSleep_Bug" ||
		lbl == "Overcurrent_Short_Fault"
}

func espPowerFaultSeverity(lbl string) string {
	if lbl == "Runaway_NoSleep_Bug" {
		return SevWarn
	}
	return SevCritical
}

func espSecurityGradeSeverity(grade string) string {
	if grade == "F" {
		return SevCritical
	}
	return SevWarn
}
