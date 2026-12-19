package busengine

import (
	"fmt"
	"strings"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
)

// IsPowerAlert enforces the Physics-Floor Guard on BusPowerAE so healthy desk idle
// states never false-alarm while real brownouts, overcurrent, and thermal faults alert reliably.
func IsPowerAlert(
	sample busdrv.PowerSample,
	health busdsp.PowerMetrics,
	ae busml.PowerAnomalyResult,
) bool {
	if (sample.BatteryMV > 0 && sample.BatteryMV < 3450) || sample.CurrentMA > 1100 {
		return true
	}
	if !ae.Valid || !ae.IsAnomaly || ae.AnomalyZ < busml.PowerAnomalyZThreshold {
		return false
	}
	physicalCond := (sample.BatteryMV > 0 && sample.BatteryMV < 3550) ||
		sample.CurrentMA > 850 ||
		health.SagMV > 180 ||
		sample.CPUTempC > 75 ||
		sample.BatTempC > 46 ||
		ae.AnomalyZ >= 6.0
	return physicalCond
}

// ComputeAdvisor evaluates cross-bus hardware telemetry and ML verdicts into plain-English hints.
func ComputeAdvisor(snap EngineSnapshot) AdvisorReport {
	var hints []AdvisorHint
	hints = appendPowerHints(hints, snap)
	hints = appendUARTHints(hints, snap)
	hints = appendLogicHints(hints, snap)
	hints = appendI2CHints(hints, snap)
	hints = appendSPIHints(hints, snap)
	hints = appendESPHints(hints, snap)

	risk := highestHintRisk(hints)
	if len(hints) == 0 {
		return AdvisorReport{
			Summary:    "All monitored buses and power rails look nominal.",
			NextAction: "Connect a module or run a bus scan.",
			RiskLevel:  LevelOK,
		}
	}
	top := hints[0]
	nextAct := top.ActionLabel
	if nextAct == "" {
		nextAct = top.Title
	}
	return AdvisorReport{
		Summary:    top.Explanation,
		NextAction: nextAct,
		Hints:      hints,
		RiskLevel:  risk,
	}
}

// ComputeHomeVerdict computes the top-level workbench verdict and status pills.
func ComputeHomeVerdict(snap EngineSnapshot) HomeVerdict {
	adv := snap.Advisor
	if adv.RiskLevel == "" {
		adv = ComputeAdvisor(snap)
	}
	v := HomeVerdict{
		Level:       adv.RiskLevel,
		BatteryText: formatBatteryText(snap.Power.Sample),
		I2CText:     formatI2CText(snap.I2C),
		RailText:    formatRailText(snap.Rails),
		TempText:    formatTempText(snap.Power.Sample),
	}
	switch v.Level {
	case LevelAlert:
		v.Headline = "POWER / BUS ALERT"
		v.Subline = adv.Summary
	case LevelWarn:
		v.Headline = "CHECK BENCH WIRING"
		v.Subline = adv.Summary
	default:
		v.Level = LevelOK
		v.Headline = "BENCH NOMINAL"
		v.Subline = adv.Summary
	}
	return v
}

func appendPowerHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	if !IsPowerAlert(snap.Power.Sample, snap.Power.Health, snap.Power.PowerAE) {
		return hints
	}
	s := snap.Power.Sample
	return append(hints, AdvisorHint{
		Category:    "POWER",
		Severity:    SevCritical,
		Title:       "Voltage Sag / Overcurrent Fault",
		Explanation: fmt.Sprintf("CRITICAL: Voltage sag %.2fV / %.0fmA — unplug external module immediately!", s.BatteryMV/1000.0, s.CurrentMA),
		ActionKey:   "5",
		ActionLabel: "Cut 5V Rails",
	})
}

func appendUARTHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	ml := snap.UART.StreamML
	if !ml.Valid {
		return hints
	}
	if isWrongBaudLabel(ml.Label) || ml.WrongBaudProb >= 0.65 {
		pct := max(ml.WrongBaudProb, ml.Confidence) * 100.0
		return append(hints, AdvisorHint{
			Category:    "UART",
			Severity:    SevWarn,
			Title:       "UART Baud Rate Mismatch",
			Explanation: fmt.Sprintf("UART stream garbled (%.0f%%) — press [A] for Auto-Baud Hunt", pct),
			ActionKey:   "A",
			ActionLabel: "Auto-Baud Hunt",
		})
	}
	return hints
}

func appendLogicHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	for ch := range 4 {
		res := snap.Logic.SignalML[ch]
		if !res.Valid {
			continue
		}
		pin := snap.Logic.Channels[ch]
		lbl := strings.ToLower(res.Label)
		switch {
		case strings.Contains(lbl, "floating") || strings.Contains(lbl, "hum"):
			hints = append(hints, AdvisorHint{
				Category:    "LOGIC",
				Severity:    SevWarn,
				Title:       fmt.Sprintf("Floating Pin on CH%d", ch),
				Explanation: fmt.Sprintf("CH%d GPIO%d is floating (50/60 Hz hum) — connect GND or enable pull-up", ch, pin),
				ActionKey:   "C",
				ActionLabel: "Re-Capture Logic",
			})
		case strings.Contains(lbl, "bounce"):
			hints = append(hints, AdvisorHint{
				Category:    "LOGIC",
				Severity:    SevWarn,
				Title:       fmt.Sprintf("Switch Bounce on CH%d", ch),
				Explanation: fmt.Sprintf("CH%d GPIO%d shows switch contact bounce — add debounce or RC filter", ch, pin),
			})
		case strings.Contains(lbl, "servo"):
			pulseMs := snap.Logic.ChannelMetrics[ch].MeanHighUs / 1000.0
			hints = append(hints, AdvisorHint{
				Category:    "LOGIC",
				Severity:    SevInfo,
				Title:       fmt.Sprintf("RC Servo PWM on CH%d", ch),
				Explanation: fmt.Sprintf("CH%d GPIO%d carries 50 Hz RC Servo PWM (%.2f ms pulse)", ch, pin, pulseMs),
			})
		}
	}
	return hints
}

func appendI2CHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	if !snap.Rails.Grove5V && snap.I2C.NewCount == 0 && len(snap.I2C.Entries) > 0 && allI2COnboard(snap.I2C.Entries) {
		hints = append(hints, AdvisorHint{
			Category:    "I2C",
			Severity:    SevInfo,
			Title:       "Grove 5V Rail OFF",
			Explanation: "Grove 5V is OFF — press [5] to power external Grove I2C module",
			ActionKey:   "5",
			ActionLabel: "Enable Grove 5V",
		})
	}
	for _, dev := range snap.I2C.Entries {
		if !dev.IsNew {
			continue
		}
		name := dev.ChipMatch.Primary.Name
		if name == "" {
			name = "I2C Device"
		}
		if dev.Verified {
			hints = append(hints, AdvisorHint{
				Category:    "I2C",
				Severity:    SevInfo,
				Title:       fmt.Sprintf("%s @ 0x%02X Verified", name, dev.Addr),
				Explanation: fmt.Sprintf("%s @ 0x%02X verified (ID 0x%02X) — open I2C tab to plot live registers", name, dev.Addr, dev.WhoAmIVal),
				ActionKey:   "2",
				ActionLabel: "Open I2C Tab",
			})
		} else {
			hints = append(hints, AdvisorHint{
				Category:    "I2C",
				Severity:    SevInfo,
				Title:       fmt.Sprintf("New I2C @ 0x%02X", dev.Addr),
				Explanation: fmt.Sprintf("%s @ 0x%02X detected — open I2C tab to inspect registers", name, dev.Addr),
				ActionKey:   "2",
				ActionLabel: "Open I2C Tab",
			})
		}
	}
	return hints
}

func appendSPIHints(hints []AdvisorHint, snap EngineSnapshot) []AdvisorHint {
	if snap.SPI.Decoded.Valid {
		d := snap.SPI.Decoded
		return append(hints, AdvisorHint{
			Category:    "SPI",
			Severity:    SevInfo,
			Title:       fmt.Sprintf("SPI Flash %s %s", d.Manufacturer, d.PartHint),
			Explanation: fmt.Sprintf("%s %s (%s, entropy %.2f) — dump read-only .bin to inspect firmware", d.Manufacturer, d.PartHint, d.CapacityLabel, snap.SPI.Entropy),
			ActionKey:   "D",
			ActionLabel: "Dump SPI Flash",
		})
	}
	raw := snap.SPI.Jedec.RawID
	blank := (raw == [3]byte{0xFF, 0xFF, 0xFF}) || (raw == [3]byte{0x00, 0x00, 0x00})
	if len(snap.SPI.SampleBytes) > 0 && blank {
		return append(hints, AdvisorHint{
			Category:    "SPI",
			Severity:    SevWarn,
			Title:       "SPI Blank Bus Response",
			Explanation: fmt.Sprintf("SPI JEDEC 0x%02X%02X%02X — verify SOIC clip seating on Pin 1 CS1=GPIO7 & 3.3V", raw[0], raw[1], raw[2]),
			ActionKey:   "R",
			ActionLabel: "Re-Probe SPI",
		})
	}
	return hints
}

func highestHintRisk(hints []AdvisorHint) string {
	risk := LevelOK
	for _, h := range hints {
		if h.Severity == SevCritical {
			return LevelAlert
		}
		if h.Severity == SevWarn {
			risk = LevelWarn
		}
	}
	return risk
}

func isWrongBaudLabel(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "wrong_baud") || strings.Contains(l, "garbl") || strings.Contains(l, "mismatch")
}

func allI2COnboard(entries []I2CDeviceView) bool {
	for _, e := range entries {
		if !e.Onboard {
			return false
		}
	}
	return true
}

func formatBatteryText(s busdrv.PowerSample) string {
	if s.BatteryMV <= 0 {
		return "BAT N/A"
	}
	return fmt.Sprintf("%.2fV %.0fmA %d%%", s.BatteryMV/1000.0, s.CurrentMA, s.CapacityPct)
}

func formatI2CText(s I2CSnapshot) string {
	if s.NewCount > 0 {
		return fmt.Sprintf("%d I2C (%d NEW)", len(s.Entries), s.NewCount)
	}
	return fmt.Sprintf("%d I2C", len(s.Entries))
}

func formatRailText(r busdrv.RailState) string {
	g := "OFF"
	if r.Grove5V {
		g = "ON"
	}
	e := "OFF"
	if r.Ext5V {
		e = "ON"
	}
	return fmt.Sprintf("G5V:%s E5V:%s", g, e)
}

func formatTempText(s busdrv.PowerSample) string {
	if s.CPUTempC <= 0 && s.BatTempC <= 0 {
		return "TEMP N/A"
	}
	return fmt.Sprintf("CPU %.0fC BAT %.0fC", s.CPUTempC, s.BatTempC)
}
