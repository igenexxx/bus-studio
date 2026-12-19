package ui

import (
	"fmt"

	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

func (a *App) handleHomeKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyLeft:
		a.CycleTab(-1)
	case input.KeyRight:
		a.CycleTab(1)
	case input.KeySoft4:
		a.SetTab(TabMissions)
	case input.KeySoft5:
		a.SetTab(TabI2C)
	case input.KeySoft6:
		a.SetTab(TabUART)
	case input.KeySoft7:
		a.SetTab(TabLogic)
	case input.KeySoft8:
		a.SetTab(TabPower)
	}
}

func (a *App) drawHome(c *fb.Canvas) {
	a.drawHomeVerdict(c)
	a.drawHomeKPIs(c)
	a.drawHomePowerSpark(c)
	a.drawHomeAdvisorStrip(c)
	a.drawNavBarStyled(c,
		[5]string{"MISS", "I2C", "UART", "LOGC", "PWR"},
		[5]uint16{fb.ColCyan, fb.ColEmerald, 0, 0, fb.ColAmber},
	)
}

func (a *App) drawHomeVerdict(c *fb.Canvas) {
	v := a.snap.Verdict
	col := levelColor(v.Level)
	drawPanel(c, 4, 18, 312, 18, col)
	c.FillRect(5, 19, 34, 16, col)
	lvl := v.Level
	if lvl == "" {
		lvl = "OK"
	}
	c.DrawTextCentered(22, 24, truncate(lvl, 5), fb.ColBg, 1)
	c.DrawText(44, 20, truncate(v.Headline, 28), col, 1)
	c.DrawText(44, 28, truncate(asciiClean(v.Subline), 44), fb.ColMuted, 1)
}

func (a *App) drawHomeKPIs(c *fb.Canvas) {
	a.drawHomeBatteryCard(c, 4, 39, 154, 23)
	a.drawHomeI2CCard(c, 162, 39, 154, 23)
	a.drawHomeRailCard(c, 4, 64, 154, 23)
	a.drawHomeTempCard(c, 162, 64, 154, 23)
}

func (a *App) drawHomeBatteryCard(c *fb.Canvas, x, y, w, h int) {
	s := a.snap.Power.Sample
	col := fb.ColEmerald
	if s.BatteryMV > 0 && s.BatteryMV < 3500 {
		col = fb.ColRed
	} else if s.CapacityPct < 40 {
		col = fb.ColAmber
	}
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+4, y+3, "BAT", fb.ColMuted, 1)
	c.DrawText(x+26, y+3, fmt.Sprintf("%.2fV %dmA", s.BatteryMV/1000.0, int(s.CurrentMA)), col, 1)
	frac := float32(s.CapacityPct) / 100.0
	c.DrawBarGauge(x+4, y+13, w-36, 7, frac, col, fb.ColBg, fb.ColBorder)
	c.DrawText(x+w-28, y+13, fmt.Sprintf("%3d%%", s.CapacityPct), fb.ColFg, 1)
}

func (a *App) drawHomeI2CCard(c *fb.Canvas, x, y, w, h int) {
	i2c := a.snap.I2C
	col := fb.ColCyan
	if i2c.NewCount > 0 {
		col = fb.ColEmerald
	}
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+4, y+3, fmt.Sprintf("I2C-%d", i2c.BusNum), fb.ColMuted, 1)
	c.DrawText(x+44, y+3, fmt.Sprintf("%d SYS", i2c.KnownCount), fb.ColFg, 1)
	if i2c.NewCount > 0 {
		c.DrawBadge(x+86, y+2, fmt.Sprintf("+%d NEW", i2c.NewCount), fb.ColBg, fb.ColEmerald)
	} else {
		c.DrawText(x+86, y+3, "0 NEW", fb.ColMuted, 1)
	}
	chipLine := "Scan I2C to detect chips"
	for _, e := range i2c.Entries {
		if e.IsNew {
			chipLine = fmt.Sprintf("0x%02X %s", e.Addr, e.ChipMatch.Primary.Name)
			break
		}
	}
	if i2c.NewCount == 0 && len(i2c.Entries) > 0 {
		chipLine = fmt.Sprintf("%d onboard chips ready", len(i2c.Entries))
	}
	c.DrawText(x+4, y+13, truncate(chipLine, 24), col, 1)
}

func (a *App) drawHomeRailCard(c *fb.Canvas, x, y, w, h int) {
	r := a.snap.Rails
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+4, y+3, "5V OUT RAILS", fb.ColMuted, 1)
	c.DrawPinDot(x+10, y+16, 3, r.Grove5V, fb.ColEmerald, fb.ColMuted)
	c.DrawText(x+17, y+13, railOnOff("GRV", r.Grove5V), railCol(r.Grove5V, fb.ColEmerald), 1)
	c.DrawPinDot(x+84, y+16, 3, r.Ext5V, fb.ColCyan, fb.ColMuted)
	c.DrawText(x+91, y+13, railOnOff("P6", r.Ext5V), railCol(r.Ext5V, fb.ColCyan), 1)
}

func (a *App) drawHomeTempCard(c *fb.Canvas, x, y, w, h int) {
	s := a.snap.Power.Sample
	col := fb.ColCyan
	if s.CPUTempC >= 70 || s.BatTempC >= 45 {
		col = fb.ColRed
	} else if s.CPUTempC >= 58 || s.BatTempC >= 38 {
		col = fb.ColAmber
	}
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+4, y+3, "THERMAL", fb.ColMuted, 1)
	grade := a.snap.Power.Health.Grade
	if grade == "" {
		grade = "A"
	}
	c.DrawText(x+w-48, y+3, "GRD:"+grade, col, 1)
	c.DrawText(x+4, y+13, fmt.Sprintf("CPU %2.0fC  BAT %2.0fC", s.CPUTempC, s.BatTempC), fb.ColFg, 1)
}

func (a *App) drawHomePowerSpark(c *fb.Canvas) {
	x, y, w, h := 4, 90, 312, 36
	drawPanel(c, x, y, w, h, fb.ColBorder)
	hist := a.snap.Power.PowerHist
	curMW := a.snap.Power.Sample.PowerMW
	c.DrawText(x+4, y+3, "POWER mW", fb.ColMuted, 1)
	c.DrawText(x+58, y+3, fmt.Sprintf("%4.0fmW", curMW), fb.ColCyan, 1)

	ae := a.snap.Power.PowerAE
	aeTxt, aeCol := fmt.Sprintf("AE Z=%.1f", ae.AnomalyZ), fb.ColEmerald
	if ae.IsAnomaly {
		aeTxt, aeCol = fmt.Sprintf("AE Z=%.1f!", ae.AnomalyZ), fb.ColRed
	}
	c.DrawText(x+w-len(aeTxt)*6-4, y+3, aeTxt, aeCol, 1)

	lo, hi := minMaxSlice(hist, 0, 3000)
	c.HLine(x+4, y+23, w-8, fb.ColSurfaceAlt)
	if len(hist) >= 2 {
		c.DrawSparkline(x+4, y+13, w-8, 20, hist, lo*0.9, hi*1.1+10, fb.ColCyan)
	} else {
		c.DrawTextCentered(x+w/2, y+19, "Collecting power samples...", fb.ColMuted, 1)
	}
}

func (a *App) drawHomeAdvisorStrip(c *fb.Canvas) {
	adv := a.snap.Advisor
	col := levelColor(adv.RiskLevel)
	c.FillRect(4, 129, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 129, 312, 14, col)
	c.FillRect(5, 130, 26, 12, col)
	c.DrawText(8, 132, "AI>", fb.ColBg, 1)
	txt := adv.NextAction
	if adv.Summary != "" && len(adv.Hints) > 0 {
		txt = adv.NextAction + " - " + adv.Hints[0].Title
	}
	c.DrawText(35, 132, truncate(asciiClean(txt), 46), fb.ColFg, 1)
}

func railOnOff(prefix string, on bool) string {
	if on {
		return prefix + ":ON"
	}
	return prefix + ":OFF"
}

func railCol(on bool, active uint16) uint16 {
	if on {
		return active
	}
	return fb.ColMuted
}
