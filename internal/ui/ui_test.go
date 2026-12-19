package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

type testHarness struct {
	eng     *busengine.Engine
	tr      *busdrv.SimTransport
	canvas  *fb.Canvas
	app     *App
	keys    chan input.KeyEvent
	cfgPath string
	tick    int
}

func newTestHarness(t *testing.T, scene busdrv.SimScene) *testHarness {
	t.Helper()
	tmp := t.TempDir()
	suite, err := busml.LoadSuite("")
	if err != nil {
		t.Fatalf("LoadSuite: %v", err)
	}
	store := busstore.NewStore(filepath.Join(tmp, "data"))
	if err := store.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	known := busstore.NewKnownI2CEnvStore(filepath.Join(tmp, "known.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(tmp, "fps.json"))
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := config.DefaultSettings()
	tr := busdrv.NewSimTransport(scene)
	eng := busengine.NewEngine(tr, suite, store, known, fps, cfgPath, cfg)
	canvas, err := fb.NewCanvas("")
	if err != nil {
		t.Fatalf("NewCanvas: %v", err)
	}
	keys := make(chan input.KeyEvent, 32)
	app := NewApp(eng, canvas, keys, cfgPath)
	h := &testHarness{eng: eng, tr: tr, canvas: canvas, app: app, keys: keys, cfgPath: cfgPath}
	h.pump(5)
	app.RefreshSnapshot()
	return h
}

func (h *testHarness) pump(n int) {
	base := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)
	for range n {
		h.tick++
		h.eng.TickOnce(base.Add(time.Duration(h.tick) * 200 * time.Millisecond))
	}
	h.app.RefreshSnapshot()
}

func TestTabCatalogAndVisibleTabs(t *testing.T) {
	simple := VisibleTabs(false)
	if len(simple) != 8 {
		t.Fatalf("Simple mode tabs = %d, want 8", len(simple))
	}
	expert := VisibleTabs(true)
	if len(expert) != 14 {
		t.Fatalf("Expert mode tabs = %d, want 14", len(expert))
	}
	for tab := range tabCount {
		if tab.Title() == "" || tab.Short() == "" {
			t.Errorf("tab %d has empty Title or Short", tab)
		}
		_ = tab.IsExpert()
	}
	// Out-of-bounds Tab safety checks.
	if Tab(-1).Title() != "BUS STUDIO" || Tab(99).Short() != "BUS" || Tab(99).IsExpert() {
		t.Errorf("out-of-range Tab metadata mismatch")
	}
}

func TestNilEngineAndCanvasDefensive(t *testing.T) {
	// Zero-value / nil dependencies must never panic.
	app := NewApp(nil, nil, nil, "")
	app.RefreshSnapshot()
	app.Render()
	app.SetTab(Tab(-5))
	if app.Tab() != TabHome {
		t.Fatalf("clamped tab = %v, want TabHome", app.Tab())
	}
	app.CycleSimScene()
	app.runI2CScan()
	app.runI2CStep()
	app.runI2CLearn()
	app.toggleUARTOpen()
	app.runUARTAutoBaud()
	app.runUARTMacro()
	app.cycleUARTBaud()
	app.runLogicCapture()
	app.runLogicEnroll()
	app.runLogicExportVCD()
	app.toggleGrove5V()
	app.toggleExt5V()
	app.runBlackBoxDump()
	app.runSPIProbe()
	app.runSPIDump()
	app.toggleSelectedGPIO()
	app.togglePWMArmed()
	app.applySelectedPWMPreset()
	app.adjustPWMDuty(5)
	app.cyclePWMFreq()
	app.mutateSetting(1)
	app.resetDefaultSettings()
	app.executeActiveMission()
	app.deleteSelectedSaved()
	if app.OpenSavedReplay(0) {
		t.Errorf("OpenSavedReplay with nil engine should return false")
	}
}

func TestAppRunLoopAndKeyDispatch(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneGroveBME280)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- h.app.Run(ctx)
	}()

	h.keys <- input.KeyEvent{Action: input.KeyTab}
	h.keys <- input.KeyEvent{Action: input.KeyH}
	h.keys <- input.KeyEvent{Action: input.KeyRight}
	h.keys <- input.KeyEvent{Action: input.KeyLeft}
	h.keys <- input.KeyEvent{Action: input.KeyBack}
	time.Sleep(120 * time.Millisecond) // allow frame ticks & toast decay
	h.keys <- input.KeyEvent{Action: input.KeyQuit}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit on KeyQuit")
	}

	// Also verify context cancellation & closed key channel exit cleanly.
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	app2 := NewApp(h.eng, h.canvas, make(chan input.KeyEvent), h.cfgPath)
	if err := app2.Run(ctx2); err != nil {
		t.Fatalf("Run(cancelled) error: %v", err)
	}

	closedKeys := make(chan input.KeyEvent)
	close(closedKeys)
	app3 := NewApp(h.eng, h.canvas, closedKeys, h.cfgPath)
	if err := app3.Run(context.Background()); err != nil {
		t.Fatalf("Run(closed keys) error: %v", err)
	}
}

func TestOverlaysHelpActionSheetAndExitConfirm(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneGroveBME280)
	app := h.app

	// Help modal navigation across all pages and close.
	app.HandleKey(input.KeyEvent{Action: input.KeyH})
	for range app.ActiveScreenHelp().PageCount() + 1 {
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeyRight})
	}
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})
	app.HandleKey(input.KeyEvent{Action: input.KeyBack})
	if app.nav.HelpOpen {
		t.Fatal("HelpOpen should be false after KeyBack")
	}

	// Smart Action Sheet on Home, I2C, UART, Logic, Power.
	for _, tab := range []Tab{TabHome, TabI2C, TabUART, TabLogic, TabPower} {
		app.SetTab(tab)
		app.HandleKey(input.KeyEvent{Action: input.KeyEnter})
		if !app.nav.ActionOpen {
			t.Fatalf("ActionOpen not set on tab %v", tab)
		}
		app.Render()
		app.HandleKey(input.KeyEvent{Action: input.KeyDown})
		app.HandleKey(input.KeyEvent{Action: input.KeyUp})
		app.HandleKey(input.KeyEvent{Action: input.KeyEnter})
		if app.nav.ActionOpen {
			t.Fatalf("ActionOpen not closed after executing action on tab %v", tab)
		}
		// Open again and dismiss with Esc.
		app.SetTab(tab)
		app.HandleKey(input.KeyEvent{Action: input.KeyEnter})
		app.HandleKey(input.KeyEvent{Action: input.KeyBack})
	}

	// Exit confirm banner on Home: Esc -> cancel with Right -> Esc -> confirm with Enter.
	app.SetTab(TabHome)
	if app.HandleKey(input.KeyEvent{Action: input.KeyBack}) {
		t.Fatal("first Back on Home should show confirm, not exit")
	}
	app.Render()
	if app.HandleKey(input.KeyEvent{Action: input.KeyRight}) {
		t.Fatal("Right should cancel ExitConfirm")
	}
	app.HandleKey(input.KeyEvent{Action: input.KeyBack})
	if !app.HandleKey(input.KeyEvent{Action: input.KeyEnter}) {
		t.Fatal("Enter during ExitConfirm should exit")
	}
}

func TestChromeHelpersAndToast(t *testing.T) {
	if got := truncate("abcdef", 0); got != "" {
		t.Errorf("truncate(0) = %q", got)
	}
	if got := truncate("abcdef", 1); got != "a" {
		t.Errorf("truncate(1) = %q", got)
	}
	if got := truncate("abcdef", 4); got != "abc." {
		t.Errorf("truncate(4) = %q", got)
	}
	if got := asciiClean("a\u2014b\u2013c\x01d"); got != "a-b-c d" {
		t.Errorf("asciiClean = %q", got)
	}
	lo, hi := minMaxSlice(nil, 10, 20)
	if lo != 10 || hi != 20 {
		t.Errorf("minMaxSlice(nil) = (%v, %v)", lo, hi)
	}
	lo, hi = minMaxSlice([]float32{5, 5, 5}, 0, 10)
	if lo >= hi {
		t.Errorf("minMaxSlice(flat) expected spread, got (%v, %v)", lo, hi)
	}
	if levelColor(busengine.LevelAlert) != fb.ColRed || levelColor(busengine.LevelWarn) != fb.ColAmber || levelColor(busengine.LevelOK) != fb.ColEmerald {
		t.Errorf("unexpected levelColor mapping")
	}
	if formatRuntime(0) != "--" || formatRuntime(45) != "45m" || formatRuntime(125) != "2h05m" {
		t.Errorf("unexpected formatRuntime")
	}
	if formatFreqShort(2_500_000) != "2.5M" || formatFreqShort(4000) != "4.0k" || formatFreqShort(50) != "50Hz" || formatFreqShort(0) != "DC" {
		t.Errorf("unexpected formatFreqShort")
	}
	if formatSizeBytes(2*1024*1024) != " 2.0M" || formatSizeBytes(2048) != " 2.0K" || formatSizeBytes(42) != "  42B" {
		t.Errorf("unexpected formatSizeBytes")
	}
	if gradeColor("A") != fb.ColEmerald || gradeColor("C") != fb.ColAmber || gradeColor("F") != fb.ColRed {
		t.Errorf("unexpected gradeColor")
	}

	h := newTestHarness(t, busdrv.SceneBenchIdle)
	h.app.SetToast("Hello Toast", fb.ColCyan)
	h.app.Render()
	h.app.onFrameTick()
	h.app.ClearToast()
	if h.app.nav.ToastTicks != 0 {
		t.Errorf("ClearToast did not reset ToastTicks")
	}
	_ = h.app.Snapshot()
	h.app.HandleKey(input.KeyEvent{Action: input.KeyR}) // CycleSimScene
}
