package ui

import (
	"strings"
	"testing"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/esp32"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
)

func TestESPTabAllThreeViewsAndKeybindings(t *testing.T) {
	h := newTestHarness(t, busdrv.SceneESP32S3NVSAudit)
	app := h.app

	// View 0: Chip & Security X-Ray (probe, audit, backup, action sheet).
	app.SetTab(TabESP)
	app.SetESPSubView(0)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // PROBE + NVS inspect
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // AUDIT eFuses
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // BKUP 4KB flash
	app.Render()
	if app.Snapshot().ESP.Chip.Family != "ESP32-S3" {
		t.Fatalf("Chip.Family = %q, want ESP32-S3", app.Snapshot().ESP.Chip.Family)
	}
	if app.Snapshot().ESP.LastBackupFile == "" {
		t.Fatal("expected LastBackupFile to be populated after [6] BKUP")
	}

	// Smart Action Sheet on TabESP.
	app.HandleKey(input.KeyEvent{Action: input.KeyEnter})
	if !app.nav.ActionOpen {
		t.Fatal("Enter on TabESP should open Smart Action Sheet")
	}
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeyBack})

	// View 1: Crash Doctor & Heap Leak.
	h.eng.SetScene(busdrv.SceneESP32S3CrashLeak)
	_ = h.eng.OpenUART("/dev/ttyACM0", 115200)
	app.HandleKey(input.KeyEvent{Rune: 'v'}) // cycle 0 -> 1
	if app.esp.SubView != 1 {
		t.Fatalf("SubView = %d, want 1", app.esp.SubView)
	}
	for range 3 {
		app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // DIAG
	}
	app.Render()
	if !app.Snapshot().ESP.Crash.HasCrash {
		t.Fatal("expected Crash.HasCrash after SceneESP32S3CrashLeak diagnostics")
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // RSET heap/crash
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // CLR heap/crash

	// View 2: Power & Sleep Profiler (enroll golden on healthy, regress on bootloop, clear).
	h.eng.SetScene(busdrv.SceneESP32S3Healthy)
	h.pump(66)
	app.HandleKey(input.KeyEvent{Action: input.KeySoft5}) // cycle 1 -> 2
	if app.esp.SubView != 2 {
		t.Fatalf("SubView = %d, want 2", app.esp.SubView)
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft4}) // PROF tick
	app.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // ENRL golden
	app.Render()
	if len(app.Snapshot().ESP.GoldenProfiles) == 0 {
		t.Fatal("expected enrolled Golden Power Profile after [6] ENRL")
	}
	h.eng.SetScene(busdrv.SceneESP32S3PSRAMBootloop)
	h.pump(66)
	app.Render()
	app.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // CLR golden
	app.Render()

	// Left/Right/Back navigation on TabESP.
	app.HandleKey(input.KeyEvent{Action: input.KeyLeft})  // 2 -> 1
	app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // 1 -> 2
	app.HandleKey(input.KeyEvent{Action: input.KeyBack})  // 2 -> 0
	if app.esp.SubView != 0 || app.Tab() != TabESP {
		t.Fatalf("Back from SubView 2 should return to SubView 0 on TabESP, got tab=%v sub=%d", app.Tab(), app.esp.SubView)
	}
	app.HandleKey(input.KeyEvent{Action: input.KeySoft8}) // NEXT tab
}

func TestESPUINilEngineAndEdgeFormatting(t *testing.T) {
	// Zero-value / nil engine must never panic on any ESP action.
	app := NewApp(nil, nil, nil, "")
	app.SetTab(TabESP)
	app.onESPTabEntered()
	app.runESPInspect()
	app.runESPAuditEFuses()
	app.runESPBackup()
	app.runESPDiagnose()
	app.runESPResetHeap()
	app.runESPProfileTick()
	app.runESPEnrollGolden()
	app.runESPClearGolden()
	app.SetESPSubView(-1)
	if app.esp.SubView != 2 {
		t.Fatalf("SetESPSubView(-1) = %d, want 2", app.esp.SubView)
	}

	// Verify strict NVS redaction invariant: raw secret text must NEVER pass safeRedactedLabel.
	if got := safeRedactedLabel("SuperSecretPassword123"); got != "[REDACTED]" {
		t.Fatalf("safeRedactedLabel leaked secret: %q", got)
	}
	if got := safeRedactedLabel("[REDACTED len=14]"); got != "[REDACTED len=14]" {
		t.Fatalf("safeRedactedLabel mangled valid redaction: %q", got)
	}

	// Table-driven formatting coverage across all ESP states & badges.
	usbTests := []struct {
		name string
		snap busengine.ESPSnapshot
		want string
	}{
		{"host_hint", busengine.ESPSnapshot{USBHostHint: true}, "USB-SW:HOST?"},
		{"s3_native_vidpid", busengine.ESPSnapshot{IsS3Native: true, USBVID: "303a", USBPID: "1001"}, "303a:1001"},
		{"s3_native_default", busengine.ESPSnapshot{IsS3Native: true}, "303a:1001"},
		{"usb_uart", busengine.ESPSnapshot{Connected: true, USBVID: "10c4", USBPID: "ea60"}, "10c4:ea60"},
		{"plain_uart", busengine.ESPSnapshot{Connected: true}, "UART"},
		{"disconnected", busengine.ESPSnapshot{}, ""},
	}
	for _, tc := range usbTests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := formatESPUSBBadge(tc.snap)
			if got != tc.want {
				t.Errorf("formatESPUSBBadge = %q, want %q", got, tc.want)
			}
		})
	}

	powerLabels := []string{
		"Silent_Bootloop_Sawtooth", "Runaway_NoSleep_Bug", "Overcurrent_Short_Fault",
		"WiFi_TX_Burst", "Deep_Sleep_Healthy", "Light_Sleep_Healthy",
		"BLE_Adv_Beacon", "Active_CPU_Idle", "", "Custom_State",
	}
	for _, lbl := range powerLabels {
		if espPowerPillText(lbl) == "" {
			t.Errorf("espPowerPillText(%q) returned empty", lbl)
		}
		_ = espPowerStateColor(lbl)
	}

	// Exercise synthetic snapshots on Canvas for USBHostHint, ResolvedSymbols, Healthy, Golden MATCH, and AI 6-model view.
	canvas, err := fb.NewCanvas("")
	if err != nil {
		t.Fatalf("NewCanvas: %v", err)
	}
	app2 := NewApp(nil, canvas, nil, "")
	app2.snap.ESP = busengine.ESPSnapshot{
		USBHostHint: true,
		Chip: esp32.ChipInfo{
			Valid: true, Family: "ESP32-S3", Revision: "v0.2",
			FlashSizeMB: 16, PSRAMSizeMB: 8, PSRAMMode: "OPI",
		},
		Security: esp32.SecurityAudit{
			SecureBootV2: true, FlashEncryption: true,
			USBJTAGDisabled: true, DownloadModeDis: true, Grade: "A",
		},
		Partitions: []esp32.PartitionEntry{
			{Name: "nvs", Type: 0x01, SubType: 0x02, Size: 0x6000},
			{Name: "ota_0", Type: 0x00, SubType: 0x10, Size: 0x180000},
			{Name: "ota_1", Type: 0x00, SubType: 0x11, Size: 0x180000},
			{Name: "spiffs", Type: 0x01, SubType: 0x82, Size: 0x80000},
			{Name: "otadata", Type: 0x01, SubType: 0x00, Size: 0x2000},
		},
		NVSRisk: esp32.NVSAudit{
			HighRisk: true,
			Findings: []esp32.NVSSecretFinding{
				{Namespace: "wifi", Key: "sta.pswd", RedactedValue: "RAW_MUST_NOT_APPEAR"},
				{Namespace: "mqtt", Key: "api_key", RedactedValue: "[REDACTED len=16]"},
			},
		},
		Crash: esp32.CrashReport{
			HasCrash: true, Core: 1, Exception: "LoadProhibited",
			PC: 0x4200841a, ExcVAddr: 0x14, PanicCount: 2,
			ResolvedSymbols: []string{"app_worker_parse+0x1a"},
		},
		CrashML: busml.ESPCrashResult{Valid: true, Label: "Null_Or_Dangling_Ptr_Panic", Confidence: 0.94, Severity: 0.85},
		PowerML: busml.ESPPowerResult{Valid: true, Label: "Deep_Sleep_Healthy", Confidence: 0.97},
		AuditML: busml.ESPAuditResult{Valid: true, Label: "NVS_Plaintext_Secrets_Risk", Confidence: 0.91, SecretRisk: 0.88},
		GoldenMatchName: "S3_Gold_1",
		GoldenMatchSim:  0.98,
		GoldenDeltaPct:  2.0,
	}
	strip, _ := formatNVSRiskStrip(app2.snap.ESP)
	if strings.Contains(strip, "RAW_MUST_NOT_APPEAR") || !strings.Contains(strip, "[REDACTED]") {
		t.Fatalf("NVS strip failed privacy redaction: %q", strip)
	}
	if badge, _ := formatGoldenMatchBadge(app2.snap.ESP); !strings.HasPrefix(badge, "MATCH") {
		t.Fatalf("expected MATCH golden badge, got %q", badge)
	}
	app2.SetTab(TabESP)
	for sub := range espViewCount {
		app2.SetESPSubView(sub)
		app2.Render()
	}
	// Also render AI Advisor with both live status and SHA256 focus mode + ESP hint action.
	app2.snap.Advisor.Hints = []busengine.AdvisorHint{{Category: "ESP", Severity: busengine.SevCritical, Title: "ESP Fault"}}
	app2.SetTab(TabAI)
	app2.Render()
	app2.ai.ModelFocus = true
	app2.Render()
	app2.runSelectedHintAction()
	if app2.Tab() != TabESP {
		t.Fatalf("ESP Advisor hint action switched to %v, want TabESP", app2.Tab())
	}
	// Render all 8 Wiring pages (including CardputerZero silhouettes & ESP32-S3 Pinout) + [W] shortcut & MUX/G5V toggles.
	for _, srcTab := range []Tab{TabESP, TabUART, TabI2C, TabSPI, TabLogic} {
		app2.SetTab(srcTab)
		app2.HandleKey(input.KeyEvent{Rune: 'w'})
		if app2.Tab() != TabWiring {
			t.Fatalf("[W] shortcut from %v switched to %v, want TabWiring", srcTab, app2.Tab())
		}
		app2.Render()
	}
	for pg := range wiringPageCount {
		app2.SetWiringPage(pg)
		app2.Render()
	}
	app2.HandleKey(input.KeyEvent{Action: input.KeySoft6}) // toggle Grove MUX UART/I2C
	app2.HandleKey(input.KeyEvent{Action: input.KeySoft7}) // toggle Grove 5V
	app2.Render()
	// Exercise out-of-range missionSpecFor fallback and openMissionDest for all 3 ESP missions.
	_ = missionSpecFor(MissionKind(99))
	for _, mk := range []MissionKind{MissionESPChip, MissionESPCrash, MissionESPPower} {
		app2.openMissionDest(mk, TabESP)
	}
}
