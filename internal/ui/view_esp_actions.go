package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

// SetESPSubView selects the ESP32-S3 Companion Lab sub-view (0=Chip, 1=Crash/Heap, 2=Power).
func (a *App) SetESPSubView(v int) {
	a.esp.SubView = ((v % espViewCount) + espViewCount) % espViewCount
}

func (a *App) cycleESPSubView() {
	a.SetESPSubView(a.esp.SubView + 1)
}

func (a *App) onESPTabEntered() {
	if a.engine == nil {
		return
	}
	if len(a.snap.UART.Ports) == 0 {
		_, _ = a.engine.RefreshUARTPorts()
	}
}

func (a *App) handleESPKey(ev input.KeyEvent) {
	if ev.Rune == 'v' || ev.Rune == 'V' {
		a.cycleESPSubView()
		return
	}
	switch ev.Action {
	case input.KeyEnter:
		a.nav.ActionOpen = true
		a.nav.ActionCursor = 0
	case input.KeyLeft:
		a.SetESPSubView(a.esp.SubView - 1)
	case input.KeyRight, input.KeySoft5:
		a.cycleESPSubView()
	case input.KeySoft4:
		a.runESPPrimaryAction()
	case input.KeySoft6:
		a.runESPSecondaryAction()
	case input.KeySoft7:
		a.runESPTertiaryAction()
	case input.KeySoft8:
		a.CycleTab(1)
	}
}

func (a *App) runESPPrimaryAction() {
	switch a.esp.SubView {
	case 0:
		a.runESPInspect()
	case 1:
		a.runESPDiagnose()
	case 2:
		a.runESPProfileTick()
	}
}

func (a *App) runESPSecondaryAction() {
	switch a.esp.SubView {
	case 0:
		a.runESPBackup()
	case 1:
		a.runESPResetHeap()
	case 2:
		a.runESPEnrollGolden()
	}
}

func (a *App) runESPTertiaryAction() {
	switch a.esp.SubView {
	case 0:
		a.runESPAuditEFuses()
	case 1:
		a.runESPResetHeap()
	case 2:
		a.runESPClearGolden()
	}
}

func (a *App) runESPInspect() {
	if a.engine == nil {
		return
	}
	snap, err := a.engine.InspectESPPartitions("", true)
	a.RefreshSnapshot()
	if err != nil {
		a.SetToast("ESP probe err: "+err.Error(), fb.ColRed)
		return
	}
	col := gradeColor(snap.Security.Grade)
	a.SetToast(fmt.Sprintf("%s %s SEC:%s", snap.Chip.Family, snap.Chip.Revision, snap.Security.Grade), col)
}

func (a *App) runESPAuditEFuses() {
	if a.engine == nil {
		return
	}
	sec, chip, err := a.engine.AuditESPEFuses("")
	a.RefreshSnapshot()
	if err != nil {
		a.SetToast("eFuse audit err: "+err.Error(), fb.ColRed)
		return
	}
	a.SetToast(fmt.Sprintf("eFuse %s Grade %s", chip.Family, sec.Grade), gradeColor(sec.Grade))
}

func (a *App) runESPBackup() {
	if a.engine == nil {
		return
	}
	dst, sha, err := a.engine.BackupESPFlash("", 0x8000, 0x1000, "")
	a.RefreshSnapshot()
	if err != nil {
		a.SetToast("Backup err: "+err.Error(), fb.ColRed)
		return
	}
	a.SetToast(fmt.Sprintf("Saved %s (%s)", filepath.Base(dst), truncate(sha, 8)), fb.ColCyan)
}

func (a *App) runESPDiagnose() {
	if a.engine == nil {
		return
	}
	snap, err := a.engine.DiagnoseESPCrash("", "")
	a.RefreshSnapshot()
	if err != nil {
		a.SetToast("Diag err: "+err.Error(), fb.ColRed)
		return
	}
	if snap.Crash.HasCrash {
		a.SetToast(fmt.Sprintf("PANIC %s PC=0x%08x", snap.Crash.Exception, snap.Crash.PC), fb.ColRed)
		return
	}
	a.SetToast("ESP UART parsed: RUNNING CLEAN", fb.ColEmerald)
}

func (a *App) runESPResetHeap() {
	if a.engine == nil {
		return
	}
	a.engine.ResetESPHeapWatch()
	a.RefreshSnapshot()
	a.SetToast("Crash & Heap Watch cleared", fb.ColCyan)
}

func (a *App) runESPProfileTick() {
	if a.engine == nil {
		return
	}
	a.engine.TickOnce(time.Now().UTC())
	a.RefreshSnapshot()
	lbl := a.snap.ESP.PowerML.Label
	if lbl == "" {
		lbl = "SAMPLING"
	}
	a.SetToast("ESP Power: "+espPowerPillText(lbl), espPowerStateColor(lbl))
}

func (a *App) runESPEnrollGolden() {
	if a.engine == nil {
		return
	}
	a.esp.EnrollSeq++
	name := fmt.Sprintf("S3_Gold_%d", a.esp.EnrollSeq)
	prof, err := a.engine.EnrollESPGoldenPower(name)
	a.RefreshSnapshot()
	if err != nil {
		a.SetToast("Enroll err: "+err.Error(), fb.ColRed)
		return
	}
	a.SetToast(fmt.Sprintf("Enrolled %s (%.0fmA)", prof.Name, prof.MeanMA), fb.ColEmerald)
}

func (a *App) runESPClearGolden() {
	if a.engine == nil {
		return
	}
	if err := a.engine.ClearESPGoldenPower(); err != nil {
		a.SetToast("Clear err: "+err.Error(), fb.ColRed)
		return
	}
	a.RefreshSnapshot()
	a.SetToast("Golden Power Profiles cleared", fb.ColAmber)
}

func formatNVSRiskStrip(esp busengine.ESPSnapshot) (string, uint16) {
	if esp.NVSRisk.HighRisk && len(esp.NVSRisk.Findings) > 0 {
		f := esp.NVSRisk.Findings[0]
		msg := fmt.Sprintf("NVS RISK: %s/%s %s", f.Namespace, f.Key, safeRedactedLabel(f.RedactedValue))
		if len(esp.NVSRisk.Findings) > 1 {
			msg += fmt.Sprintf(" (+%d)", len(esp.NVSRisk.Findings)-1)
		}
		return msg, fb.ColRed
	}
	if esp.LastErr != "" {
		return "ERR: " + esp.LastErr, fb.ColRed
	}
	if esp.LastBackupFile != "" {
		return fmt.Sprintf("BKUP: %s SHA:%s", filepath.Base(esp.LastBackupFile), truncate(esp.LastBackupSHA, 8)), fb.ColCyan
	}
	return "NVS AUDIT: No plaintext secrets detected", fb.ColEmerald
}

// safeRedactedLabel enforces the strict privacy invariant: never render raw NVS values.
func safeRedactedLabel(v string) string {
	if strings.HasPrefix(v, "[REDACTED") {
		return v
	}
	return "[REDACTED]"
}
