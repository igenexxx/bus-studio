package ui

import (
	"testing"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/input"
)

func TestContextAwareHelpAllScreensAndBounds(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneGroveBME280)
	app := h.app

	setExpert := func(on bool) {
		s := h.eng.Snapshot().Settings
		s.ExpertMode = on
		if err := h.eng.UpdateSettings(s); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}
		app.RefreshSnapshot()
	}

	setupCases := []struct {
		name      string
		setup     func()
		wantTitle string
	}{
		{"home simple", func() { setExpert(false); app.SetTab(TabHome) }, "HOME DASHBOARD"},
		{"home expert", func() { setExpert(true); app.SetTab(TabHome) }, "HOME DASHBOARD (EXPERT)"},
		{"missions menu", func() { app.SetTab(TabMissions); app.SetMission(MissionProbeI2C, StageMenu) }, "GUIDED MISSIONS"},
		{"missions wire", func() { app.SetTab(TabMissions); app.SetMission(MissionProbeI2C, StageWire) }, "MISSIONS (1/3 WIRE)"},
		{"missions run", func() { app.SetTab(TabMissions); app.SetMission(MissionProbeI2C, StageRun) }, "MISSIONS (2/3 RUN)"},
		{"missions done", func() { app.SetTab(TabMissions); app.SetMission(MissionProbeI2C, StageDone) }, "MISSIONS (3/3 RESULT)"},
		{"i2c radar", func() { app.SetTab(TabI2C); app.SetI2CPlotMode(false) }, "I2C RADAR"},
		{"i2c plot", func() { app.SetTab(TabI2C); app.SetI2CPlotMode(true) }, "I2C REGISTER PLOT"},
		{"uart ascii", func() { app.SetTab(TabUART); app.SetUARTHexMode(false) }, "UART CONSOLE"},
		{"uart hex", func() { app.SetTab(TabUART); app.SetUARTHexMode(true) }, "UART CONSOLE (HEX)"},
		{"logic", func() { app.SetTab(TabLogic) }, "LOGIC 4-CH"},
		{"power scope", func() { app.SetTab(TabPower); app.SetPowerADCMode(false) }, "POWER SCOPE"},
		{"power adc", func() { app.SetTab(TabPower); app.SetPowerADCMode(true) }, "4-CH ADC VOLTMETER"},
		{"esp chip", func() { app.SetTab(TabESP); app.SetESPSubView(0) }, "ESP32-S3 (CHIP & AUDIT)"},
		{"esp crash", func() { app.SetTab(TabESP); app.SetESPSubView(1) }, "ESP32-S3 (CRASH & HEAP)"},
		{"esp power", func() { app.SetTab(TabESP); app.SetESPSubView(2) }, "ESP32-S3 (POWER & SLEEP)"},
		{"settings simple", func() { setExpert(false); app.SetTab(TabSettings) }, "SETTINGS (SIMPLE)"},
		{"settings expert", func() { setExpert(true); app.SetTab(TabSettings) }, "SETTINGS (EXPERT)"},
		{"spi", func() { setExpert(true); app.SetTab(TabSPI) }, "SPI FLASH (READ-ONLY)"},
		{"gpio", func() { app.SetTab(TabGPIO) }, "GPIO MATRIX"},
		{"pwm", func() { app.SetTab(TabPWM) }, "PWM GENERATOR"},
		{"wiring", func() { app.SetTab(TabWiring) }, "WIRING REFERENCE"},
		{"saved list", func() { app.SetTab(TabSaved); app.saved.ReplayOpen = false }, "SAVED CAPTURES"},
		{"saved replay", func() { app.SetTab(TabSaved); app.saved.ReplayOpen = true }, "SAVED REPLAY VIEWER"},
		{"ai advisor", func() { app.SetTab(TabAI) }, "AI HARDWARE ADVISOR"},
		{"out of bounds tab fallback", func() { app.nav.Tab = Tab(99) }, "HOME DASHBOARD (EXPERT)"},
	}

	for _, tc := range setupCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup()
			sh := app.ActiveScreenHelp()
			if sh.ScreenTitle != tc.wantTitle {
				t.Fatalf("ScreenTitle = %q, want %q", sh.ScreenTitle, tc.wantTitle)
			}
			if sh.Summary[0] == "" {
				t.Fatalf("Summary[0] must not be empty")
			}
			if len(sh.Summary[0]) > helpSummaryMaxCh || len(sh.Summary[1]) > helpSummaryMaxCh {
				t.Fatalf("summary line exceeds %d chars: %q (%d) / %q (%d)",
					helpSummaryMaxCh, sh.Summary[0], len(sh.Summary[0]), sh.Summary[1], len(sh.Summary[1]))
			}
			if len(sh.Keys) == 0 {
				t.Fatalf("Keys must not be empty")
			}
			for _, k := range sh.Keys {
				if k.Key == "" || len(k.Key) > 7 {
					t.Fatalf("keycap label %q must be 1..7 chars", k.Key)
				}
				if k.Desc == "" || len(k.Desc) > helpDescMaxCh {
					t.Fatalf("key desc %q (%d) must be 1..%d chars", k.Desc, len(k.Desc), helpDescMaxCh)
				}
			}

			// Open Help via KeyH, render every page without panic, verify paging wrap, and close cleanly.
			app.HandleKey(input.KeyEvent{Action: input.KeyH})
			if !app.nav.HelpOpen || app.nav.HelpPage != 0 {
				t.Fatalf("expected HelpOpen=true HelpPage=0, got open=%v page=%d", app.nav.HelpOpen, app.nav.HelpPage)
			}
			pages := sh.PageCount()
			for p := range pages {
				if app.nav.HelpPage != p {
					t.Fatalf("HelpPage = %d, want %d", app.nav.HelpPage, p)
				}
				app.Render()
				if pages > 1 {
					app.HandleKey(input.KeyEvent{Action: input.KeyRight})
				}
			}
			if pages > 1 && app.nav.HelpPage != 0 {
				t.Fatalf("expected HelpPage wrap back to 0, got %d", app.nav.HelpPage)
			}
			if pages > 1 {
				app.HandleKey(input.KeyEvent{Action: input.KeyLeft})
				if app.nav.HelpPage != pages-1 {
					t.Fatalf("expected KeyLeft wrap to %d, got %d", pages-1, app.nav.HelpPage)
				}
			}
			// Verify KeyBack closes Help modal.
			app.HandleKey(input.KeyEvent{Action: input.KeyBack})
			if app.nav.HelpOpen {
				t.Fatalf("expected KeyBack to close Help modal")
			}
			// Verify KeyH toggles Help modal closed as well.
			app.HandleKey(input.KeyEvent{Action: input.KeyH})
			if !app.nav.HelpOpen {
				t.Fatalf("expected KeyH to open Help modal")
			}
			app.HandleKey(input.KeyEvent{Action: input.KeyH})
			if app.nav.HelpOpen {
				t.Fatalf("expected second KeyH to close Help modal")
			}
		})
	}
}
