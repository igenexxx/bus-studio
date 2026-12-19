package ui

import (
	"bus-studio/internal/fb"
)

// drawESP32S3Diagram renders Page 5/5 of TabWiring: ESP32-S3 strapping pins,
// reserved Octal PSRAM GPIO35-37 warning, Native USB-JTAG (GPIO19/20, 303a:1001),
// and CardputerZero USB-SW DOWN=HOST / UP=ADB hardware switch guide.
func drawESP32S3Diagram(c *fb.Canvas, x, y, w, h int) {
	drawPanel(c, x, y, w, h, fb.ColBorder)

	// Left card: Strapping Pins with amber caution markers
	lx, ly, lw, lh := x+4, y+4, 146, 68
	c.FillRect(lx, ly, lw, lh, fb.ColSurfaceAlt)
	c.DrawRect(lx, ly, lw, lh, fb.ColAmber)
	c.DrawText(lx+5, ly+3, "STRAPPING PINS (!)", fb.ColAmber, 1)

	straps := [4]struct {
		pin  string
		role string
	}{
		{"GPIO0 ", "BOOT (LOW=DL)"},
		{"GPIO3 ", "JTAG SRC SEL"},
		{"GPIO45", "VDD_SPI 3.3V"},
		{"GPIO46", "ROM LOG / EN"},
	}
	for i, s := range straps {
		py := ly + 15 + i*12
		c.FillCircle(lx+8, py+3, 3, fb.ColAmber)
		c.DrawText(lx+14, py, s.pin, fb.ColFg, 1)
		c.DrawText(lx+54, py, s.role, fb.ColAmber, 1)
	}

	// Right top card: Reserved Octal PSRAM warning
	rx, rw := x+154, w-158
	c.FillRect(rx, ly, rw, 32, fb.ColSurfaceAlt)
	c.DrawRect(rx, ly, rw, 32, fb.ColRed)
	c.DrawText(rx+5, ly+3, "OCTAL PSRAM (S3R8)", fb.ColRed, 1)
	c.DrawText(rx+5, ly+13, "GPIO35-37 DO NOT USE!", fb.ColFg, 1)
	c.DrawText(rx+5, ly+22, "OPI Bus: 35/36/37", fb.ColMuted, 1)

	// Right bottom card: Native USB-Serial/JTAG
	uy := ly + 35
	c.FillRect(rx, uy, rw, 33, fb.ColSurfaceAlt)
	c.DrawRect(rx, uy, rw, 33, fb.ColCyan)
	c.DrawText(rx+5, uy+3, "NATIVE USB-JTAG", fb.ColCyan, 1)
	c.DrawText(rx+5, uy+13, "GPIO19 D- / GPIO20 D+", fb.ColFg, 1)
	c.DrawText(rx+5, uy+23, "USB ID: 303a:1001", fb.ColEmerald, 1)

	// Bottom full-width CardputerZero USB-SW physical switch banner
	by := y + 75
	c.FillRect(x+4, by, w-8, 14, fb.ColSurfaceAlt)
	c.DrawRect(x+4, by, w-8, 14, fb.ColEmerald)
	c.DrawTextCentered(x+w/2, by+3, "USB-SW: DOWN=HOST (S3 USB-C) | UP=ADB", fb.ColEmerald, 1)
}

// drawESPMissionWireDiagram renders Step 1/3 physical connection guidance for Missions #7-#9.
func drawESPMissionWireDiagram(c *fb.Canvas, x, y, w, h int, kind MissionKind) {
	drawPanel(c, x, y, w, h, fb.ColBorder)

	// Option A: Native USB-C Host Mode
	c.FillRect(x+6, y+5, w-12, 34, fb.ColSurfaceAlt)
	c.DrawRect(x+6, y+5, w-12, 34, fb.ColCyan)
	c.DrawText(x+10, y+8, "OPTION A: USB-C NATIVE (RECOMMENDED)", fb.ColCyan, 1)
	c.DrawText(x+10, y+19, "1. Flip USB-SW switch DOWN = HOST (Wi-Fi SSH)", fb.ColFg, 1)
	c.DrawText(x+10, y+29, "2. Plug ESP32-S3 USB-C -> /dev/ttyACM0 303a:1001", fb.ColEmerald, 1)

	// Option B: 3.3V TTL UART Crossover (works while USB-SW stays UP for ADB!)
	c.FillRect(x+6, y+43, w-12, 27, fb.ColSurfaceAlt)
	c.DrawRect(x+6, y+43, w-12, 27, fb.ColAmber)
	c.DrawText(x+10, y+46, "OPTION B: WIRES (ADB STAYS UP! [W]=MAP)", fb.ColAmber, 1)
	c.DrawText(x+10, y+57, "EXT P4:GND P12:RX->TX P14:TX->RX (3.3V!)", fb.ColFg, 1)

	// Mission-specific step tip
	tip := "Read-only ROM SLIP sync + eFuse/NVS audit"
	switch kind {
	case MissionESPCrash:
		tip = "Reads 115200bps logs for Guru panic & heap leak"
	case MissionESPPower:
		tip = "Power S3 via 5V/USB so bq27220 profiles current"
	}
	c.DrawText(x+8, y+75, truncate(tip, 49), fb.ColMuted, 1)
}
