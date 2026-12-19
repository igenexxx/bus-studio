package busengine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
)

func newTestEngine(t *testing.T, scene busdrv.SimScene) (*Engine, *busdrv.SimTransport, string) {
	t.Helper()
	dir := t.TempDir()
	tr := busdrv.NewSimTransport(scene)
	store := busstore.NewStore(filepath.Join(dir, "data"))
	known := busstore.NewKnownI2CEnvStore(filepath.Join(dir, "known_i2c.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(dir, "fingerprints.json"))
	cfgPath := filepath.Join(dir, "config.json")
	eng := NewEngine(tr, nil, store, known, fps, cfgPath, config.DefaultSettings())
	return eng, tr, dir
}

func TestAllNineSimScenesAndSnapshotJSON(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneBenchIdle)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	for _, sc := range busdrv.AllSimScenes() {
		t.Run(sc.String(), func(t *testing.T) {
			eng.SetScene(sc)
			eng.TickOnce(now)
			if _, err := eng.ScanI2C(1); err != nil {
				t.Fatalf("ScanI2C(%s): %v", sc, err)
			}
			if _, err := eng.ProbeSPI("", 0); err != nil {
				t.Fatalf("ProbeSPI(%s): %v", sc, err)
			}
			if _, err := eng.CaptureLogic(nil, 60*time.Millisecond); err != nil {
				t.Fatalf("CaptureLogic(%s): %v", sc, err)
			}
			snap := eng.Snapshot()
			if !snap.SimMode || snap.SimScene != sc.String() {
				t.Fatalf("unexpected sim metadata: sim=%v scene=%q want %q", snap.SimMode, snap.SimScene, sc.String())
			}
			if snap.Verdict.Level == "" || snap.Advisor.RiskLevel == "" {
				t.Fatalf("missing verdict or advisor risk level in scene %s", sc)
			}
			raw, err := json.Marshal(snap)
			if err != nil || len(raw) < 200 {
				t.Fatalf("json.Marshal(snap) failed: err=%v len=%d", err, len(raw))
			}
		})
	}
}

func TestI2CScanBME280DiffWatchAndKnownBaseline(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneGroveBME280)

	i2cSnap, err := eng.ScanI2C(1)
	if err != nil {
		t.Fatalf("ScanI2C: %v", err)
	}
	if i2cSnap.NewCount != 2 {
		t.Fatalf("NewCount = %d, want 2 (0x3C SSD1306 + 0x76 BME280)", i2cSnap.NewCount)
	}
	var bme *I2CDeviceView
	for i := range i2cSnap.Entries {
		if i2cSnap.Entries[i].Addr == 0x76 {
			bme = &i2cSnap.Entries[i]
		}
	}
	if bme == nil || !bme.IsNew || !bme.Verified || bme.WhoAmIVal != 0x60 {
		t.Fatalf("BME280 @ 0x76 mismatch: %+v", bme)
	}

	// Verify EventNewI2C was emitted.
	evs := eng.PollEvents(0, 32)
	foundNewEvt := false
	for _, ev := range evs {
		if ev.Kind == EventNewI2C && ev.I2CAddr == "0x76" {
			foundNewEvt = true
		}
	}
	if !foundNewEvt {
		t.Fatalf("expected EventNewI2C for 0x76, got %+v", evs)
	}

	// Select BME280, plot temp MSB/LSB reg 0xFB, and run multiple DiffWatch steps.
	eng.SelectI2CAddr(0x76)
	eng.SetI2CPlotReg(0xFB)
	for range 4 {
		if err := eng.StepI2CDiffWatch(); err != nil {
			t.Fatalf("StepI2CDiffWatch: %v", err)
		}
	}
	snap := eng.Snapshot()
	if !snap.I2C.RegsValid || snap.I2C.Regs[0xD0] != 0x60 {
		t.Fatalf("expected BME280 WHO_AM_I 0x60 in regs, got valid=%v reg=0x%02x", snap.I2C.RegsValid, snap.I2C.Regs[0xD0])
	}
	if len(snap.I2C.PlotHistory) != 4 {
		t.Fatalf("PlotHistory len = %d, want 4", len(snap.I2C.PlotHistory))
	}
	if snap.I2C.DiffChanges[0xFB] == 0 {
		t.Fatalf("expected non-zero DiffChanges on live-fluctuating reg 0xFB")
	}

	// Advisor must highlight verified BME280.
	hasBMEHint := false
	for _, h := range snap.Advisor.Hints {
		if strings.Contains(h.Explanation, "0x76") && strings.Contains(h.Explanation, "0x60") {
			hasBMEHint = true
		}
	}
	if !hasBMEHint {
		t.Fatalf("expected verified BME280 advisor hint, got %+v", snap.Advisor.Hints)
	}

	// Learn baseline -> NewCount drops to 0; Clear baseline -> NewCount returns to 2.
	if err := eng.LearnKnownI2C(); err != nil {
		t.Fatalf("LearnKnownI2C: %v", err)
	}
	if got := eng.Snapshot().I2C.NewCount; got != 0 {
		t.Fatalf("after LearnKnownI2C NewCount = %d, want 0", got)
	}
	if err := eng.ClearKnownI2C(); err != nil {
		t.Fatalf("ClearKnownI2C: %v", err)
	}
	if got := eng.Snapshot().I2C.NewCount; got != 2 {
		t.Fatalf("after ClearKnownI2C NewCount = %d, want 2", got)
	}

	// Negative bus defaults to current BusNum; invalid addr on ReadI2CRegs returns error.
	if _, err := eng.ScanI2C(-1); err != nil {
		t.Fatalf("ScanI2C(-1) fallback failed: %v", err)
	}
	if err := eng.ReadI2CRegs(1, 0x00); err == nil {
		t.Fatal("expected error for invalid I2C addr 0x00")
	}
	eng.SelectI2CAddr(0)
	if err := eng.StepI2CDiffWatch(); err == nil {
		t.Fatal("expected error when no I2C address is selected")
	}
}

func TestSPIWinbondProbeDumpAndSafetyCap(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneSPIWinbond)

	spiSnap, err := eng.ProbeSPI("", 0)
	if err != nil {
		t.Fatalf("ProbeSPI: %v", err)
	}
	if !spiSnap.Decoded.Valid || spiSnap.Decoded.Manufacturer != "Winbond" || spiSnap.Decoded.PartHint != "W25Q64" {
		t.Fatalf("unexpected Winbond JEDEC decode: %+v", spiSnap.Decoded)
	}
	if len(spiSnap.SampleBytes) != spiProbeSampleBytes {
		t.Fatalf("SampleBytes len = %d, want %d", len(spiSnap.SampleBytes), spiProbeSampleBytes)
	}

	// Read-only bounded dump into store dumps/.
	dst, err := eng.DumpSPIFlash("", 0, 8192, "winbond_head")
	if err != nil {
		t.Fatalf("DumpSPIFlash: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil || len(raw) != 8192 {
		t.Fatalf("dumped file read failed: err=%v len=%d", err, len(raw))
	}
	if !strings.Contains(string(raw[:256]), "U-Boot") {
		t.Fatalf("expected U-Boot strings in Winbond dump")
	}

	// Safety cap > 16 MiB MUST fail with ErrSPITransferTooLarge.
	if _, err := eng.DumpSPIFlash("", 0, busdrv.MaxSPIFlashReadBytes+1, "too_big.bin"); !errors.Is(err, busdrv.ErrSPITransferTooLarge) {
		t.Fatalf("expected ErrSPITransferTooLarge, got %v", err)
	}
	if _, err := eng.DumpSPIFlash("", 0, 0, "zero.bin"); !errors.Is(err, busdrv.ErrSPITransferTooLarge) {
		t.Fatalf("expected ErrSPITransferTooLarge for 0 length, got %v", err)
	}

	// Blank bus on SceneBenchIdle triggers SOIC clip advisor warning.
	eng.SetScene(busdrv.SceneBenchIdle)
	if _, err := eng.ProbeSPI("", 0); err != nil {
		t.Fatalf("ProbeSPI idle: %v", err)
	}
	snap := eng.Snapshot()
	hasBlankHint := false
	for _, h := range snap.Advisor.Hints {
		if h.Category == "SPI" && h.Severity == SevWarn {
			hasBlankHint = true
		}
	}
	if !hasBlankHint {
		t.Fatalf("expected SPI blank bus WARN hint, got %+v", snap.Advisor.Hints)
	}
}

func TestUARTAutoBaudLockKeywordsAndSafetyCap(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneUARTWrongBaud)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	ports, err := eng.RefreshUARTPorts()
	if err != nil || len(ports) < 2 {
		t.Fatalf("RefreshUARTPorts: err=%v ports=%+v", err, ports)
	}

	// Open at wrong baud (115200) -> garbled stream -> Advisor recommends Auto-Baud Hunt.
	if err := eng.OpenUART("/dev/ttyUSB0", 115200); err != nil {
		t.Fatalf("OpenUART: %v", err)
	}
	eng.TickOnce(now)
	eng.TickOnce(now.Add(time.Second))
	snap := eng.Snapshot()
	if snap.UART.StreamML.WrongBaudProb < 0.65 {
		t.Fatalf("expected high WrongBaudProb at 115200 on WrongBaud scene, got %+v", snap.UART.StreamML)
	}
	hasBaudHint := false
	for _, h := range snap.Advisor.Hints {
		if h.Category == "UART" && h.ActionKey == "A" {
			hasBaudHint = true
		}
	}
	if !hasBaudHint {
		t.Fatalf("expected UART Auto-Baud advisor hint, got %+v", snap.Advisor.Hints)
	}

	// AutoBaudHunt MUST lock onto 74880!
	lockedBaud, mlRes, err := eng.AutoBaudHunt()
	if err != nil {
		t.Fatalf("AutoBaudHunt: %v", err)
	}
	if lockedBaud != 74880 {
		t.Fatalf("AutoBaudHunt locked %d, want 74880 (ml=%+v)", lockedBaud, mlRes)
	}
	if mlRes.WrongBaudProb >= 0.35 {
		t.Fatalf("expected low WrongBaudProb after locking 74880, got %+v", mlRes)
	}

	// Test GPS scene lock at 9600 & NMEA keyword event.
	eng.SetScene(busdrv.SceneUARTGPS)
	gpsBaud, _, err := eng.AutoBaudHunt()
	if err != nil || gpsBaud != 9600 {
		t.Fatalf("GPS AutoBaudHunt: baud=%d err=%v, want 9600", gpsBaud, err)
	}
	gpsSnap := eng.Snapshot()
	if len(gpsSnap.UART.DetectedKeywords) == 0 || gpsSnap.UART.DetectedKeywords[0] != "NMEA_GPS" {
		t.Fatalf("expected NMEA_GPS keyword, got %+v", gpsSnap.UART.DetectedKeywords)
	}

	// Test TX send and >256B safety cap.
	if n, err := eng.SendUART([]byte("AT\r\n")); err != nil || n != 4 {
		t.Fatalf("SendUART: n=%d err=%v", n, err)
	}
	oversized := make([]byte, MaxUARTSendBytes+1)
	if _, err := eng.SendUART(oversized); err == nil {
		t.Fatal("expected error for UART write > 256 bytes")
	}
	if err := eng.CloseUART(); err != nil {
		t.Fatalf("CloseUART: %v", err)
	}
}

func TestLogicServoPWMDecodingVCDAndFingerprints(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneLogicServoPWM)

	logicSnap, err := eng.CaptureLogic(nil, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("CaptureLogic: %v", err)
	}
	if logicSnap.EdgeCount < 10 {
		t.Fatalf("expected logic edges on SceneLogicServoPWM, got %d", logicSnap.EdgeCount)
	}
	// DefaultLogicChannels = {5 (UART), 16 (RC Servo), 22 (1kHz PWM), 23 (Button Bounce)}
	if logicSnap.SignalML[1].Label != "RC_Servo_50Hz" {
		t.Fatalf("CH1 (GPIO16) label = %q, want RC_Servo_50Hz", logicSnap.SignalML[1].Label)
	}
	if logicSnap.SignalML[3].Label != "Switch_Button_Bounce" {
		t.Fatalf("CH3 (GPIO23) label = %q, want Switch_Button_Bounce", logicSnap.SignalML[3].Label)
	}

	protos := make(map[string]bool)
	for _, tok := range logicSnap.DecodedTokens {
		protos[tok.Protocol] = true
	}
	for _, want := range []string{"SERVO", "PWM", "UART"} {
		if !protos[want] {
			t.Fatalf("expected decoded token protocol %s, got %+v", want, logicSnap.DecodedTokens)
		}
	}

	// Enroll 16D fingerprint on CH1 (RC Servo) and re-capture -> must match >= 0.85 and emit EventSignalMatch.
	fp, err := eng.EnrollSignalFingerprint("bench_servo_50hz", 1)
	if err != nil {
		t.Fatalf("EnrollSignalFingerprint: %v", err)
	}
	if fp.Name != "bench_servo_50hz" {
		t.Fatalf("enrolled name = %q", fp.Name)
	}

	beforeID := eng.Events().LatestID()
	logicSnap2, err := eng.CaptureLogic(nil, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("second CaptureLogic: %v", err)
	}
	if logicSnap2.MatchedFingerprint != "bench_servo_50hz" || logicSnap2.MatchedSim < SignalMatchThreshold {
		t.Fatalf("expected fingerprint match, got name=%q sim=%.3f", logicSnap2.MatchedFingerprint, logicSnap2.MatchedSim)
	}
	matchEvs := eng.PollEvents(beforeID, 16)
	sawMatchEvt := false
	for _, ev := range matchEvs {
		if ev.Kind == EventSignalMatch && ev.Signal == "bench_servo_50hz" {
			sawMatchEvt = true
		}
	}
	if !sawMatchEvt {
		t.Fatalf("expected EventSignalMatch after fingerprint match, got %+v", matchEvs)
	}

	// Export IEEE 1364 .vcd and PulseView .csv.
	vcdPath, err := eng.ExportLogicVCD("servo_capture")
	if err != nil {
		t.Fatalf("ExportLogicVCD: %v", err)
	}
	vcdBytes, err := os.ReadFile(vcdPath)
	if err != nil || !strings.Contains(string(vcdBytes), "$timescale 1us $end") {
		t.Fatalf("invalid VCD output at %s: err=%v", vcdPath, err)
	}
	csvPath, err := eng.ExportLogicCSV("servo_capture")
	if err != nil {
		t.Fatalf("ExportLogicCSV: %v", err)
	}
	if info, err := os.Stat(csvPath); err != nil || info.Size() == 0 {
		t.Fatalf("invalid CSV output at %s: err=%v", csvPath, err)
	}

	// Clear fingerprints and test invalid channel guard.
	if err := eng.ClearSignalFingerprints(); err != nil {
		t.Fatalf("ClearSignalFingerprints: %v", err)
	}
	if _, err := eng.EnrollSignalFingerprint("bad", 9); err == nil {
		t.Fatal("expected error for invalid channel 9")
	}

	// Floating scene advisor hint check.
	eng.SetScene(busdrv.SceneLogicFloating)
	if _, err := eng.CaptureLogic(nil, 100*time.Millisecond); err != nil {
		t.Fatalf("CaptureLogic floating: %v", err)
	}
	floatSnap := eng.Snapshot()
	hasFloatHint := false
	for _, h := range floatSnap.Advisor.Hints {
		if h.Category == "LOGIC" && strings.Contains(h.Explanation, "floating") {
			hasFloatHint = true
		}
	}
	if !hasFloatHint {
		t.Fatalf("expected floating pin advisor hint, got %+v", floatSnap.Advisor.Hints)
	}
}

func TestPowerBrownoutAlertBlackBoxAutoSaveAndPhysicsFloor(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneBenchIdle)
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	// Healthy idle scene must remain OK with zero power alerts.
	for i := range 5 {
		eng.TickOnce(t0.Add(time.Duration(i) * 200 * time.Millisecond))
	}
	idleSnap := eng.Snapshot()
	if idleSnap.Verdict.Level == LevelAlert {
		t.Fatalf("healthy idle scene must NOT raise ALERT, got %+v", idleSnap.Verdict)
	}
	if idleSnap.BlackBox.AutoSaveCount != 0 {
		t.Fatalf("healthy idle must not trigger BlackBox, got %+v", idleSnap.BlackBox)
	}

	// Switch to ScenePowerBrownout -> immediate ALERT, BlackBox latches, then saves after 60 post ticks.
	eng.SetScene(busdrv.ScenePowerBrownout)
	for i := range 65 {
		eng.TickOnce(t0.Add(time.Duration(10+i) * 200 * time.Millisecond))
	}
	brSnap := eng.Snapshot()
	if brSnap.Verdict.Level != LevelAlert {
		t.Fatalf("expected ALERT on ScenePowerBrownout, got %+v", brSnap.Verdict)
	}
	if brSnap.BlackBox.AutoSaveCount < 1 || !strings.HasPrefix(brSnap.BlackBox.LastSavedFile, busstore.BlackBoxPrefix) {
		t.Fatalf("expected BlackBox auto-save on brownout, got %+v", brSnap.BlackBox)
	}
	if _, err := eng.Store().LoadCapture(brSnap.BlackBox.LastSavedFile); err != nil {
		t.Fatalf("LoadCapture(%s): %v", brSnap.BlackBox.LastSavedFile, err)
	}

	// Verify both EventPowerAnomaly and EventBlackBoxSaved were emitted.
	var sawAnomaly, sawSaved bool
	for _, ev := range eng.PollEvents(0, 64) {
		if ev.Kind == EventPowerAnomaly {
			sawAnomaly = true
		}
		if ev.Kind == EventBlackBoxSaved {
			sawSaved = true
		}
	}
	if !sawAnomaly || !sawSaved {
		t.Fatalf("expected EventPowerAnomaly (%v) and EventBlackBoxSaved (%v)", sawAnomaly, sawSaved)
	}

	// Manual TriggerBlackBoxDump also works cleanly.
	manualFile, err := eng.TriggerBlackBoxDump("bench_manual_check")
	if err != nil || manualFile == "" {
		t.Fatalf("TriggerBlackBoxDump: file=%q err=%v", manualFile, err)
	}
}

func TestGPIOPWMRailsLifecycleAndSettings(t *testing.T) {
	eng, tr, dir := newTestEngine(t, busdrv.SceneBenchIdle)

	// Protected pins MUST be refused with ErrProtectedPin.
	for _, protected := range []int{-1, 2, 3, 7, 8, 9, 10, 11, 14, 15, 18, 24, 25, 28} {
		if err := eng.SetGPIOPin(protected, true); !errors.Is(err, busdrv.ErrProtectedPin) {
			t.Fatalf("SetGPIOPin(%d) = %v, want ErrProtectedPin", protected, err)
		}
	}

	// Safe user pin succeeds and reflects in RefreshGPIO.
	if err := eng.SetGPIOPin(16, true); err != nil {
		t.Fatalf("SetGPIOPin(16, true): %v", err)
	}
	eng.SelectGPIOLine(16)
	gpioSnap, err := eng.RefreshGPIO()
	if err != nil || len(gpioSnap.Pins) != busdrv.NumBCMUserBankLines || gpioSnap.Pins[16].Value != 1 {
		t.Fatalf("unexpected GPIO state: err=%v pin16=%+v", err, gpioSnap.Pins[16])
	}

	// PWM presets + invalid preset + invalid channel.
	for _, preset := range []string{"servo_min", "servo_mid", "servo_max", "led_50", "fan_25k", "tone_440", "off"} {
		if err := eng.ApplyPWMPreset(0, preset); err != nil {
			t.Fatalf("ApplyPWMPreset(%s): %v", preset, err)
		}
	}
	if err := eng.ApplyPWMPreset(0, "invalid_preset"); err == nil {
		t.Fatal("expected error for unknown PWM preset")
	}
	if err := eng.SetPWM(9, true, 1000, 50); !errors.Is(err, busdrv.ErrInvalidPWMChannel) {
		t.Fatalf("expected ErrInvalidPWMChannel, got %v", err)
	}

	// Rails toggle emits EventRailChanged; invalid rail fails.
	if err := eng.SetRail("grove_5v", true); err != nil {
		t.Fatalf("SetRail(grove_5v, true): %v", err)
	}
	if err := eng.SetRail("bad_rail", true); !errors.Is(err, busdrv.ErrInvalidRail) {
		t.Fatalf("expected ErrInvalidRail, got %v", err)
	}

	// Settings persistence round-trip.
	cfg := config.DefaultSettings()
	cfg.ExpertMode = true
	cfg.MCPEnabled = true
	if err := eng.UpdateSettings(cfg); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	loaded, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil || !loaded.ExpertMode || !loaded.MCPEnabled {
		t.Fatalf("persisted config mismatch: err=%v cfg=%+v", err, loaded)
	}

	// Start (idempotent) + Stop unconditionally closes UART, disables PWM, and cuts rails.
	if err := eng.OpenUART("/dev/ttyS0", 115200); err != nil {
		t.Fatalf("OpenUART: %v", err)
	}
	if err := eng.ApplyPWMPreset(1, "led_50"); err != nil {
		t.Fatalf("ApplyPWMPreset(1): %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Start(ctx) // idempotent no-op
	time.Sleep(50 * time.Millisecond)
	eng.Stop()

	if tr.GetPWM(1).Enabled {
		t.Fatal("expected PWM ch1 disabled after Stop()")
	}
	if tr.ReadRails().Grove5V {
		t.Fatal("expected Grove5V rail OFF after Stop() with AutoRailOffOnExit=true")
	}
	if eng.Snapshot().UART.Open {
		t.Fatal("expected UART closed after Stop()")
	}
	if eng.Transport() != tr {
		t.Fatal("Transport() accessor mismatch")
	}
}

func TestConcurrentRaceStress(t *testing.T) {
	eng, _, _ := newTestEngine(t, busdrv.SceneGroveBME280)
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	defer func() {
		cancel()
		eng.Stop()
	}()

	var wg sync.WaitGroup
	workers := []func(){
		func() {
			for range 15 {
				_ = eng.Snapshot()
			}
		},
		func() {
			for range 8 {
				_, _ = eng.ScanI2C(1)
				_ = eng.StepI2CDiffWatch()
			}
		},
		func() {
			for range 8 {
				_, _ = eng.ProbeSPI("", 0)
				_, _ = eng.CaptureLogic(nil, 20*time.Millisecond)
			}
		},
		func() {
			for range 10 {
				_, _ = eng.RefreshGPIO()
				_ = eng.SetGPIOPin(22, true)
				_ = eng.ApplyPWMPreset(0, "led_50")
				_ = eng.SetRail("grove_5v", true)
				_ = eng.PollEvents(0, 16)
			}
		},
	}
	for _, fn := range workers {
		wg.Add(1)
		go func(f func()) {
			defer wg.Done()
			f()
		}(fn)
	}
	wg.Wait()
}

func TestNilSuiteWithLoadedModelsInfo(t *testing.T) {
	suite, err := busml.LoadDefaultSuite("")
	if err != nil {
		t.Fatalf("LoadDefaultSuite: %v", err)
	}
	tr := busdrv.NewSimTransport(busdrv.SceneBenchIdle)
	eng := NewEngine(tr, suite, nil, nil, nil, "", config.DefaultSettings())
	eng.TickOnce(time.Time{}) // exercises zero-time fallback
	snap := eng.Snapshot()
	if snap.Verdict.Level != LevelOK {
		t.Fatalf("expected OK on fresh idle snapshot, got %+v", snap.Verdict)
	}
}
