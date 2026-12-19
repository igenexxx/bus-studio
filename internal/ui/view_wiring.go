package ui

import (
	"fmt"

	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

const (
	wiringPageCount    = 8
	wiringPageESPExt   = 0
	wiringPageESPGrove = 1
	wiringPageI2C      = 2
	wiringPageSPI      = 3
	wiringPageLogic    = 4
	wiringPageExt14Map = 5
	wiringPageGroveRef = 6
	wiringPageS3Strap  = 7
)

// SetWiringPage switches the visual pinout reference sheet page (0..7).
func (a *App) SetWiringPage(p int) {
	a.wiring.Page = ((p % wiringPageCount) + wiringPageCount) % wiringPageCount
}

// OpenWiringForTab jumps straight to TabWiring on the case diagram matching tab.
func (a *App) OpenWiringForTab(tab Tab) {
	page := wiringPageESPExt
	switch tab {
	case TabESP:
		page = wiringPageESPExt
	case TabUART:
		page = wiringPageESPGrove
	case TabI2C:
		page = wiringPageI2C
	case TabSPI:
		page = wiringPageSPI
	case TabLogic, TabGPIO, TabPWM:
		page = wiringPageLogic
	}
	a.SetTab(TabWiring)
	a.SetWiringPage(page)
}

func (a *App) handleWiringKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyLeft, input.KeySoft4:
		a.SetWiringPage(a.wiring.Page - 1)
	case input.KeyRight, input.KeySoft5, input.KeySpace:
		a.SetWiringPage(a.wiring.Page + 1)
	case input.KeySoft6:
		a.toggleGroveMuxFromWiring()
	case input.KeySoft7:
		if a.isEXTWiringPage() {
			a.toggleExt5V()
		} else {
			a.toggleGrove5VFromWiring()
		}
	case input.KeySoft8:
		a.SetTab(TabHome)
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	}
}

func (a *App) toggleGroveMuxFromWiring() {
	if a.engine == nil {
		return
	}
	next := !a.snap.Rails.GroveFunc
	if err := a.engine.SetRail("grove_fun", next); err != nil {
		a.SetToast("MUX ERR: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	if next {
		a.SetToast("Grove MUX -> I2C1 (G2/G3)", fb.ColAmber)
	} else {
		a.SetToast("Grove MUX -> UART (G14/G15)", fb.ColEmerald)
	}
}

func (a *App) toggleGrove5VFromWiring() {
	if a.engine == nil {
		return
	}
	next := !a.snap.Rails.Grove5V
	if err := a.engine.SetRail("grove_5v_out", next); err != nil {
		a.SetToast("G5V ERR: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(railOnOff("Grove 5V", next), fb.ColEmerald)
}

var wiringTitles = [wiringPageCount]string{
	"1/8 PLUG WIRES: ESP32/S3 UART (EXT 14P)",
	"2/8 PLUG WIRES: ESP32/UART (GROVE RIGHT)",
	"3/8 PLUG WIRES: I2C SENSOR (GROVE / EXT)",
	"4/8 PLUG WIRES: SPI NOR FLASH (EXT 14P)",
	"5/8 PLUG WIRES: 4-CH LOGIC PROBE (EXT)",
	"6/8 OFFICIAL CARDPUTERZERO EXT 2.54-14P",
	"7/8 GROVE HY2.0-4P DUAL-MODE (UART/I2C)",
	"8/8 ESP32-S3 STRAPPING, PSRAM & USB-SW",
}

func (a *App) drawWiring(c *fb.Canvas) {
	pg := a.wiring.Page % wiringPageCount
	c.FillRect(4, 18, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 18, 312, 14, fb.ColCyan)
	c.DrawText(8, 21, wiringTitles[pg], fb.ColCyan, 1)

	safety := fmt.Sprintf("Page %d/%d | Z/C: Switch | All I/O 3.3V CMOS", pg+1, wiringPageCount)
	switch {
	case pg < len(cardputerWiringCases):
		spec := cardputerWiringCases[pg]
		drawCardputerWiringCase(c, 4, 34, 312, 92, spec, a.snap.Rails)
		safety = spec.safety
	case pg == wiringPageExt14Map:
		drawOfficial14PinHeaderDiagram(c, 4, 34, 312, 92)
		safety = "Top 2x7 Header | P1/P3 default G26/G23 (HAT_SW=0)"
	case pg == wiringPageGroveRef:
		drawGroveDiagram(c, 4, 34, 312, 92, a.snap.Rails.Grove5V, a.snap.Rails.GroveFunc)
		safety = "[6] Switch MUX: LOW=UART(G14/15) HIGH=I2C(G2/3)"
	default:
		drawESP32S3Diagram(c, 4, 34, 312, 92)
		safety = "USB-SW DOWN=HOST (ESP USB-C) | UP=ADB (Use EXT/GRV)"
	}

	c.FillRect(4, 129, 312, 14, fb.ColSurface)
	c.DrawRect(4, 129, 312, 14, fb.ColAmber)
	c.DrawText(8, 132, truncate(safety, 50), fb.ColAmber, 1)

	muxBtn := "I2C"
	if a.snap.Rails.GroveFunc {
		muxBtn = "UART"
	}
	pwrLbl, pwrCol := "GR5VO", fb.ColMuted
	if a.isEXTWiringPage() {
		pwrLbl = "P6-5V"
		if a.snap.Rails.Ext5V {
			pwrCol = fb.ColCyan
		}
	} else if a.snap.Rails.Grove5V {
		pwrCol = fb.ColEmerald
	}
	a.drawNavBarStyled(c,
		[5]string{"PREV", "NEXT", muxBtn, pwrLbl, "HOME"},
		[5]uint16{0, fb.ColCyan, fb.ColAmber, pwrCol, 0},
	)
}

func (a *App) isEXTWiringPage() bool {
	pg := a.wiring.Page % wiringPageCount
	return pg == wiringPageESPExt || pg == wiringPageSPI || pg == wiringPageLogic || pg == wiringPageExt14Map
}
