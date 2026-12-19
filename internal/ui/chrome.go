package ui

import (
	"fmt"
	"strings"

	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
)

const (
	topBarH = 16
	mainY   = 16
	mainH   = 130
	navBarY = 146
)

// navCentersX aligns the 5 contextual softkey pills (4..8) to CardputerZero physical keys.
var navCentersX = [5]int{49, 105, 161, 217, 273}

func (a *App) drawHeader(c *fb.Canvas) {
	c.FillRect(0, 0, fb.ScreenW, topBarH, fb.ColNavBg)
	c.HLine(0, topBarH-1, fb.ScreenW, fb.ColBorder)

	x := fb.ScreenW - 3
	// SIM / LIVE badge
	modeLbl, modeCol := "LIVE", fb.ColEmerald
	if a.nav.SimMode {
		modeLbl, modeCol = "SIM", fb.ColAmber
	}
	x -= 28
	drawTopPill(c, x, 2, 28, modeLbl, modeCol, fb.ColSurfaceAlt)

	// Battery % + V compact pill
	x = a.drawHeaderBattery(c, x-3)

	// 5V rail pill (GRV / EXT)
	x = a.drawHeaderRails(c, x-3)

	// BB BlackBox pill
	x = a.drawHeaderBlackBox(c, x-3)

	// AI Advisor alert dot
	aiCol := levelColor(a.snap.Advisor.RiskLevel)
	x -= 22
	c.FillRect(x, 2, 22, 11, fb.ColSurfaceAlt)
	c.DrawRect(x, 2, 22, 11, fb.ColBorder)
	c.FillCircle(x+5, 7, 2, aiCol)
	c.DrawText(x+9, 4, "AI", aiCol, 1)

	maxChars := max(8, (x-8)/6)
	c.DrawText(4, 4, truncate(a.nav.Tab.Title(), maxChars), fb.ColCyan, 1)
}

func (a *App) drawHeaderBattery(c *fb.Canvas, rightX int) int {
	s := a.snap.Power.Sample
	lbl := fmt.Sprintf("%d%% %.1fV", s.CapacityPct, s.BatteryMV/1000.0)
	if s.BatteryMV <= 0 {
		lbl = "--% -.--V"
	}
	col := fb.ColEmerald
	if s.BatteryMV > 0 && (s.BatteryMV < 3500 || s.CapacityPct < 20) {
		col = fb.ColRed
	} else if s.CapacityPct < 45 {
		col = fb.ColAmber
	}
	w := len(lbl)*6 + 4
	x := rightX - w
	drawTopPill(c, x, 2, w, lbl, col, fb.ColSurfaceAlt)
	return x
}

func (a *App) drawHeaderRails(c *fb.Canvas, rightX int) int {
	r := a.snap.Rails
	lbl, col := "5V", fb.ColMuted
	switch {
	case r.Grove5V && r.Ext5V:
		lbl, col = "G+E", fb.ColEmerald
	case r.Grove5V:
		lbl, col = "GRV", fb.ColEmerald
	case r.Ext5V:
		lbl, col = "EXT", fb.ColCyan
	}
	w := 24
	x := rightX - w
	drawTopPill(c, x, 2, w, lbl, col, fb.ColSurfaceAlt)
	return x
}

func (a *App) drawHeaderBlackBox(c *fb.Canvas, rightX int) int {
	bb := a.snap.BlackBox
	w := 18
	x := rightX - w
	switch {
	case bb.Phase == busengine.BlackBoxCapturing:
		c.FillRect(x, 2, w, 11, fb.ColAmber)
		c.DrawTextCentered(x+w/2, 4, "BB", fb.ColBg, 1)
	case bb.AutoEnabled:
		drawTopPill(c, x, 2, w, "BB", fb.ColEmerald, fb.ColSurfaceAlt)
	default:
		drawTopPill(c, x, 2, w, "BB", fb.ColMuted, fb.ColSurfaceAlt)
	}
	return x
}

func drawTopPill(c *fb.Canvas, x, y, w int, text string, fg, bg uint16) {
	c.FillRect(x, y, w, 11, bg)
	c.DrawRect(x, y, w, 11, fg)
	c.DrawTextCentered(x+w/2, y+2, text, fg, 1)
}

func (a *App) drawNavBar(c *fb.Canvas, labels [5]string) {
	a.drawNavBarStyled(c, labels, [5]uint16{})
}

func (a *App) drawNavBarStyled(c *fb.Canvas, labels [5]string, accents [5]uint16) {
	c.FillRect(0, navBarY, fb.ScreenW, fb.ScreenH-navBarY, fb.ColNavBg)
	c.HLine(0, navBarY, fb.ScreenW, fb.ColBorder)

	tabs := VisibleTabs(a.snap.Settings.ExpertMode)
	idx := 1
	for i, t := range tabs {
		if t == a.nav.Tab {
			idx = i + 1
			break
		}
	}
	c.DrawText(2, 150, fmt.Sprintf("%2d", idx), fb.ColMuted, 1)
	c.DrawText(2, 159, fmt.Sprintf("/%d", len(tabs)), fb.ColBorder, 1)

	for i, lbl := range labels {
		cx := navCentersX[i]
		x0 := cx - 26
		border, fg := fb.ColBorder, fb.ColFg
		if accents[i] != 0 {
			border, fg = accents[i], accents[i]
		}
		c.FillRect(x0, 148, 52, 20, fb.ColSurface)
		c.DrawRect(x0, 148, 52, 20, border)
		c.FillRect(x0+1, 149, 9, 9, fb.ColNavActive)
		c.DrawText(x0+3, 150, fmt.Sprintf("%d", i+4), fb.ColCyan, 1)
		if lbl != "" {
			c.DrawTextCentered(cx+5, 153, truncate(lbl, 6), fg, 1)
		}
	}
}

func (a *App) drawToast(c *fb.Canvas) {
	if a.nav.ToastTicks <= 0 || a.nav.ToastText == "" {
		return
	}
	txt := truncate(asciiClean(a.nav.ToastText), 46)
	w := min(fb.ScreenW-16, len(txt)*6+14)
	x0 := (fb.ScreenW - w) / 2
	c.FillRect(x0, 19, w, 14, fb.ColSurfaceAlt)
	c.DrawRect(x0, 19, w, 14, a.nav.ToastCol)
	c.DrawTextCentered(fb.ScreenW/2, 23, txt, a.nav.ToastCol, 1)
}

func drawConfirmBanner(c *fb.Canvas, msg string) {
	c.FillRect(8, 126, fb.ScreenW-16, 16, fb.ColSurface)
	c.DrawRect(8, 126, fb.ScreenW-16, 16, fb.ColRed)
	c.DrawTextCentered(fb.ScreenW/2, 131, truncate(asciiClean(msg), 48), fb.ColRed, 1)
}

func drawPanel(c *fb.Canvas, x, y, w, h int, border uint16) {
	c.FillRect(x, y, w, h, fb.ColSurface)
	c.DrawRect(x, y, w, h, border)
}

func levelColor(lvl string) uint16 {
	switch strings.ToUpper(lvl) {
	case busengine.LevelAlert, busengine.SevCritical:
		return fb.ColRed
	case busengine.LevelWarn:
		return fb.ColAmber
	default:
		return fb.ColEmerald
	}
}

func truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}
	if maxLen == 1 {
		return s[:1]
	}
	return s[:maxLen-1] + "."
}

func asciiClean(s string) string {
	s = strings.ReplaceAll(s, "\u2014", "-")
	s = strings.ReplaceAll(s, "\u2013", "-")
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		ch := s[i]
		if ch >= 0x20 && ch <= 0x7E {
			b.WriteByte(ch)
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func minMaxSlice(vals []float32, defMin, defMax float32) (float32, float32) {
	if len(vals) == 0 {
		return defMin, defMax
	}
	lo, hi := vals[0], vals[0]
	for _, v := range vals[1:] {
		lo = min(lo, v)
		hi = max(hi, v)
	}
	if hi-lo < 1e-3 {
		return lo - 1, hi + 1
	}
	return lo, hi
}
