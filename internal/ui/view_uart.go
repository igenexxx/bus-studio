package ui

import (
	"fmt"
	"strings"

	"bus-studio/internal/config"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

type uartMacro struct {
	Label string
	Data  []byte
}

var uartMacros = [5]uartMacro{
	{Label: "CR+LF", Data: []byte("\r\n")},
	{Label: "AT", Data: []byte("AT\r\n")},
	{Label: "help", Data: []byte("help\r\n")},
	{Label: "CtrlC", Data: []byte{0x03}},
	{Label: "ver", Data: []byte("ver\r\n")},
}

// SetUARTHexMode switches the UART console between ASCII lines and HEX+ASCII view.
func (a *App) SetUARTHexMode(on bool) {
	a.uart.HexMode = on
}

func (a *App) handleUARTKey(ev input.KeyEvent) {
	switch ev.Rune {
	case 'a', 'A':
		a.runUARTAutoBaud()
		return
	case 'm', 'M':
		a.runUARTMacro()
		return
	case 'X':
		a.uart.HexMode = !a.uart.HexMode
		return
	}
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyLeft:
		a.uart.MacroIdx = (a.uart.MacroIdx + len(uartMacros) - 1) % len(uartMacros)
	case input.KeyRight:
		a.uart.MacroIdx = (a.uart.MacroIdx + 1) % len(uartMacros)
	case input.KeyUp:
		a.uart.Scroll = min(a.uart.Scroll+1, max(0, len(a.snap.UART.Lines)-8))
	case input.KeyDown:
		a.uart.Scroll = max(0, a.uart.Scroll-1)
	case input.KeySoft4:
		a.toggleUARTOpen()
	case input.KeySoft5:
		a.runUARTAutoBaud()
	case input.KeySoft6:
		a.uart.HexMode = !a.uart.HexMode
	case input.KeySoft7:
		a.runUARTMacro()
	case input.KeySoft8:
		a.cycleUARTBaud()
	}
}

func (a *App) toggleUARTOpen() {
	if a.engine == nil {
		return
	}
	if a.snap.UART.Open {
		_ = a.engine.CloseUART()
		a.RefreshSnapshot()
		a.SetToast("UART closed", fb.ColMuted)
		return
	}
	if err := a.engine.OpenUART(a.snap.UART.Port, a.snap.UART.Baud); err != nil {
		a.SetToast("UART open err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(fmt.Sprintf("Opened %s @ %d", a.snap.UART.Port, a.snap.UART.Baud), fb.ColEmerald)
}

func (a *App) runUARTAutoBaud() {
	if a.engine == nil {
		return
	}
	baud, ml, err := a.engine.AutoBaudHunt()
	if err != nil {
		a.SetToast("Auto-Baud err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast(fmt.Sprintf("Locked %d bps (%s)", baud, ml.Label), fb.ColEmerald)
}

func (a *App) runUARTMacro() {
	if a.engine == nil {
		return
	}
	if !a.snap.UART.Open {
		_ = a.engine.OpenUART(a.snap.UART.Port, a.snap.UART.Baud)
	}
	m := uartMacros[a.uart.MacroIdx%len(uartMacros)]
	if _, err := a.engine.SendUART(m.Data); err != nil {
		a.SetToast("TX err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Sent macro: "+m.Label, fb.ColCyan)
}

func (a *App) cycleUARTBaud() {
	if a.engine == nil {
		return
	}
	rates := config.StandardBaudRates
	idx := 0
	for i, r := range rates {
		if r == a.snap.UART.Baud {
			idx = (i + 1) % len(rates)
			break
		}
	}
	next := rates[idx]
	_ = a.engine.OpenUART(a.snap.UART.Port, next)
	a.RefreshSnapshot()
	a.SetToast(fmt.Sprintf("UART baud: %d", next), fb.ColCyan)
}

func (a *App) drawUART(c *fb.Canvas) {
	a.drawUARTHeader(c)
	if a.uart.HexMode {
		a.drawUARTHexBody(c)
	} else {
		a.drawUARTTextBody(c)
	}
	a.drawUARTMacroBar(c)

	openLbl, openCol := "OPEN", fb.ColEmerald
	if a.snap.UART.Open {
		openLbl, openCol = "CLOS", fb.ColAmber
	}
	hexLbl := "HEX"
	if a.uart.HexMode {
		hexLbl = "ASC"
	}
	a.drawNavBarStyled(c,
		[5]string{openLbl, "AUTO", hexLbl, "SEND", "BAUD"},
		[5]uint16{openCol, fb.ColCyan, 0, fb.ColMagenta, 0},
	)
}

func (a *App) drawUARTHeader(c *fb.Canvas) {
	u := a.snap.UART
	drawPanel(c, 4, 18, 312, 18, fb.ColBorder)
	c.DrawPinDot(11, 24, 3, u.Open, fb.ColEmerald, fb.ColRed)
	portShort := strings.TrimPrefix(u.Port, "/dev/")
	if portShort == "" {
		portShort = "ttyS0"
	}
	c.DrawText(18, 21, fmt.Sprintf("%s %d", truncate(portShort, 7), u.Baud), fb.ColFg, 1)

	// BusStreamNet-1D ML Badge
	mlTxt, mlCol := "ML: IDLE", fb.ColMuted
	if u.StreamML.Valid {
		if u.StreamML.WrongBaudProb >= 0.65 || strings.Contains(strings.ToLower(u.StreamML.Label), "wrong") {
			pct := max(u.StreamML.WrongBaudProb, u.StreamML.Confidence) * 100
			mlTxt = fmt.Sprintf("WRONG BAUD %.0f%%", pct)
			mlCol = fb.ColRed
		} else {
			mlTxt = fmt.Sprintf("%s %.0f%%", truncate(u.StreamML.Label, 12), u.StreamML.Confidence*100)
			mlCol = fb.ColEmerald
		}
	}
	c.DrawBadge(118, 20, truncate(mlTxt, 19), fb.ColBg, mlCol)

	// RX/TX B/s activity bar on right
	rate := u.RxBytesPerSec + u.TxBytesPerSec
	c.DrawBarGauge(244, 21, 68, 6, min(rate/2000.0, 1.0), fb.ColCyan, fb.ColBg, fb.ColBorder)
	c.DrawText(244, 28, fmt.Sprintf("R:%dB T:%d", u.TotalRxBytes, u.TotalTxBytes), fb.ColMuted, 1)
}

func (a *App) drawUARTTextBody(c *fb.Canvas) {
	drawPanel(c, 4, 38, 312, 88, fb.ColBorder)
	lines := a.snap.UART.Lines
	if len(lines) == 0 {
		c.DrawTextCentered(160, 74, "No UART traffic yet. [4] OPEN or [A] AUTO-BAUD", fb.ColMuted, 1)
		return
	}
	const maxRows = 9
	end := max(0, len(lines)-a.uart.Scroll)
	start := max(0, end-maxRows)
	y := 41
	for _, ln := range lines[start:end] {
		col := uartLineColor(ln.Dir, ln.Text)
		prefix := ">"
		if ln.Dir == "TX" {
			prefix = "<"
		}
		rowTxt := fmt.Sprintf("%s %s", prefix, asciiClean(ln.Text))
		c.DrawText(8, y, truncate(rowTxt, 50), col, 1)
		y += 9
	}
}

func uartLineColor(dir, text string) uint16 {
	if dir == "TX" {
		return fb.ColCyan
	}
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "err") || strings.Contains(low, "fail") || strings.Contains(low, "panic"):
		return fb.ColRed
	case strings.Contains(low, "boot") || strings.Contains(low, "ready") || strings.Contains(low, "ok"):
		return fb.ColEmerald
	case strings.Contains(low, "warn") || strings.Contains(low, "gps") || strings.Contains(low, "$gp"):
		return fb.ColAmber
	default:
		return fb.ColFg
	}
}

func (a *App) drawUARTHexBody(c *fb.Canvas) {
	drawPanel(c, 4, 38, 312, 88, fb.ColCyan)
	raw := a.snap.UART.RawTail
	if len(raw) == 0 {
		c.DrawTextCentered(160, 74, "HEX BUFFER EMPTY - PRESS [5] AUTO OR [4] OPEN", fb.ColMuted, 1)
		return
	}
	start := max(0, len(raw)-64)
	view := raw[start:]
	y := 41
	for off := 0; off < len(view) && y < 120; off += 8 {
		end := min(off+8, len(view))
		var hx, asc strings.Builder
		for i := off; i < end; i++ {
			fmt.Fprintf(&hx, "%02X ", view[i])
			if view[i] >= 0x20 && view[i] <= 0x7E {
				asc.WriteByte(view[i])
			} else {
				asc.WriteByte('.')
			}
		}
		line := fmt.Sprintf("%03X: %-24s |%s", start+off, hx.String(), asc.String())
		c.DrawText(8, y, truncate(line, 50), fb.ColFg, 1)
		y += 10
	}
}

func (a *App) drawUARTMacroBar(c *fb.Canvas) {
	c.FillRect(4, 129, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 129, 312, 14, fb.ColBorder)
	c.DrawText(8, 132, "MACROS:", fb.ColMuted, 1)
	x := 54
	for i, m := range uartMacros {
		w := len(m.Label)*6 + 6
		sel := i == a.uart.MacroIdx%len(uartMacros)
		if sel {
			c.FillRect(x, 130, w, 12, fb.ColCyan)
			c.DrawText(x+3, 132, m.Label, fb.ColBg, 1)
		} else {
			c.DrawRect(x, 130, w, 12, fb.ColBorder)
			c.DrawText(x+3, 132, m.Label, fb.ColFg, 1)
		}
		x += w + 4
	}
}
