package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

var spiSpeeds = [4]int{500_000, 1_000_000, 4_000_000, 8_000_000}

func (a *App) handleSPIKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyLeft:
		a.spi.DumpOff = max(0, a.spi.DumpOff-48)
	case input.KeyRight:
		maxOff := max(0, len(a.snap.SPI.SampleBytes)-48)
		a.spi.DumpOff = min(maxOff, a.spi.DumpOff+48)
	case input.KeySoft4, input.KeyR:
		a.runSPIProbe()
	case input.KeySoft5:
		a.runSPIDump()
	case input.KeySoft6:
		a.spi.SpeedIdx = (a.spi.SpeedIdx + 1) % len(spiSpeeds)
		a.runSPIProbe()
	case input.KeySoft7:
		maxOff := max(0, len(a.snap.SPI.SampleBytes)-48)
		if a.spi.DumpOff+48 > maxOff {
			a.spi.DumpOff = 0
		} else {
			a.spi.DumpOff += 48
		}
	case input.KeySoft8:
		a.CycleTab(1)
	}
}

func (a *App) runSPIProbe() {
	if a.engine == nil {
		return
	}
	spd := spiSpeeds[a.spi.SpeedIdx%len(spiSpeeds)]
	snap, err := a.engine.ProbeSPI(a.snap.SPI.Dev, spd)
	if err != nil {
		a.SetToast("SPI probe err: "+err.Error(), fb.ColRed)
		return
	}
	a.spi.DumpOff = 0
	a.RefreshSnapshot()
	if snap.Decoded.Valid {
		a.SetToast(fmt.Sprintf("%s %s (%s)", snap.Decoded.Manufacturer, snap.Decoded.PartHint, snap.Decoded.CapacityLabel), fb.ColEmerald)
	} else {
		a.SetToast("No SPI Flash answered (check clip)", fb.ColAmber)
	}
}

func (a *App) runSPIDump() {
	if a.engine == nil {
		return
	}
	spd := spiSpeeds[a.spi.SpeedIdx%len(spiSpeeds)]
	fname := fmt.Sprintf("spi_dump_%s.bin", time.Now().UTC().Format("150405"))
	dst, err := a.engine.DumpSPIFlash(a.snap.SPI.Dev, spd, 4096, fname)
	if err != nil {
		a.SetToast("SPI dump err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Dumped 4KiB -> "+filepath.Base(dst), fb.ColEmerald)
}

func (a *App) drawSPI(c *fb.Canvas) {
	a.drawSPIJedecCard(c)
	a.drawSPIEntropyStrip(c)
	a.drawSPIHexDump(c)
	a.drawNavBarStyled(c,
		[5]string{"PRBE", "DUMP", "SPD", "PG+", "NEXT"},
		[5]uint16{fb.ColCyan, fb.ColEmerald, 0, 0, 0},
	)
}

func (a *App) drawSPIJedecCard(c *fb.Canvas) {
	sp := a.snap.SPI
	dec := sp.Decoded
	border := fb.ColBorder
	if dec.Valid {
		border = fb.ColEmerald
	}
	drawPanel(c, 4, 18, 312, 38, border)

	title := "NO SPI FLASH DETECTED"
	titleCol := fb.ColAmber
	if dec.Valid {
		title = fmt.Sprintf("%s %s", dec.Manufacturer, dec.PartHint)
		titleCol = fb.ColCyan
	}
	c.DrawText(8, 21, truncate(title, 28), titleCol, 1)
	c.DrawBadge(220, 20, "READ-ONLY SAFE", fb.ColBg, fb.ColEmerald)

	raw := sp.Jedec.RawID
	capLbl := dec.CapacityLabel
	if capLbl == "" {
		capLbl = "Unknown"
	}
	spdMHz := float32(sp.SpeedHz) / 1e6
	if spdMHz <= 0 {
		spdMHz = 1.0
	}
	c.DrawText(8, 33, fmt.Sprintf("JEDEC:%02X %02X %02X  %s  %.1fMHz", raw[0], raw[1], raw[2], truncate(capLbl, 14), spdMHz), fb.ColFg, 1)

	// Status Register 0x05 flags
	st := sp.Status
	c.DrawText(8, 44, fmt.Sprintf("SR1:0x%02X", st.Raw), fb.ColMuted, 1)
	drawFlagPill(c, 64, 43, "BUSY", st.Busy, fb.ColRed)
	drawFlagPill(c, 102, 43, "WEL", st.WriteEnabled, fb.ColAmber)
	drawFlagPill(c, 134, 43, "WP", st.WriteProtected, fb.ColMagenta)
	c.DrawText(164, 44, truncate(st.Summary, 24), fb.ColMuted, 1)
}

func drawFlagPill(c *fb.Canvas, x, y int, lbl string, active bool, activeCol uint16) {
	w := len(lbl)*6 + 4
	if active {
		c.FillRect(x, y, w, 10, activeCol)
		c.DrawText(x+2, y+1, lbl, fb.ColBg, 1)
	} else {
		c.FillRect(x, y, w, 10, fb.ColSurfaceAlt)
		c.DrawRect(x, y, w, 10, fb.ColBorder)
		c.DrawText(x+2, y+1, lbl, fb.ColMuted, 1)
	}
}

func (a *App) drawSPIEntropyStrip(c *fb.Canvas) {
	sp := a.snap.SPI
	drawPanel(c, 4, 58, 312, 24, fb.ColBorder)
	ent := sp.Entropy
	entCol := fb.ColCyan
	if ent >= 7.2 {
		entCol = fb.ColMagenta
	} else if ent >= 4.5 {
		entCol = fb.ColEmerald
	}
	c.DrawText(8, 61, fmt.Sprintf("ENTROPY %.2f/8 b/B", ent), entCol, 1)
	c.DrawBarGauge(8, 71, 140, 8, ent/8.0, entCol, fb.ColBg, fb.ColBorder)

	// BusStreamNet-1D Firmware Archetype Badge
	ml := sp.StreamML
	arch := sp.Firmware.Kind
	if arch == "" {
		arch = "UNSCANNED"
	}
	if ml.Valid {
		arch = fmt.Sprintf("%s %.0f%%", truncate(ml.Label, 13), ml.Confidence*100)
	}
	c.DrawText(156, 61, "STREAM-ML ARCHETYPE:", fb.ColMuted, 1)
	c.DrawBadge(156, 70, truncate(arch, 24), fb.ColBg, fb.ColCyan)
}

func (a *App) drawSPIHexDump(c *fb.Canvas) {
	drawPanel(c, 4, 84, 312, 59, fb.ColBorder)
	data := a.snap.SPI.SampleBytes
	if len(data) == 0 {
		c.DrawTextCentered(160, 110, "Press [4] PRBE to read JEDEC 0x9F + 4KiB header", fb.ColMuted, 1)
		return
	}
	off := min(a.spi.DumpOff, max(0, len(data)-1))
	y := 87
	for row := range 6 {
		pos := off + row*8
		if pos >= len(data) {
			break
		}
		end := min(pos+8, len(data))
		var hx, asc strings.Builder
		for i := pos; i < end; i++ {
			fmt.Fprintf(&hx, "%02X ", data[i])
			if data[i] >= 0x20 && data[i] <= 0x7E {
				asc.WriteByte(data[i])
			} else {
				asc.WriteByte('.')
			}
		}
		line := fmt.Sprintf("%04X: %-24s |%s", pos, hx.String(), asc.String())
		c.DrawText(8, y, truncate(line, 50), fb.ColFg, 1)
		y += 9
	}
}
