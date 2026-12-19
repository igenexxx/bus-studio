package ui

import (
	"fmt"
	"time"

	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
)

const missionVisibleRows = 6

var espMissionSpecs = [3]missionSpec{
	{
		Kind:      MissionESPChip,
		Tag:       "ESP3",
		TagCol:    fb.ColCyan,
		Title:     "ESP32-S3 Chip & Security X-Ray",
		Subtitle:  "ROM SLIP ID, eFuse SEC grade & redacted NVS",
		WireTitle: "ESP32-S3 USB-SW HOST OR 3.3V UART",
		Safety:    "Read-only eFuse/flash; USB-SW DOWN=HOST",
		DestTab:   TabESP,
	},
	{
		Kind:      MissionESPCrash,
		Tag:       "CRSH",
		TagCol:    fb.ColRed,
		Title:     "ESP32-S3 Crash & Leak Doctor",
		Subtitle:  "Xtensa Guru triage, heap slope & D26 ML fix",
		WireTitle: "ESP32-S3 115200bps CONSOLE (USB/UART)",
		Safety:    "Connect common GND; 3.3V TTL only on ttyS0",
		DestTab:   TabESP,
	},
	{
		Kind:      MissionESPPower,
		Tag:       "EPWR",
		TagCol:    fb.ColAmber,
		Title:     "ESP32-S3 Power & Sleep Profiler",
		Subtitle:  "D27 PowerProfileNet + Golden regression check",
		WireTitle: "ESP32-S3 LIVE CURRENT & SLEEP TRACE",
		Safety:    "Power S3 from CardputerZero to sample mA",
		DestTab:   TabESP,
	},
}

func missionSpecFor(kind MissionKind) missionSpec {
	if kind >= 0 && int(kind) < len(missionCatalog) {
		return missionCatalog[kind]
	}
	idx := int(kind) - len(missionCatalog)
	if idx >= 0 && idx < len(espMissionSpecs) {
		return espMissionSpecs[idx]
	}
	return missionCatalog[0]
}

func (a *App) openMissionDest(kind MissionKind, dest Tab) {
	switch kind {
	case MissionESPChip:
		a.SetESPSubView(0)
	case MissionESPCrash:
		a.SetESPSubView(1)
	case MissionESPPower:
		a.SetESPSubView(2)
	}
	a.SetTab(dest)
}

func (a *App) drawMissionMenuWindow(c *fb.Canvas) {
	total := int(missionCount)
	hdr := fmt.Sprintf("SELECT GUIDED 3-STEP MISSION (%d/%d):", a.mission.Cursor+1, total)
	c.DrawText(6, 19, hdr, fb.ColMuted, 1)

	start := 0
	if a.mission.Cursor >= missionVisibleRows {
		start = a.mission.Cursor - missionVisibleRows + 1
	}
	if start+missionVisibleRows > total {
		start = max(0, total-missionVisibleRows)
	}

	y := 30
	for i := start; i < min(total, start+missionVisibleRows); i++ {
		m := missionSpecFor(MissionKind(i))
		sel := i == a.mission.Cursor
		bg, border := fb.ColSurface, fb.ColBorder
		if sel {
			bg, border = fb.ColNavActive, fb.ColCyan
		}
		c.FillRect(4, y, 307, 18, bg)
		c.DrawRect(4, y, 307, 18, border)
		c.FillRect(6, y+2, 28, 14, m.TagCol)
		c.DrawTextCentered(20, y+6, m.Tag, fb.ColBg, 1)
		c.DrawText(38, y+2, truncate(m.Title, 43), fb.ColFg, 1)
		c.DrawText(38, y+10, truncate(m.Subtitle, 43), fb.ColMuted, 1)
		y += 19
	}

	// Crisp right-edge scrollbar track (x=313..315, y=30..143)
	trackH := missionVisibleRows*19 - 1
	c.FillRect(313, 30, 3, trackH, fb.ColSurfaceAlt)
	thumbH := max(14, (trackH*missionVisibleRows)/total)
	maxOff := max(1, total-missionVisibleRows)
	thumbY := 30 + ((trackH - thumbH) * start / maxOff)
	c.FillRect(313, thumbY, 3, thumbH, fb.ColCyan)

	a.drawNavBarStyled(c,
		[5]string{"WIRE", "START", "REFS", "", "HOME"},
		[5]uint16{fb.ColCyan, fb.ColEmerald, 0, 0, 0},
	)
}

func (a *App) runESPMission(kind MissionKind) {
	switch kind {
	case MissionESPChip:
		a.runMissionESPChip()
	case MissionESPCrash:
		a.runMissionESPCrash()
	case MissionESPPower:
		a.runMissionESPPower()
	}
}

func (a *App) runMissionESPChip() {
	snap, err := a.engine.InspectESPPartitions("", true)
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "ESP32-S3 Probe Failed"
		a.mission.Detail = err.Error()
		a.mission.Subline = "Flip USB-SW DOWN=HOST or wire 3.3V UART ttyS0."
		return
	}
	if snap.Security.Grade == "D" || snap.Security.Grade == "F" || snap.NVSRisk.HighRisk {
		a.mission.Verdict = busengine.LevelAlert
	}
	a.mission.Headline = fmt.Sprintf("%s %s | SEC:%s", snap.Chip.Family, snap.Chip.Revision, snap.Security.Grade)
	a.mission.Detail = fmt.Sprintf("%dM/%dM %s | %d parts | NVS risks:%d",
		snap.Chip.FlashSizeMB, snap.Chip.PSRAMSizeMB, snap.Chip.PSRAMMode,
		len(snap.Partitions), len(snap.NVSRisk.Findings))
	a.mission.Subline = "Open ESP32-S3 tab to inspect partitions & NVS audit."
}

func (a *App) runMissionESPCrash() {
	snap, err := a.engine.DiagnoseESPCrash("", "")
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "ESP Crash Diag Failed"
		a.mission.Detail = err.Error()
		a.mission.Subline = "Verify 115200bps USB-JTAG or ttyS0 TX/RX wiring."
		return
	}
	if snap.Crash.HasCrash || snap.Heap.LeakSlopeKBMin <= -0.5 {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = fmt.Sprintf("%s (%.0f%%)", truncate(snap.CrashML.Label, 28), snap.CrashML.Confidence*100)
		a.mission.Detail = snap.Prescription
		a.mission.Subline = "Open ESP32-S3 Crash Doctor for live heap & backtrace."
		return
	}
	a.mission.Headline = "ESP32-S3 RUNNING CLEAN"
	a.mission.Detail = fmt.Sprintf("Free Heap: %.0fKB | 0 Panics detected", float32(snap.Heap.FreeHeapB)/1024.0)
	a.mission.Subline = "Open ESP32-S3 Crash Doctor to watch live heap slope."
}

func (a *App) runMissionESPPower() {
	a.engine.TickOnce(time.Now().UTC())
	snap := a.engine.Snapshot().ESP
	pwr := a.engine.Snapshot().Power
	if isESPPowerAlert(snap.PowerML.Label) || snap.PowerML.Label == "Runaway_NoSleep_Bug" {
		a.mission.Verdict = busengine.LevelAlert
	}
	a.mission.Headline = fmt.Sprintf("%s (%.0f%%)", espPowerPillText(snap.PowerML.Label), snap.PowerML.Confidence*100)
	a.mission.Detail = fmt.Sprintf("Live: %.0fmA %.2fV | Golden:%d",
		pwr.Sample.CurrentMA, pwr.Sample.BatteryMV/1000.0, len(snap.GoldenProfiles))
	a.mission.Subline = "Open ESP32-S3 Power Profiler to enroll Golden trace."
}
