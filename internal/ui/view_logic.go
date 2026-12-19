package ui

import (
	"fmt"
	"path/filepath"
	"time"

	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

var logicDurations = [4]time.Duration{
	50 * time.Millisecond,
	100 * time.Millisecond,
	250 * time.Millisecond,
	500 * time.Millisecond,
}

func (a *App) handleLogicKey(ev input.KeyEvent) {
	if ev.Rune == 'e' || ev.Rune == 'E' {
		a.runLogicExportVCD()
		return
	}
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyUp:
		a.logic.SelectedCh = (a.logic.SelectedCh + 3) % 4
	case input.KeyDown:
		a.logic.SelectedCh = (a.logic.SelectedCh + 1) % 4
	case input.KeyLeft:
		a.logic.DurationIdx = (a.logic.DurationIdx + len(logicDurations) - 1) % len(logicDurations)
	case input.KeyRight:
		a.logic.DurationIdx = (a.logic.DurationIdx + 1) % len(logicDurations)
	case input.KeySoft4, input.KeySpace:
		a.runLogicCapture()
	case input.KeySoft5:
		a.logic.SelectedCh = (a.logic.SelectedCh + 1) % 4
	case input.KeySoft6:
		a.logic.DurationIdx = (a.logic.DurationIdx + 1) % len(logicDurations)
	case input.KeySoft7:
		a.runLogicEnroll()
	case input.KeySoft8:
		a.runLogicExportVCD()
	}
}

func (a *App) runLogicCapture() {
	if a.engine == nil {
		return
	}
	dur := logicDurations[a.logic.DurationIdx%len(logicDurations)]
	snap, err := a.engine.CaptureLogic(nil, dur)
	if err != nil {
		a.SetToast("Logic capture err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.logic.SelectedCh = snap.ActiveChannel
	a.SetToast(fmt.Sprintf("Captured %d edges (%dms)", snap.EdgeCount, snap.DurationMs), fb.ColEmerald)
}

func (a *App) runLogicEnroll() {
	if a.engine == nil {
		return
	}
	a.logic.EnrollSeq++
	ch := a.logic.SelectedCh
	name := fmt.Sprintf("sig_ch%d_%02d", ch, a.logic.EnrollSeq)
	fp, err := a.engine.EnrollSignalFingerprint(name, ch)
	if err != nil {
		a.SetToast("Enroll: "+err.Error(), fb.ColAmber)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Enrolled 16D FP: "+fp.Name, fb.ColMagenta)
}

func (a *App) runLogicExportVCD() {
	if a.engine == nil {
		return
	}
	fname := fmt.Sprintf("logic_%s.vcd", time.Now().UTC().Format("150405"))
	dst, err := a.engine.ExportLogicVCD(fname)
	if err != nil {
		a.SetToast("VCD export: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Saved "+filepath.Base(dst), fb.ColEmerald)
}

func (a *App) drawLogic(c *fb.Canvas) {
	a.drawLogicHeader(c)
	a.drawLogicTracks(c)
	a.drawLogicDecodedBar(c)
	a.drawNavBarStyled(c,
		[5]string{"CAPT", "CH", "WIN", "ENRL", "VCD"},
		[5]uint16{fb.ColCyan, 0, 0, fb.ColMagenta, fb.ColEmerald},
	)
}

func (a *App) drawLogicHeader(c *fb.Canvas) {
	l := a.snap.Logic
	ch := a.logic.SelectedCh
	durMs := int(logicDurations[a.logic.DurationIdx%len(logicDurations)].Milliseconds())
	if l.DurationMs > 0 {
		durMs = l.DurationMs
	}
	drawPanel(c, 4, 18, 312, 15, fb.ColBorder)
	c.DrawText(8, 22, fmt.Sprintf("%dms %dE", durMs, l.EdgeCount), fb.ColFg, 1)

	ml := l.SignalML[ch]
	mlTxt, mlCol := "ML: READY", fb.ColMuted
	if ml.Valid {
		mlTxt = fmt.Sprintf("CH%d:%s %.0f%%", ch, truncate(ml.Label, 11), ml.Confidence*100)
		mlCol = logicChanCols[ch]
	}
	c.DrawBadge(76, 20, truncate(mlTxt, 21), fb.ColBg, mlCol)

	if l.MatchedFingerprint != "" {
		fpTxt := fmt.Sprintf("FP:%s %.0f%%", truncate(l.MatchedFingerprint, 7), l.MatchedSim*100)
		c.DrawBadge(214, 20, truncate(fpTxt, 16), fb.ColBg, fb.ColMagenta)
	} else {
		c.DrawText(224, 22, fmt.Sprintf("FPs:%d [E]VCD", len(l.Fingerprints)), fb.ColMuted, 1)
	}
}

func (a *App) drawLogicTracks(c *fb.Canvas) {
	l := a.snap.Logic
	const trackX, trackW = 68, 246
	y := 35
	for ch := range 4 {
		sel := ch == a.logic.SelectedCh
		col := logicChanCols[ch]
		border := fb.ColBorder
		if sel {
			border = col
		}
		drawPanel(c, 4, y, 312, 22, border)
		// Channel label + frequency/duty
		pin := l.Channels[ch]
		c.DrawText(8, y+3, fmt.Sprintf("CH%d G%-2d", ch, pin), col, 1)
		m := l.ChannelMetrics[ch]
		if m.EdgeCount >= 2 {
			c.DrawText(8, y+12, formatFreqShort(m.FreqHz), fb.ColMuted, 1)
		} else {
			c.DrawText(8, y+12, "IDLE", fb.ColMuted, 1)
		}

		// Subtle vertical timing gridlines & trigger marker
		c.FillRect(trackX, y+2, trackW, 18, fb.ColBg)
		for g := 1; g < 6; g++ {
			c.VLine(trackX+(g*trackW)/6, y+2, 18, fb.ColSurfaceAlt)
		}
		// Trigger line at ~12%
		trigX := trackX + 24
		c.VLine(trigX, y+2, 18, fb.ColAmber)
		if ch == 0 {
			c.DrawText(trigX+2, y+3, "T", fb.ColAmber, 1)
		}
		// Waveform bits (0=low, 1=high, 2=multi-edge burst rendered as crisp pulse train)
		var bits [128]uint8
		for i, v := range l.Waveforms[ch] {
			switch v {
			case 1:
				bits[i] = 1
			case 2:
				bits[i] = uint8((i / 2) & 1)
			}
		}
		c.DrawLogicTrack(trackX+2, y+4, trackW-4, 14, bits[:], col)
		y += 23
	}
}

func (a *App) drawLogicDecodedBar(c *fb.Canvas) {
	c.FillRect(4, 129, 312, 14, fb.ColSurfaceAlt)
	c.DrawRect(4, 129, 312, 14, fb.ColBorder)
	toks := a.snap.Logic.DecodedTokens
	if len(toks) == 0 {
		ch := a.logic.SelectedCh
		hint := a.snap.Logic.ChannelMetrics[ch].ProtocolHint
		if hint == "" {
			hint = "Press [4] CAPT to sample 4-CH GPIO edges"
		}
		c.DrawText(8, 132, truncate("DECODE: "+hint, 50), fb.ColMuted, 1)
		return
	}
	x := 6
	for _, tok := range toks {
		tag := tok.Protocol
		tagW := len(tag)*6 + 6
		if x+tagW+42 > 314 {
			break
		}
		col := logicChanCols[tok.Channel%4]
		c.DrawBadge(x, 130, tag, fb.ColBg, col)
		x += tagW
		maxChars := min(18, max(5, (312-x)/6))
		sum := truncate(asciiClean(tok.Summary), maxChars)
		c.DrawText(x, 132, sum, fb.ColFg, 1)
		x += len(sum)*6 + 6
	}
}

func formatFreqShort(hz float64) string {
	switch {
	case hz >= 1000000:
		return fmt.Sprintf("%.1fM", hz/1e6)
	case hz >= 1000:
		return fmt.Sprintf("%.1fk", hz/1e3)
	case hz >= 1:
		return fmt.Sprintf("%.0fHz", hz)
	default:
		return "DC"
	}
}
