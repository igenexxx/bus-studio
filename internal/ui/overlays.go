package ui

import (
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

func (a *App) drawActionSheet(c *fb.Canvas) {
	items := a.currentActions()
	if len(items) == 0 {
		return
	}
	h := 24 + len(items)*16 + 14
	y0 := max(18, (fb.ScreenH-h)/2)
	x0, w := 36, fb.ScreenW-72
	c.FillRect(x0, y0, w, h, fb.ColSurface)
	c.DrawRect(x0, y0, w, h, fb.ColCyan)
	c.FillRect(x0+1, y0+1, w-2, 14, fb.ColSurfaceAlt)
	c.DrawText(x0+6, y0+4, "SMART ACTIONS", fb.ColCyan, 1)
	c.DrawText(x0+w-56, y0+4, "F/X ENT", fb.ColMuted, 1)

	y := y0 + 20
	for i, it := range items {
		sel := i == a.nav.ActionCursor%len(items)
		fg := it.Col
		if fg == 0 {
			fg = fb.ColFg
		}
		if sel {
			c.FillRect(x0+4, y-2, w-8, 14, fb.ColNavActive)
			c.DrawRect(x0+4, y-2, w-8, 14, fb.ColCyan)
		}
		c.DrawText(x0+8, y+1, truncate(it.Label, 24), fg, 1)
		if it.Hint != "" {
			c.DrawText(x0+w-len(it.Hint)*6-8, y+1, it.Hint, fb.ColMuted, 1)
		}
		y += 16
	}
	c.DrawTextCentered(fb.ScreenW/2, y0+h-11, "Enter: Run   Esc: Close", fb.ColAmber, 1)
}

func (a *App) handleActionSheetKey(ev input.KeyEvent) {
	items := a.currentActions()
	if len(items) == 0 {
		a.nav.ActionOpen = false
		return
	}
	switch ev.Action {
	case input.KeyUp:
		a.nav.ActionCursor = (a.nav.ActionCursor + len(items) - 1) % len(items)
	case input.KeyDown:
		a.nav.ActionCursor = (a.nav.ActionCursor + 1) % len(items)
	case input.KeyEnter, input.KeySpace:
		fn := items[a.nav.ActionCursor%len(items)].Run
		a.nav.ActionOpen = false
		if fn != nil {
			fn()
		}
	case input.KeyBack:
		a.nav.ActionOpen = false
	}
}

func (a *App) currentActions() []ActionItem {
	switch a.nav.Tab {
	case TabI2C:
		return []ActionItem{
			{Label: "Scan I2C Bus Now", Hint: "4", Col: fb.ColCyan, Run: a.runI2CScan},
			{Label: "Toggle Reg Sparkline", Hint: "P", Col: fb.ColEmerald, Run: func() { a.i2c.PlotMode = !a.i2c.PlotMode }},
			{Label: "Learn Known Baseline", Hint: "7", Col: fb.ColAmber, Run: a.runI2CLearn},
			{Label: "Toggle Grove 5V Rail", Hint: "5V", Col: fb.ColMagenta, Run: a.toggleGrove5V},
		}
	case TabUART:
		return []ActionItem{
			{Label: "Auto-Baud Hunt (ML)", Hint: "A", Col: fb.ColEmerald, Run: a.runUARTAutoBaud},
			{Label: "Toggle HEX+ASCII View", Hint: "6", Col: fb.ColCyan, Run: func() { a.uart.HexMode = !a.uart.HexMode }},
			{Label: "Send Selected Macro", Hint: "M", Col: fb.ColAmber, Run: a.runUARTMacro},
			{Label: "Toggle Port Open/Close", Hint: "4", Col: fb.ColFg, Run: a.toggleUARTOpen},
		}
	case TabLogic:
		return []ActionItem{
			{Label: "Capture 4-CH Logic", Hint: "4", Col: fb.ColCyan, Run: a.runLogicCapture},
			{Label: "Enroll 16D Fingerprint", Hint: "7", Col: fb.ColMagenta, Run: a.runLogicEnroll},
			{Label: "Export IEEE .VCD", Hint: "E", Col: fb.ColEmerald, Run: a.runLogicExportVCD},
			{Label: "Open Wiring Diagrams", Hint: "W", Col: fb.ColAmber, Run: func() { a.SetTab(TabWiring) }},
		}
	case TabPower:
		return []ActionItem{
			{Label: "Toggle 4-CH ADC Meter", Hint: "V", Col: fb.ColCyan, Run: func() { a.power.ADCMode = !a.power.ADCMode }},
			{Label: "Toggle Grove 5V Rail", Hint: "4", Col: fb.ColEmerald, Run: a.toggleGrove5V},
			{Label: "Toggle Ext 5V Rail", Hint: "5", Col: fb.ColAmber, Run: a.toggleExt5V},
			{Label: "Save Black-Box Dump", Hint: "7", Col: fb.ColMagenta, Run: a.runBlackBoxDump},
		}
	case TabESP:
		return []ActionItem{
			{Label: "Probe Chip & Audit NVS", Hint: "4", Col: fb.ColCyan, Run: a.runESPInspect},
			{Label: "Diagnose Crash & Heap", Hint: "D", Col: fb.ColRed, Run: a.runESPDiagnose},
			{Label: "Cycle ESP32-S3 View", Hint: "V", Col: fb.ColEmerald, Run: a.cycleESPSubView},
			{Label: "Backup 4KB Flash Table", Hint: "6", Col: fb.ColAmber, Run: a.runESPBackup},
			{Label: "Cardputer Wire Map", Hint: "W", Col: fb.ColMagenta, Run: func() { a.OpenWiringForTab(TabESP) }},
			{Label: "ESP32-S3 Pinout Sheet", Hint: "S3", Col: fb.ColAmber, Run: func() { a.SetTab(TabWiring); a.SetWiringPage(wiringPageS3Strap) }},
		}
	default:
		return []ActionItem{
			{Label: "Guided Missions (9)", Hint: "4", Col: fb.ColCyan, Run: func() { a.SetTab(TabMissions) }},
			{Label: "ESP32-S3 Companion Lab", Hint: "ESP", Col: fb.ColEmerald, Run: func() { a.SetTab(TabESP) }},
			{Label: "AI Advisor & 6 Models", Hint: "AI", Col: fb.ColMagenta, Run: func() { a.SetTab(TabAI) }},
			{Label: "Save Black-Box Dump", Hint: "BB", Col: fb.ColAmber, Run: a.runBlackBoxDump},
			{Label: "Open Settings", Hint: "SET", Col: fb.ColFg, Run: func() { a.SetTab(TabSettings) }},
		}
	}
}
