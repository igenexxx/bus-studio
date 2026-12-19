package ui

import (
	"fmt"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

type pwmPresetEntry struct {
	Key   string
	Label string
}

var pwmPresetList = [6]pwmPresetEntry{
	{Key: "servo_min", Label: "Srv1.0"},
	{Key: "servo_mid", Label: "Srv1.5"},
	{Key: "servo_max", Label: "Srv2.0"},
	{Key: "led_50", Label: "LED50%"},
	{Key: "fan_25k", Label: "Fan25k"},
	{Key: "tone_440", Label: "440Hz"},
}

var pwmFreqSteps = [6]int{50, 100, 440, 1000, 10000, 25000}

func (a *App) handleGPIOKey(ev input.KeyEvent) {
	pins := a.snap.GPIO.Pins
	n := len(pins)
	if n == 0 {
		n = busdrv.NumBCMUserBankLines
	}
	switch ev.Action {
	case input.KeyUp:
		a.io.GPIOCursor = (a.io.GPIOCursor + n - 1) % n
	case input.KeyDown:
		a.io.GPIOCursor = (a.io.GPIOCursor + 1) % n
	case input.KeyLeft:
		a.io.GPIOCursor = (a.io.GPIOCursor + n - 7) % n
	case input.KeyRight:
		a.io.GPIOCursor = (a.io.GPIOCursor + 7) % n
	case input.KeyEnter, input.KeySoft4, input.KeySpace:
		a.toggleSelectedGPIO()
	case input.KeySoft5:
		if a.engine != nil {
			_, _ = a.engine.RefreshGPIO()
			a.RefreshSnapshot()
			a.SetToast("GPIO bank refreshed", fb.ColCyan)
		}
	case input.KeySoft6:
		a.jumpToNextSafeGPIO()
	case input.KeySoft7:
		a.io.GPIOCursor = (a.io.GPIOCursor + 14) % n
	case input.KeySoft8:
		a.CycleTab(1)
	}
}

func (a *App) toggleSelectedGPIO() {
	if a.engine == nil || len(a.snap.GPIO.Pins) == 0 {
		return
	}
	p := a.snap.GPIO.Pins[a.io.GPIOCursor%len(a.snap.GPIO.Pins)]
	nextHigh := p.Value == 0
	if err := a.engine.SetGPIOPin(p.Line, nextHigh); err != nil {
		a.SetToast(fmt.Sprintf("LOCKED: GPIO%d (%s)", p.Line, p.Name), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	lvl := "LOW"
	if nextHigh {
		lvl = "HIGH"
	}
	a.SetToast(fmt.Sprintf("GPIO%d -> %s", p.Line, lvl), fb.ColEmerald)
}

func (a *App) jumpToNextSafeGPIO() {
	pins := a.snap.GPIO.Pins
	if len(pins) == 0 {
		return
	}
	for off := 1; off <= len(pins); off++ {
		idx := (a.io.GPIOCursor + off) % len(pins)
		if !pins[idx].Protected {
			a.io.GPIOCursor = idx
			return
		}
	}
}

func (a *App) drawGPIO(c *fb.Canvas) {
	pins := a.snap.GPIO.Pins
	drawPanel(c, 4, 18, 312, 13, fb.ColBorder)
	page := (a.io.GPIOCursor / 14) % 2
	c.DrawText(8, 21, fmt.Sprintf("BCM2837 PINS (%d/2)  SAFE:6 LOCKED:22", page+1), fb.ColCyan, 1)

	start := page * 14
	for slot := range 14 {
		idx := start + slot
		if idx >= len(pins) {
			break
		}
		p := pins[idx]
		colIdx := slot / 7
		rowIdx := slot % 7
		x := 4 + colIdx*158
		y := 33 + rowIdx*13
		sel := idx == a.io.GPIOCursor%max(len(pins), 1)
		bg, border := fb.ColSurface, fb.ColBorder
		if sel {
			bg, border = fb.ColNavActive, fb.ColCyan
		}
		c.FillRect(x, y, 154, 12, bg)
		c.DrawRect(x, y, 154, 12, border)

		dotCol := fb.ColEmerald
		if p.Protected {
			dotCol = fb.ColAmber
		}
		c.DrawPinDot(x+7, y+6, 3, p.Value != 0, dotCol, fb.ColMuted)
		c.DrawText(x+14, y+2, fmt.Sprintf("G%02d %-9s", p.Line, truncate(p.Name, 9)), fb.ColFg, 1)
		if p.Protected {
			c.DrawText(x+124, y+2, "[LK]", fb.ColAmber, 1)
		} else if p.IsOutput {
			c.DrawText(x+124, y+2, "OUT", fb.ColEmerald, 1)
		} else {
			c.DrawText(x+124, y+2, "IN ", fb.ColCyan, 1)
		}
	}

	// Bottom selected pin status strip
	c.FillRect(4, 127, 312, 16, fb.ColSurfaceAlt)
	c.DrawRect(4, 127, 312, 16, fb.ColBorder)
	if len(pins) > 0 {
		p := pins[a.io.GPIOCursor%len(pins)]
		role, col := "SAFE USER GPIO", fb.ColEmerald
		if p.Protected {
			role, col = "PROTECTED SYS PIN", fb.ColAmber
		}
		c.DrawText(8, 131, fmt.Sprintf("GPIO%d %s | %s | VAL=%d", p.Line, p.Name, role, p.Value), col, 1)
	}
	a.drawNavBarStyled(c,
		[5]string{"TOGL", "READ", "SAFE", "PAGE", "NEXT"},
		[5]uint16{fb.ColEmerald, 0, fb.ColCyan, 0, 0},
	)
}

func (a *App) handlePWMKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyUp:
		a.adjustPWMDuty(5.0)
	case input.KeyDown:
		a.adjustPWMDuty(-5.0)
	case input.KeyLeft:
		a.io.PWMPresetIdx = (a.io.PWMPresetIdx + len(pwmPresetList) - 1) % len(pwmPresetList)
	case input.KeyRight:
		a.io.PWMPresetIdx = (a.io.PWMPresetIdx + 1) % len(pwmPresetList)
	case input.KeyEnter, input.KeySoft6:
		a.applySelectedPWMPreset()
	case input.KeySoft4, input.KeySpace:
		a.togglePWMArmed()
	case input.KeySoft5:
		a.io.PWMCh = (a.io.PWMCh + 1) % busdrv.NumPWMChannels
	case input.KeySoft7:
		a.adjustPWMDuty(10.0)
	case input.KeySoft8:
		a.cyclePWMFreq()
	}
}

func (a *App) togglePWMArmed() {
	if a.engine == nil {
		return
	}
	cur := a.snap.PWM.Channels[a.io.PWMCh]
	freq := cur.FreqHz
	duty := cur.DutyPct
	if freq <= 0 {
		freq = 50
	}
	if duty <= 0 {
		duty = 7.5
	}
	if err := a.engine.SetPWM(a.io.PWMCh, !cur.Enabled, freq, duty); err != nil {
		a.SetToast("PWM err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	if !cur.Enabled {
		a.SetToast(fmt.Sprintf("PWM CH%d ARMED (%dHz %.1f%%)", a.io.PWMCh, freq, duty), fb.ColRed)
	} else {
		a.SetToast(fmt.Sprintf("PWM CH%d SAFE OFF", a.io.PWMCh), fb.ColEmerald)
	}
}

func (a *App) applySelectedPWMPreset() {
	if a.engine == nil {
		return
	}
	p := pwmPresetList[a.io.PWMPresetIdx%len(pwmPresetList)]
	if err := a.engine.ApplyPWMPreset(a.io.PWMCh, p.Key); err != nil {
		a.SetToast("Preset err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("PWM Preset: "+p.Label, fb.ColEmerald)
}

func (a *App) adjustPWMDuty(delta float32) {
	if a.engine == nil {
		return
	}
	cur := a.snap.PWM.Channels[a.io.PWMCh]
	freq := cur.FreqHz
	if freq <= 0 {
		freq = 1000
	}
	duty := max(float32(1.0), min(float32(99.0), cur.DutyPct+delta))
	_ = a.engine.SetPWM(a.io.PWMCh, cur.Enabled, freq, duty)
	a.RefreshSnapshot()
}

func (a *App) cyclePWMFreq() {
	if a.engine == nil {
		return
	}
	cur := a.snap.PWM.Channels[a.io.PWMCh]
	idx := 0
	for i, f := range pwmFreqSteps {
		if f == cur.FreqHz {
			idx = (i + 1) % len(pwmFreqSteps)
			break
		}
	}
	duty := cur.DutyPct
	if duty <= 0 {
		duty = 50
	}
	_ = a.engine.SetPWM(a.io.PWMCh, cur.Enabled, pwmFreqSteps[idx], duty)
	a.RefreshSnapshot()
}

func (a *App) drawPWM(c *fb.Canvas) {
	st := a.snap.PWM.Channels[a.io.PWMCh]
	// Channel pills + ARMED / SAFE OFF banner (y=18..33)
	drawPanel(c, 4, 18, 312, 16, fb.ColBorder)
	for ch := range 4 {
		px := 8 + ch*46
		sel := ch == a.io.PWMCh
		bg, fg := fb.ColSurfaceAlt, fb.ColMuted
		if sel {
			bg, fg = fb.ColCyan, fb.ColBg
		}
		c.FillRect(px, 20, 40, 12, bg)
		c.DrawTextCentered(px+20, 22, fmt.Sprintf("CH%d", ch), fg, 1)
	}
	if st.Enabled {
		c.DrawBadge(234, 20, "  ARMED  ", fb.ColBg, fb.ColRed)
	} else {
		c.DrawBadge(234, 20, "SAFE OFF ", fb.ColFg, fb.ColSurfaceAlt)
	}

	// Live Square-Wave Preview Chart (y=36..82)
	waveCol := fb.ColMuted
	if st.Enabled {
		waveCol = fb.ColEmerald
	}
	drawPanel(c, 4, 36, 312, 46, waveCol)
	freq := st.FreqHz
	if freq <= 0 {
		freq = 50
	}
	periodMs := 1000.0 / float32(freq)
	pulseMs := periodMs * st.DutyPct / 100.0
	c.DrawText(8, 39, fmt.Sprintf("T=%.2fms  PW=%.2fms  %dHz %.1f%%", periodMs, pulseMs, freq, st.DutyPct), fb.ColFg, 1)
	c.FillRect(8, 50, 304, 28, fb.ColBg)
	var bits [128]uint8
	fillPWMPreviewBits(bits[:], st.Enabled, st.DutyPct)
	c.DrawLogicTrack(10, 52, 300, 24, bits[:], waveCol)

	// Frequency & Duty Bar Gauges (y=85..118)
	drawPanel(c, 4, 85, 312, 33, fb.ColBorder)
	c.DrawText(8, 89, fmt.Sprintf("FREQ %6d Hz", freq), fb.ColCyan, 1)
	c.DrawBarGauge(104, 89, 206, 9, min(float32(freq)/25000.0, 1.0), fb.ColCyan, fb.ColBg, fb.ColBorder)
	c.DrawText(8, 103, fmt.Sprintf("DUTY  %5.1f %%", st.DutyPct), fb.ColAmber, 1)
	c.DrawBarGauge(104, 103, 206, 9, st.DutyPct/100.0, fb.ColAmber, fb.ColBg, fb.ColBorder)

	// Presets bar (y=121..143)
	drawPanel(c, 4, 121, 312, 22, fb.ColBorder)
	x := 8
	for i, p := range pwmPresetList {
		w := 48
		sel := i == a.io.PWMPresetIdx%len(pwmPresetList)
		if sel {
			c.FillRect(x, 125, w, 14, fb.ColCyan)
			c.DrawTextCentered(x+w/2, 128, p.Label, fb.ColBg, 1)
		} else {
			c.DrawRect(x, 125, w, 14, fb.ColBorder)
			c.DrawTextCentered(x+w/2, 128, p.Label, fb.ColFg, 1)
		}
		x += w + 3
	}

	armLbl, armCol := "ARM", fb.ColRed
	if st.Enabled {
		armLbl, armCol = "OFF", fb.ColEmerald
	}
	a.drawNavBarStyled(c,
		[5]string{armLbl, "CH", "PRST", "DUTY", "FREQ"},
		[5]uint16{armCol, 0, fb.ColCyan, fb.ColAmber, 0},
	)
}

func fillPWMPreviewBits(dst []uint8, enabled bool, dutyPct float32) {
	clear(dst)
	if !enabled || dutyPct <= 0 {
		return
	}
	const cycles = 4
	per := len(dst) / cycles
	hi := max(1, int(float32(per)*dutyPct/100.0+0.5))
	for i := range dst {
		if i%per < hi {
			dst[i] = 1
		}
	}
}
