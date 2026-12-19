package ui

import (
	"fmt"
	"strings"

	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/fb"
)

func (a *App) drawESPCrashView(c *fb.Canvas) {
	esp := a.snap.ESP
	a.drawESPCrashCard(c, esp)
	a.drawESPPrescriptionStrip(c, esp)
	a.drawESPHeapChart(c, esp)
	a.drawNavBarStyled(c,
		[5]string{"DIAG", "VIEW", "RSET", "CLR", "NEXT"},
		[5]uint16{fb.ColRed, fb.ColEmerald, fb.ColAmber, 0, 0},
	)
}

func (a *App) drawESPCrashCard(c *fb.Canvas, esp busengine.ESPSnapshot) {
	cr := esp.Crash
	hasFault := cr.HasCrash || (esp.CrashML.Valid && esp.CrashML.Label != "Healthy_Running_App")
	border := fb.ColEmerald
	if cr.HasCrash {
		border = fb.ColRed
	} else if hasFault || esp.Heap.LeakSlopeKBMin <= -0.5 {
		border = fb.ColAmber
	}
	drawPanel(c, 4, 18, 312, 42, border)

	// Row 1: Guru Meditation banner OR RUNNING CLEAN + view indicator
	if cr.HasCrash {
		c.DrawBadge(8, 20, "PANIC", fb.ColBg, fb.ColRed)
		exc := cr.Exception
		if exc == "" {
			exc = "Fault"
		}
		coreStr := ""
		if cr.Core >= 0 {
			coreStr = fmt.Sprintf("C%d ", cr.Core)
		}
		pcStr := ""
		if cr.PC != 0 {
			pcStr = fmt.Sprintf(" PC=0x%08x", cr.PC)
		}
		c.DrawText(46, 22, truncate(coreStr+exc+pcStr, 34), fb.ColRed, 1)
	} else {
		c.DrawBadge(8, 20, "CLEAN", fb.ColBg, fb.ColEmerald)
		c.DrawText(46, 22, "RUNNING CLEAN (0 panics)", fb.ColEmerald, 1)
	}
	c.DrawText(252, 22, "[2/3 CRSH]", fb.ColCyan, 1)

	// Row 2: Resolved symbol / EXCVADDR / Reset reason
	subLine := formatCrashDetailLine(esp)
	c.DrawText(8, 34, truncate(asciiClean(subLine), 50), fb.ColMuted, 1)

	// Row 3: ESPBootCrashNet-1D (D26) ML Root-Cause Badge
	c.DrawText(8, 47, "D26:", fb.ColRed, 1)
	if esp.CrashML.Valid {
		mlCol := fb.ColEmerald
		if esp.CrashML.Label != "Healthy_Running_App" {
			mlCol = fb.ColRed
			if esp.CrashML.Severity < 0.55 {
				mlCol = fb.ColAmber
			}
		}
		c.DrawBadge(34, 45, truncate(esp.CrashML.Label, 28), fb.ColBg, mlCol)
		meta := fmt.Sprintf("%.0f%% S:%.2f", esp.CrashML.Confidence*100, esp.CrashML.Severity)
		c.DrawText(312-len(meta)*6, 47, meta, mlCol, 1)
	} else {
		c.DrawText(36, 47, "ESPBootCrashNet-1D READY ([4] DIAG)", fb.ColMuted, 1)
	}
}

func formatCrashDetailLine(esp busengine.ESPSnapshot) string {
	cr := esp.Crash
	if len(cr.ResolvedSymbols) > 0 && cr.ResolvedSymbols[0] != "" {
		return fmt.Sprintf("SYM:%s EXCV:0x%08x Panics:%d", cr.ResolvedSymbols[0], cr.ExcVAddr, cr.PanicCount)
	}
	if cr.HasCrash {
		bt := ""
		if len(cr.Backtrace) > 0 {
			bt = fmt.Sprintf(" BT:0x%08x", cr.Backtrace[0])
		}
		return fmt.Sprintf("EXCV:0x%08x CAUSE:0x%02x%s Panics:%d", cr.ExcVAddr, cr.ExcCause, bt, cr.PanicCount)
	}
	if cr.ResetReason != "" {
		return fmt.Sprintf("RST:%s  BOOT:%s", cr.ResetReason, cr.BootMode)
	}
	return "Press [4] DIAG to parse Xtensa LX7 UART logs"
}

func (a *App) drawESPPrescriptionStrip(c *fb.Canvas, esp busengine.ESPSnapshot) {
	fix := esp.Prescription
	if fix == "" {
		fix = esp.Crash.FixPrescription
	}
	col := fb.ColAmber
	if fix == "" {
		fix = "No active crash fault; monitoring live heap telemetry"
		col = fb.ColEmerald
	} else if !esp.Crash.HasCrash && esp.CrashML.Label == "Healthy_Running_App" {
		col = fb.ColEmerald
	}
	c.FillRect(4, 62, 312, 15, fb.ColSurfaceAlt)
	c.DrawRect(4, 62, 312, 15, col)
	c.FillRect(5, 63, 26, 13, col)
	c.DrawText(7, 66, "FIX>", fb.ColBg, 1)
	c.DrawText(35, 66, truncate(asciiClean(fix), 46), fb.ColFg, 1)
}

func (a *App) drawESPHeapChart(c *fb.Canvas, esp busengine.ESPSnapshot) {
	hp := esp.Heap
	drawPanel(c, 4, 79, 312, 64, fb.ColBorder)

	// Header: free_heap (cyan), PSRAM (emerald), Leak/OOM (red/emerald)
	heapKB := float32(hp.FreeHeapB) / 1024.0
	psramMB := float32(hp.PSRAMFreeB) / (1024.0 * 1024.0)
	c.DrawText(8, 82, fmt.Sprintf("HEAP:%.0fKB", heapKB), fb.ColCyan, 1)
	c.DrawText(84, 82, fmt.Sprintf("PSRAM:%.1fM", psramMB), fb.ColEmerald, 1)

	leakTxt, leakCol := formatLeakBadge(esp)
	c.DrawText(312-len(leakTxt)*6, 82, leakTxt, leakCol, 1)

	// Sparkline frame
	gx, gy, gw, gh := 38, 93, 272, 36
	c.FillRect(gx, gy, gw, gh, fb.ColBg)
	c.DrawRect(gx, gy, gw, gh, fb.ColSurfaceAlt)
	c.HLine(gx+1, gy+gh/2, gw-2, fb.ColBorder)

	if len(hp.History) >= 2 {
		kbHist := make([]float32, len(hp.History))
		for i, b := range hp.History {
			kbHist[i] = b / 1024.0
		}
		lo, hi := minMaxSlice(kbHist, 0, 260)
		lo = max(0, lo-4)
		hi += 4
		c.DrawText(8, gy+1, fmt.Sprintf("%3.0fK", hi), fb.ColCyan, 1)
		c.DrawText(8, gy+gh-8, fmt.Sprintf("%3.0fK", lo), fb.ColCyan, 1)

		// Plot PSRAM reference trace (emerald) alongside free_heap (cyan)
		if hp.PSRAMFreeB > 0 {
			psramY := gy + 4
			for px := gx + 2; px < gx+gw-2; px += 4 {
				c.HLine(px, psramY, 2, fb.ColEmerald)
			}
		}
		c.DrawSparkline(gx+2, gy+2, gw-4, gh-4, kbHist, lo, hi, fb.ColCyan)
	} else {
		c.DrawText(8, gy+1, "256K", fb.ColMuted, 1)
		c.DrawText(8, gy+gh-8, "  0K", fb.ColMuted, 1)
		c.DrawTextCentered(gx+gw/2, gy+gh/2-3, "Collecting free_heap telemetry...", fb.ColMuted, 1)
	}

	minKB := float32(hp.MinFreeHeapB) / 1024.0
	c.DrawText(8, 132, fmt.Sprintf("Min:%.0fKB  Samples:%d", minKB, hp.SampleCount), fb.ColMuted, 1)
	c.DrawText(196, 132, "Cyan:Heap Grn:PSRAM", fb.ColMuted, 1)
}

func formatLeakBadge(esp busengine.ESPSnapshot) (string, uint16) {
	hp := esp.Heap
	if hp.LeakSlopeKBMin <= -0.1 {
		if hp.EstOOMMin > 0 {
			return fmt.Sprintf("Leak:%.1fKB/m OOM~%.0fm", hp.LeakSlopeKBMin, hp.EstOOMMin), fb.ColRed
		}
		return fmt.Sprintf("Leak:%.1fKB/m", hp.LeakSlopeKBMin), fb.ColRed
	}
	if hp.SampleCount > 0 {
		return "Heap Stable", fb.ColEmerald
	}
	return "Idle", fb.ColMuted
}

func (a *App) drawESPPowerView(c *fb.Canvas) {
	esp := a.snap.ESP
	pwr := a.snap.Power
	a.drawESPPowerHeader(c, esp, pwr)
	a.drawESPPowerWaveform(c, esp, pwr)
	a.drawESPGoldenFooter(c, esp)
	a.drawNavBarStyled(c,
		[5]string{"PROF", "VIEW", "ENRL", "CLR", "NEXT"},
		[5]uint16{fb.ColCyan, fb.ColEmerald, fb.ColAmber, fb.ColRed, 0},
	)
}

func (a *App) drawESPPowerHeader(c *fb.Canvas, esp busengine.ESPSnapshot, pwr busengine.PowerSnapshot) {
	lbl := esp.PowerML.Label
	col := espPowerStateColor(lbl)
	drawPanel(c, 4, 18, 312, 28, col)

	pill := espPowerPillText(lbl)
	c.DrawBadge(8, 20, truncate(pill, 20), fb.ColBg, col)
	if esp.PowerML.Valid {
		confTxt := fmt.Sprintf("%.0f%%", esp.PowerML.Confidence*100)
		c.DrawText(16+min(len(pill), 20)*6, 22, confTxt, col, 1)
	}
	c.DrawText(256, 22, "[3/3 PWR]", fb.ColCyan, 1)

	// Row 2: Live mA/V + Golden match/regression badge
	liveTxt := fmt.Sprintf("D27: %.0fmA %.2fV", pwr.Sample.CurrentMA, pwr.Sample.BatteryMV/1000.0)
	c.DrawText(8, 35, liveTxt, fb.ColFg, 1)

	gTxt, gCol := formatGoldenMatchBadge(esp)
	gw := len(gTxt)*6 + 3
	c.DrawBadge(312-gw, 33, gTxt, fb.ColBg, gCol)
}

func (a *App) drawESPPowerWaveform(c *fb.Canvas, esp busengine.ESPSnapshot, pwr busengine.PowerSnapshot) {
	drawPanel(c, 4, 48, 312, 64, fb.ColBorder)
	curr := pwr.CurrHist
	if len(curr) > busml.ESPPowerSeqLen {
		curr = curr[len(curr)-busml.ESPPowerSeqLen:]
	}
	meanMA, peakMA := meanPeakSlice(curr)

	c.DrawText(8, 51, "ESP CURRENT mA (64-SMP)", fb.ColAmber, 1)
	c.DrawText(160, 51, fmt.Sprintf("Avg:%3.0fmA", meanMA), fb.ColCyan, 1)
	c.DrawText(238, 51, fmt.Sprintf("Pk:%3.0fmA", peakMA), fb.ColRed, 1)

	gx, gy, gw, gh := 38, 62, 272, 45
	c.FillRect(gx, gy, gw, gh, fb.ColBg)
	c.DrawRect(gx, gy, gw, gh, fb.ColSurfaceAlt)

	if len(curr) >= 2 {
		lo, hi := minMaxSlice(curr, 0, 500)
		lo = max(0, lo-10)
		hi += 15
		c.DrawText(8, gy+1, fmt.Sprintf("%4.0f", hi), fb.ColAmber, 1)
		c.DrawText(8, gy+gh/2-3, fmt.Sprintf("%4.0f", (lo+hi)/2), fb.ColMuted, 1)
		c.DrawText(8, gy+gh-8, fmt.Sprintf("%4.0f", lo), fb.ColAmber, 1)

		// Mean horizontal dashed marker (cyan)
		if hi > lo {
			meanY := gy + gh - 2 - int((meanMA-lo)/(hi-lo)*float32(gh-4))
			meanY = max(gy+2, min(gy+gh-3, meanY))
			for px := gx + 2; px < gx+gw-2; px += 6 {
				c.HLine(px, meanY, 3, fb.ColCyan)
			}
		}
		traceCol := fb.ColAmber
		if isESPPowerAlert(esp.PowerML.Label) {
			traceCol = fb.ColRed
		}
		c.DrawSparkline(gx+2, gy+2, gw-4, gh-4, curr, lo, hi, traceCol)
	} else {
		c.DrawTextCentered(gx+gw/2, gy+gh/2-3, "Collecting 64-sample ESP power trace...", fb.ColMuted, 1)
	}
}

func (a *App) drawESPGoldenFooter(c *fb.Canvas, esp busengine.ESPSnapshot) {
	drawPanel(c, 4, 114, 312, 29, fb.ColBorder)
	if len(esp.GoldenProfiles) == 0 {
		c.DrawText(8, 118, "GOLDEN PROFILES: 0 enrolled ([6] ENRL)", fb.ColMuted, 1)
		c.DrawText(8, 130, "Save known-good trace to catch sleep regressions", fb.ColMuted, 1)
		return
	}
	prof := esp.GoldenProfiles[0]
	for _, p := range esp.GoldenProfiles {
		if p.Name == esp.GoldenMatchName {
			prof = p
			break
		}
	}
	hdr := fmt.Sprintf("GOLDEN(%d): %s  Avg:%.0fmA Pk:%.0fmA",
		len(esp.GoldenProfiles), truncate(prof.Name, 14), prof.MeanMA, prof.PeakMA)
	c.DrawText(8, 118, truncate(hdr, 50), fb.ColEmerald, 1)

	sub := fmt.Sprintf("Sim:%.0f%% Delta:%+.0f%%  [6]ENRL [7]CLR", esp.GoldenMatchSim*100, esp.GoldenDeltaPct)
	subCol := fb.ColCyan
	if esp.GoldenDeltaPct >= 15 || esp.GoldenMatchSim < 0.85 {
		subCol = fb.ColAmber
	}
	c.DrawText(8, 130, truncate(sub, 50), subCol, 1)
}

func espPowerPillText(lbl string) string {
	switch lbl {
	case "Silent_Bootloop_Sawtooth":
		return "BOOTLOOP_SAWTOOTH!"
	case "Runaway_NoSleep_Bug":
		return "RUNAWAY_NOSLEEP!"
	case "Overcurrent_Short_Fault":
		return "OVERCURRENT_SHORT!"
	case "WiFi_TX_Burst":
		return "WIFI_TX_BURST"
	case "Deep_Sleep_Healthy":
		return "DEEP_SLEEP"
	case "Light_Sleep_Healthy":
		return "LIGHT_SLEEP"
	case "BLE_Adv_Beacon":
		return "BLE_ADV_BEACON"
	case "Active_CPU_Idle":
		return "ACTIVE_CPU_IDLE"
	case "":
		return "SAMPLING..."
	default:
		return strings.ToUpper(lbl)
	}
}

func espPowerStateColor(lbl string) uint16 {
	switch lbl {
	case "Silent_Bootloop_Sawtooth", "Overcurrent_Short_Fault":
		return fb.ColRed
	case "Runaway_NoSleep_Bug":
		return fb.ColAmber
	case "Deep_Sleep_Healthy", "Light_Sleep_Healthy":
		return fb.ColEmerald
	case "WiFi_TX_Burst", "BLE_Adv_Beacon":
		return fb.ColCyan
	default:
		return fb.ColMuted
	}
}

func isESPPowerAlert(lbl string) bool {
	return lbl == "Silent_Bootloop_Sawtooth" || lbl == "Overcurrent_Short_Fault"
}

func formatGoldenMatchBadge(esp busengine.ESPSnapshot) (string, uint16) {
	if esp.GoldenMatchName == "" {
		return "NO GOLDEN", fb.ColMuted
	}
	if esp.GoldenDeltaPct >= 15 || esp.GoldenDeltaPct <= -15 || esp.GoldenMatchSim < 0.85 {
		return fmt.Sprintf("vs Golden:%+.0f%%!", esp.GoldenDeltaPct), fb.ColRed
	}
	return fmt.Sprintf("MATCH %.0f%%", esp.GoldenMatchSim*100), fb.ColEmerald
}

func meanPeakSlice(vals []float32) (float32, float32) {
	if len(vals) == 0 {
		return 0, 0
	}
	var sum float64
	peak := vals[0]
	for _, v := range vals {
		sum += float64(v)
		peak = max(peak, v)
	}
	return float32(sum / float64(len(vals))), peak
}
