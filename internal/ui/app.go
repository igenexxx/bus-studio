package ui

import (
	"context"
	"fmt"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

const (
	frameInterval = 50 * time.Millisecond
	toastTicks    = 36
)

// App coordinates the 320x170 CardputerZero bus-studio UI state machine and render loop.
type App struct {
	engine *busengine.Engine
	canvas *fb.Canvas
	keys   <-chan input.KeyEvent

	nav     navState
	mission missionState
	i2c     i2cUIState
	uart    uartUIState
	logic   logicUIState
	power   powerUIState
	esp     espUIState
	spi     spiUIState
	io      gpioPWMState
	wiring  wiringUIState
	saved   savedUIState
	ai      aiUIState
	set     settingsUIState

	snap busengine.EngineSnapshot
	quit bool
}

// NewApp constructs a bus-studio UI coordinator with injected engine, canvas, keys, and config path.
func NewApp(eng *busengine.Engine, canvas *fb.Canvas, keys <-chan input.KeyEvent, cfgPath string) *App {
	a := &App{
		engine: eng,
		canvas: canvas,
		keys:   keys,
		nav:    navState{Tab: TabHome},
		i2c:    i2cUIState{GridAddr: 0x76},
		set:    settingsUIState{CfgPath: cfgPath},
	}
	a.RefreshSnapshot()
	a.reloadSaved()
	return a
}

// RefreshSnapshot pulls the latest thread-safe EngineSnapshot from the bus engine.
func (a *App) RefreshSnapshot() {
	if a.engine == nil {
		return
	}
	a.snap = a.engine.Snapshot()
	a.nav.SimMode = a.snap.SimMode
	if a.i2c.GridAddr == 0 && a.snap.I2C.SelectedAddr != 0 {
		a.i2c.GridAddr = a.snap.I2C.SelectedAddr
	}
}

// Snapshot returns the most recently cached EngineSnapshot.
func (a *App) Snapshot() busengine.EngineSnapshot { return a.snap }

// Tab returns the currently active screen tab.
func (a *App) Tab() Tab { return a.nav.Tab }

// SetToast displays a temporary status banner at the top of the viewport.
func (a *App) SetToast(msg string, col uint16) {
	a.nav.ToastText = msg
	a.nav.ToastCol = col
	a.nav.ToastTicks = toastTicks
}

// ClearToast hides any visible status toast immediately.
func (a *App) ClearToast() {
	a.nav.ToastText = ""
	a.nav.ToastTicks = 0
}

// Run executes the non-blocking 50 ms UI event and render loop until ctx cancellation or exit.
func (a *App) Run(ctx context.Context) error {
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()

	a.RefreshSnapshot()
	a.renderAndFlush()

	for !a.quit {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-a.keys:
			if !ok {
				return nil
			}
			if a.HandleKey(ev) {
				return nil
			}
			a.RefreshSnapshot()
			a.renderAndFlush()
		case <-ticker.C:
			a.onFrameTick()
			a.renderAndFlush()
		}
	}
	return nil
}

func (a *App) onFrameTick() {
	if a.nav.ToastTicks > 0 {
		a.nav.ToastTicks--
	}
	if a.nav.Tab == TabI2C && a.i2c.AutoWatch && a.engine != nil {
		a.i2c.TickDiv++
		if a.i2c.TickDiv%4 == 0 {
			_ = a.engine.StepI2CDiffWatch()
		}
	}
	a.RefreshSnapshot()
}

func (a *App) renderAndFlush() {
	a.Render()
	if a.canvas != nil {
		_ = a.canvas.Flush()
	}
}

// SetTab switches to tab while resetting transient overlays and initializing tab state.
func (a *App) SetTab(tab Tab) {
	if tab < 0 || tab >= tabCount {
		tab = TabHome
	}
	a.nav.ExitConfirm = false
	a.nav.ActionOpen = false
	a.nav.ActionCursor = 0
	a.saved.ConfirmDel = false
	a.nav.Tab = tab
	a.onTabEntered(tab)
}

func (a *App) onTabEntered(tab Tab) {
	if a.engine == nil {
		return
	}
	switch tab {
	case TabI2C:
		if len(a.snap.I2C.Entries) == 0 {
			_, _ = a.engine.ScanI2C(a.snap.I2C.BusNum)
			_ = a.engine.StepI2CDiffWatch()
		}
		a.RefreshSnapshot()
		if a.snap.I2C.SelectedAddr != 0 {
			a.i2c.GridAddr = a.snap.I2C.SelectedAddr
		}
	case TabUART:
		if len(a.snap.UART.Ports) == 0 {
			_, _ = a.engine.RefreshUARTPorts()
		}
	case TabGPIO:
		if len(a.snap.GPIO.Pins) == 0 {
			_, _ = a.engine.RefreshGPIO()
		}
	case TabSaved:
		a.reloadSaved()
	case TabESP:
		a.onESPTabEntered()
	}
	a.RefreshSnapshot()
}

// CycleTab advances (+1) or retreats (-1) across the visible tabs for Simple/Expert mode.
func (a *App) CycleTab(dir int) {
	tabs := VisibleTabs(a.snap.Settings.ExpertMode)
	if len(tabs) == 0 {
		return
	}
	cur := 0
	for i, t := range tabs {
		if t == a.nav.Tab {
			cur = i
			break
		}
	}
	next := (cur + dir + len(tabs)) % len(tabs)
	a.SetTab(tabs[next])
}

// CycleSimScene switches to the next deterministic hardware simulation scene in --sim mode.
func (a *App) CycleSimScene() {
	if a.engine == nil || !a.nav.SimMode {
		return
	}
	scenes := busdrv.AllSimScenes()
	cur, _ := busdrv.ParseSimScene(a.snap.SimScene)
	next := scenes[(int(cur)+1)%len(scenes)]
	a.engine.SetScene(next)
	a.engine.TickOnce(time.Now().UTC())
	_, _ = a.engine.ScanI2C(a.snap.I2C.BusNum)
	a.RefreshSnapshot()
	a.SetToast(fmt.Sprintf("SIM Scene: %s", next.String()), fb.ColAmber)
}

// HandleKey routes one KeyEvent and returns true when the application should exit.
func (a *App) HandleKey(ev input.KeyEvent) bool {
	if ev.Action == input.KeyQuit {
		a.quit = true
		return true
	}
	if a.nav.HelpOpen {
		a.handleHelpKey(ev)
		return false
	}
	if ev.Action == input.KeyH {
		a.nav.HelpOpen = true
		a.nav.HelpPage = 0
		return false
	}
	if a.nav.ActionOpen {
		a.handleActionSheetKey(ev)
		return a.quit
	}
	if a.nav.ExitConfirm {
		if ev.Action == input.KeyEnter || ev.Action == input.KeyBack {
			a.quit = true
			return true
		}
		a.nav.ExitConfirm = false
		return false
	}
	if ev.Action == input.KeyR && a.nav.SimMode && a.nav.Tab != TabSPI {
		a.CycleSimScene()
		return false
	}
	if ev.Action == input.KeyTab {
		a.CycleTab(1)
		return false
	}
	if (ev.Rune == 'w' || ev.Rune == 'W') && a.nav.Tab != TabWiring {
		a.OpenWiringForTab(a.nav.Tab)
		return false
	}
	if ev.Action == input.KeyBack {
		a.handleBackKey()
		return false
	}
	a.dispatchTabKey(ev)
	return a.quit
}

func (a *App) handleBackKey() {
	switch a.nav.Tab {
	case TabMissions:
		if a.mission.Stage != StageMenu {
			a.mission.Stage = StageMenu
			return
		}
	case TabI2C:
		if a.i2c.PlotMode {
			a.i2c.PlotMode = false
			return
		}
	case TabPower:
		if a.power.ADCMode {
			a.power.ADCMode = false
			return
		}
	case TabESP:
		if a.esp.SubView != 0 {
			a.esp.SubView = 0
			return
		}
	case TabSaved:
		if a.saved.ConfirmDel {
			a.saved.ConfirmDel = false
			return
		}
		if a.saved.ReplayOpen {
			a.saved.ReplayOpen = false
			return
		}
	case TabHome:
		a.nav.ExitConfirm = true
		return
	}
	a.SetTab(TabHome)
}

func (a *App) dispatchTabKey(ev input.KeyEvent) {
	handlers := [tabCount]func(input.KeyEvent){
		TabHome: a.handleHomeKey, TabMissions: a.handleMissionsKey,
		TabI2C: a.handleI2CKey, TabUART: a.handleUARTKey,
		TabLogic: a.handleLogicKey, TabPower: a.handlePowerKey,
		TabESP: a.handleESPKey, TabSettings: a.handleSettingsKey,
		TabSPI: a.handleSPIKey, TabGPIO: a.handleGPIOKey,
		TabPWM: a.handlePWMKey, TabWiring: a.handleWiringKey,
		TabSaved: a.handleSavedKey, TabAI: a.handleAIKey,
	}
	if a.nav.Tab >= 0 && a.nav.Tab < tabCount && handlers[a.nav.Tab] != nil {
		handlers[a.nav.Tab](ev)
	}
}

// Render paints the active 320x170 screen and overlays onto the injected Canvas.
func (a *App) Render() {
	c := a.canvas
	if c == nil {
		return
	}
	c.Clear(fb.ColBg)
	a.drawHeader(c)
	a.drawActiveTab(c)
	if a.nav.ActionOpen {
		a.drawActionSheet(c)
	}
	if a.nav.ExitConfirm {
		drawConfirmBanner(c, "Exit Bus Studio? [Enter/Esc=YES]")
	}
	a.drawToast(c)
	if a.nav.HelpOpen {
		a.drawHelpModal(c)
	}
}

func (a *App) drawActiveTab(c *fb.Canvas) {
	drawers := [tabCount]func(*fb.Canvas){
		TabHome: a.drawHome, TabMissions: a.drawMissions,
		TabI2C: a.drawI2C, TabUART: a.drawUART,
		TabLogic: a.drawLogic, TabPower: a.drawPower,
		TabESP: a.drawESP, TabSettings: a.drawSettings,
		TabSPI: a.drawSPI, TabGPIO: a.drawGPIO,
		TabPWM: a.drawPWM, TabWiring: a.drawWiring,
		TabSaved: a.drawSaved, TabAI: a.drawAI,
	}
	if a.nav.Tab >= 0 && a.nav.Tab < tabCount && drawers[a.nav.Tab] != nil {
		drawers[a.nav.Tab](c)
	}
}
