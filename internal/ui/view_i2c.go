package ui

import (
	"fmt"
	"strings"

	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

// SetI2CPlotMode switches the I2C screen between 16x8 Radar and Live Register Sparkline.
func (a *App) SetI2CPlotMode(on bool) {
	a.i2c.PlotMode = on
}

func (a *App) handleI2CKey(ev input.KeyEvent) {
	if ev.Rune == 'p' || ev.Rune == 'P' {
		a.i2c.PlotMode = !a.i2c.PlotMode
		return
	}
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyLeft:
		a.stepI2CCursor(-1)
	case input.KeyRight:
		a.stepI2CCursor(1)
	case input.KeyUp:
		a.stepI2CVertical(-1)
	case input.KeyDown:
		a.stepI2CVertical(1)
	case input.KeySoft4:
		a.runI2CScan()
	case input.KeySoft5:
		a.runI2CStep()
	case input.KeySoft6:
		a.i2c.PlotMode = !a.i2c.PlotMode
	case input.KeySoft7:
		a.runI2CLearn()
	case input.KeySoft8:
		a.selectNextI2CDevice()
	}
}

func (a *App) stepI2CCursor(delta int) {
	if a.i2c.PlotMode {
		next := uint8((int(a.snap.I2C.PlotReg) + delta + 256) % 256)
		if a.engine != nil {
			a.engine.SetI2CPlotReg(next)
			_ = a.engine.StepI2CDiffWatch()
			a.RefreshSnapshot()
		}
		return
	}
	next := int(a.i2c.GridAddr) + delta
	if next < 0x03 {
		next = 0x77
	} else if next > 0x77 {
		next = 0x03
	}
	a.selectI2CGridAddr(uint8(next))
}

func (a *App) stepI2CVertical(dir int) {
	if a.i2c.PlotMode {
		a.stepI2CCursor(dir * 16)
		return
	}
	next := int(a.i2c.GridAddr) + dir*16
	if next < 0x03 {
		next += 0x70
	} else if next > 0x77 {
		next -= 0x70
	}
	next = max(0x03, min(0x77, next))
	a.selectI2CGridAddr(uint8(next))
}

func (a *App) selectI2CGridAddr(addr uint8) {
	a.i2c.GridAddr = addr
	if a.engine != nil && a.findI2CEntry(addr) != nil {
		a.engine.SelectI2CAddr(addr)
		_ = a.engine.StepI2CDiffWatch()
		a.RefreshSnapshot()
	}
}

func (a *App) selectNextI2CDevice() {
	entries := a.snap.I2C.Entries
	if len(entries) == 0 {
		a.runI2CScan()
		return
	}
	idx := 0
	for i, e := range entries {
		if e.Addr == a.i2c.GridAddr {
			idx = (i + 1) % len(entries)
			break
		}
	}
	a.selectI2CGridAddr(entries[idx].Addr)
}

func (a *App) runI2CScan() {
	if a.engine == nil {
		return
	}
	snap, err := a.engine.ScanI2C(a.snap.I2C.BusNum)
	if err != nil {
		a.SetToast("I2C scan err: "+err.Error(), fb.ColRed)
		return
	}
	_ = a.engine.StepI2CDiffWatch()
	a.RefreshSnapshot()
	if snap.SelectedAddr != 0 {
		a.i2c.GridAddr = snap.SelectedAddr
	}
	a.SetToast(fmt.Sprintf("I2C-%d: %d chips (%d NEW)", snap.BusNum, len(snap.Entries), snap.NewCount), fb.ColEmerald)
}

func (a *App) runI2CStep() {
	if a.engine == nil {
		return
	}
	if err := a.engine.StepI2CDiffWatch(); err != nil {
		a.SetToast(err.Error(), fb.ColAmber)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(fmt.Sprintf("Reg 0x%02X = 0x%02X", a.snap.I2C.PlotReg, a.snap.I2C.Regs[a.snap.I2C.PlotReg]), fb.ColCyan)
}

func (a *App) runI2CLearn() {
	if a.engine == nil {
		return
	}
	if err := a.engine.LearnKnownI2C(); err != nil {
		a.SetToast("Learn failed: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Saved known I2C baseline", fb.ColEmerald)
}

func (a *App) findI2CEntry(addr uint8) *busengine.I2CDeviceView {
	for i := range a.snap.I2C.Entries {
		if a.snap.I2C.Entries[i].Addr == addr {
			return &a.snap.I2C.Entries[i]
		}
	}
	return nil
}

func (a *App) drawI2C(c *fb.Canvas) {
	if a.i2c.PlotMode {
		a.drawI2CPlot(c)
		return
	}
	a.drawI2CRadar(c)
}

func (a *App) drawI2CRadar(c *fb.Canvas) {
	// Left 16x8 Address Heatmap panel (x=4..145, y=18..143)
	drawPanel(c, 4, 18, 142, 125, fb.ColBorder)
	c.DrawText(8, 21, fmt.Sprintf("I2C-%d 16x8 RADAR", a.snap.I2C.BusNum), fb.ColCyan, 1)

	byAddr := make(map[uint8]busengine.I2CDeviceView, len(a.snap.I2C.Entries))
	for _, e := range a.snap.I2C.Entries {
		byAddr[e.Addr] = e
	}

	// Column headers 0..F
	const gx, gy, cw, ch = 15, 39, 8, 10
	const hexDigits = "0123456789ABCDEF"
	for col := range 16 {
		if col%2 == 0 {
			c.DrawText(gx+col*cw+1, 30, hexDigits[col:col+1], fb.ColMuted, 1)
		}
	}
	for row := range 8 {
		c.DrawText(7, gy+row*ch+1, hexDigits[row:row+1], fb.ColMuted, 1)
		for col := range 16 {
			addr := uint8(row*16 + col)
			cx, cy := gx+col*cw, gy+row*ch
			cellCol := i2cCellColor(addr, byAddr)
			c.FillRect(cx+1, cy+1, cw-2, ch-2, cellCol)
			if addr == a.i2c.GridAddr {
				c.DrawRect(cx, cy, cw, ch, fb.ColFg)
			}
		}
	}
	// Legend strip
	a.drawI2CLegend(c, 8, 125)

	// Right Chip Info & Live Register Hex Grid (x=148..316, y=18..143)
	a.drawI2CDetailCard(c, 148, 18, 168, 125, byAddr)

	a.drawNavBarStyled(c,
		[5]string{"SCAN", "STEP", "PLOT", "LRN", "NEXT"},
		[5]uint16{fb.ColCyan, 0, fb.ColEmerald, fb.ColAmber, 0},
	)
}

func i2cCellColor(addr uint8, byAddr map[uint8]busengine.I2CDeviceView) uint16 {
	if addr < 0x03 || addr > 0x77 {
		return fb.ColBg
	}
	dev, ok := byAddr[addr]
	if !ok {
		return fb.ColSurfaceAlt
	}
	switch {
	case dev.IsNew:
		return fb.ColEmerald
	case dev.KernelBound:
		return fb.ColAmber
	case dev.Onboard:
		return fb.ColMuted
	default:
		return fb.ColCyan
	}
}

func (a *App) drawI2CLegend(c *fb.Canvas, x, y int) {
	items := [3]struct {
		lbl string
		col uint16
	}{
		{"NEW", fb.ColEmerald},
		{"UU", fb.ColAmber},
		{"SYS", fb.ColMuted},
	}
	cx := x
	for _, it := range items {
		c.FillRect(cx, y+1, 6, 6, it.col)
		c.DrawText(cx+8, y, it.lbl, it.col, 1)
		cx += 8 + len(it.lbl)*6 + 6
	}
	c.DrawText(x, y+9, fmt.Sprintf("ADDR:0x%02X %d/%d", a.i2c.GridAddr, a.snap.I2C.KnownCount, a.snap.I2C.NewCount), fb.ColCyan, 1)
}

func (a *App) drawI2CDetailCard(c *fb.Canvas, x, y, w, h int, byAddr map[uint8]busengine.I2CDeviceView) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	dev, present := byAddr[a.i2c.GridAddr]
	if !present {
		c.DrawText(x+6, y+6, fmt.Sprintf("0x%02X EMPTY SLOT", a.i2c.GridAddr), fb.ColMuted, 1)
		c.DrawText(x+6, y+22, "No ACK received at addr.", fb.ColMuted, 1)
		c.DrawText(x+6, y+36, "Press [8] NEXT to jump", fb.ColCyan, 1)
		c.DrawText(x+6, y+48, "to next detected chip.", fb.ColCyan, 1)
		return
	}
	headCol := fb.ColCyan
	if dev.IsNew {
		headCol = fb.ColEmerald
	}
	title := fmt.Sprintf("0x%02X %s", dev.Addr, dev.ChipMatch.Primary.Name)
	c.DrawText(x+5, y+4, truncate(title, 26), headCol, 1)

	badge := string(dev.ChipMatch.Primary.Category)
	if dev.Verified {
		badge = fmt.Sprintf("ID 0x%02X", dev.WhoAmIVal)
	}
	c.DrawBadge(x+5, y+14, truncate(badge, 9), fb.ColBg, headCol)
	tag := "SYS"
	if dev.IsNew {
		tag = "NEW EXT"
	} else if dev.KernelBound {
		tag = "UU:" + dev.KernelDriver
	}
	c.DrawText(x+70, y+16, truncate(tag, 15), fb.ColAmber, 1)
	c.DrawText(x+5, y+28, truncate(dev.ChipMatch.Primary.Description, 26), fb.ColMuted, 1)

	// Live Register Hex Grid with amber DiffHeat highlight
	c.HLine(x+3, y+38, w-6, fb.ColBorder)
	base := a.i2cRegGridBase()
	c.DrawText(x+5, y+41, fmt.Sprintf("REGS 0x%02X..0x%02X (DIFF)", base, base+31), fb.ColCyan, 1)
	for row := range 4 {
		ry := y + 52 + row*14
		regRow := base + row*8
		c.DrawText(x+4, ry, fmt.Sprintf("%02X", regRow), fb.ColMuted, 1)
		for col := range 8 {
			reg := uint8(regRow + col)
			rx := x + 20 + col*18
			val := a.snap.I2C.Regs[reg]
			fg := fb.ColFg
			if a.snap.I2C.DiffHeat[reg] > 0 {
				c.FillRect(rx-1, ry-1, 15, 10, fb.ColAmber)
				fg = fb.ColBg
			} else if reg == a.snap.I2C.PlotReg {
				c.DrawRect(rx-1, ry-1, 15, 10, fb.ColCyan)
				fg = fb.ColCyan
			}
			c.DrawText(rx, ry, fmt.Sprintf("%02X", val), fg, 1)
		}
	}
	c.DrawText(x+5, y+h-11, fmt.Sprintf("[P] Plot 0x%02X=%02X", a.snap.I2C.PlotReg, a.snap.I2C.Regs[a.snap.I2C.PlotReg]), fb.ColEmerald, 1)
}

func (a *App) i2cRegGridBase() int {
	// Center grid page around PlotReg (e.g. 0xE0 for BME280 0xFA sensor regs)
	return (int(a.snap.I2C.PlotReg) / 32) * 32
}

func (a *App) drawI2CPlot(c *fb.Canvas) {
	i2c := a.snap.I2C
	dev := a.findI2CEntry(i2c.SelectedAddr)
	chipName := fmt.Sprintf("0x%02X I2C DEVICE", i2c.SelectedAddr)
	if dev != nil {
		chipName = fmt.Sprintf("0x%02X %s", dev.Addr, dev.ChipMatch.Primary.Name)
	}
	reg := i2c.PlotReg
	curVal := i2c.Regs[reg]

	drawPanel(c, 4, 18, 312, 22, fb.ColCyan)
	c.DrawText(8, 21, truncate(chipName, 22), fb.ColCyan, 1)
	c.DrawBadge(152, 20, fmt.Sprintf("REG 0x%02X", reg), fb.ColBg, fb.ColEmerald)
	c.DrawText(224, 21, fmt.Sprintf("0x%02X (%3d)", curVal, curVal), fb.ColAmber, 1)
	c.DrawText(8, 31, fmt.Sprintf("CHANGES: %d  HEAT: %d  SAMPLES: %d", i2c.DiffChanges[reg], i2c.DiffHeat[reg], len(i2c.PlotHistory)), fb.ColMuted, 1)

	// Sparkline plot area (x=4..316, y=43..126)
	drawPanel(c, 4, 43, 312, 83, fb.ColBorder)
	c.HLine(32, 64, 278, fb.ColSurfaceAlt)
	c.HLine(32, 85, 278, fb.ColSurfaceAlt)
	c.HLine(32, 106, 278, fb.ColSurfaceAlt)
	lo, hi := minMaxSlice(i2c.PlotHistory, 0, 255)
	c.DrawText(8, 48, fmt.Sprintf("%3.0f", hi), fb.ColMuted, 1)
	c.DrawText(8, 82, fmt.Sprintf("%3.0f", (lo+hi)/2), fb.ColMuted, 1)
	c.DrawText(8, 114, fmt.Sprintf("%3.0f", lo), fb.ColMuted, 1)
	if len(i2c.PlotHistory) >= 2 {
		c.DrawSparkline(32, 48, 278, 72, i2c.PlotHistory, lo-2, hi+2, fb.ColEmerald)
	} else {
		c.DrawTextCentered(170, 80, "Press [5] STEP to sample register", fb.ColMuted, 1)
	}

	c.FillRect(4, 129, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 129, 312, 14, fb.ColBorder)
	c.DrawText(8, 132, strings.TrimSpace("Z/C: Reg +-1 | F/X: Reg +-16 | [P]/6: Radar"), fb.ColFg, 1)

	a.drawNavBarStyled(c,
		[5]string{"SCAN", "STEP", "RADAR", "LRN", "NEXT"},
		[5]uint16{0, fb.ColEmerald, fb.ColCyan, 0, 0},
	)
}
