package ui

import (
	"testing"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busstore"
	"bus-studio/internal/input"
)

func TestHomeAndMissionsViews(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneGroveBME280)
	app := h.app

	// Home softkeys & navigation.
	app.SetTab(TabHome)
	app.Render()
	for _, k := range []input.KeyAction{
		input.KeyRight, input.KeyLeft, input.KeySoft4, input.KeySoft5,
		input.KeySoft6, input.KeySoft7, input.KeySoft8,
	} {
		app.SetTab(TabHome)
		app.HandleKey(input.KeyEvent{Action: k})
		app.Render()
	}

	// Run all 9 guided 3-step missions end-to-end across scenes.
	scenes := [missionCount]busdrv.SimScene{
		MissionProbeI2C:      busdrv.SceneGroveBME280,
		MissionAutoBaudUART:  busdrv.SceneUARTESPBoot,
		MissionIDSPIFlash:    busdrv.SceneSPIWinbond,
		MissionAnalyzeSignal: busdrv.SceneLogicServoPWM,
		MissionPowerAudit:    busdrv.ScenePowerBrownout,
		MissionPWMTester:     busdrv.SceneBenchIdle,
		MissionESPChip:       busdrv.SceneESP32S3NVSAudit,
		MissionESPCrash:      busdrv.SceneESP32S3CrashLeak,
		MissionESPPower:      busdrv.SceneESP32S3PSRAMBootloop,
	}
	for m := range missionCount {
		h.eng.SetScene(scenes[m])
		h.pump(5)
		app.SetTab(TabMissions)
		app.SetMission(m, StageMenu)
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeyDown})
		app.HandleKey(input.KeyEvent{Action: input.KeyUp})
		app.HandleKey(input.KeyEvent{Action: input.KeyEnter}) // StageWire
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // toggle Grove 5V
		app.HandleKey(input.KeyEvent{Action: input.KeyEnter}) // StageRun -> StageDone
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // save capture
		app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // again -> StageWire
		app.HandleKey(input.KeyEvent{Action: input.KeyBack})  // StageMenu
	}

	// Also exercise empty/warn mission paths (no new I2C, blank SPI, StageRun direct render).
	h.eng.SetScene(busdrv.SceneBenchIdle)
	app.SetTab(TabMissions)
	app.SetMission(MissionProbeI2C, StageRun)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5})
	app.SetMission(MissionIDSPIFlash, StageWire)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // jump to TabWiring
}

func TestI2CUARTAndLogicViews(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneGroveBME280)
	app := h.app

	// I2C Radar & Plotter.
	app.SetTab(TabI2C)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // SCAN
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // STEP
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyRight})
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // NEXT chip
	app.HandleKey(input.KeyEvent{Rune: 'p'})              // Plot mode ON
	app.i2c.AutoWatch = true
	for range 5 {
		app.onFrameTick()
	}
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // Reg +1
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})  // Reg +16
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // LEARN
	app.HandleKey(input.KeyEvent{Action: input.KeyBack})  // exit Plot mode
	if app.i2c.PlotMode {
		t.Fatal("Back should exit I2C PlotMode")
	}

	// UART Console (ESP boot, WrongBaud, HEX+ASCII, Macros, Baud cycle).
	h.eng.SetScene(busdrv.SceneUARTESPBoot)
	app.SetTab(TabUART)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // OPEN
	app.HandleKey(input.KeyEvent{Rune: 'a'})              // Auto-Baud Hunt
	h.pump(8)
	app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // next macro
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})  // prev macro
	app.HandleKey(input.KeyEvent{Rune: 'm'})              // send macro
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})    // scroll up
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})  // scroll down
	app.Render()
	app.HandleKey(input.KeyEvent{Rune: 'X'}) // HEX mode
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // back to ASCII
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // cycle baud
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // CLOSE
	h.eng.SetScene(busdrv.SceneUARTWrongBaud)
	_ = h.eng.OpenUART("/dev/ttyS0", 9600)
	h.pump(5)
	app.Render()

	// Logic 4-CH Analyzer (capture, channel, window, enroll 16D FP, export .vcd).
	h.eng.SetScene(busdrv.SceneLogicServoPWM)
	app.SetTab(TabLogic)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // CAPT
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // ENRL
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // CAPT again for match
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // CH+
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})    // CH-
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})  // CH+
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})  // WIN-
	app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // WIN+
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // WIN cycle
	app.HandleKey(input.KeyEvent{Rune: 'e'})              // Export .vcd
	app.Render()
}

func TestPowerSPIGPIOPWMViews(t *testing.T) {
	h := newTestHarness(t, busdrv.ScenePowerBrownout)
	app := h.app
	h.pump(20)

	// Power Scope & 4-CH ADC Voltmeter.
	app.SetTab(TabPower)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // GRV5
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // EXT5
	app.HandleKey(input.KeyEvent{Rune: 'v'})              // ADC mode
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyBack}) // back to Scope
	if app.power.ADCMode {
		t.Fatal("Back should exit ADC mode")
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // Black-Box dump
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // NEXT tab

	// SPI Flash (Winbond + blank).
	h.eng.SetScene(busdrv.SceneSPIWinbond)
	app.SetTab(TabSPI)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // PRBE
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // DUMP
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // SPD
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // PG+
	app.HandleKey(input.KeyEvent{Action: input.KeyRight})
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})
	app.Render()
	h.eng.SetScene(busdrv.SceneBenchIdle)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // blank bus
	app.Render()

	// GPIO Matrix: protected pin refused vs safe user pin toggled.
	app.SetTab(TabGPIO)
	app.io.GPIOCursor = 8                                 // GPIO8 LCD_CS (protected!)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // TOGL -> refused
	if app.nav.ToastText == "" {
		t.Fatal("expected protected pin refusal toast")
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // jump to safe user pin
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // TOGL safe pin -> succeeds
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // READ
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // PAGE 2
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})
	app.HandleKey(input.KeyEvent{Action: input.KeyRight})
	app.Render()

	// PWM Generator.
	app.SetTab(TabPWM)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // ARM
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // CH+
	app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // preset+
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})  // preset-
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // apply preset
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})    // duty+
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})  // duty-
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // duty+10
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // freq cycle
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // disarm
}

func TestWiringSavedAIAndSettingsViews(t *testing.T) {
	h := newTestHarness(t, busdrv.ScenePowerBrownout)
	app := h.app
	h.pump(16)

	// Wiring Reference: all 4 pages.
	app.SetTab(TabWiring)
	for p := range wiringPageCount {
		app.SetWiringPage(p)
		app.Render()
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8})

	// Saved & In-App Replay: power capture, logic-only capture, binary dump, delete.
	app.SetTab(TabSaved)
	app.Render() // empty list
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // save BlackBox (power)
	_, _ = h.eng.Store().SaveCapture(busstore.CaptureRecord{
		Name:    "logic_replay.busjson",
		Kind:    "logic",
		Scene:   "servo",
		Summary: "4-CH logic test replay",
		Edges: []busdrv.LogicEdge{
			{TimestampNs: 0, Channel: 0, Level: 1},
			{TimestampNs: 1_500_000, Channel: 0, Level: 0},
			{TimestampNs: 20_000_000, Channel: 0, Level: 1},
		},
	})
	_, _ = h.eng.Store().SaveCapture(busstore.CaptureRecord{
		Name:     "uart_only.busjson",
		Kind:     "uart",
		Scene:    "esp",
		Summary:  "UART log replay",
		UARTText: "ESP-IDF ready OK",
	})
	_, _ = h.eng.Store().SaveBinary(busstore.CategoryDumps, "flash.bin", []byte{0xEF, 0x40, 0x17})
	_, _ = h.eng.Store().SaveBinary(busstore.CategoryLogs, "session.log", []byte("ok\n"))

	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // REFR
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})
	for idx := range 3 {
		if !app.OpenSavedReplay(idx) {
			t.Fatalf("OpenSavedReplay(%d) failed", idx)
		}
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeyBack}) // close replay
	}
	// Cycle to dumps and logs categories and open non-busjson replay.
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // dumps
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyEnter}) // open flash.bin replay
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // confirm delete
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyEnter}) // delete flash.bin
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // logs
	app.Render()

	// AI Advisor with active alerts across buses.
	_, _ = h.eng.ScanI2C(1)
	_, _ = h.eng.CaptureLogic(nil, 50*time.Millisecond)
	_, _, _ = h.eng.AutoBaudHunt()
	app.SetTab(TabAI)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // MODL
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // ACT on hint
	app.SetTab(TabAI)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // SCAN
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // BB

	// Settings: mutate every row (Expert, I2C bus, Baud, AutoRailOff, BlackBox, MCP ON/OFF, SimScene) & Reset.
	app.SetTab(TabSettings)
	for row := range app.settingsRowCount() {
		app.set.Cursor = row
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeySoft4})
		if row == 5 { // MCP Server toggle back OFF too
			app.HandleKey(input.KeyEvent{Action: input.KeySoft4})
		}
	}
	app.HandleKey(input.KeyEvent{Action: input.KeyDown})
	app.HandleKey(input.KeyEvent{Action: input.KeyUp})
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // RSET defaults
	if app.Snapshot().Settings.MCPEnabled {
		t.Fatal("MCPEnabled must be false after reset to safe defaults")
	}
}
