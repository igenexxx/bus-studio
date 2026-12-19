package esp32

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type modemStep struct {
	dtr, rts bool
}

// mockLink connects SerialLink directly to a SimROMResponder and records modem transitions.
type mockLink struct {
	rom       *SimROMResponder
	rxBuf     []byte
	modem     []modemStep
	writeErr  error
	readErr   error
	modemErr  error
	dropReply bool
}

func (m *mockLink) ReadUART(max int) ([]byte, error) {
	if m.readErr != nil {
		return nil, m.readErr
	}
	if len(m.rxBuf) == 0 {
		return nil, nil
	}
	n := min(max, len(m.rxBuf))
	out := append([]byte(nil), m.rxBuf[:n]...)
	m.rxBuf = m.rxBuf[n:]
	return out, nil
}

func (m *mockLink) WriteUART(data []byte) (int, error) {
	if m.writeErr != nil {
		return 0, m.writeErr
	}
	if m.rom != nil && !m.dropReply {
		if resp := m.rom.HandleSLIP(data); len(resp) > 0 {
			m.rxBuf = append(m.rxBuf, resp...)
		}
	}
	return len(data), nil
}

func (m *mockLink) SetUARTModemLines(dtr, rts bool) error {
	if m.modemErr != nil {
		return m.modemErr
	}
	m.modem = append(m.modem, modemStep{dtr: dtr, rts: rts})
	return nil
}

func TestSLIPCodecAndCommandFraming(t *testing.T) {
	payload := []byte{0x00, 0x08, 0xC0, 0xDB, 0xDC, 0xDD, 0xFF, 0x42}
	encoded := EncodeSLIP(payload)
	if encoded[0] != slipEnd || encoded[len(encoded)-1] != slipEnd {
		t.Fatalf("missing SLIP delimiters: %x", encoded)
	}
	// Prepend noise and extra 0xC0 delimiter to verify framing resynchronization.
	noisy := append([]byte{0x11, 0x22, slipEnd}, encoded...)
	decoded, err := DecodeSLIP(noisy)
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatalf("DecodeSLIP = (%x, %v), want %x", decoded, err, payload)
	}

	if cs := XORChecksum([]byte{0x01, 0x02, 0x04}); cs != (0xEF ^ 0x01 ^ 0x02 ^ 0x04) {
		t.Errorf("XORChecksum = 0x%x", cs)
	}

	// Real ESP32-S3 ROM SPI_ATTACH (0x0D) returns 4-byte status trailer [0x00, 0x00, 0xFF, 0xFF].
	rawS3 := make([]byte, 12)
	rawS3[0], rawS3[1] = 0x01, OpSPIAttach
	rawS3[2], rawS3[3] = 4, 0
	rawS3[8], rawS3[9], rawS3[10], rawS3[11] = 0x00, 0x00, 0xFF, 0xFF
	if got, err := ParseResponse(EncodeSLIP(rawS3)); err != nil || got.Status != 0 || got.ErrCode != 0 || len(got.Data) != 0 {
		t.Fatalf("ParseResponse(ESP32-S3 4-byte status) = (%+v, %v), want status=0 err=nil", got, err)
	}

	// Adversarial malformed SLIP frames.
	badFrames := []struct {
		name  string
		frame []byte
		want  error
	}{
		{"empty", nil, ErrSLIPTruncated},
		{"no_end", []byte{0xC0, 0x01, 0x02}, ErrSLIPTruncated},
		{"only_delims", []byte{0xC0, 0xC0, 0xC0}, ErrSLIPTruncated},
		{"dangling_esc", []byte{0xC0, 0xDB}, ErrSLIPEscape},
		{"bad_esc_code", []byte{0xC0, 0xDB, 0x99, 0xC0}, ErrSLIPEscape},
	}
	for _, tc := range badFrames {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeSLIP(tc.frame); !errors.Is(err, tc.want) {
				t.Errorf("DecodeSLIP(%x) err = %v, want %v", tc.frame, err, tc.want)
			}
		})
	}

	// ParseResponse error cases: short packet, wrong direction, truncated body, non-zero status.
	if _, err := ParseResponse(EncodeSLIP([]byte{1, 2})); !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("short response err = %v, want ErrInvalidResponse", err)
	}
	if _, err := ParseResponse(EncodeSLIP([]byte{0x00, 0x08, 0, 0, 0, 0, 0, 0})); !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("wrong dir err = %v, want ErrInvalidResponse", err)
	}
	if _, err := ParseResponse(EncodeSLIP([]byte{0x01, 0x08, 10, 0, 0, 0, 0, 0, 1})); !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("truncated payload err = %v, want ErrInvalidResponse", err)
	}
	failResp := buildSimResponse(OpReadReg, 0, nil, 1, 0x05)
	if _, err := ParseResponse(failResp); !errors.Is(err, ErrROMCommandFailed) {
		t.Errorf("non-zero status err = %v, want ErrROMCommandFailed", err)
	}
}

func TestResetSequencesS3NativeVsClassicAndHardReset(t *testing.T) {
	if ResetS3NativeUSB.String() != "s3_usb_jtag" || ResetMode(99).String() != "auto" {
		t.Error("unexpected ResetMode.String()")
	}
	for _, tc := range []struct {
		in   string
		want ResetMode
		ok   bool
	}{
		{"auto", ResetAuto, true},
		{"s3_usb_jtag", ResetS3NativeUSB, true},
		{"classic", ResetClassicUART, true},
		{"normal", ResetNormal, true},
		{"invalid_mode", ResetAuto, false},
	} {
		got, ok := ParseResetMode(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseResetMode(%q) = (%v,%v), want (%v,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if ResolveResetMode(ResetAuto, true) != ResetS3NativeUSB || ResolveResetMode(ResetAuto, false) != ResetClassicUART {
		t.Error("ResolveResetMode mismatch")
	}
	if ResolveResetMode(ResetNormal, true) != ResetNormal {
		t.Error("ResolveResetMode should preserve explicit mode")
	}

	// Nil link & unknown mode guards.
	if err := EnterBootloader(nil, ResetAuto, -1); !errors.Is(err, ErrNilLink) {
		t.Errorf("nil link err = %v", err)
	}
	if err := HardReset(nil, -1); !errors.Is(err, ErrNilLink) {
		t.Errorf("HardReset nil err = %v", err)
	}

	// Exact S3 Native USB sequence: (0,0) -> (1,0) -> (0,1) -> (0,0).
	s3Link := &mockLink{}
	if err := EnterBootloader(s3Link, ResetS3NativeUSB, -1); err != nil {
		t.Fatal(err)
	}
	wantS3 := []modemStep{{false, false}, {true, false}, {false, true}, {false, false}}
	if len(s3Link.modem) != len(wantS3) {
		t.Fatalf("S3 sequence len = %d, want %d: %+v", len(s3Link.modem), len(wantS3), s3Link.modem)
	}
	for i := range wantS3 {
		if s3Link.modem[i] != wantS3[i] {
			t.Errorf("S3 step[%d] = %+v, want %+v", i, s3Link.modem[i], wantS3[i])
		}
	}

	// Exact Classic UART sequence: (0,1) -> (1,0) -> (0,0).
	clLink := &mockLink{}
	if err := EnterBootloader(clLink, ResetClassicUART, -1); err != nil {
		t.Fatal(err)
	}
	wantCl := []modemStep{{false, true}, {true, false}, {false, false}}
	if len(clLink.modem) != len(wantCl) {
		t.Fatalf("Classic sequence = %+v, want %+v", clLink.modem, wantCl)
	}
	for i := range wantCl {
		if clLink.modem[i] != wantCl[i] {
			t.Errorf("Classic step[%d] = %+v, want %+v", i, clLink.modem[i], wantCl[i])
		}
	}

	// Normal/HardReset sequence: (0,1) -> (0,0) and modem error propagation.
	normLink := &mockLink{}
	if err := EnterBootloader(normLink, ResetNormal, time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if len(normLink.modem) != 2 || !normLink.modem[0].rts || normLink.modem[1].rts {
		t.Fatalf("HardReset sequence = %+v", normLink.modem)
	}
	errLink := &mockLink{modemErr: errors.New("ioctl fail")}
	if err := EnterBootloader(errLink, ResetAuto, -1); err == nil {
		t.Error("expected modem error propagation")
	}
	if err := EnterBootloader(normLink, ResetMode(77), -1); err == nil {
		t.Error("expected unknown reset mode error")
	}
}

func TestChipMagicEFusesGradesAndProbeROM(t *testing.T) {
	magics := map[uint32]string{
		MagicESP32S3:   "ESP32-S3",
		MagicESP32:     "ESP32",
		MagicESP32S2:   "ESP32-S2",
		MagicESP32C3:   "ESP32-C3",
		MagicESP32C3v7: "ESP32-C3",
		MagicESP32C6:   "ESP32-C6",
		MagicESP32H2:   "ESP32-H2",
		0xDEADBEEF:     "Unknown (0xdeadbeef)",
	}
	for m, want := range magics {
		if got := DecodeChipMagic(m); got != want {
			t.Errorf("DecodeChipMagic(0x%08x) = %q, want %q", m, got, want)
		}
	}

	// Grade A..F coverage.
	gradeCases := []struct {
		name string
		sec  SecurityAudit
		nvs  NVSAudit
		want string
	}{
		{"A", SecurityAudit{SecureBootV2: true, FlashEncryption: true, DownloadModeDis: true}, NVSAudit{}, "A"},
		{"B", SecurityAudit{SecureBootV2: true, FlashEncryption: true}, NVSAudit{}, "B"},
		{"C", SecurityAudit{SecureBootV2: true}, NVSAudit{}, "C"},
		{"D", SecurityAudit{}, NVSAudit{}, "D"},
		{"F", SecurityAudit{}, NVSAudit{HighRisk: true, Findings: []NVSSecretFinding{{Namespace: "wifi", Key: "sta.pswd", RedactedValue: "[REDACTED len=12]"}}}, "F"},
	}
	for _, tc := range gradeCases {
		got := EvaluateESPSecurityGrade(tc.sec, tc.nvs)
		if got.Grade != tc.want || got.Summary == "" {
			t.Errorf("grade case %s = %+v, want %s", tc.name, got, tc.want)
		}
	}

	// ProbeChipROM end-to-end on healthy (Grade A) and NVS (Grade D before NVS audit) scenes.
	linkOK := &mockLink{rom: NewSimROMResponder("esp32s3_ok")}
	info, sec, err := ProbeChipROM(linkOK, true)
	if err != nil {
		t.Fatalf("ProbeChipROM ok: %v", err)
	}
	if !info.Valid || info.Family != "ESP32-S3" || info.MAC != "34:85:18:AB:CD:EF" ||
		info.FlashSizeMB != 16 || info.PSRAMSizeMB != 8 || info.PSRAMMode != "Octal" || !info.NativeUSB {
		t.Fatalf("unexpected ChipInfo: %+v", info)
	}
	if sec.Grade != "A" || !sec.SecureBootV2 || !sec.FlashEncryption || !sec.DownloadModeDis {
		t.Fatalf("unexpected hardened SecurityAudit: %+v", sec)
	}

	// Non-S3 chip probe (ESP32-C3).
	c3ROM := NewSimROMResponder("esp32s3_nvs")
	c3ROM.regs[RegChipMagic] = MagicESP32C3
	c3Info, c3Sec, err := ProbeChipROM(&mockLink{rom: c3ROM}, false)
	if err != nil || c3Info.Family != "ESP32-C3" || c3Sec.Grade != "D" {
		t.Fatalf("ESP32-C3 probe = (%+v, %+v, %v)", c3Info, c3Sec, err)
	}

	// Nil link & timeout failure paths.
	if _, _, err := ProbeChipROM(nil, true); !errors.Is(err, ErrNilLink) {
		t.Errorf("nil ProbeChipROM err = %v", err)
	}
	if err := Sync(&mockLink{dropReply: true}, 20*time.Millisecond); !errors.Is(err, ErrSyncFailed) {
		t.Errorf("timeout Sync err = %v, want ErrSyncFailed", err)
	}
	if _, err := ReadReg(nil, RegChipMagic, 10*time.Millisecond); !errors.Is(err, ErrNilLink) {
		t.Errorf("nil ReadReg err = %v", err)
	}
}

func TestPartitionsImageHeaderNVSRedactionAndAuditTensor(t *testing.T) {
	rom := NewSimROMResponder("esp32s3_nvs")

	// Partition table with valid MD5.
	parts, md5OK := ParsePartitionTable(rom.flash[0x8000:0x9000])
	if !md5OK || len(parts) != 4 || parts[0].Name != "nvs" || parts[0].TypeName != "data/nvs" || parts[2].TypeName != "app/ota_0" {
		t.Fatalf("ParsePartitionTable = (%+v, md5OK=%v)", parts, md5OK)
	}
	// Corrupt MD5 fails verification cleanly.
	corruptPT := append([]byte(nil), rom.flash[0x8000:0x9000]...)
	corruptPT[150] ^= 0xFF
	if _, ok := ParsePartitionTable(corruptPT); ok {
		t.Error("corrupt partition table MD5 should return false")
	}

	// Image header + esp_app_desc_t parsing.
	appDesc := ParseESPImageHeader(rom.flash[0x10000:0x10200])
	if !appDesc.Valid || appDesc.ProjectName != "cardputer_sensor_node" || appDesc.IDFVersion != "v5.3.1" ||
		appDesc.FlashMode != "DIO" || appDesc.FlashFreqMHz != 80 {
		t.Fatalf("ParseESPImageHeader = %+v", appDesc)
	}
	if ParseESPImageHeader([]byte{0x00, 0x01}).Valid {
		t.Error("invalid magic must return Valid=false")
	}

	// NVS plaintext scan + STRICT PRIVACY INVARIANT verification.
	nvsRaw := rom.flash[0x9000:0xA000]
	audit := ScanNVSPlaintextRisk(nvsRaw)
	if !audit.HighRisk || len(audit.Findings) < 2 || len(audit.Namespaces) < 2 {
		t.Fatalf("ScanNVSPlaintextRisk = %+v", audit)
	}
	for _, f := range audit.Findings {
		if !strings.HasPrefix(f.RedactedValue, "[REDACTED len=") || !strings.HasSuffix(f.RedactedValue, "]") {
			t.Fatalf("privacy violation! RedactedValue = %q", f.RedactedValue)
		}
		if strings.Contains(f.RedactedValue, "SuperSecret") || strings.Contains(f.RedactedValue, "tok_live") {
			t.Fatalf("CRITICAL PRIVACY LEAK in %+v", f)
		}
	}
	if ScanNVSPlaintextRisk(nil).HighRisk {
		t.Error("nil slice must not be HighRisk")
	}

	// ExtractAuditTensor: exact Domain 28 [2, 64] feature verification + 0-alloc check!
	var tensor [2 * 64]float32
	ExtractAuditTensor(nvsRaw, &tensor)
	if tensor[64+10] != 1.0 || tensor[64+11] != 1.0 {
		t.Errorf("expected nvs_page_hdr=1 & secret_key_marker=1, got [10]=%v [11]=%v", tensor[64+10], tensor[64+11])
	}
	var histSum float32
	for i := range 64 {
		histSum += tensor[i]
	}
	if math.Abs(float64(histSum-1.0)) > 1e-4 {
		t.Errorf("histogram sum = %f, want 1.0", histSum)
	}

	// Verify ESP-IDF app tensor and high-entropy encrypted tensor and truncated tensor.
	idfImg := append([]byte(nil), rom.flash[0x10000:0x10200]...)
	idfImg = append(idfImg, []byte("ESP-IDF FreeRTOS app_main")...)
	ExtractAuditTensor(idfImg, &tensor)
	if tensor[64+4] != 1.0 || tensor[64+5] != 1.0 || tensor[64+6] != 1.0 {
		t.Errorf("ESP-IDF markers mismatch: e9=%v desc=%v idf=%v", tensor[64+4], tensor[64+5], tensor[64+6])
	}

	// Uniform 256-byte distribution has entropy == 8.0 (> 7.5).
	enc := make([]byte, 512)
	for i := range enc {
		enc[i] = byte(i & 0xFF)
	}
	ExtractAuditTensor(enc, &tensor)
	if tensor[64+14] != 1.0 || tensor[64+0] < 0.99 {
		t.Errorf("high entropy flags mismatch: ent=%v gt75=%v", tensor[64+0], tensor[64+14])
	}

	// Zero-allocation assertion on ExtractAuditTensor.
	if allocs := testing.AllocsPerRun(50, func() { ExtractAuditTensor(nvsRaw, &tensor) }); allocs != 0 {
		t.Fatalf("ExtractAuditTensor allocated %.1f allocs/run, want 0", allocs)
	}
	ExtractAuditTensor(nil, &tensor)
	ExtractAuditTensor(nvsRaw, nil)
}

func TestCrashDoctorSymbolsHeapRegressionAndTensor(t *testing.T) {
	// Write a temporary GNU ld .map file and load it via LoadMapFile.
	mapPath := filepath.Join(t.TempDir(), "app.map")
	mapText := strings.Join([]string{
		" .text.sensor_read",
		"                0x42008400       0x40 build/sensor.o",
		"                0x42008400                sensor_read_i2c",
		"                0x42009100                app_worker_loop",
		"4200a400 T main_task",
	}, "\n")
	if err := os.WriteFile(mapPath, []byte(mapText), 0o600); err != nil {
		t.Fatal(err)
	}
	syms, err := LoadMapFile(mapPath)
	if err != nil || syms.Len() != 3 {
		t.Fatalf("LoadMapFile = (len=%d, %v)", syms.Len(), err)
	}
	if got := syms.Resolve(0x42008417); got != "sensor_read_i2c+0x17" {
		t.Errorf("Resolve(0x42008417) = %q, want sensor_read_i2c+0x17", got)
	}
	if got := syms.Resolve(0x42009100); got != "app_worker_loop+0x0" {
		t.Errorf("Resolve exact = %q", got)
	}
	if got := syms.Resolve(0x3F000000); got != "0x3f000000" {
		t.Errorf("Resolve below table = %q", got)
	}
	if got := (*SymbolTable)(nil).Resolve(0x42008400); got != "0x42008400" {
		t.Errorf("nil SymbolTable.Resolve = %q", got)
	}
	if _, err := LoadMapFile(filepath.Join(t.TempDir(), "missing.map")); err == nil {
		t.Error("expected missing map file error")
	}

	// Feed leaking heap + Xtensa LX7 LoadProhibited panic dump via chunked IngestBytes.
	doc := NewCrashDoctor()
	doc.SetSymbols(syms)
	logStream := strings.Join([]string{
		"I (0) app: free_heap=248320 psram_free=7912448",
		"I (60000) app: free_heap=241766 psram_free=7912448",
		"I (120000) app: free_heap=235212 psram_free=7912448",
		"I (180000) app: free_heap=228658 psram_free=7912448",
		"Guru Meditation Error: Core  1 panic'ed (LoadProhibited). Exception was unhandled.",
		"PC      : 0x4200841a  PS      : 0x00060a30",
		"EXCCAUSE: 0x0000001c  EXCVADDR: 0x00000014",
		"Backtrace: 0x42008417:0x3fcb1200 0x42009120:0x3fcb1230",
		"",
	}, "\r\n")
	// Split mid-line to verify partialLine reassembly.
	doc.IngestBytes([]byte(logStream[:55]))
	doc.IngestBytes([]byte(logStream[55:]))

	rep := doc.Report()
	if !rep.HasCrash || rep.Core != 1 || rep.Exception != "LoadProhibited" ||
		rep.ExcCause != 0x1c || rep.PC != 0x4200841a || rep.ExcVAddr != 0x14 || rep.PanicCount != 1 {
		t.Fatalf("unexpected CrashReport: %+v", rep)
	}
	if len(rep.ResolvedSymbols) != 2 || rep.ResolvedSymbols[0] != "sensor_read_i2c+0x17" || rep.ResolvedSymbols[1] != "app_worker_loop+0x20" {
		t.Fatalf("ResolvedSymbols = %+v", rep.ResolvedSymbols)
	}
	hp := doc.Heap()
	if hp.SampleCount != 4 || hp.PSRAMFreeB != 7912448 || math.Abs(float64(hp.LeakSlopeKBMin-(-6.4))) > 0.05 || hp.EstOOMMin <= 0 {
		t.Fatalf("unexpected HeapMetrics: %+v", hp)
	}

	// Verify ExtractCrashTensor exact Domain 26 [2, 64] scalars and 0 allocations.
	var crashX [2 * 64]float32
	ExtractCrashTensor(doc, &crashX)
	if crashX[64+4] != 1.0 || crashX[64+5] != 1.0 || crashX[64+13] < 0.30 || crashX[64+15] != 0.2 {
		t.Errorf("unexpected crash scalars: load=%v null=%v slope=%v panic=%v",
			crashX[64+4], crashX[64+5], crashX[64+13], crashX[64+15])
	}
	if allocs := testing.AllocsPerRun(50, func() { ExtractCrashTensor(doc, &crashX) }); allocs != 0 {
		t.Fatalf("ExtractCrashTensor allocated %.1f allocs/run, want 0", allocs)
	}

	// Verify all 12 Domain 26 classes have distinct, actionable prescriptions + fault marker branches.
	allClasses := []string{
		"Healthy_Running_App", "Bootloop_Brownout_PowerSag", "Bootloop_Flash_Mode_Mismatch",
		"Bootloop_PSRAM_Octal_Mismatch", "Memory_Leak_Heap_Exhaustion", "Stack_Overflow_Canary_Trip",
		"Task_Or_Interrupt_WDT", "Null_Or_Dangling_Ptr_Panic", "I2C_SPI_Peripheral_Hang",
		"WiFi_BLE_RF_Cal_Fail", "Strapping_Download_Trap", "Corrupt_OTA_Partition",
	}
	for _, cls := range allClasses {
		if rx := PrescriptionForClass(cls); len(rx) < 20 {
			t.Errorf("PrescriptionForClass(%q) too short: %q", cls, rx)
		}
	}
	if PrescriptionForClass("UnknownClass") == "" {
		t.Error("default prescription must be non-empty")
	}

	// Exercise remaining fault markers via Reset().
	markerLines := []struct {
		line string
		want string
	}{
		{"rst:0xf (BROWNOUT_RESET),boot:0x8 (SPI_FAST_FLASH_BOOT)\nBrownout detector was triggered", "Bootloop_Brownout_PowerSag"},
		{"E (128) octal_psram: PSRAM ID read error: 0xffffffff\nabort() was called at PC 0x40378c12 on core 0", "Bootloop_PSRAM_Octal_Mismatch"},
		{"***ERROR*** A stack overflow in task sensor_task has been detected.", "Stack_Overflow_Canary_Trip"},
		{"E (10512) task_wdt: Task watchdog got triggered", "Task_Or_Interrupt_WDT"},
		{"invalid header: 0xffffffff", "Bootloop_Flash_Mode_Mismatch"},
		{"E (98) esp_image: Checksum failed", "Corrupt_OTA_Partition"},
		{"rst:0x1 (POWERON),boot:0x0 (DOWNLOAD(USB/UART0))\nwaiting for download", "Strapping_Download_Trap"},
		{"E (4412) i2c.master: I2C transaction unexpected nack detected", "I2C_SPI_Peripheral_Hang"},
		{"E (845) phy_init: failed to load RF calibration data", "WiFi_BLE_RF_Cal_Fail"},
	}
	for _, tc := range markerLines {
		doc.Reset()
		doc.IngestBytes([]byte(tc.line + "\n"))
		if got := doc.Report().RootCauseHint; got != tc.want {
			t.Errorf("marker %q -> RootCauseHint=%q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestBackupFlashAndFlashBinarySafetyGates(t *testing.T) {
	rom := NewSimROMResponder("esp32s3_nvs")
	link := &mockLink{rom: rom}

	// BackupFlash reads 4 KiB partition table cleanly and returns valid SHA-256.
	var lastDone uint32
	bk, err := BackupFlash(link, 0x8000, 4096, func(done, total uint32) { lastDone = done })
	if err != nil || len(bk.Data) != 4096 || lastDone != 4096 || len(bk.SHA256Hex) != 64 {
		t.Fatalf("BackupFlash = (len=%d, done=%d, sha=%s, err=%v)", len(bk.Data), lastDone, bk.SHA256Hex, err)
	}
	if _, md5OK := ParsePartitionTable(bk.Data); !md5OK {
		t.Fatal("backed-up partition table failed MD5 verification")
	}

	// BackupFlash bounds/nil guards.
	if _, err := BackupFlash(nil, 0, 1024, nil); !errors.Is(err, ErrNilLink) {
		t.Errorf("nil link BackupFlash err = %v", err)
	}
	if _, err := BackupFlash(link, 0, 0, nil); !errors.Is(err, ErrTransferTooLarge) {
		t.Errorf("zero len BackupFlash err = %v", err)
	}
	if _, err := BackupFlash(link, 0, MaxFlashTransferBytes+1, nil); !errors.Is(err, ErrTransferTooLarge) {
		t.Errorf(">16MiB BackupFlash err = %v", err)
	}

	// Build a valid 2500-byte 0xE9 firmware image.
	fw := make([]byte, 2500)
	fw[0] = ESPImageMagic
	fw[1] = 2
	for i := 2; i < len(fw); i++ {
		fw[i] = byte((i * 37) & 0xFF)
	}

	// Safety gate tests: ConfirmHW, ConfirmFlash, empty data, >16MiB, missing 0xE9.
	if _, err := FlashBinary(nil, FlashOptions{ConfirmHW: true, ConfirmFlash: true, Data: fw}, nil); !errors.Is(err, ErrNilLink) {
		t.Errorf("nil link FlashBinary = %v", err)
	}
	if _, err := FlashBinary(link, FlashOptions{ConfirmHW: true, ConfirmFlash: false, Data: fw}, nil); !errors.Is(err, ErrSafetyGate) {
		t.Errorf("missing ConfirmFlash = %v, want ErrSafetyGate", err)
	}
	if _, err := FlashBinary(link, FlashOptions{ConfirmHW: false, ConfirmFlash: true, Data: fw}, nil); !errors.Is(err, ErrSafetyGate) {
		t.Errorf("missing ConfirmHW = %v, want ErrSafetyGate", err)
	}
	if _, err := FlashBinary(link, FlashOptions{ConfirmHW: true, ConfirmFlash: true, Data: nil}, nil); !errors.Is(err, ErrTransferTooLarge) {
		t.Errorf("empty Data = %v, want ErrTransferTooLarge", err)
	}
	if _, err := FlashBinary(link, FlashOptions{ConfirmHW: true, ConfirmFlash: true, Data: []byte{0x00, 0x01}}, nil); !errors.Is(err, ErrInvalidFirmware) {
		t.Errorf("non-0xE9 without AllowRaw = %v, want ErrInvalidFirmware", err)
	}

	// Happy path: FlashBinary with VerifyMD5 + progress callback + readback verification.
	var flashedBytes int
	res, err := FlashBinary(link, FlashOptions{
		Offset:       0x12000,
		Data:         fw,
		VerifyMD5:    true,
		ConfirmHW:    true,
		ConfirmFlash: true,
		RebootAfter:  true,
	}, func(done, total int) { flashedBytes = done })
	if err != nil {
		t.Fatalf("FlashBinary: %v", err)
	}
	wantMD5 := md5.Sum(fw)
	if !res.Verified || res.BytesWritten != len(fw) || res.Blocks != 3 || flashedBytes != len(fw) {
		t.Fatalf("unexpected FlashResult: %+v flashed=%d", res, flashedBytes)
	}
	if !bytes.Equal(rom.flash[0x12000:0x12000+len(fw)], fw) {
		t.Fatal("written flash bytes do not match input firmware")
	}
	if res.MD5Hex == "" || len(res.MD5Hex) != 32 || wantMD5[0] == 0 && res.MD5Hex == "" {
		t.Errorf("invalid MD5Hex: %q", res.MD5Hex)
	}

	// AllowRaw permits writing non-0xE9 data (e.g., partition table).
	if _, err := FlashBinary(link, FlashOptions{
		Offset:       0x18000,
		Data:         []byte{0xAA, 0x50, 0x01, 0x02},
		AllowRaw:     true,
		VerifyMD5:    true,
		ConfirmHW:    true,
		ConfirmFlash: true,
	}, nil); err != nil {
		t.Fatalf("AllowRaw FlashBinary: %v", err)
	}

	// Verify SimROMResponder rejects bad checksum on OpFlashData.
	badPkt := make([]byte, 16+4)
	binary.LittleEndian.PutUint32(badPkt[0:4], 4)
	if _, err := ParseResponse(rom.HandleSLIP(BuildCommand(OpFlashData, badPkt, 0x1234))); !errors.Is(err, ErrROMCommandFailed) {
		t.Errorf("bad FLASH_DATA checksum err = %v, want ErrROMCommandFailed", err)
	}
}

func FuzzDecodeSLIP(f *testing.F) {
	f.Add([]byte{0xC0, 0x01, 0x08, 0xDB, 0xDC, 0xDB, 0xDD, 0xC0})
	f.Add([]byte{0xC0, 0xDB})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		dec, err := DecodeSLIP(data)
		if err == nil {
			re := EncodeSLIP(dec)
			dec2, err2 := DecodeSLIP(re)
			if err2 != nil || !bytes.Equal(dec, dec2) {
				t.Fatalf("SLIP roundtrip mismatch: %x vs %x (err=%v)", dec, dec2, err2)
			}
		}
	})
}

func FuzzScanNVSPlaintextRisk(f *testing.F) {
	f.Add([]byte("wifi\x00sta.pswd\x00MyTopSecret999\x00"))
	f.Add([]byte("-----BEGIN PRIVATE KEY-----\nabcdef\n"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		audit := ScanNVSPlaintextRisk(raw)
		for _, finding := range audit.Findings {
			if !strings.HasPrefix(finding.RedactedValue, "[REDACTED len=") {
				t.Fatalf("unredacted finding value: %q", finding.RedactedValue)
			}
		}
	})
}
