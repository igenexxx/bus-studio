package busengine

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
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
	"bus-studio/internal/esp32"
)

func newESPTestEngine(t *testing.T, scene busdrv.SimScene, withML bool) (*Engine, *busdrv.SimTransport, string) {
	t.Helper()
	dir := t.TempDir()
	tr := busdrv.NewSimTransport(scene)
	var suite *busml.Suite
	if withML {
		var err error
		suite, err = busml.LoadDefaultSuite("")
		if err != nil {
			t.Fatalf("LoadDefaultSuite: %v", err)
		}
	}
	store := busstore.NewStore(filepath.Join(dir, "data"))
	known := busstore.NewKnownI2CEnvStore(filepath.Join(dir, "known_i2c.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(dir, "fingerprints.json"))
	cfgPath := filepath.Join(dir, "config.json")
	eng := NewEngine(tr, suite, store, known, fps, cfgPath, config.DefaultSettings())
	return eng, tr, dir
}

// noUSBTransport wraps SimTransport to simulate CardputerZero USB-SW in DEVICE mode (only /dev/ttyS0 visible).
type noUSBTransport struct {
	*busdrv.SimTransport
	ports []busdrv.UARTPortInfo
	openErr error
}

func (n *noUSBTransport) ListUARTPorts() ([]busdrv.UARTPortInfo, error) {
	return n.ports, nil
}

func (n *noUSBTransport) OpenUART(port string, baud int) error {
	if n.openErr != nil {
		return n.openErr
	}
	return n.SimTransport.OpenUART(port, baud)
}

func TestESPFourSimScenesEndToEndWithMLAndFallbacks(t *testing.T) {
	for _, withML := range []bool{false, true} {
		modeName := "fallback"
		if withML {
			modeName = "czml"
		}
		t.Run(modeName, func(t *testing.T) {
			runESPFourScenesCheck(t, withML)
		})
	}
}

func runESPFourScenesCheck(t *testing.T, withML bool) {
	t.Helper()
	eng, tr, _ := newESPTestEngine(t, busdrv.SceneESP32S3Healthy, withML)
	t0 := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)

	// 1. esp32s3_ok: Native USB-JTAG detected, Grade A hardened eFuses, clean app, healthy power.
	snap, err := eng.ProbeESPChip("", esp32.ResetAuto)
	if err != nil {
		t.Fatalf("ProbeESPChip(esp32s3_ok): %v", err)
	}
	if !snap.Connected || snap.Port != "/dev/ttyACM0" || !snap.IsS3Native || snap.USBVID != "303a" {
		t.Fatalf("unexpected USB detection: %+v", snap)
	}
	if !snap.Chip.Valid || snap.Chip.Family != "ESP32-S3" || snap.Chip.MAC != "34:85:18:AB:CD:EF" ||
		snap.Chip.FlashSizeMB != 16 || snap.Chip.PSRAMSizeMB != 8 || snap.Chip.PSRAMMode != "Octal" {
		t.Fatalf("unexpected ChipInfo: %+v", snap.Chip)
	}
	if snap.Security.Grade != "A" || !snap.Security.SecureBootV2 || !snap.Security.FlashEncryption {
		t.Fatalf("expected Grade A hardened eFuses on esp32s3_ok, got %+v", snap.Security)
	}
	if _, _, cnt := tr.UARTModemState(); cnt < 4 {
		t.Fatalf("expected >=4 S3 native USB reset modem transitions, got %d", cnt)
	}
	partSnap, err := eng.InspectESPPartitions("", true)
	if err != nil {
		t.Fatalf("InspectESPPartitions(esp32s3_ok): %v", err)
	}
	if len(partSnap.Partitions) != 4 || !partSnap.AppDesc.Valid || partSnap.AppDesc.ProjectName != "cardputer_sensor_node" {
		t.Fatalf("unexpected partitions/appDesc: parts=%d desc=%+v", len(partSnap.Partitions), partSnap.AppDesc)
	}
	if partSnap.NVSRisk.HighRisk || !partSnap.AuditML.Valid {
		t.Fatalf("esp32s3_ok should have clean NVS and valid AuditML, got nvs=%+v ml=%+v", partSnap.NVSRisk, partSnap.AuditML)
	}

	// 2. esp32s3_crash: Symbol table resolution + heap leak + LoadProhibited panic + EventESPCrash.
	eng.SetScene(busdrv.SceneESP32S3CrashLeak)
	mapContent := "0x42008400 sensor_read_frame\n0x42009100 mqtt_publish_loop\n"
	if _, err := eng.Store().SaveESPFile(busstore.CategorySymbols, "firmware.map", []byte(mapContent)); err != nil {
		t.Fatalf("SaveESPFile symbols: %v", err)
	}
	beforeCrashEv := eng.Events().LatestID()
	crashSnap, err := eng.DiagnoseESPCrash("", "firmware.map")
	if err != nil {
		t.Fatalf("DiagnoseESPCrash: %v", err)
	}
	if !crashSnap.Crash.HasCrash || crashSnap.Crash.Exception != "LoadProhibited" {
		t.Fatalf("expected LoadProhibited crash on esp32s3_crash, got %+v", crashSnap.Crash)
	}
	if len(crashSnap.Crash.ResolvedSymbols) == 0 || !strings.HasPrefix(crashSnap.Crash.ResolvedSymbols[0], "sensor_read_frame+") {
		t.Fatalf("expected resolved symbol sensor_read_frame+..., got %+v", crashSnap.Crash.ResolvedSymbols)
	}
	if crashSnap.Heap.LeakSlopeKBMin >= -1.0 || crashSnap.Heap.SampleCount < 4 {
		t.Fatalf("expected negative heap leak slope on esp32s3_crash, got %+v", crashSnap.Heap)
	}
	if !crashSnap.CrashML.Valid || crashSnap.Prescription == "" {
		t.Fatalf("expected valid CrashML + Prescription, got ml=%+v rx=%q", crashSnap.CrashML, crashSnap.Prescription)
	}
	if !hasEventKind(eng.PollEvents(beforeCrashEv, 32), EventESPCrash) {
		t.Fatal("expected EventESPCrash on esp32s3_crash")
	}

	// ResetESPHeapWatch clears crash/heap state cleanly.
	eng.ResetESPHeapWatch()
	resetSnap := eng.Snapshot().ESP
	if resetSnap.Crash.HasCrash || resetSnap.Heap.SampleCount != 0 || resetSnap.CrashML.Valid {
		t.Fatalf("ResetESPHeapWatch did not clear state: %+v", resetSnap)
	}

	// 3. esp32s3_psram: Octal PSRAM bootloop UART + 450 ms sawtooth power fault.
	eng.SetScene(busdrv.SceneESP32S3PSRAMBootloop)
	beforePSRAM := eng.Events().LatestID()
	if err := eng.OpenUART("/dev/ttyACM0", 115200); err != nil {
		t.Fatalf("OpenUART: %v", err)
	}
	for i := range 64 {
		eng.TickOnce(t0.Add(time.Duration(i) * 200 * time.Millisecond))
	}
	psramFull := eng.Snapshot()
	if !psramFull.ESP.CrashML.Valid || psramFull.ESP.CrashML.Label != "Bootloop_PSRAM_Octal_Mismatch" {
		t.Fatalf("expected Bootloop_PSRAM_Octal_Mismatch, got %+v", psramFull.ESP.CrashML)
	}
	if !strings.Contains(psramFull.ESP.Prescription, "CONFIG_SPIRAM_MODE_OCT") {
		t.Fatalf("expected Octal PSRAM prescription, got %q", psramFull.ESP.Prescription)
	}
	if !psramFull.ESP.PowerML.Valid || !isESPPowerFaultLabel(psramFull.ESP.PowerML.Label) {
		t.Fatalf("expected ESP power fault on sawtooth bootloop, got %+v", psramFull.ESP.PowerML)
	}
	psramEvs := eng.PollEvents(beforePSRAM, 64)
	if !hasEventKind(psramEvs, EventESPCrash) || !hasEventKind(psramEvs, EventESPPowerFault) {
		t.Fatalf("expected both EventESPCrash and EventESPPowerFault on esp32s3_psram, got %+v", psramEvs)
	}
	if psramFull.Advisor.RiskLevel != LevelAlert {
		t.Fatalf("expected ALERT advisor risk on esp32s3_psram, got %+v", psramFull.Advisor)
	}

	// 4. esp32s3_nvs: Read-only eFuse Grade D -> NVS audit Grade F, STRICTLY REDACTED secrets!
	eng.SetScene(busdrv.SceneESP32S3NVSAudit)
	beforeNVS := eng.Events().LatestID()
	secAudit, _, err := eng.AuditESPEFuses("")
	if err != nil {
		t.Fatalf("AuditESPEFuses: %v", err)
	}
	if secAudit.Grade != "D" {
		t.Fatalf("expected Grade D before NVS scan on esp32s3_nvs, got %+v", secAudit)
	}
	nvsSnap, err := eng.InspectESPPartitions("", true)
	if err != nil {
		t.Fatalf("InspectESPPartitions(esp32s3_nvs): %v", err)
	}
	if !nvsSnap.NVSRisk.HighRisk || len(nvsSnap.NVSRisk.Findings) < 2 || nvsSnap.Security.Grade != "F" {
		t.Fatalf("expected Grade F + >=2 redacted NVS findings, got sec=%+v nvs=%+v", nvsSnap.Security, nvsSnap.NVSRisk)
	}
	for _, f := range nvsSnap.NVSRisk.Findings {
		if !strings.HasPrefix(f.RedactedValue, "[REDACTED len=") {
			t.Fatalf("PRIVACY VIOLATION: unredacted finding value %+v", f)
		}
	}
	nvsEvs := eng.PollEvents(beforeNVS, 32)
	if !hasEventKind(nvsEvs, EventESPSecurityRisk) {
		t.Fatalf("expected EventESPSecurityRisk on esp32s3_nvs, got %+v", nvsEvs)
	}
	// STRICT PRIVACY INVARIANT: Raw secrets from sim_rom.go MUST NOT leak in snapshot JSON or event JSON!
	fullSnapJSON, _ := json.Marshal(eng.Snapshot())
	evsJSON, _ := json.Marshal(nvsEvs)
	combined := string(fullSnapJSON) + string(evsJSON)
	for _, forbidden := range []string{"SuperSecretLabWiFi2026!", "tok_live_99182736"} {
		if strings.Contains(combined, forbidden) {
			t.Fatalf("PRIVACY VIOLATION: raw secret %q leaked into snapshot/events JSON!", forbidden)
		}
	}
}

func TestESPBackupFlashDoubleGateAndSandbox(t *testing.T) {
	eng, _, _ := newESPTestEngine(t, busdrv.SceneESP32S3Healthy, false)

	// 1. BackupESPFlash: bounded readback saved in esp_backups/ with matching SHA-256.
	dst, shaHex, err := eng.BackupESPFlash("", 0x8000, 4096, "pt_backup")
	if err != nil {
		t.Fatalf("BackupESPFlash: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil || len(raw) != 4096 {
		t.Fatalf("backup file read failed: err=%v len=%d", err, len(raw))
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != shaHex {
		t.Fatalf("SHA-256 mismatch: got %s want %s", shaHex, hex.EncodeToString(sum[:]))
	}
	if !strings.HasSuffix(dst, ".bin") || eng.Snapshot().ESP.LastBackupSHA != shaHex {
		t.Fatalf("unexpected backup metadata: dst=%q snap=%+v", dst, eng.Snapshot().ESP)
	}

	// Auto-generated filename works when filename == "".
	if autoDst, _, err := eng.BackupESPFlash("", 0x10000, 1024, ""); err != nil || autoDst == "" {
		t.Fatalf("BackupESPFlash auto filename failed: dst=%q err=%v", autoDst, err)
	}

	// Traversal & bounds rejections.
	if _, _, err := eng.BackupESPFlash("", 0, 1024, "../escape.bin"); err == nil {
		t.Fatal("expected path traversal rejection on BackupESPFlash")
	}
	if _, _, err := eng.BackupESPFlash("", 0, 0, "zero.bin"); !errors.Is(err, esp32.ErrTransferTooLarge) {
		t.Fatalf("expected ErrTransferTooLarge for len=0, got %v", err)
	}
	if _, _, err := eng.BackupESPFlash("", 0, esp32.MaxFlashTransferBytes+1, "huge.bin"); !errors.Is(err, esp32.ErrTransferTooLarge) {
		t.Fatalf("expected ErrTransferTooLarge for >16MiB, got %v", err)
	}

	// 2. WriteESPFlash: double-gate refusal MUST block before any I/O!
	fw := make([]byte, 2048)
	fw[0] = esp32.ESPImageMagic
	fw[1] = 2
	fw[2] = 0x02
	fw[3] = 0x3F
	copy(fw[64:], "ESP-IDF test firmware image")
	if _, err := eng.Store().SaveESPFile(busstore.CategoryFirmware, "app_v2.bin", fw); err != nil {
		t.Fatalf("SaveESPFile firmware: %v", err)
	}
	for _, tc := range []struct {
		name string
		hw   bool
		fl   bool
	}{
		{"both_false", false, false},
		{"hw_only", true, false},
		{"flash_only", false, true},
	} {
		t.Run("gate/"+tc.name, func(t *testing.T) {
			if _, err := eng.WriteESPFlash("", "app_v2.bin", 0x10000, true, false, tc.hw, tc.fl); !errors.Is(err, esp32.ErrSafetyGate) {
				t.Fatalf("expected ErrSafetyGate, got %v", err)
			}
		})
	}

	// Path traversal rejected even with both confirm flags.
	if _, err := eng.WriteESPFlash("", "../../etc/passwd", 0x10000, true, true, true, true); err == nil {
		t.Fatal("expected traversal rejection on WriteESPFlash")
	}

	// Non-0xE9 firmware refused unless allowRaw=true.
	rawBlob := []byte("NOT_AN_ESP_IMAGE_PAYLOAD_0123456789")
	if _, err := eng.Store().SaveESPFile(busstore.CategoryFirmware, "raw_nvs.bin", rawBlob); err != nil {
		t.Fatalf("SaveESPFile raw: %v", err)
	}
	if _, err := eng.WriteESPFlash("", "raw_nvs.bin", 0x9000, true, false, true, true); !errors.Is(err, esp32.ErrInvalidFirmware) {
		t.Fatalf("expected ErrInvalidFirmware when allowRaw=false, got %v", err)
	}
	if _, err := eng.WriteESPFlash("", "raw_nvs.bin", 0x9000, true, true, true, true); err != nil {
		t.Fatalf("WriteESPFlash allowRaw=true failed: %v", err)
	}

	// Valid 0xE9 flash from firmware/ with MD5 verification succeeds end-to-end!
	gotMD5, err := eng.WriteESPFlash("", "app_v2.bin", 0x10000, true, false, true, true)
	if err != nil {
		t.Fatalf("WriteESPFlash(app_v2.bin): %v", err)
	}
	wantMD5 := md5.Sum(fw)
	if gotMD5 != hex.EncodeToString(wantMD5[:]) {
		t.Fatalf("WriteESPFlash MD5 = %q, want %q", gotMD5, hex.EncodeToString(wantMD5[:]))
	}
	if eng.Snapshot().ESP.LastFlashFile != "app_v2.bin" {
		t.Fatalf("LastFlashFile = %q, want app_v2.bin", eng.Snapshot().ESP.LastFlashFile)
	}

	// Fallback load from esp_backups/ also works!
	if _, err := eng.WriteESPFlash("", "pt_backup.bin", 0x8000, true, true, true, true); err != nil {
		t.Fatalf("WriteESPFlash from esp_backups fallback failed: %v", err)
	}
}

func TestESPGoldenPowerProfileEnrollMatchAndClear(t *testing.T) {
	eng, _, _ := newESPTestEngine(t, busdrv.SceneESP32S3Healthy, true)
	t0 := time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC)

	// Enrolling before collecting any power telemetry returns an error.
	if _, err := eng.EnrollESPGoldenPower("too_early"); err == nil {
		t.Fatal("expected error enrolling golden power profile before telemetry")
	}

	for i := range 64 {
		eng.TickOnce(t0.Add(time.Duration(i) * 200 * time.Millisecond))
	}
	prof, err := eng.EnrollESPGoldenPower("s3_healthy_wifi")
	if err != nil {
		t.Fatalf("EnrollESPGoldenPower: %v", err)
	}
	if prof.Name != "s3_healthy_wifi" || prof.MeanMA <= 0 {
		t.Fatalf("unexpected enrolled profile: %+v", prof)
	}

	// Next tick matches against the enrolled golden profile (1-tick phase shift >= 0.75; full 10-tick cycle >= 0.95).
	eng.TickOnce(t0.Add(64 * 200 * time.Millisecond))
	snap := eng.Snapshot().ESP
	if len(snap.GoldenProfiles) != 1 || snap.GoldenMatchName != "s3_healthy_wifi" || snap.GoldenMatchSim < 0.75 {
		t.Fatalf("expected golden profile match, got name=%q sim=%.3f len=%d",
			snap.GoldenMatchName, snap.GoldenMatchSim, len(snap.GoldenProfiles))
	}
	for i := 1; i < 10; i++ {
		eng.TickOnce(t0.Add(time.Duration(64+i) * 200 * time.Millisecond))
	}
	snapCycle := eng.Snapshot().ESP
	if snapCycle.GoldenMatchSim < 0.95 {
		t.Fatalf("expected >=0.95 similarity after full 10-tick cycle, got %.3f", snapCycle.GoldenMatchSim)
	}

	// Empty name rejected by store.
	if _, err := eng.EnrollESPGoldenPower("   "); err == nil {
		t.Fatal("expected error enrolling blank profile name")
	}

	// Clear resets profiles & match fields.
	if err := eng.ClearESPGoldenPower(); err != nil {
		t.Fatalf("ClearESPGoldenPower: %v", err)
	}
	cleared := eng.Snapshot().ESP
	if len(cleared.GoldenProfiles) != 0 || cleared.GoldenMatchName != "" {
		t.Fatalf("ClearESPGoldenPower did not clear state: %+v", cleared)
	}
}

func TestESPUSBSWHostModeAdvisorHintAndNonESPUSB(t *testing.T) {
	// Case 1: Only /dev/ttyS0 visible -> USBHostHint = true -> INFO advisor hint emitted.
	sim := busdrv.NewSimTransport(busdrv.SceneBenchIdle)
	noUSB := &noUSBTransport{
		SimTransport: sim,
		ports:        []busdrv.UARTPortInfo{{Path: "/dev/ttyS0", Name: "Mini UART (ttyS0)", IsUSB: false}},
	}
	eng := NewEngine(noUSB, nil, nil, nil, nil, "", config.DefaultSettings())
	snap := eng.Snapshot()
	if snap.ESP.Connected || !snap.ESP.USBHostHint {
		t.Fatalf("expected Connected=false USBHostHint=true, got %+v", snap.ESP)
	}
	if snap.Advisor.RiskLevel != LevelOK {
		t.Fatalf("USBHostHint must be INFO (LevelOK), got %+v", snap.Advisor)
	}
	foundHint := false
	for _, h := range snap.Advisor.Hints {
		if h.Category == "ESP" && h.Severity == SevInfo && strings.Contains(h.Explanation, "USB-SW to HOST") {
			foundHint = true
		}
	}
	if !foundHint {
		t.Fatalf("expected USB-SW HOST INFO hint, got %+v", snap.Advisor.Hints)
	}

	// Case 2: Non-ESP USB device (u-blox GPS) -> Connected=false AND USBHostHint=false.
	noUSB.ports = []busdrv.UARTPortInfo{
		{Path: "/dev/ttyS0", IsUSB: false},
		{Path: "/dev/ttyUSB0", Name: "u-blox GPS", IsUSB: true, USBVID: "1546", USBPID: "01a7"},
	}
	if _, err := eng.RefreshUARTPorts(); err != nil {
		t.Fatalf("RefreshUARTPorts: %v", err)
	}
	snap2 := eng.Snapshot()
	if snap2.ESP.Connected || snap2.ESP.USBHostHint {
		t.Fatalf("non-ESP USB device should have Connected=false USBHostHint=false, got %+v", snap2.ESP)
	}

	// Case 3: OpenUART error propagates cleanly through ProbeESPChip / InspectESPPartitions / DiagnoseESPCrash / BackupESPFlash.
	noUSB.openErr = errors.New("permission denied")
	if _, err := eng.ProbeESPChip("/dev/ttyS0", esp32.ResetClassicUART); err == nil {
		t.Fatal("expected ProbeESPChip error when OpenUART fails")
	}
	if _, _, err := eng.AuditESPEFuses("/dev/ttyS0"); err == nil {
		t.Fatal("expected AuditESPEFuses error when OpenUART fails")
	}
	if _, err := eng.InspectESPPartitions("/dev/ttyS0", true); err == nil {
		t.Fatal("expected InspectESPPartitions error when OpenUART fails")
	}
	if _, err := eng.DiagnoseESPCrash("/dev/ttyS0", ""); err == nil {
		t.Fatal("expected DiagnoseESPCrash error when OpenUART fails")
	}
}

func TestESPFallbacksAndAdvisorPriorityMatrix(t *testing.T) {
	// 1. Crash fallback covering all 12 classes via tensor scalar flags and report hints.
	crashCases := []struct {
		name     string
		scalarIx int
		val      float32
		want     string
	}{
		{"healthy", -1, 0, "Healthy_Running_App"},
		{"brownout", 1, 1, "Bootloop_Brownout_PowerSag"},
		{"flash_mode", 8, 1, "Bootloop_Flash_Mode_Mismatch"},
		{"psram", 7, 1, "Bootloop_PSRAM_Octal_Mismatch"},
		{"heap_leak", 13, 0.2, "Memory_Leak_Heap_Exhaustion"},
		{"stack", 3, 1, "Stack_Overflow_Canary_Trip"},
		{"wdt", 2, 1, "Task_Or_Interrupt_WDT"},
		{"ptr", 4, 1, "Null_Or_Dangling_Ptr_Panic"},
		{"i2c_spi", 9, 1, "I2C_SPI_Peripheral_Hang"},
		{"wifi_rf", 10, 1, "WiFi_BLE_RF_Cal_Fail"},
		{"strap", 11, 1, "Strapping_Download_Trap"},
		{"ota", 12, 1, "Corrupt_OTA_Partition"},
	}
	for _, tc := range crashCases {
		t.Run("crash/"+tc.name, func(t *testing.T) {
			var feat [busml.ESPCrashChannels * busml.ESPCrashSeqLen]float32
			if tc.scalarIx >= 0 {
				feat[64+tc.scalarIx] = tc.val
			}
			res := fallbackESPCrashInfer(esp32.CrashReport{}, esp32.HeapMetrics{}, &feat)
			if !res.Valid || res.Label != tc.want {
				t.Fatalf("got %q want %q", res.Label, tc.want)
			}
			// Verify Advisor formats every non-healthy class cleanly.
			adv := ComputeAdvisor(EngineSnapshot{ESP: ESPSnapshot{
				CrashML: res,
				Crash:   esp32.CrashReport{TaskName: "net_task", ResolvedSymbols: []string{"app_main+0x14"}},
				Heap:    esp32.HeapMetrics{LeakSlopeKBMin: -5.5, EstOOMMin: 22},
			}})
			if tc.want != "Healthy_Running_App" && len(adv.Hints) == 0 {
				t.Fatalf("expected advisor hint for %s", tc.want)
			}
		})
	}
	// Leak-only fallback without tensor.
	if res := fallbackESPCrashInfer(esp32.CrashReport{}, esp32.HeapMetrics{LeakSlopeKBMin: -2.0}, nil); res.Label != "Memory_Leak_Heap_Exhaustion" {
		t.Fatalf("expected leak fallback, got %+v", res)
	}

	// 2. Power fallback covering all 8 classes.
	rep := func(v float32, n int) []float32 {
		s := make([]float32, n)
		for i := range s {
			s[i] = v
		}
		return s
	}
	saw := []float32{70, 120, 170, 220, 270, 320, 370, 415, 65, 115, 165, 215}
	wifi := []float32{40, 42, 40, 41, 210, 220, 42, 40, 41, 215}
	ble := []float32{30, 32, 30, 110, 30, 31, 115, 30, 30, 31}
	pwrCases := []struct {
		name string
		curr []float32
		volt []float32
		want string
	}{
		{"empty", nil, nil, "CPU_Active_Idle"},
		{"deep_sleep", rep(5, 12), rep(4180, 12), "Deep_Sleep_uA"},
		{"light_sleep", rep(45, 12), rep(4150, 12), "Light_Sleep_Beacon"},
		{"cpu_idle", rep(140, 12), rep(4120, 12), "CPU_Active_Idle"},
		{"wifi_burst", wifi, rep(4130, len(wifi)), "WiFi_TX_Burst"},
		{"ble_adv", ble, rep(4140, len(ble)), "BLE_Advertising"},
		{"sawtooth", saw, rep(3950, len(saw)), "Silent_Bootloop_Sawtooth"},
		{"runaway", append(rep(240, 10), 290, 280), rep(4050, 12), "Runaway_NoSleep_Bug"},
		{"overcurrent", rep(850, 10), rep(3500, 10), "Overcurrent_Short_Fault"},
	}
	var pFeat [busml.ESPPowerChannels * busml.ESPPowerSeqLen]float32
	for _, tc := range pwrCases {
		t.Run("power/"+tc.name, func(t *testing.T) {
			busml.ExtractESPPowerTensor(tc.curr, tc.volt, &pFeat)
			res := fallbackESPPowerInfer(tc.curr, tc.volt, &pFeat)
			if !res.Valid || res.Label != tc.want {
				t.Fatalf("got %q want %q", res.Label, tc.want)
			}
			if isESPPowerFaultLabel(res.Label) {
				adv := ComputeAdvisor(EngineSnapshot{ESP: ESPSnapshot{PowerML: res}})
				if len(adv.Hints) == 0 || adv.Hints[0].Category != "ESP" {
					t.Fatalf("expected ESP power advisor hint for %s, got %+v", res.Label, adv.Hints)
				}
			}
		})
	}

	// 3. Audit fallback covering all 10 classes.
	if res := fallbackESPAuditInfer(nil, esp32.NVSAudit{}, nil); res.Label != "Empty_Erased_FF" {
		t.Fatalf("expected Empty_Erased_FF for nil input, got %+v", res)
	}
	auditCases := []struct {
		name string
		set  func(sc []float32)
		want string
	}{
		{"idf", func(sc []float32) { sc[4] = 1; sc[5] = 1; sc[6] = 1 }, "ESP_IDF_App_Code"},
		{"arduino", func(sc []float32) { sc[7] = 1 }, "Arduino_Sketch"},
		{"mpy", func(sc []float32) { sc[8] = 1 }, "MicroPython_CircuitPython"},
		{"iot", func(sc []float32) { sc[9] = 1 }, "ESPHome_Tasmota_IoT"},
		{"nvs_secret", func(sc []float32) { sc[10] = 1; sc[11] = 1 }, "NVS_Plaintext_Secrets_Risk"},
		{"fs", func(sc []float32) { sc[12] = 1 }, "FATFS_LittleFS_SPIFFS"},
		{"encrypted", func(sc []float32) { sc[14] = 1 }, "Encrypted_Flash_Ciphertext"},
		{"boot2", func(sc []float32) { sc[13] = 1 }, "Bootloader_Stage2"},
		{"erased", func(sc []float32) { sc[3] = 0.99 }, "Empty_Erased_FF"},
		{"truncated", func(sc []float32) { sc[15] = 1 }, "Corrupt_Truncated_Image"},
	}
	for _, tc := range auditCases {
		t.Run("audit/"+tc.name, func(t *testing.T) {
			var aFeat [busml.ESPAuditChannels * busml.ESPAuditSeqLen]float32
			tc.set(aFeat[64:80])
			res := fallbackESPAuditInfer([]byte{1, 2, 3}, esp32.NVSAudit{}, &aFeat)
			if !res.Valid || res.Label != tc.want {
				t.Fatalf("got %q want %q", res.Label, tc.want)
			}
		})
	}
}

func TestESPNilDependencyGuards(t *testing.T) {
	eng := NewEngine(nil, nil, nil, nil, nil, "", config.DefaultSettings())
	eng.esp.golden = nil

	if _, err := eng.ProbeESPChip("", esp32.ResetAuto); err == nil {
		t.Fatal("expected error with nil transport on ProbeESPChip")
	}
	if _, _, err := eng.AuditESPEFuses(""); err == nil {
		t.Fatal("expected error with nil transport on AuditESPEFuses")
	}
	if _, err := eng.InspectESPPartitions("", true); err == nil {
		t.Fatal("expected error with nil transport on InspectESPPartitions")
	}
	if _, err := eng.DiagnoseESPCrash("", "missing.map"); err == nil {
		t.Fatal("expected error with nil store on DiagnoseESPCrash with symbolMapFile")
	}
	if _, err := eng.EnrollESPGoldenPower("x"); err == nil {
		t.Fatal("expected error with nil golden store")
	}
	if err := eng.ClearESPGoldenPower(); err == nil {
		t.Fatal("expected error with nil golden store")
	}
	if _, _, err := eng.BackupESPFlash("", 0, 1024, "b.bin"); err == nil {
		t.Fatal("expected error with nil transport/store on BackupESPFlash")
	}
	if _, err := eng.WriteESPFlash("", "a.bin", 0, true, false, true, true); err == nil {
		t.Fatal("expected error with nil transport/store on WriteESPFlash")
	}
}

func TestESPConcurrentRaceStress(t *testing.T) {
	eng, _, _ := newESPTestEngine(t, busdrv.SceneESP32S3CrashLeak, true)
	t0 := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)

	fw := make([]byte, 1024)
	fw[0] = esp32.ESPImageMagic
	if _, err := eng.Store().SaveESPFile(busstore.CategoryFirmware, "stress.bin", fw); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		eng.TickOnce(t0.Add(time.Duration(i) * 200 * time.Millisecond))
	}

	var wg sync.WaitGroup
	tasks := []func(){
		func() {
			for i := range 10 {
				eng.TickOnce(t0.Add(time.Duration(20+i) * 200 * time.Millisecond))
				_ = eng.Snapshot()
			}
		},
		func() {
			for range 6 {
				_, _ = eng.ProbeESPChip("", esp32.ResetAuto)
				_, _ = eng.InspectESPPartitions("", true)
			}
		},
		func() {
			for range 6 {
				_, _ = eng.DiagnoseESPCrash("", "")
				eng.ResetESPHeapWatch()
			}
		},
		func() {
			for range 4 {
				_, _, _ = eng.BackupESPFlash("", 0x8000, 1024, "race_bk.bin")
				_, _ = eng.EnrollESPGoldenPower("race_prof")
				_ = eng.PollEvents(0, 32)
			}
		},
	}
	for _, fn := range tasks {
		wg.Add(1)
		go func(f func()) {
			defer wg.Done()
			f()
		}(fn)
	}
	wg.Wait()
}

func hasEventKind(evs []BusEvent, kind string) bool {
	for _, ev := range evs {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}
