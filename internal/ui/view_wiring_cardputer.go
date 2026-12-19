package ui

import (
	"fmt"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/fb"
)

// wireHighlight highlights one physical hole on CardputerZero's EXT 2.54-14P header
// (pin 1..14) or right-side HY2.0-4P Grove port (grove 1..4).
type wireHighlight struct {
	extPin   int // 1..14 (0 = unused)
	grovePin int // 1..4  (0 = unused)
	col      uint16
	label    string // e.g. "P12 RXD -> ESP TX"
}

// wiringCaseSpec defines one interactive "Where to plug wires on CardputerZero" page.
type wiringCaseSpec struct {
	title     string
	portBadge string
	badgeCol  uint16
	wires     []wireHighlight
	note      string
	safety    string
}

var cardputerWiringCases = [...]wiringCaseSpec{
	{
		title:     "1/8 ESP32/S3 UART (EXT 14-PIN)",
		portBadge: "EXT 14P",
		badgeCol:  fb.ColCyan,
		wires: []wireHighlight{
			{extPin: 4, col: fb.ColMuted, label: "P4  GND -> ESP GND"},
			{extPin: 12, col: fb.ColEmerald, label: "P12 G14 TX->ESP RX"},
			{extPin: 14, col: fb.ColCyan, label: "P14 G15 RX->ESP TX"},
			{extPin: 6, col: fb.ColRed, label: "P6 5VOUT->opt VIN"},
		},
		note:   "ADB stays UP! Hold BOOT+RST",
		safety: "3.3V TTL ONLY! Leave P6 off if ESP has USB",
	},
	{
		title:     "2/8 ESP32/UART VIA GROVE (RIGHT)",
		portBadge: "GRV:UART",
		badgeCol:  fb.ColEmerald,
		wires: []wireHighlight{
			{grovePin: 1, col: fb.ColMuted, label: "1 BLK GND -> ESP GND"},
			{grovePin: 3, col: fb.ColAmber, label: "3 YLW TXD -> ESP RX"},
			{grovePin: 4, col: fb.ColFg, label: "4 WHT RXD -> ESP TX"},
			{grovePin: 2, col: fb.ColRed, label: "2 RED 5V  -> opt VIN"},
		},
		note:   "Set grove_fun=0 (UART) [6]",
		safety: "Grove Pin3=G14 TX, Pin4=G15 RX when MUX=UART",
	},
	{
		title:     "3/8 I2C SENSOR (GROVE OR EXT 14P)",
		portBadge: "GRV/EXT",
		badgeCol:  fb.ColAmber,
		wires: []wireHighlight{
			{extPin: 4, grovePin: 1, col: fb.ColMuted, label: "P4/G1  GND -> GND"},
			{extPin: 6, grovePin: 2, col: fb.ColRed, label: "P6/G2  5VO -> VCC"},
			{extPin: 8, grovePin: 3, col: fb.ColAmber, label: "P8/G3  SDA -> SDA"},
			{extPin: 10, grovePin: 4, col: fb.ColFg, label: "P10/G4 SCL -> SCL"},
		},
		note:   "Set grove_fun=1 (I2C) [6]",
		safety: "3.3V I2C pull-ups on board | Max 500mA on 5V",
	},
	{
		title:     "4/8 SPI NOR FLASH CLIP (EXT 14P)",
		portBadge: "SPI0 CS1",
		badgeCol:  fb.ColMagenta,
		wires: []wireHighlight{
			{extPin: 4, col: fb.ColMuted, label: "P4  GND -> SOIC P4"},
			{extPin: 7, col: fb.ColCyan, label: "P7  CLK -> SOIC P6"},
			{extPin: 9, col: fb.ColMagenta, label: "P9 MOSI -> SOIC P5"},
			{extPin: 11, col: fb.ColEmerald, label: "P11 MISO-> SOIC P2"},
			{extPin: 13, col: fb.ColRed, label: "P13 CS1 -> SOIC P1"},
		},
		note:   "SOIC P8/3/7 -> ext 3.3V!",
		safety: "NO 5V ON 3.3V FLASH! spidev0.1 READ-ONLY",
	},
	{
		title:     "5/8 4-CH LOGIC PROBE (EXT 14-PIN)",
		portBadge: "LOGIC4",
		badgeCol:  fb.ColCyan,
		wires: []wireHighlight{
			{extPin: 4, col: fb.ColMuted, label: "P4  GND -> Target GND"},
			{extPin: 1, col: fb.ColCyan, label: "P1  G26 -> Probe A"},
			{extPin: 3, col: fb.ColEmerald, label: "P3  G23 -> Probe B"},
			{extPin: 5, col: fb.ColAmber, label: "P5  G22 -> Probe C"},
			{extPin: 12, col: fb.ColMagenta, label: "P12 G15 -> RX Sniff"},
		},
		note:   "Clip P4 GND first! 3.3V max",
		safety: "P1/P3 need ext_usb_gpio_fun=0 (default GPIO)",
	},
}

// drawCardputerWiringCase renders a miniature top-down CardputerZero silhouette on
// the left with glowing pin holes showing exactly where to insert jumper wires, and
// a color-coded wire checklist on the right.
func drawCardputerWiringCase(c *fb.Canvas, x, y, w, h int, spec wiringCaseSpec, rails busdrv.RailState) {
	drawPanel(c, x, y, w, h, fb.ColBorder)

	// Collect active EXT (1..14) and Grove (1..4) highlight colors.
	var extCol [15]uint16
	var grvCol [5]uint16
	for _, wh := range spec.wires {
		if wh.extPin >= 1 && wh.extPin <= 14 {
			extCol[wh.extPin] = wh.col
		}
		if wh.grovePin >= 1 && wh.grovePin <= 4 {
			grvCol[wh.grovePin] = wh.col
		}
	}

	drawCardputerBoardSilhouette(c, x+4, y+3, &extCol, &grvCol)
	drawWiringChecklist(c, x+142, y+3, w-146, h-6, spec, rails)
}

func drawCardputerBoardSilhouette(c *fb.Canvas, bx, by int, extCol *[15]uint16, grvCol *[5]uint16) {
	// Top EXT 2.54-14P female header (2 rows x 7 pins, horizontal across top edge).
	// Verified against physical CardputerZero silkscreen:
	//   Top/far row (back side, away from LCD): EVEN pins 2..14 (5VIN, G, 5VOUT, G2 SDA, G3 SCL, G14 TX, G15 RX)
	//   Bottom/near row (front side, near LCD): ODD  pins 1..13 (G26/D+, G23/D-, G22, G11 CLK, G10 MO, G9 MI, G7 CS1)
	hx, hy, hw, hh := bx+8, by+1, 108, 26
	c.FillRect(hx, hy, hw, hh, fb.ColSurfaceAlt)
	c.DrawRect(hx, hy, hw, hh, fb.ColCyan)
	c.DrawText(bx+1, hy+3, "2", fb.ColRed, 1)
	c.DrawText(bx+1, hy+16, "1", fb.ColAmber, 1)

	for i := range 7 {
		px := hx + 11 + i*14
		oddPin := 1 + i*2
		evenPin := 2 + i*2
		drawHeaderHole(c, px, hy+7, evenPin, extCol[evenPin], false)
		drawHeaderHole(c, px, hy+19, oddPin, extCol[oddPin], oddPin == 1)
	}
	c.DrawText(hx+hw+2, hy+3, "14", fb.ColCyan, 1)
	c.DrawText(hx+hw+2, hy+16, "13", fb.ColMuted, 1)

	// Miniature CardputerZero body (LCD + 46-key keyboard) for unmistakable orientation.
	bodyX, bodyY, bodyW, bodyH := bx+8, by+30, 108, 54
	c.FillRect(bodyX, bodyY, bodyW, bodyH, fb.ColBg)
	c.DrawRect(bodyX, bodyY, bodyW, bodyH, fb.ColMuted)
	// Mini LCD
	c.FillRect(bodyX+8, bodyY+4, 92, 20, fb.ColSurfaceAlt)
	c.DrawRect(bodyX+8, bodyY+4, 92, 20, fb.ColBorder)
	c.DrawTextCentered(bodyX+bodyW/2, bodyY+10, "CARDPUTER LCD", fb.ColCyan, 1)
	// Mini keyboard rows
	for row := range 3 {
		for col := range 9 {
			kx := bodyX + 8 + col*10
			ky := bodyY + 28 + row*8
			c.FillRect(kx, ky, 8, 5, fb.ColSurfaceAlt)
		}
	}
	c.DrawText(bx, bodyY+6, "U", fb.ColMuted, 1)
	c.DrawText(bx, bodyY+15, "S", fb.ColMuted, 1)
	c.DrawText(bx, bodyY+24, "B", fb.ColMuted, 1)

	// Right-edge HY2.0-4P Grove socket (vertical, 4 pins top->bottom: 1 BLK, 2 RED, 3 YLW, 4 WHT).
	gx, gy := bodyX+bodyW+2, bodyY+6
	c.FillRect(gx, gy, 15, 42, fb.ColSurfaceAlt)
	c.DrawRect(gx, gy, 15, 42, fb.ColEmerald)
	for i := range 4 {
		py := gy + 6 + i*10
		pNum := i + 1
		if col := grvCol[pNum]; col != 0 {
			c.FillCircle(gx+7, py, 3, col)
			c.SetPixel(gx+7, py, fb.ColFg)
		} else {
			c.DrawCircle(gx+7, py, 2, fb.ColBorder)
		}
	}
	c.DrawText(gx+2, gy-8, "GRV", fb.ColEmerald, 1)
}

func drawHeaderHole(c *fb.Canvas, cx, cy, pin int, activeCol uint16, isPin1 bool) {
	if activeCol != 0 {
		c.FillCircle(cx, cy, 4, activeCol)
		c.SetPixel(cx, cy, fb.ColFg)
		if isPin1 {
			c.DrawRect(cx-4, cy-4, 9, 9, fb.ColFg)
		}
		return
	}
	if isPin1 {
		c.DrawRect(cx-3, cy-3, 7, 7, fb.ColMuted)
	} else {
		c.DrawCircle(cx, cy, 2, fb.ColBorder)
	}
}

func drawWiringChecklist(c *fb.Canvas, x, y, w, h int, spec wiringCaseSpec, rails busdrv.RailState) {
	c.FillRect(x, y, w, h, fb.ColSurfaceAlt)
	c.DrawRect(x, y, w, h, fb.ColBorder)

	// Top status badges: port + live Grove mux/5V indicator.
	c.DrawBadge(x+3, y+3, spec.portBadge, fb.ColBg, spec.badgeCol)
	muxTxt, muxCol := "MUX:UART", fb.ColEmerald
	if rails.GroveFunc {
		muxTxt, muxCol = "MUX:I2C ", fb.ColAmber
	}
	c.DrawText(x+w-50, y+5, muxTxt, muxCol, 1)

	// Wire table rows.
	rowY := y + 17
	step := 11
	if len(spec.wires) >= 5 {
		step = 10
	}
	for i, wh := range spec.wires {
		ry := rowY + i*step
		c.FillCircle(x+7, ry+3, 3, wh.col)
		c.DrawText(x+14, ry, truncate(wh.label, 25), wh.col, 1)
	}

	// Bottom tip + live 5V status.
	c.HLine(x+2, y+h-15, w-4, fb.ColBorder)
	c.DrawText(x+4, y+h-12, truncate(spec.note, 27), fb.ColFg, 1)
}

// drawOfficial14PinHeaderDiagram renders the official verified CardputerZero EXT 2.54-14P
// 2x7 pinout table (source: docs.m5stack.com / cardputer.cc).
func drawOfficial14PinHeaderDiagram(c *fb.Canvas, x, y, w, h int) {
	drawPanel(c, x, y, w, h, fb.ColBorder)
	type pinCell struct {
		num int
		lbl string
		col uint16
	}
	leftRow := [7]pinCell{
		{1, "G26 HAT0", fb.ColCyan},
		{3, "G23 HAT1", fb.ColEmerald},
		{5, "G22 GPIO", fb.ColAmber},
		{7, "G11 SCLK", fb.ColMagenta},
		{9, "G10 MOSI", fb.ColMagenta},
		{11, "G09 MISO", fb.ColMagenta},
		{13, "G07 CS1 ", fb.ColRed},
	}
	rightRow := [7]pinCell{
		{2, "5VIN  IN", fb.ColRed},
		{4, "GND   0V", fb.ColMuted},
		{6, "5VOUT SW", fb.ColRed},
		{8, "G02  SDA", fb.ColAmber},
		{10, "G03  SCL", fb.ColAmber},
		{12, "G14  TXD", fb.ColEmerald},
		{14, "G15  RXD", fb.ColCyan},
	}
	cx := x + w/2
	c.FillRect(cx-16, y+5, 32, 82, fb.ColSurfaceAlt)
	c.DrawRect(cx-16, y+5, 32, 82, fb.ColBorder)

	for i := range 7 {
		py := y + 8 + i*11
		lp, rp := leftRow[i], rightRow[i]
		c.DrawText(x+12, py, fmt.Sprintf("%2d %s", lp.num, lp.lbl), lp.col, 1)
		c.FillCircle(cx-7, py+3, 3, lp.col)
		c.FillCircle(cx+7, py+3, 3, rp.col)
		c.DrawText(cx+22, py, fmt.Sprintf("%2d %s", rp.num, rp.lbl), rp.col, 1)
	}
}
