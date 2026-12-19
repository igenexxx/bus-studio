package ui

import (
	"bus-studio/internal/fb"
)

func (a *App) drawMissionWireStep(c *fb.Canvas) {
	spec := missionSpecFor(a.mission.Active)
	c.FillRect(4, 18, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 18, 312, 14, fb.ColCyan)
	c.DrawText(8, 21, "STEP 1/3 WIRE: "+truncate(spec.WireTitle, 32), fb.ColCyan, 1)

	switch a.mission.Active {
	case MissionProbeI2C:
		drawGroveDiagram(c, 4, 34, 312, 92, a.snap.Rails.Grove5V, a.snap.Rails.GroveFunc)
	case MissionAutoBaudUART:
		drawUARTDiagram(c, 4, 34, 312, 92)
	case MissionIDSPIFlash:
		drawSOIC8Diagram(c, 4, 34, 312, 92)
	case MissionAnalyzeSignal:
		drawLogicProbeDiagram(c, 4, 34, 312, 92)
	case MissionPowerAudit:
		drawPowerAuditDiagram(c, 4, 34, 312, 92, a.snap.Rails.Grove5V, a.snap.Rails.Ext5V)
	case MissionPWMTester:
		drawLogicProbeDiagram(c, 4, 34, 312, 92)
	case MissionESPChip, MissionESPCrash, MissionESPPower:
		drawESPMissionWireDiagram(c, 4, 34, 312, 92, a.mission.Active)
	}

	c.FillRect(4, 129, 312, 14, fb.ColSurface)
	c.DrawRect(4, 129, 312, 14, fb.ColAmber)
	c.DrawText(8, 132, truncate("SAFE: "+spec.Safety, 50), fb.ColAmber, 1)

	a.drawNavBarStyled(c,
		[5]string{"G5V", "RUN!", "", "", "BACK"},
		[5]uint16{fb.ColAmber, fb.ColEmerald, 0, 0, 0},
	)
}

// drawGroveDiagram renders a crisp color-coded HY2.0-4P Grove socket & dual-mode
// UART (grove_fun=0 default) / I2C1 (grove_fun=1) lead pinout.
func drawGroveDiagram(c *fb.Canvas, x, y, w, h int, grove5V, groveI2C bool) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	// Socket housing on left
	sx, sy := x+12, y+14
	c.FillRect(sx, sy, 58, 66, fb.ColSurfaceAlt)
	c.DrawRect(sx, sy, 58, 66, fb.ColFg)
	c.FillRect(sx-4, sy+18, 4, 30, fb.ColMuted) // key notch
	c.DrawText(sx+6, sy+3, "HY2.0-4P", fb.ColCyan, 1)

	sig3 := "TXD  (G14 UART)  "
	sig4 := "RXD  (G15 UART)  "
	muxTxt, muxCol := "MUX:UART", fb.ColCyan
	if groveI2C {
		sig3 = "SDA  (G02 I2C1)  "
		sig4 = "SCL  (G03 I2C1)  "
		muxTxt, muxCol = "MUX:I2C ", fb.ColAmber
	}
	wires := [4]struct {
		pin  string
		wire string
		sig  string
		col  uint16
	}{
		{"1", "BLK", "GND  (0V COMMON)", fb.ColMuted},
		{"2", "RED", "5V   (GROVE <0.5A)", fb.ColRed},
		{"3", "YLW", sig3, fb.ColAmber},
		{"4", "WHT", sig4, fb.ColFg},
	}
	for i, lw := range wires {
		py := sy + 16 + i*12
		c.FillRect(sx+6, py, 8, 8, lw.col)
		c.DrawRect(sx+6, py, 8, 8, fb.ColFg)
		c.DrawText(sx+18, py+1, lw.pin+":"+lw.wire, lw.col, 1)
		// Colored wire trace to right legend
		c.FillRect(sx+58, py+2, 34, 4, lw.col)
		c.DrawText(sx+96, py+1, lw.sig, lw.col, 1)
	}
	railTxt, railCol := "G5V:OFF", fb.ColAmber
	if grove5V {
		railTxt, railCol = "G5V:ON ", fb.ColEmerald
	}
	c.DrawBadge(x+w-108, y+4, muxTxt, fb.ColBg, muxCol)
	c.DrawBadge(x+w-52, y+4, railTxt, fb.ColBg, railCol)
	c.DrawText(x+12, y+h-10, "Right-side Grove | grove_fun: 0=UART 1=I2C1", fb.ColMuted, 1)
}

// drawUARTDiagram renders a crisp 3-wire 3.3V TTL TX/RX crossover diagram.
func drawUARTDiagram(c *fb.Canvas, x, y, w, h int) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	// Left CardputerZero block
	c.FillRect(x+10, y+12, 82, 56, fb.ColSurfaceAlt)
	c.DrawRect(x+10, y+12, 82, 56, fb.ColCyan)
	c.DrawText(x+14, y+16, "CARDPUTER", fb.ColCyan, 1)
	c.DrawText(x+14, y+28, "TXD GPIO14", fb.ColEmerald, 1)
	c.DrawText(x+14, y+42, "RXD GPIO15", fb.ColAmber, 1)
	c.DrawText(x+14, y+56, "GND (0V)  ", fb.ColMuted, 1)

	// Right Target MCU block
	rx := x + w - 92
	c.FillRect(rx, y+12, 82, 56, fb.ColSurfaceAlt)
	c.DrawRect(rx, y+12, 82, 56, fb.ColMagenta)
	c.DrawText(rx+8, y+16, "TARGET MCU", fb.ColMagenta, 1)
	c.DrawText(rx+10, y+28, "RX (IN)   ", fb.ColEmerald, 1)
	c.DrawText(rx+10, y+42, "TX (OUT)  ", fb.ColAmber, 1)
	c.DrawText(rx+10, y+56, "GND (0V)  ", fb.ColMuted, 1)

	// Crossover arrows
	c.DrawLine(x+92, y+31, rx, y+45, fb.ColEmerald)
	c.DrawLine(x+92, y+45, rx, y+31, fb.ColAmber)
	c.HLine(x+92, y+59, rx-(x+92), fb.ColMuted)
	c.DrawTextCentered(x+w/2, y+14, "CROSS TX <-> RX", fb.ColFg, 1)

	c.FillRect(x+10, y+73, w-20, 14, fb.ColRed)
	c.DrawTextCentered(x+w/2, y+77, "WARNING: 3.3V TTL ONLY! NO 5V / RS232", fb.ColBg, 1)
}

// drawSOIC8Diagram renders an 8-pin SOIC SPI NOR Flash clip pinout with Pin-1 notch.
func drawSOIC8Diagram(c *fb.Canvas, x, y, w, h int) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	cx := x + w/2
	// IC Package body
	c.FillRect(cx-24, y+12, 48, 62, fb.ColSurfaceAlt)
	c.DrawRect(cx-24, y+12, 48, 62, fb.ColFg)
	c.FillCircle(cx-16, y+20, 3, fb.ColRed) // Pin 1 dot
	c.DrawTextCentered(cx, y+34, "SOIC-8", fb.ColCyan, 1)
	c.DrawTextCentered(cx, y+46, "NOR", fb.ColMuted, 1)

	leftPins := [4]struct {
		lbl string
		col uint16
	}{
		{"1:CS1  G7 ", fb.ColRed},
		{"2:MISO G9 ", fb.ColEmerald},
		{"3:WP# 3V3 ", fb.ColMuted},
		{"4:GND  0V ", fb.ColMuted},
	}
	rightPins := [4]struct {
		lbl string
		col uint16
	}{
		{"8:VCC 3.3V", fb.ColAmber},
		{"7:HLD 3.3V", fb.ColMuted},
		{"6:CLK G11 ", fb.ColCyan},
		{"5:MOSI G10", fb.ColMagenta},
	}
	for i := range 4 {
		py := y + 18 + i*14
		c.FillRect(cx-34, py, 10, 4, leftPins[i].col)
		c.DrawText(x+8, py-1, leftPins[i].lbl, leftPins[i].col, 1)
		c.FillRect(cx+24, py, 10, 4, rightPins[i].col)
		c.DrawText(cx+38, py-1, rightPins[i].lbl, rightPins[i].col, 1)
	}
	c.DrawTextCentered(cx, y+h-11, "spidev0.1 READ-ONLY (CMD 0x9F/0x05/0x03)", fb.ColEmerald, 1)
}

// drawLogicProbeDiagram renders the 4-CH color-coded logic/PWM probe hookup guide.
func drawLogicProbeDiagram(c *fb.Canvas, x, y, w, h int) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+8, y+6, "4-CH DIGITAL PROBE & SAFE USER GPIO:", fb.ColCyan, 1)
	probes := [4]struct {
		ch, pin, role string
		col           uint16
	}{
		{"CH0", "GPIO5 ", "Primary Signal / Servo / UART", fb.ColCyan},
		{"CH1", "GPIO16", "Clock / I2C SCL / Second Bus ", fb.ColEmerald},
		{"CH2", "GPIO22", "Trigger / MOSI / Aux Channel ", fb.ColAmber},
		{"CH3", "GPIO23", "CS / Aux Digital Input       ", fb.ColMagenta},
	}
	for i, p := range probes {
		py := y + 20 + i*14
		c.FillCircle(x+14, py+4, 4, p.col)
		c.DrawText(x+24, py+1, p.ch+" "+p.pin, p.col, 1)
		c.DrawText(x+94, py+1, p.role, fb.ColFg, 1)
	}
	c.DrawText(x+8, y+h-12, "Always clip BLK->GND first! 3.3V CMOS max.", fb.ColAmber, 1)
}

func drawPowerAuditDiagram(c *fb.Canvas, x, y, w, h int, g5v, e5v bool) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	c.DrawText(x+10, y+8, "ON-BOARD POWER & ADC SENSING TOPOLOGY:", fb.ColCyan, 1)
	// Battery -> BQ27220 -> 5V Boost -> Grove/Ext
	drawBoxNode(c, x+10, y+26, 66, 26, "LiPo 3.7V", "CELL", fb.ColEmerald)
	c.HLine(x+76, y+39, 14, fb.ColCyan)
	drawBoxNode(c, x+90, y+26, 74, 26, "BQ27220", "0x55 GAUGE", fb.ColCyan)
	c.HLine(x+164, y+39, 14, fb.ColAmber)
	drawBoxNode(c, x+178, y+26, 62, 26, "5V BOOST", "SW RAILS", fb.ColAmber)
	c.HLine(x+240, y+39, 12, fb.ColMagenta)
	drawBoxNode(c, x+252, y+26, 52, 26, "M5IOE1", "4-CH ADC", fb.ColMagenta)

	c.DrawText(x+10, y+62, railOnOff("Grove 5V", g5v)+"   "+railOnOff("Ext 5V", e5v), fb.ColFg, 1)
	c.DrawText(x+10, y+76, "Audits sag, R_int, cycles, thermal & BusPowerAE.", fb.ColMuted, 1)
}

func drawBoxNode(c *fb.Canvas, x, y, w, h int, top, bot string, col uint16) {
	c.FillRect(x, y, w, h, fb.ColSurfaceAlt)
	c.DrawRect(x, y, w, h, col)
	c.DrawTextCentered(x+w/2, y+4, top, col, 1)
	c.DrawTextCentered(x+w/2, y+15, bot, fb.ColMuted, 1)
}
