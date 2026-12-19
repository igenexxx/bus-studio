package esp32

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDecodeS3EFusesVariantsAndPartitionTypes(t *testing.T) {
	// Test all flash/PSRAM/package combinations via DecodeS3EFuses.
	efuseCases := []struct {
		mac1, sys2, sys3 uint32
		wantFlash        int
		wantPSRAM        int
		wantMode         string
		wantPkg          string
	}{
		{(0 << 21) | (0 << 24), 0, 0 << 26, 4, 0, "None", "QFN56"},
		{(1 << 21) | (2 << 24), 0, 1 << 26, 8, 2, "Quad", "ESP32-S3-PICO-1 (LGA56)"},
		{(2 << 21) | (3 << 24), 0, 2 << 26, 4, 4, "Quad", "Pkg-2"},
		{(3 << 21) | (3 << 24), 1 << 28, 0 << 26, 16, 8, "Octal", "QFN56 (ESP32-S3R8)"},
	}
	for _, tc := range efuseCases {
		var regs [8]uint32
		regs[5], regs[6], regs[7] = tc.mac1, tc.sys2, tc.sys3
		info, _ := DecodeS3EFuses(regs)
		if info.FlashSizeMB != tc.wantFlash || info.PSRAMSizeMB != tc.wantPSRAM ||
			info.PSRAMMode != tc.wantMode || info.Package != tc.wantPkg {
			t.Errorf("DecodeS3EFuses = (%+v), want flash=%d psram=%d mode=%s pkg=%s",
				info, tc.wantFlash, tc.wantPSRAM, tc.wantMode, tc.wantPkg)
		}
	}

	// Cover all partition type/subtype names and flash mode/freq decoders.
	ptRaw := make([]byte, 32*10)
	ptDefs := [][2]uint8{
		{0x00, 0x00}, {0x00, 0x11}, {0x00, 0x55},
		{0x01, 0x01}, {0x01, 0x04}, {0x01, 0x81}, {0x01, 0x83}, {0x01, 0x99},
		{0x40, 0x05},
	}
	for i, d := range ptDefs {
		e := ptRaw[i*32 : (i+1)*32]
		e[0], e[1], e[2], e[3] = partMagic0, partMagic1, d[0], d[1]
		e[28] = 0x01 // encrypted flag
	}
	parts, md5OK := ParsePartitionTable(ptRaw)
	if md5OK || len(parts) != len(ptDefs) || !parts[0].Encrypted ||
		parts[0].TypeName != "app/factory" || parts[1].TypeName != "app/ota_1" ||
		parts[3].TypeName != "data/phy" || parts[4].TypeName != "data/nvs_keys" ||
		parts[5].TypeName != "data/fat" || parts[6].TypeName != "data/littlefs" {
		t.Fatalf("ParsePartitionTable variants = (%+v, md5OK=%v)", parts, md5OK)
	}

	for _, mode := range []uint8{0, 1, 2, 3, 9} {
		for _, freq := range []uint8{0x00, 0x01, 0x02, 0x0F, 0x05} {
			hdr := make([]byte, 24)
			hdr[0], hdr[1], hdr[2], hdr[3] = ESPImageMagic, 2, mode, freq
			d := ParseESPImageHeader(hdr)
			if !d.Valid || d.FlashMode == "" || d.FlashFreqMHz <= 0 {
				t.Fatalf("ParseESPImageHeader(mode=%d freq=%d) = %+v", mode, freq, d)
			}
		}
	}
}

func TestAuditNVSAndCrashDoctorEdgePaths(t *testing.T) {
	// Private key finding + trailing ASCII token without trailing NUL.
	pemRaw := []byte("tls\x00-----BEGIN PRIVATE KEY-----\x00password\x00TopSecretTrailing")
	audit := ScanNVSPlaintextRisk(pemRaw)
	if !audit.HighRisk || len(audit.Findings) < 2 {
		t.Fatalf("PEM/trailing NVS scan = %+v", audit)
	}
	for _, f := range audit.Findings {
		if strings.Contains(f.RedactedValue, "TopSecret") {
			t.Fatalf("leaked secret: %+v", f)
		}
	}

	// Truncated image detection (invalid segment count & high-FF truncated image).
	var out [2 * 64]float32
	badSegs := make([]byte, 64)
	badSegs[0], badSegs[1] = ESPImageMagic, 0
	ExtractAuditTensor(badSegs, &out)
	if out[64+15] != 1.0 {
		t.Errorf("expected truncated flag for 0 segments, got %v", out[64+15])
	}
	truncFF := make([]byte, 256)
	truncFF[0], truncFF[1] = ESPImageMagic, 2
	for i := 32; i < len(truncFF); i++ {
		truncFF[i] = 0xFF
	}
	ExtractAuditTensor(truncFF, &out)
	if out[64+15] != 1.0 {
		t.Errorf("expected truncated flag for FF-padded image, got %v", out[64+15])
	}
	if clampUnit(-0.5) != 0 || clampUnit(1.5) != 1 {
		t.Error("clampUnit bounds failed")
	}

	// CrashDoctor sliding window (>64 samples), poisoned 0xA5A5A5A5, JSON/ms/fallback timestamps, nil guards.
	doc := NewCrashDoctor()
	doc.IngestBytes(nil)
	doc.IngestLine("   ")
	for i := range 70 {
		doc.IngestLine(`{"ts":` + string(rune('1'+(i%9))) + `0000,"free_heap":200000}`)
	}
	doc.IngestLine("free_heap=190000")
	doc.IngestLine("rst:0x10,boot:0x8")
	doc.IngestLine("Guru Meditation Error: Core 0 panic'ed (StoreProhibited Interrupt wdt)")
	doc.IngestLine("EXCVADDR: 0xa5a5a5a5")
	doc.IngestLine("Stack canary watchpoint triggered (mqtt_worker)")
	doc.IngestLine("CORRUPT HEAP: multi_heap.c")
	if doc.Report().TaskName != "mqtt_worker" {
		t.Errorf("TaskName = %q, want mqtt_worker", doc.Report().TaskName)
	}
	var cx [2 * 64]float32
	ExtractCrashTensor(doc, &cx)
	if cx[64+6] != 1.0 {
		t.Errorf("expected freed_a5_vaddr=1.0, got %v", cx[64+6])
	}
	ExtractCrashTensor(nil, &cx)
	ExtractCrashTensor(doc, nil)

	// SymbolTable edge branches: nil Len, far offset > 0x10000.
	if (*SymbolTable)(nil).Len() != 0 {
		t.Error("nil SymbolTable.Len != 0")
	}
	st := ParseMapBytes([]byte("0x42000000 base_fn\nshort\n0x1234 too_low\n0x42000010 .section\n"))
	if got := st.Resolve(0x42050000); got != "0x42050000" {
		t.Errorf("far Resolve = %q, want hex addr", got)
	}
}

func TestSimROMAndFlasherErrorBranches(t *testing.T) {
	rom := NewSimROMResponder("esp32s3_crash")
	// Malformed/short commands and unsupported opcode return non-zero ROM status or nil.
	if rom.HandleSLIP([]byte{0x01, 0x02}) != nil {
		t.Error("invalid SLIP should return nil")
	}
	for _, op := range []uint8{OpReadReg, OpReadFlashSlow, OpFlashBegin, OpFlashData, OpSPIFlashMD5, 0x77} {
		respBytes := rom.HandleSLIP(BuildCommand(op, []byte{1}, 0))
		if _, err := ParseResponse(respBytes); !errors.Is(err, ErrROMCommandFailed) {
			t.Errorf("short/unknown op 0x%02x err = %v, want ErrROMCommandFailed", op, err)
		}
	}
	// Out-of-range read flash & MD5 requests.
	var badRead [8]byte
	binary.LittleEndian.PutUint32(badRead[4:8], 99999)
	if _, err := ParseResponse(rom.HandleSLIP(BuildCommand(OpReadFlashSlow, badRead[:], 0))); !errors.Is(err, ErrROMCommandFailed) {
		t.Errorf("oversized read flash err = %v", err)
	}
	var badMD5 [8]byte
	binary.LittleEndian.PutUint32(badMD5[0:4], simFlashSize)
	binary.LittleEndian.PutUint32(badMD5[4:8], 16)
	if _, err := ParseResponse(rom.HandleSLIP(BuildCommand(OpSPIFlashMD5, badMD5[:], 0))); !errors.Is(err, ErrROMCommandFailed) {
		t.Errorf("oob MD5 err = %v", err)
	}

	// decodeROMMD5 16-byte binary and short invalid slice.
	if got := decodeROMMD5(make([]byte, 16)); len(got) != 32 {
		t.Errorf("16-byte decodeROMMD5 = %q", got)
	}
	if got := decodeROMMD5([]byte{1, 2}); got != "" {
		t.Errorf("short decodeROMMD5 = %q", got)
	}

	// Write/read transport errors and wrong-opcode response skipping in exchangeCommand.
	wErrLink := &mockLink{writeErr: errors.New("broken pipe")}
	if _, err := ReadReg(wErrLink, RegChipMagic, 20*time.Millisecond); err == nil {
		t.Error("expected write error")
	}
	rErrLink := &mockLink{readErr: errors.New("io err")}
	if _, err := ReadReg(rErrLink, RegChipMagic, 20*time.Millisecond); err == nil {
		t.Error("expected read error")
	}
	// Preload an unsolicited OpSync frame before a real ReadReg response so exchangeCommand skips it!
	skipLink := &mockLink{
		rom:   rom,
		rxBuf: append([]byte("boot noise "), buildSimResponse(OpSync, 0, nil, 0, 0)...),
	}
	val, err := ReadReg(skipLink, RegChipMagic, 200*time.Millisecond)
	if err != nil || val != MagicESP32S3 {
		t.Fatalf("ReadReg after skip = (0x%x, %v), want MagicESP32S3", val, err)
	}

	// FlashBinary MD5 mismatch error path.
	badMD5Link := &mockLink{
		rom: rom,
	}
	fw := []byte{ESPImageMagic, 1, 2, 3, 4, 5, 6, 7}
	// Pre-queue a wrong MD5 response only after FLASH_DATA by using verifyFlashMD5 directly with bogus reply.
	bogusMD5 := &mockLink{rxBuf: buildSimResponse(OpSPIFlashMD5, 0, []byte("00000000000000000000000000000000"), 0, 0)}
	if err := verifyFlashMD5(bogusMD5, 0, 8, "ffffffffffffffffffffffffffffffff"); err == nil {
		t.Error("expected MD5 mismatch error")
	}
	// SPI attach failure propagates from BackupFlash and FlashBinary.
	failAttach := &mockLink{writeErr: errors.New("tx fail")}
	if _, err := BackupFlash(failAttach, 0, 64, nil); err == nil {
		t.Error("expected BackupFlash spiAttach error")
	}
	if _, err := FlashBinary(failAttach, FlashOptions{Data: fw, ConfirmHW: true, ConfirmFlash: true}, nil); err == nil {
		t.Error("expected FlashBinary spiAttach error")
	}
	_ = badMD5Link
}
