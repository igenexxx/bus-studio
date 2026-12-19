package ui

import (
	"fmt"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

// SetPowerADCMode switches the Power tab between Dual-Trace Scope and 4-CH ADC Voltmeter.
func (a *App) SetPowerADCMode(on bool) {
	a.power.ADCMode = on
}

func (a *App) handlePowerKey(ev input.KeyEvent) {
	if ev.Rune == 'v' || ev.Rune == 'V' {
		a.power.ADCMode = !a.power.ADCMode
		return
	}
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeySoft4:
		a.toggleGrove5V()
	case input.KeySoft5:
		a.toggleExt5V()
	case input.KeySoft6:
		a.power.ADCMode = !a.power.ADCMode
	case input.KeySoft7:
		a.runBlackBoxDump()
	case input.KeySoft8:
		a.CycleTab(1)
	}
}

func (a *App) toggleGrove5V() {
	if a.engine == nil {
		return
	}
	next := !a.snap.Rails.Grove5V
	if err := a.engine.SetRail(busdrv.RailGrove5V, next); err != nil {
		a.SetToast("Grove 5V err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(railOnOff("Grove 5V", next), railCol(next, fb.ColEmerald))
}

func (a *App) toggleExt5V() {
	if a.engine == nil {
		return
	}
	next := !a.snap.Rails.Ext5V
	if err := a.engine.SetRail(busdrv.RailExt5V, next); err != nil {
		a.SetToast("Ext 5V err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(railOnOff("EXT Pin6 5VOUT", next), railCol(next, fb.ColCyan))
}

func (a *App) runBlackBoxDump() {
	if a.engine == nil {
		return
	}
	name, err := a.engine.TriggerBlackBoxDump("manual_ui_dump")
	if err != nil {
		a.SetToast("Black-Box err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.reloadSaved()
	a.SetToast("Saved "+name, fb.ColAmber)
}

func (a *App) drawPower(c *fb.Canvas) {
	if a.power.ADCMode {
		a.drawPowerADC(c)
		return
	}
	a.drawPowerScope(c)
}

func (a *App) drawPowerScope(c *fb.Canvas) {
	p := a.snap.Power
	s := p.Sample
	h := p.Health
	ae := p.PowerAE

	// Top telemetry + Health Grade + BusPowerAE strip (y=18..36)
	drawPanel(c, 4, 18, 312, 18, fb.ColBorder)
	c.DrawText(8, 20, fmt.Sprintf("%.2fV", s.BatteryMV/1000.0), fb.ColCyan, 1)
	c.DrawText(46, 20, fmt.Sprintf("%.0fmA", s.CurrentMA), fb.ColAmber, 1)
	c.DrawText(92, 20, fmt.Sprintf("%.2fW", s.PowerMW/1000.0), fb.ColFg, 1)
	c.DrawText(8, 28, fmt.Sprintf("SoC:%d%% Cyc:%d", s.CapacityPct, s.CycleCount), fb.ColMuted, 1)

	grade := h.Grade
	if grade == "" {
		grade = "A"
	}
	gCol := gradeColor(grade)
	c.DrawBadge(138, 20, "GRD:"+grade, fb.ColBg, gCol)

	aeTxt, aeCol := fmt.Sprintf("AE Z=%.1f OK", ae.AnomalyZ), fb.ColEmerald
	if ae.IsAnomaly {
		reason := ae.FaultReason
		if reason == "" {
			reason = "FAULT"
		}
		aeTxt = fmt.Sprintf("Z=%.1f %s", ae.AnomalyZ, truncate(reason, 9))
		aeCol = fb.ColRed
	}
	c.DrawBadge(186, 20, truncate(aeTxt, 20), fb.ColBg, aeCol)

	// Dual-trace Power Oscillograph (x=4..316, y=38..104)
	drawPanel(c, 4, 38, 312, 66, fb.ColBorder)
	c.DrawText(8, 41, "V(mV)", fb.ColCyan, 1)
	c.DrawText(46, 41, "I(mA)", fb.ColAmber, 1)
	c.DrawText(206, 41, fmt.Sprintf("Sag:%.0fmV", h.SagMV), fb.ColMuted, 1)

	vMin, vMax := minMaxSlice(p.VoltHist, 3200, 4200)
	iMin, iMax := minMaxSlice(p.CurrHist, 0, 1200)
	vMin, vMax = min(vMin, 3300), max(vMax, 4150)
	iMin, iMax = min(iMin, 0), max(iMax, 500)

	c.DrawText(8, 52, fmt.Sprintf("%4.0f", vMax), fb.ColCyan, 1)
	c.DrawText(8, 92, fmt.Sprintf("%4.0f", vMin), fb.ColCyan, 1)
	c.DrawText(284, 52, fmt.Sprintf("%4.0f", iMax), fb.ColAmber, 1)
	c.DrawText(284, 92, fmt.Sprintf("%4.0f", iMin), fb.ColAmber, 1)
	c.DrawDualSparkline(36, 51, 244, 48, p.VoltHist, vMin, vMax, fb.ColCyan, p.CurrHist, iMin, iMax, fb.ColAmber)

	// Bottom Health & Safe Rail Controls (y=106..143)
	drawPanel(c, 4, 106, 312, 37, fb.ColBorder)
	estStr := formatRuntime(h.EstRuntimeMin)
	c.DrawText(8, 110, fmt.Sprintf("R_int:%3.0fmO  Est:%s  CPU:%2.0fC BAT:%2.0fC", h.InternalResistanceMOhm, estStr, s.CPUTempC, s.BatTempC), fb.ColFg, 1)
	c.HLine(8, 121, 304, fb.ColSurfaceAlt)

	r := a.snap.Rails
	c.DrawPinDot(14, 132, 3, r.Grove5V, fb.ColEmerald, fb.ColMuted)
	c.DrawText(22, 129, railOnOff("[4]GRV5O", r.Grove5V), railCol(r.Grove5V, fb.ColEmerald), 1)
	c.DrawPinDot(112, 132, 3, r.Ext5V, fb.ColCyan, fb.ColMuted)
	c.DrawText(120, 129, railOnOff("[5]P6-5VO", r.Ext5V), railCol(r.Ext5V, fb.ColCyan), 1)
	bbLbl, bbCol := "BB:IDLE", fb.ColEmerald
	if a.snap.BlackBox.Phase == busengine.BlackBoxCapturing {
		bbLbl, bbCol = fmt.Sprintf("BB:%d%%", a.snap.BlackBox.ProgressPct), fb.ColAmber
	}
	c.DrawText(224, 129, bbLbl+" [V]ADC", bbCol, 1)

	a.drawNavBarStyled(c,
		[5]string{"GR5VO", "P6-5V", "ADC", "DUMP", "NEXT"},
		[5]uint16{railCol(r.Grove5V, fb.ColEmerald), railCol(r.Ext5V, fb.ColCyan), fb.ColMagenta, fb.ColAmber, 0},
	)
}

func (a *App) drawPowerADC(c *fb.Canvas) {
	p := a.snap.Power
	s := p.Sample
	drawPanel(c, 4, 18, 312, 15, fb.ColMagenta)
	c.DrawText(8, 22, "M5IOE1 4-CH LIVE ADC VOLTMETER (0.00-5.50V)", fb.ColMagenta, 1)

	adcNames := [4]string{"CH0 3V3 ", "CH1 VBAT", "CH2 5V  ", "CH3 AUX "}
	y := 35
	for ch := range 4 {
		mv := s.ADCMV[ch]
		volts := mv / 1000.0
		col := logicChanCols[ch]
		fullMV := float32(3300)
		if mv > 3350 {
			fullMV = 5500
		}
		drawPanel(c, 4, y, 312, 22, fb.ColBorder)
		c.DrawText(8, y+3, adcNames[ch], col, 1)
		c.DrawText(8, y+12, fmt.Sprintf("%4.0fmV", mv), fb.ColMuted, 1)

		c.DrawBarGauge(62, y+5, 114, 11, mv/fullMV, col, fb.ColBg, fb.ColBorder)
		c.DrawText(182, y+7, fmt.Sprintf("%4.2fV", volts), fb.ColFg, 1)

		// Rolling mini sparkline on right (auto-scaled around live range)
		c.FillRect(222, y+3, 90, 16, fb.ColBg)
		c.DrawRect(222, y+3, 90, 16, fb.ColSurfaceAlt)
		hist := p.ADCHist[ch]
		if len(hist) >= 2 {
			lo, hi := minMaxSlice(hist, 0, fullMV)
			c.DrawSparkline(224, y+4, 86, 14, hist, lo-15, hi+15, col)
		}
		y += 23
	}

	c.FillRect(4, 129, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 129, 312, 14, fb.ColBorder)
	c.DrawText(8, 132, fmt.Sprintf("IOE:%.0fC  BAT:%.2fV  [V]/6: Power Scope", s.IOETempC, s.BatteryMV/1000.0), fb.ColFg, 1)

	a.drawNavBarStyled(c,
		[5]string{"GR5VO", "P6-5V", "SCP", "DUMP", "NEXT"},
		[5]uint16{0, 0, fb.ColCyan, fb.ColAmber, 0},
	)
}

func gradeColor(g string) uint16 {
	switch g {
	case "A", "B":
		return fb.ColEmerald
	case "C":
		return fb.ColAmber
	default:
		return fb.ColRed
	}
}

func formatRuntime(min float32) string {
	if min <= 0 {
		return "--"
	}
	m := int(min)
	if m >= 60 {
		return fmt.Sprintf("%dh%02dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}
