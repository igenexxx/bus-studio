package ui

import (
	"fmt"
	"strings"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busstore"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

var savedCategories = [3]busstore.Category{
	busstore.CategoryCaptures,
	busstore.CategoryDumps,
	busstore.CategoryLogs,
}

func (a *App) reloadSaved() {
	if a.engine == nil || a.engine.Store() == nil {
		a.saved.Items = nil
		return
	}
	cat := savedCategories[a.saved.CatIdx%len(savedCategories)]
	items, err := a.engine.Store().List(cat)
	if err != nil {
		a.saved.Items = nil
		return
	}
	a.saved.Items = items
	if a.saved.Cursor >= len(items) {
		a.saved.Cursor = max(0, len(items)-1)
	}
}

// OpenSavedReplay loads and opens capture index idx in the in-app Replay viewer.
func (a *App) OpenSavedReplay(idx int) bool {
	a.reloadSaved()
	if len(a.saved.Items) == 0 {
		return false
	}
	a.saved.Cursor = max(0, min(idx, len(a.saved.Items)-1))
	return a.openSelectedCapture()
}

func (a *App) openSelectedCapture() bool {
	if a.engine == nil || a.engine.Store() == nil || len(a.saved.Items) == 0 {
		return false
	}
	it := a.saved.Items[a.saved.Cursor%len(a.saved.Items)]
	if it.Category == busstore.CategoryCaptures && strings.HasSuffix(it.Name, busstore.CaptureExt) {
		rec, err := a.engine.Store().LoadCapture(it.Name)
		if err != nil {
			a.SetToast("Load err: "+err.Error(), fb.ColRed)
			return false
		}
		a.saved.ReplayRec = rec
		a.saved.ReplayName = it.Name
		a.saved.ReplayOpen = true
		return true
	}
	a.saved.ReplayRec = busstore.CaptureRecord{
		Name:    it.Name,
		Kind:    string(it.Category),
		Summary: fmt.Sprintf("%s (%d bytes)", it.Name, it.SizeBytes),
	}
	a.saved.ReplayName = it.Name
	a.saved.ReplayOpen = true
	return true
}

func (a *App) handleSavedKey(ev input.KeyEvent) {
	if a.saved.ConfirmDel {
		if ev.Action == input.KeyEnter || ev.Action == input.KeySoft7 {
			a.deleteSelectedSaved()
		}
		a.saved.ConfirmDel = false
		return
	}
	if a.saved.ReplayOpen {
		if ev.Action == input.KeySoft4 || ev.Action == input.KeyEnter || ev.Action == input.KeySpace {
			a.saved.ReplayOpen = false
		} else if ev.Action == input.KeySoft7 {
			a.saved.ConfirmDel = true
		} else if ev.Action == input.KeySoft8 {
			a.SetTab(TabHome)
		}
		return
	}
	switch ev.Action {
	case input.KeyUp:
		if len(a.saved.Items) > 0 {
			a.saved.Cursor = (a.saved.Cursor + len(a.saved.Items) - 1) % len(a.saved.Items)
		}
	case input.KeyDown:
		if len(a.saved.Items) > 0 {
			a.saved.Cursor = (a.saved.Cursor + 1) % len(a.saved.Items)
		}
	case input.KeyEnter, input.KeySoft4, input.KeySpace:
		a.openSelectedCapture()
	case input.KeySoft5, input.KeyLeft, input.KeyRight:
		a.saved.CatIdx = (a.saved.CatIdx + 1) % len(savedCategories)
		a.saved.Cursor = 0
		a.reloadSaved()
	case input.KeySoft6:
		a.runBlackBoxDump()
	case input.KeySoft7, input.KeyDel:
		if len(a.saved.Items) > 0 {
			a.saved.ConfirmDel = true
		}
	case input.KeySoft8:
		a.reloadSaved()
		a.SetToast("Refreshed saved files", fb.ColCyan)
	}
}

func (a *App) deleteSelectedSaved() {
	if a.engine == nil || a.engine.Store() == nil || len(a.saved.Items) == 0 {
		return
	}
	it := a.saved.Items[a.saved.Cursor%len(a.saved.Items)]
	if err := a.engine.Store().Delete(it.Category, it.Name); err != nil {
		a.SetToast("Delete err: "+err.Error(), fb.ColRed)
		return
	}
	a.saved.ReplayOpen = false
	a.reloadSaved()
	a.SetToast("Deleted "+it.Name, fb.ColAmber)
}

func (a *App) drawSaved(c *fb.Canvas) {
	if a.saved.ReplayOpen {
		a.drawSavedReplay(c)
	} else {
		a.drawSavedList(c)
	}
	if a.saved.ConfirmDel {
		drawConfirmBanner(c, "Delete selected file? [Enter/7=YES]")
	}
}

func (a *App) drawSavedList(c *fb.Canvas) {
	cat := savedCategories[a.saved.CatIdx%len(savedCategories)]
	drawPanel(c, 4, 18, 312, 14, fb.ColBorder)
	c.DrawText(8, 21, fmt.Sprintf("SAVED %s (%d files)", strings.ToUpper(string(cat)), len(a.saved.Items)), fb.ColCyan, 1)

	drawPanel(c, 4, 34, 312, 109, fb.ColBorder)
	if len(a.saved.Items) == 0 {
		c.DrawTextCentered(160, 78, "No saved files in "+string(cat)+"/", fb.ColMuted, 1)
		c.DrawTextCentered(160, 92, "Press [6] BB to capture a Black-Box dump", fb.ColAmber, 1)
	} else {
		const maxVis = 7
		start := max(0, a.saved.Cursor-maxVis+1)
		end := min(len(a.saved.Items), start+maxVis)
		y := 37
		for i := start; i < end; i++ {
			it := a.saved.Items[i]
			sel := i == a.saved.Cursor
			if sel {
				c.FillRect(6, y-1, 308, 13, fb.ColNavActive)
				c.DrawRect(6, y-1, 308, 13, fb.ColCyan)
			}
			tag, tagCol := savedBadge(it.Name, it.Category)
			c.FillRect(8, y, 22, 10, tagCol)
			c.DrawTextCentered(19, y+1, tag, fb.ColBg, 1)
			c.DrawText(34, y+1, truncate(it.Name, 34), fb.ColFg, 1)
			c.DrawText(252, y+1, formatSizeBytes(it.SizeBytes), fb.ColMuted, 1)
			y += 14
		}
	}
	a.drawNavBarStyled(c,
		[5]string{"PLAY", "CAT", "BB", "DEL", "REFR"},
		[5]uint16{fb.ColEmerald, fb.ColCyan, fb.ColAmber, fb.ColRed, 0},
	)
}

func (a *App) drawSavedReplay(c *fb.Canvas) {
	rec := a.saved.ReplayRec
	drawPanel(c, 4, 18, 312, 24, fb.ColCyan)
	c.DrawText(8, 21, truncate("REPLAY: "+rec.Name, 36), fb.ColCyan, 1)
	kind := strings.ToUpper(rec.Kind)
	if kind == "" {
		kind = "CAP"
	}
	c.DrawBadge(256, 20, truncate(kind, 8), fb.ColBg, fb.ColAmber)
	c.DrawText(8, 32, truncate(asciiClean(rec.Summary), 50), fb.ColMuted, 1)

	// Replay visualization box (y=44..122)
	drawPanel(c, 4, 44, 312, 78, fb.ColBorder)
	switch {
	case len(rec.PowerSamples) >= 2:
		drawReplayPowerChart(c, 8, 47, 304, 72, rec.PowerSamples)
	case len(rec.Edges) >= 2:
		drawReplayLogicChart(c, 8, 47, 304, 72, rec.Edges)
	default:
		c.DrawText(12, 54, "Scene: "+rec.Scene, fb.ColFg, 1)
		c.DrawText(12, 68, fmt.Sprintf("I2C Entries: %d | Power: %d | Edges: %d", len(rec.I2CEntries), len(rec.PowerSamples), len(rec.Edges)), fb.ColCyan, 1)
		if rec.UARTText != "" {
			c.DrawText(12, 84, truncate("UART: "+asciiClean(rec.UARTText), 48), fb.ColEmerald, 1)
		}
	}

	c.FillRect(4, 125, 312, 18, fb.ColSurfaceAlt)
	c.DrawRect(4, 125, 312, 18, fb.ColBorder)
	c.DrawText(8, 130, fmt.Sprintf("PWR:%d  EDGES:%d  I2C:%d  SCENE:%s", len(rec.PowerSamples), len(rec.Edges), len(rec.I2CEntries), truncate(rec.Scene, 12)), fb.ColFg, 1)

	a.drawNavBarStyled(c,
		[5]string{"BACK", "", "", "DEL", "HOME"},
		[5]uint16{fb.ColCyan, 0, 0, fb.ColRed, 0},
	)
}

func drawReplayPowerChart(c *fb.Canvas, x, y, w, h int, samples []busdrv.PowerSample) {
	volts := make([]float32, len(samples))
	currs := make([]float32, len(samples))
	for i, s := range samples {
		volts[i] = s.BatteryMV
		currs[i] = s.CurrentMA
	}
	vMin, vMax := minMaxSlice(volts, 3200, 4200)
	iMin, iMax := minMaxSlice(currs, 0, 1200)
	c.DrawText(x, y, fmt.Sprintf("V:%.2f-%.2fV", vMin/1000, vMax/1000), fb.ColCyan, 1)
	c.DrawText(x+110, y, fmt.Sprintf("I:%.0f-%.0fmA", iMin, iMax), fb.ColAmber, 1)
	c.DrawText(x+w-78, y, fmt.Sprintf("N=%d TICKS", len(samples)), fb.ColMuted, 1)
	c.DrawDualSparkline(x, y+11, w, h-13, volts, min(vMin, 3300), max(vMax, 4150), fb.ColCyan, currs, min(iMin, 0), max(iMax, 500), fb.ColAmber)
}

func drawReplayLogicChart(c *fb.Canvas, x, y, w, h int, edges []busdrv.LogicEdge) {
	dspEdges := make([]busdsp.EdgeEvent, len(edges))
	for i, e := range edges {
		dspEdges[i] = busdsp.EdgeEvent{TimestampNs: e.TimestampNs, Channel: e.Channel, Level: e.Level}
	}
	startNs := dspEdges[0].TimestampNs
	spanNs := max(dspEdges[len(dspEdges)-1].TimestampNs-startNs, int64(1))
	rowH := max(12, h/4)
	for ch := range 4 {
		ry := y + ch*rowH
		col := logicChanCols[ch]
		c.DrawText(x, ry+3, fmt.Sprintf("CH%d", ch), col, 1)
		var q [128]uint8
		busdsp.QuantizeWaveform(dspEdges, uint8(ch), startNs, spanNs, q[:])
		for i, v := range q {
			if v != 0 {
				q[i] = 1
			}
		}
		c.DrawLogicTrack(x+24, ry+1, w-26, rowH-3, q[:], col)
	}
}

func savedBadge(name string, cat busstore.Category) (string, uint16) {
	switch {
	case strings.HasPrefix(name, busstore.BlackBoxPrefix):
		return "BB", fb.ColAmber
	case strings.HasSuffix(name, busstore.VCDExt):
		return "VCD", fb.ColEmerald
	case strings.HasSuffix(name, busstore.DumpExt):
		return "BIN", fb.ColMagenta
	case cat == busstore.CategoryLogs:
		return "LOG", fb.ColCyan
	default:
		return "CAP", fb.ColCyan
	}
}

func formatSizeBytes(n int64) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%4.1fM", float64(n)/(1024*1024))
	}
	if n >= 1024 {
		return fmt.Sprintf("%4.1fK", float64(n)/1024)
	}
	return fmt.Sprintf("%4dB", n)
}
