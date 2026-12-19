package ui

import (
	"fmt"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/config"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

func (a *App) settingsRowCount() int {
	if a.nav.SimMode {
		return 7
	}
	return 6
}

func (a *App) handleSettingsKey(ev input.KeyEvent) {
	n := a.settingsRowCount()
	switch ev.Action {
	case input.KeyUp:
		a.set.Cursor = (a.set.Cursor + n - 1) % n
	case input.KeyDown:
		a.set.Cursor = (a.set.Cursor + 1) % n
	case input.KeyLeft, input.KeySoft5:
		a.mutateSetting(-1)
	case input.KeyRight, input.KeySoft6, input.KeySoft4, input.KeyEnter, input.KeySpace:
		a.mutateSetting(1)
	case input.KeySoft7:
		a.resetDefaultSettings()
	case input.KeySoft8:
		a.SetTab(TabHome)
	}
}

func (a *App) mutateSetting(dir int) {
	if a.engine == nil {
		return
	}
	s := a.snap.Settings
	switch a.set.Cursor {
	case 0:
		s.ExpertMode = !s.ExpertMode
	case 1:
		if s.DefaultI2CBus == 1 {
			s.DefaultI2CBus = 0
		} else {
			s.DefaultI2CBus = 1
		}
	case 2:
		rates := config.StandardBaudRates
		idx := 0
		for i, r := range rates {
			if r == s.DefaultUARTBaud {
				idx = i
				break
			}
		}
		s.DefaultUARTBaud = rates[(idx+dir+len(rates))%len(rates)]
	case 3:
		s.AutoRailOffOnExit = !s.AutoRailOffOnExit
	case 4:
		s.BlackBoxAuto = !s.BlackBoxAuto
	case 5:
		s.MCPEnabled = !s.MCPEnabled
	case 6:
		if a.nav.SimMode {
			a.stepSimScene(dir)
			return
		}
	}
	if err := a.engine.UpdateSettings(s); err != nil {
		a.SetToast("Save settings err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	if a.set.Cursor == 5 {
		if s.MCPEnabled {
			a.SetToast("MCP --mcp ENABLED (SSH opt-in)", fb.ColEmerald)
		} else {
			a.SetToast("MCP --mcp DISABLED (default safe)", fb.ColAmber)
		}
	} else {
		a.SetToast("Settings saved", fb.ColCyan)
	}
}

func (a *App) stepSimScene(dir int) {
	scenes := busdrv.AllSimScenes()
	cur, _ := busdrv.ParseSimScene(a.snap.SimScene)
	next := scenes[(int(cur)+dir+len(scenes))%len(scenes)]
	a.engine.SetScene(next)
	a.engine.TickOnce(time.Now().UTC())
	_, _ = a.engine.ScanI2C(a.snap.I2C.BusNum)
	a.RefreshSnapshot()
	a.SetToast("Sim Scene: "+next.String(), fb.ColAmber)
}

func (a *App) resetDefaultSettings() {
	if a.engine == nil {
		return
	}
	if err := a.engine.UpdateSettings(config.DefaultSettings()); err != nil {
		a.SetToast("Reset err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Reset to safe defaults (MCP OFF)", fb.ColAmber)
}

func (a *App) drawSettings(c *fb.Canvas) {
	s := a.snap.Settings
	type settingRow struct {
		label string
		val   string
		col   uint16
		pill  bool
	}
	expTotal := len(VisibleTabs(true))
	simTotal := len(VisibleTabs(false))
	rows := []settingRow{
		{fmt.Sprintf("Expert Mode (%d Tabs)", expTotal), boolLabel(s.ExpertMode, fmt.Sprintf("EXPERT %d", expTotal), fmt.Sprintf("SIMPLE %d", simTotal)), boolCol(s.ExpertMode, fb.ColMagenta, fb.ColCyan), true},
		{"Default I2C Bus", fmt.Sprintf("i2c-%d", s.DefaultI2CBus), fb.ColCyan, false},
		{"Default UART Baud", fmt.Sprintf("%d bps", s.DefaultUARTBaud), fb.ColCyan, false},
		{"Auto Rail Off on Exit", boolLabel(s.AutoRailOffOnExit, "ON", "OFF"), boolCol(s.AutoRailOffOnExit, fb.ColEmerald, fb.ColRed), true},
		{"Power Black-Box Auto", boolLabel(s.BlackBoxAuto, "ON", "OFF"), boolCol(s.BlackBoxAuto, fb.ColEmerald, fb.ColMuted), true},
		{"MCP Server (--mcp)", boolLabel(s.MCPEnabled, "ON (SSH)", "OFF SAFE"), boolCol(s.MCPEnabled, fb.ColEmerald, fb.ColAmber), true},
	}
	if a.nav.SimMode {
		rows = append(rows, settingRow{
			label: "Sim Bench Scene",
			val:   a.snap.SimScene,
			col:   fb.ColAmber,
			pill:  true,
		})
	}

	y := 18
	for i, r := range rows {
		sel := i == a.set.Cursor%len(rows)
		bg, border := fb.ColSurface, fb.ColBorder
		if sel {
			bg, border = fb.ColNavActive, fb.ColCyan
		}
		c.FillRect(4, y, 312, 15, bg)
		c.DrawRect(4, y, 312, 15, border)
		c.DrawText(10, y+4, r.label, fb.ColFg, 1)
		if r.pill {
			w := len(r.val)*6 + 8
			px := 312 - w - 4
			c.FillRect(px, y+2, w, 11, r.col)
			c.DrawTextCentered(px+w/2, y+4, r.val, fb.ColBg, 1)
		} else {
			c.DrawText(312-len(r.val)*6-8, y+4, r.val, r.col, 1)
		}
		y += 16
	}

	c.DrawText(6, 136, "Config: ~/.config/bus-studio/config.json (0600)", fb.ColMuted, 1)

	a.drawNavBarStyled(c,
		[5]string{"TGL", "PREV", "NEXT", "RSET", "HOME"},
		[5]uint16{fb.ColEmerald, 0, fb.ColCyan, fb.ColAmber, 0},
	)
}

func boolLabel(v bool, on, off string) string {
	if v {
		return on
	}
	return off
}

func boolCol(v bool, onCol, offCol uint16) uint16 {
	if v {
		return onCol
	}
	return offCol
}
