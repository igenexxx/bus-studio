package ui

import (
	"fmt"
	"time"

	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

type missionSpec struct {
	Kind      MissionKind
	Tag       string
	TagCol    uint16
	Title     string
	Subtitle  string
	WireTitle string
	Safety    string
	DestTab   Tab
}

var missionCatalog = [6]missionSpec{
	MissionProbeI2C: {
		Kind: MissionProbeI2C, Tag: "I2C", TagCol: fb.ColEmerald,
		Title:     "Probe I2C Module (Grove)",
		Subtitle:  "Auto-ID chip via WHO_AM_I & diff new addr",
		WireTitle: "HY2.0-4P GROVE PORT (I2C1)",
		Safety:    "3.3V SDA/SCL logic; toggle Grove 5V if needed",
		DestTab:   TabI2C,
	},
	MissionAutoBaudUART: {
		Kind: MissionAutoBaudUART, Tag: "UART", TagCol: fb.ColCyan,
		Title:     "Auto-Baud UART Hunt",
		Subtitle:  "Sweep 9 rates + BusStreamNet-1D classifier",
		WireTitle: "UART 3.3V TTL CROSSOVER",
		Safety:    "3.3V TTL ONLY! NEVER connect +/-12V RS232",
		DestTab:   TabUART,
	},
	MissionIDSPIFlash: {
		Kind: MissionIDSPIFlash, Tag: "SPI", TagCol: fb.ColMagenta,
		Title:     "ID SPI Flash Chip",
		Subtitle:  "Read-only JEDEC 0x9F + Shannon entropy",
		WireTitle: "SOIC-8 SPI FLASH CLIP (CE1)",
		Safety:    "STRICTLY READ-ONLY; verify Pin 1 dot & 3.3V",
		DestTab:   TabSPI,
	},
	MissionAnalyzeSignal: {
		Kind: MissionAnalyzeSignal, Tag: "LOGC", TagCol: fb.ColAmber,
		Title:     "Analyze Unknown Signal",
		Subtitle:  "4-CH edge capture + BusSignalNet-1D decode",
		WireTitle: "4-CH LOGIC PROBE (GPIO5/16/22/23)",
		Safety:    "Max 3.3V digital input; connect common GND",
		DestTab:   TabLogic,
	},
	MissionPowerAudit: {
		Kind: MissionPowerAudit, Tag: "PWR", TagCol: fb.ColRed,
		Title:     "Power & Battery Audit",
		Subtitle:  "bq27220 grade, R_int, sag & BusPowerAE Z",
		WireTitle: "ON-BOARD BQ27220 & 5V RAIL AUDIT",
		Safety:    "Checks battery health & Grove/Ext 5V load",
		DestTab:   TabPower,
	},
	MissionPWMTester: {
		Kind: MissionPWMTester, Tag: "PWM", TagCol: fb.ColCyan,
		Title:     "PWM / Servo / LED Tester",
		Subtitle:  "Generate safe 50Hz servo or 1kHz LED wave",
		WireTitle: "HARDWARE PWM OUTPUT (CH0)",
		Safety:    "Use external 5V for high-torque RC servos",
		DestTab:   TabPWM,
	},
}

// SetMission selects a mission and stage (used by tests and screenshot generator).
func (a *App) SetMission(kind MissionKind, stage MissionStage) {
	if kind < 0 || kind >= missionCount {
		kind = MissionProbeI2C
	}
	a.mission.Cursor = int(kind)
	a.mission.Active = kind
	a.mission.Stage = stage
}

func (a *App) handleMissionsKey(ev input.KeyEvent) {
	switch a.mission.Stage {
	case StageMenu:
		a.handleMissionMenuKey(ev)
	case StageWire:
		a.handleMissionWireKey(ev)
	case StageRun:
		if ev.Action == input.KeySoft5 || ev.Action == input.KeyEnter {
			a.executeActiveMission()
		} else if ev.Action == input.KeySoft8 {
			a.mission.Stage = StageMenu
		}
	case StageDone:
		a.handleMissionDoneKey(ev)
	}
}

func (a *App) handleMissionMenuKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyUp:
		a.mission.Cursor = (a.mission.Cursor + int(missionCount) - 1) % int(missionCount)
	case input.KeyDown:
		a.mission.Cursor = (a.mission.Cursor + 1) % int(missionCount)
	case input.KeyEnter, input.KeySoft4, input.KeySoft5:
		a.mission.Active = MissionKind(a.mission.Cursor)
		a.mission.Stage = StageWire
	case input.KeySoft6:
		a.SetTab(TabWiring)
	case input.KeySoft8:
		a.SetTab(TabHome)
	}
}

func (a *App) handleMissionWireKey(ev input.KeyEvent) {
	switch ev.Action {
	case input.KeyEnter, input.KeySoft5, input.KeySpace:
		a.mission.Stage = StageRun
		a.mission.Progress = 35
		a.executeActiveMission()
	case input.KeySoft4:
		a.toggleGrove5V()
	case input.KeySoft8:
		a.mission.Stage = StageMenu
	}
}

func (a *App) handleMissionDoneKey(ev input.KeyEvent) {
	spec := missionSpecFor(a.mission.Active)
	switch ev.Action {
	case input.KeyEnter, input.KeySoft5:
		a.openMissionDest(a.mission.Active, spec.DestTab)
	case input.KeySoft6:
		a.runBlackBoxDump()
	case input.KeySoft7:
		a.mission.Stage = StageWire
	case input.KeySoft8:
		a.mission.Stage = StageMenu
	}
}

func (a *App) executeActiveMission() {
	a.mission.Progress = 100
	a.mission.Stage = StageDone
	a.mission.Verdict = busengine.LevelOK
	if a.engine == nil {
		a.mission.Headline = "Engine Offline"
		a.mission.Detail = "No bus engine attached."
		return
	}
	switch a.mission.Active {
	case MissionProbeI2C:
		a.runMissionI2C()
	case MissionAutoBaudUART:
		a.runMissionUART()
	case MissionIDSPIFlash:
		a.runMissionSPI()
	case MissionAnalyzeSignal:
		a.runMissionLogic()
	case MissionPowerAudit:
		a.runMissionPower()
	case MissionPWMTester:
		a.runMissionPWM()
	default:
		a.runESPMission(a.mission.Active)
	}
	a.RefreshSnapshot()
}

func (a *App) runMissionI2C() {
	snap, err := a.engine.ScanI2C(a.snap.I2C.BusNum)
	_ = a.engine.StepI2CDiffWatch()
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "I2C Scan Failed"
		a.mission.Detail = err.Error()
		return
	}
	if snap.NewCount > 0 {
		for _, e := range snap.Entries {
			if e.IsNew {
				a.mission.Headline = fmt.Sprintf("FOUND 0x%02X %s", e.Addr, e.ChipMatch.Primary.Name)
				a.mission.Detail = fmt.Sprintf("Verified=%v ID=0x%02X (%s)", e.Verified, e.WhoAmIVal, e.ChipMatch.Primary.Category)
				a.mission.Subline = "Open I2C tab to inspect live register heat & plot"
				return
			}
		}
	}
	a.mission.Verdict = busengine.LevelWarn
	a.mission.Headline = fmt.Sprintf("%d On-Board Chips Only", snap.KnownCount)
	a.mission.Detail = "No new external I2C chip answered on bus."
	a.mission.Subline = "Check Grove 5V rail & SDA/SCL cable seating."
}

func (a *App) runMissionUART() {
	baud, ml, err := a.engine.AutoBaudHunt()
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "UART Hunt Failed"
		a.mission.Detail = err.Error()
		return
	}
	a.mission.Headline = fmt.Sprintf("LOCKED %d bps", baud)
	a.mission.Detail = fmt.Sprintf("ML: %s (%.0f%%) WrongBaud=%.0f%%", ml.Label, ml.Confidence*100, ml.WrongBaudProb*100)
	a.mission.Subline = "Open UART Console to read logs & send macros."
}

func (a *App) runMissionSPI() {
	snap, err := a.engine.ProbeSPI("", 0)
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "SPI Probe Failed"
		a.mission.Detail = err.Error()
		return
	}
	if !snap.Decoded.Valid {
		a.mission.Verdict = busengine.LevelWarn
		a.mission.Headline = "No SPI Flash Detected"
		a.mission.Detail = fmt.Sprintf("Raw JEDEC: %02X %02X %02X", snap.Jedec.RawID[0], snap.Jedec.RawID[1], snap.Jedec.RawID[2])
		a.mission.Subline = "Check SOIC-8 Pin 1 dot, CS1=GPIO7 & 3.3V."
		return
	}
	a.mission.Headline = fmt.Sprintf("%s %s", snap.Decoded.Manufacturer, snap.Decoded.PartHint)
	a.mission.Detail = fmt.Sprintf("%s | H=%.2f b/B | %s", snap.Decoded.CapacityLabel, snap.Entropy, snap.Firmware.Kind)
	a.mission.Subline = "Open SPI Flash tab to inspect hex & save .bin."
}

func (a *App) runMissionLogic() {
	snap, err := a.engine.CaptureLogic(nil, 100*time.Millisecond)
	if err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "Logic Capture Failed"
		a.mission.Detail = err.Error()
		return
	}
	ch := snap.ActiveChannel
	ml := snap.SignalML[ch]
	m := snap.ChannelMetrics[ch]
	a.mission.Headline = fmt.Sprintf("CH%d: %s (%.0f%%)", ch, ml.Label, ml.Confidence*100)
	a.mission.Detail = fmt.Sprintf("%.1fHz Duty=%.1f%% Edges=%d", m.FreqHz, m.DutyPct, snap.EdgeCount)
	a.mission.Subline = "Open Logic tab to view 4-CH waves & export .vcd."
}

func (a *App) runMissionPower() {
	a.engine.TickOnce(time.Now().UTC())
	s := a.engine.Snapshot().Power
	if s.PowerAE.IsAnomaly || s.Health.Grade == "D" || s.Health.Grade == "F" {
		a.mission.Verdict = busengine.LevelAlert
	}
	a.mission.Headline = fmt.Sprintf("GRADE %s | %.2fV %.0fmA", s.Health.Grade, s.Sample.BatteryMV/1000.0, s.Sample.CurrentMA)
	a.mission.Detail = fmt.Sprintf("BusPowerAE Z=%.2f | Rint=%.0fmO Sag=%.0fmV", s.PowerAE.AnomalyZ, s.Health.InternalResistanceMOhm, s.Health.SagMV)
	a.mission.Subline = s.Health.Summary
}

func (a *App) runMissionPWM() {
	if err := a.engine.ApplyPWMPreset(a.io.PWMCh, "servo_mid"); err != nil {
		a.mission.Verdict = busengine.LevelAlert
		a.mission.Headline = "PWM Setup Failed"
		a.mission.Detail = err.Error()
		return
	}
	a.mission.Headline = fmt.Sprintf("CH%d ARMED: 50Hz 7.5%%", a.io.PWMCh)
	a.mission.Detail = "Servo Center (1.50ms pulse) active on pwmchip0."
	a.mission.Subline = "Open PWM Gen tab to sweep duty or disarm."
}

func (a *App) drawMissions(c *fb.Canvas) {
	switch a.mission.Stage {
	case StageMenu:
		a.drawMissionMenu(c)
	case StageWire:
		a.drawMissionWireStep(c)
	case StageRun:
		a.drawMissionRunStep(c)
	case StageDone:
		a.drawMissionDoneStep(c)
	}
}

func (a *App) drawMissionMenu(c *fb.Canvas) {
	a.drawMissionMenuWindow(c)
}

func (a *App) drawMissionRunStep(c *fb.Canvas) {
	spec := missionSpecFor(a.mission.Active)
	drawPanel(c, 8, 24, 304, 112, fb.ColCyan)
	c.DrawText(16, 32, "STEP 2/3: RUNNING HARDWARE SCAN", fb.ColCyan, 1)
	c.DrawText(16, 48, spec.Title, fb.ColFg, 1)
	c.DrawBarGauge(16, 70, 288, 14, float32(a.mission.Progress)/100.0, fb.ColEmerald, fb.ColBg, fb.ColCyan)
	c.DrawText(16, 94, "Acquiring bus telemetry & running INT8 ML...", fb.ColMuted, 1)
	a.drawNavBar(c, [5]string{"", "NOW", "", "", "BACK"})
}

func (a *App) drawMissionDoneStep(c *fb.Canvas) {
	spec := missionSpecFor(a.mission.Active)
	col := levelColor(a.mission.Verdict)
	drawPanel(c, 6, 20, 308, 122, col)
	c.FillRect(7, 21, 306, 15, fb.ColSurfaceAlt)
	c.DrawText(12, 25, "STEP 3/3 RESULT: "+spec.Tag, col, 1)
	c.DrawBadge(256, 23, a.mission.Verdict, fb.ColBg, col)
	c.DrawText(12, 44, truncate(a.mission.Headline, 48), col, 1)
	c.DrawText(12, 62, truncate(asciiClean(a.mission.Detail), 48), fb.ColFg, 1)
	c.HLine(12, 82, 296, fb.ColBorder)
	c.DrawText(12, 90, "NEXT STEP:", fb.ColCyan, 1)
	c.DrawText(12, 102, truncate(asciiClean(a.mission.Subline), 48), fb.ColMuted, 1)
	c.DrawText(12, 124, "[5] Open "+spec.DestTab.Title()+"  [6] Save Capture", fb.ColAmber, 1)
	a.drawNavBarStyled(c,
		[5]string{"", "OPEN", "SAVE", "AGAIN", "LIST"},
		[5]uint16{0, fb.ColEmerald, fb.ColCyan, 0, 0},
	)
}
