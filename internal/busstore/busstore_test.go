package busstore

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bus-studio/internal/busdrv"
)

func TestSanitizeFilenameAdversarial(t *testing.T) {
	bad := []string{"", "   ", ".", "..", "../etc/passwd", "a/b", `a\b`, "foo\x00bar", "..foo"}
	for _, in := range bad {
		if got, err := SanitizeFilename(in); !errors.Is(err, ErrInvalidName) {
			t.Errorf("SanitizeFilename(%q) = (%q, %v), want ErrInvalidName", in, got, err)
		}
	}
	long := strings.Repeat("a", 80)
	got, err := SanitizeFilename(long)
	if err != nil || len(got) != 64 {
		t.Fatalf("SanitizeFilename(80 chars) = (%d, %v), want len 64", len(got), err)
	}
	got, err = SanitizeFilename("my capture 01!.busjson")
	if err != nil || got != "my_capture_01_.busjson" {
		t.Fatalf("SanitizeFilename special = (%q, %v)", got, err)
	}
}

func TestStoreSaveLoadListDeleteAndBlackBoxPrune(t *testing.T) {
	base := t.TempDir()
	st := NewStore(base)
	if st.BaseDir() != base {
		t.Fatalf("BaseDir = %q, want %q", st.BaseDir(), base)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	// Reject path traversal on every mutation/read entrypoint.
	if _, err := st.SaveCapture(CaptureRecord{Name: "../escape"}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("SaveCapture traversal err = %v, want ErrInvalidName", err)
	}
	if _, err := st.LoadCapture("../escape"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("LoadCapture traversal err = %v, want ErrInvalidName", err)
	}
	if _, err := st.SaveBinary(CategoryDumps, "a/b.bin", []byte{1}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("SaveBinary traversal err = %v, want ErrInvalidName", err)
	}
	if err := st.Delete(CategoryDumps, `..\x`); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Delete traversal err = %v, want ErrInvalidName", err)
	}
	if _, err := st.List(Category("bogus")); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("List bogus err = %v, want ErrInvalidCategory", err)
	}

	// Save & Load CaptureRecord with 0600 permissions.
	saved, err := st.SaveCapture(CaptureRecord{
		Name:    "bench_bme280",
		Kind:    "i2c",
		Scene:   "bme280",
		Summary: "BME280 at 0x76",
		I2CEntries: []busdrv.I2CScanEntry{
			{Addr: 0x76, Present: true},
		},
	})
	if err != nil || saved.Name != "bench_bme280.busjson" {
		t.Fatalf("SaveCapture = (%+v, %v)", saved, err)
	}
	info, err := os.Stat(filepath.Join(st.CapturesDir(), saved.Name))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("capture perm = %o (err=%v), want 0600", info.Mode().Perm(), err)
	}
	loaded, err := st.LoadCapture("bench_bme280")
	if err != nil || loaded.Summary != "BME280 at 0x76" || len(loaded.I2CEntries) != 1 {
		t.Fatalf("LoadCapture = (%+v, %v)", loaded, err)
	}

	// SaveBinary / LoadBinary / List / Delete on dumps & logs.
	dumpPath, err := st.SaveBinary(CategoryDumps, "w25q64.bin", []byte{0xEF, 0x40, 0x17})
	if err != nil {
		t.Fatalf("SaveBinary: %v", err)
	}
	if di, err := os.Stat(dumpPath); err != nil || di.Mode().Perm() != 0o600 {
		t.Fatalf("dump perm = %o, want 0600", di.Mode().Perm())
	}
	raw, err := st.LoadBinary(CategoryDumps, "w25q64.bin")
	if err != nil || len(raw) != 3 || raw[0] != 0xEF {
		t.Fatalf("LoadBinary = (%x, %v)", raw, err)
	}
	if _, err := st.SaveBinary(CategoryLogs, "uart.log", []byte("ready\n")); err != nil {
		t.Fatal(err)
	}
	logs, err := st.List(CategoryLogs)
	if err != nil || len(logs) != 1 || logs[0].Name != "uart.log" {
		t.Fatalf("List logs = (%+v, %v)", logs, err)
	}
	if err := st.Delete(CategoryDumps, "w25q64.bin"); err != nil {
		t.Fatalf("Delete dump: %v", err)
	}

	// Auto-prune bb_*.busjson to <= 20 while preserving manual captures!
	baseTime := time.Now().Add(-time.Hour)
	for i := range 25 {
		name := fmt.Sprintf("bb_%03d", i)
		rec, err := st.SaveCapture(CaptureRecord{Name: name, Kind: "brownout"})
		if err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
		ts := baseTime.Add(time.Duration(i) * time.Second)
		_ = os.Chtimes(filepath.Join(st.CapturesDir(), rec.Name), ts, ts)
	}
	// Run explicit prune check & verify count.
	_, err = st.PruneBlackBox(MaxBlackBoxFiles)
	if err != nil {
		t.Fatalf("PruneBlackBox: %v", err)
	}
	caps, err := st.List(CategoryCaptures)
	if err != nil {
		t.Fatal(err)
	}
	bbCount := 0
	foundManual := false
	for _, c := range caps {
		if strings.HasPrefix(c.Name, BlackBoxPrefix) {
			bbCount++
		}
		if c.Name == "bench_bme280.busjson" {
			foundManual = true
		}
	}
	if bbCount != MaxBlackBoxFiles {
		t.Errorf("bb_*.busjson count = %d, want %d", bbCount, MaxBlackBoxFiles)
	}
	if !foundManual {
		t.Error("auto-prune must NEVER delete non-blackbox captures")
	}
}

func TestVCDAndCSVExport(t *testing.T) {
	sim := busdrv.NewSimTransport(busdrv.SceneLogicServoPWM)
	edges, err := sim.CaptureLogicEdges([]int{5, 16, 22, 23}, 40*time.Millisecond, 500)
	if err != nil {
		t.Fatalf("CaptureLogicEdges: %v", err)
	}
	names := []string{"GPIO5 UART", "GPIO16_SERVO", "GPIO22_PWM", "GPIO23_BTN"}
	ts := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)

	vcd := FormatVCD(edges, names, ts)
	for _, want := range []string{
		"$timescale 1us $end",
		"$scope module logic $end",
		"$var wire 1 ! GPIO5_UART $end",
		"$var wire 1 \" GPIO16_SERVO $end",
		"$enddefinitions $end",
		"$dumpvars",
		"#0",
		"#1500",
	} {
		if !strings.Contains(vcd, want) {
			t.Errorf("VCD missing %q", want)
		}
	}

	// Out-of-order + coalesced timestamp check.
	sampleEdges := []busdrv.LogicEdge{
		{TimestampNs: 2_000_000, Channel: 1, Level: 0},
		{TimestampNs: 1_000_000, Channel: 0, Level: 1},
		{TimestampNs: 1_000_000, Channel: 1, Level: 1},
	}
	vcdSmall := FormatVCD(sampleEdges, nil, ts)
	if strings.Count(vcdSmall, "#0\n") != 1 || !strings.Contains(vcdSmall, "#1000\n0\"\n") {
		t.Errorf("VCD timestamp rebasing/coalescing mismatch:\n%s", vcdSmall)
	}

	csvOut := FormatLogicCSV(sampleEdges, []string{"CH0", "CH1"})
	wantCSV := "time_us,CH0,CH1\n0,1,1\n1000,1,0\n"
	if csvOut != wantCSV {
		t.Errorf("FormatLogicCSV =\n%q\nwant:\n%q", csvOut, wantCSV)
	}

	dir := t.TempDir()
	vcdPath, vcdCount, err := ExportVCD(dir, "servo_trace", edges, names)
	if err != nil || vcdCount != len(edges) || !strings.HasSuffix(vcdPath, ".vcd") {
		t.Fatalf("ExportVCD = (%q, %d, %v)", vcdPath, vcdCount, err)
	}
	if info, err := os.Stat(vcdPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("VCD file perm = %o, want 0600", info.Mode().Perm())
	}

	csvPath, csvRows, err := ExportLogicCSV(dir, "servo_trace", sampleEdges, []string{"CH0", "CH1"})
	if err != nil || csvRows != 2 || !strings.HasSuffix(csvPath, ".csv") {
		t.Fatalf("ExportLogicCSV = (%q, %d, %v)", csvPath, csvRows, err)
	}
	if _, _, err := ExportVCD(dir, "../bad", edges, names); !errors.Is(err, ErrInvalidName) {
		t.Errorf("ExportVCD traversal err = %v, want ErrInvalidName", err)
	}
	if _, _, err := ExportLogicCSV(dir, "../bad", edges, names); !errors.Is(err, ErrInvalidName) {
		t.Errorf("ExportLogicCSV traversal err = %v, want ErrInvalidName", err)
	}
}

func TestKnownI2CEnvStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_i2c.json")
	store := NewKnownI2CEnvStore(path)

	sim := busdrv.NewSimTransport(busdrv.SceneBenchIdle)
	idleEntries, _ := sim.ScanI2C(1)
	if err := store.Learn(1, idleEntries); err != nil {
		t.Fatalf("Learn idle: %v", err)
	}
	if !store.IsKnown(1, 0x55) || store.IsKnown(1, 0x76) {
		t.Fatal("IsKnown mismatch after learning idle baseline")
	}

	// Reload from disk and verify 0600 permissions + NEW ONLY diffing against BME280 scene!
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("known_i2c.json perm = %o, want 0600", info.Mode().Perm())
	}
	reloaded := NewKnownI2CEnvStore(path)
	sim.SetScene(busdrv.SceneGroveBME280)
	bmeEntries, _ := sim.ScanI2C(1)
	novel := reloaded.DiffNew(1, bmeEntries)
	if len(novel) != 2 || novel[0].Addr != 0x3C || novel[1].Addr != 0x76 {
		t.Fatalf("DiffNew = %+v, want [0x3C, 0x76]", novel)
	}

	snap := reloaded.Snapshot()
	if len(snap.Devices) != 6 {
		t.Fatalf("Snapshot len = %d, want 6", len(snap.Devices))
	}
	if err := reloaded.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if reloaded.IsKnown(1, 0x55) {
		t.Error("expected cleared baseline")
	}
}

func TestFingerprintStoreEnrollMatchDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fingerprints.json")
	store := NewFingerprintStore(path)

	// Invalid enrollments must return ErrInvalidFingerprint.
	if _, err := store.Enroll(SignalFingerprint{Name: ""}); !errors.Is(err, ErrInvalidFingerprint) {
		t.Errorf("empty name err = %v, want ErrInvalidFingerprint", err)
	}
	if _, err := store.Enroll(SignalFingerprint{Name: "zero"}); !errors.Is(err, ErrInvalidFingerprint) {
		t.Errorf("zero embedding err = %v, want ErrInvalidFingerprint", err)
	}
	var nanEmb [EmbeddingDim]float32
	nanEmb[0] = float32(math.NaN())
	if _, err := store.Enroll(SignalFingerprint{Name: "nan", Embedding: nanEmb}); !errors.Is(err, ErrInvalidFingerprint) {
		t.Errorf("NaN embedding err = %v, want ErrInvalidFingerprint", err)
	}

	embServo := [EmbeddingDim]float32{3, 4, 0, 0} // norm 5 -> [0.6, 0.8, 0...]
	embUART := [EmbeddingDim]float32{0, 0, 1, 0}
	enrolled, err := store.Enroll(SignalFingerprint{
		Name:      "RC_Servo_50Hz",
		Label:     "PWM_Servo",
		Embedding: embServo,
		FreqHz:    50,
		DutyPct:   7.5,
	})
	if err != nil {
		t.Fatalf("Enroll servo: %v", err)
	}
	if math.Abs(float64(enrolled.Embedding[0]-0.6)) > 1e-5 {
		t.Errorf("expected L2 normalized embedding[0]=0.6, got %f", enrolled.Embedding[0])
	}
	if _, err := store.Enroll(SignalFingerprint{Name: "UART_115k", Embedding: embUART}); err != nil {
		t.Fatalf("Enroll uart: %v", err)
	}

	// Reload from disk and verify match + threshold + delete.
	reloaded := NewFingerprintStore(path)
	if len(reloaded.List()) != 2 {
		t.Fatalf("reloaded List len = %d, want 2", len(reloaded.List()))
	}
	match, ok := reloaded.Match([EmbeddingDim]float32{0.61, 0.79, 0.05}, 0.90)
	if !ok || !match.Matched || match.Fingerprint.Name != "RC_Servo_50Hz" || match.Similarity < 0.99 {
		t.Fatalf("Match = (%+v, %v), want RC_Servo_50Hz", match, ok)
	}
	if _, ok := reloaded.Match([EmbeddingDim]float32{0, 0, 0, 1}, 0.80); ok {
		t.Error("orthogonal vector should not match at minSim=0.80")
	}

	if err := reloaded.Delete("rc_servo_50hz"); err != nil {
		t.Fatalf("Delete case-insensitive: %v", err)
	}
	if err := reloaded.Delete("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Delete missing = %v, want os.ErrNotExist", err)
	}
	if err := reloaded.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(reloaded.List()) != 0 {
		t.Error("expected empty list after Clear")
	}
}

func TestStoresConcurrentRace(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	env := NewKnownI2CEnvStore(filepath.Join(dir, "known.json"))
	fps := NewFingerprintStore(filepath.Join(dir, "fps.json"))

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 10 {
				_, _ = st.SaveCapture(CaptureRecord{Name: fmt.Sprintf("c_%d_%d", id, i)})
				_, _ = st.List(CategoryCaptures)
				_ = env.Learn(1, []busdrv.I2CScanEntry{{Addr: uint8(0x20 + id), Present: true}})
				_ = env.IsKnown(1, uint8(0x20+id))
				var e [EmbeddingDim]float32
				e[id] = 1
				_, _ = fps.Enroll(SignalFingerprint{Name: fmt.Sprintf("sig_%d", id), Embedding: e})
				_, _ = fps.Match(e, 0.8)
			}
		}(g)
	}
	wg.Wait()
}

func TestStoreAndProfilesEdgeBranches(t *testing.T) {
	// Missing directories, corrupt JSON, and in-memory profile stores.
	emptyStore := NewStore(filepath.Join(t.TempDir(), "nonexistent"))
	if list, err := emptyStore.List(CategoryCaptures); err != nil || len(list) != 0 {
		t.Errorf("List missing dir = (%v, %v)", list, err)
	}
	if deleted, err := emptyStore.PruneBlackBox(0); err != nil || deleted != 0 {
		t.Errorf("PruneBlackBox missing dir = (%d, %v)", deleted, err)
	}
	if _, err := emptyStore.SaveBinary(Category("bad"), "x.bin", nil); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("SaveBinary bad cat = %v", err)
	}
	if _, err := emptyStore.LoadBinary(Category("bad"), "x.bin"); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("LoadBinary bad cat = %v", err)
	}
	if _, err := emptyStore.LoadBinary(CategoryDumps, "../bad"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("LoadBinary bad name = %v", err)
	}
	if _, err := emptyStore.LoadBinary(CategoryDumps, "missing.bin"); err == nil {
		t.Error("LoadBinary missing should error")
	}
	if err := emptyStore.Delete(Category("bad"), "x.bin"); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("Delete bad cat = %v", err)
	}
	if _, err := emptyStore.LoadCapture("missing"); err == nil {
		t.Error("LoadCapture missing should error")
	}
	// Corrupt capture JSON.
	_ = os.MkdirAll(emptyStore.CapturesDir(), 0o700)
	_ = os.WriteFile(filepath.Join(emptyStore.CapturesDir(), "corrupt.busjson"), []byte("{bad"), 0o600)
	if _, err := emptyStore.LoadCapture("corrupt.busjson"); err == nil {
		t.Error("LoadCapture corrupt JSON should error")
	}

	// Empty VCD & zero timestamp & blank channel name.
	vcdEmpty := FormatVCD(nil, []string{""}, time.Time{})
	if !strings.Contains(vcdEmpty, "$var wire 1 ! CH0 $end") {
		t.Errorf("empty VCD missing CH0:\n%s", vcdEmpty)
	}

	// In-memory KnownI2CEnvStore + empty/corrupt file load + upsert/skip absent entries.
	memEnv := NewKnownI2CEnvStore("")
	_ = memEnv.Learn(1, []busdrv.I2CScanEntry{
		{Addr: 0x55, Present: true, KernelDriver: "bq27220"},
		{Addr: 0x55, Present: true, KernelDriver: "bq27220"}, // upsert
		{Addr: 0x70, Present: false, KernelBound: false},     // skipped
	})
	_ = memEnv.Learn(0, []busdrv.I2CScanEntry{{Addr: 0x10, Present: true}})
	if len(memEnv.DiffNew(1, []busdrv.I2CScanEntry{{Addr: 0x70}})) != 0 {
		t.Error("DiffNew should ignore absent entry")
	}
	_ = memEnv.Clear()

	envPath := filepath.Join(t.TempDir(), "env.json")
	_ = os.WriteFile(envPath, []byte("   "), 0o600)
	if err := NewKnownI2CEnvStore(envPath).Load(); err != nil {
		t.Errorf("empty env load err: %v", err)
	}
	_ = os.WriteFile(envPath, []byte("{bad"), 0o600)
	if err := NewKnownI2CEnvStore(envPath).Load(); err == nil {
		t.Error("corrupt env load should error")
	}

	// In-memory FingerprintStore + upsert + empty/corrupt file load + empty Match/Delete.
	memFP := NewFingerprintStore("")
	if _, ok := memFP.Match([EmbeddingDim]float32{1}, 0.5); ok {
		t.Error("Match on empty store should be false")
	}
	if _, ok := memFP.Match([EmbeddingDim]float32{}, 0.5); ok {
		t.Error("Match on zero query should be false")
	}
	if err := memFP.Delete(""); !errors.Is(err, ErrInvalidFingerprint) {
		t.Errorf("Delete empty = %v", err)
	}
	_, _ = memFP.Enroll(SignalFingerprint{Name: "A", Embedding: [EmbeddingDim]float32{1}})
	_, _ = memFP.Enroll(SignalFingerprint{Name: "a", Embedding: [EmbeddingDim]float32{0, 1}}) // upsert
	if len(memFP.List()) != 1 {
		t.Errorf("expected upsert to keep len 1, got %d", len(memFP.List()))
	}
	_ = memFP.Clear()

	fpPath := filepath.Join(t.TempDir(), "fp.json")
	_ = os.WriteFile(fpPath, []byte("  "), 0o600)
	if err := NewFingerprintStore(fpPath).Load(); err != nil {
		t.Errorf("empty fp load err: %v", err)
	}
	_ = os.WriteFile(fpPath, []byte("{bad"), 0o600)
	if err := NewFingerprintStore(fpPath).Load(); err == nil {
		t.Error("corrupt fp load should error")
	}
}

func FuzzSanitizeFilename(f *testing.F) {
	f.Add("capture_01.busjson")
	f.Add("../etc/passwd")
	f.Add("a\\b\\c")
	f.Add("")
	f.Fuzz(func(t *testing.T, in string) {
		out, err := SanitizeFilename(in)
		if err == nil {
			if out == "" || out == "." || out == ".." || strings.Contains(out, "..") || strings.ContainsAny(out, `/\`) {
				t.Fatalf("unsafe sanitized filename %q from %q", out, in)
			}
		}
	})
}

func FuzzFormatVCD(f *testing.F) {
	f.Add(int64(1000), uint8(0), uint8(1))
	f.Add(int64(0), uint8(15), uint8(0))
	f.Fuzz(func(t *testing.T, ts int64, ch uint8, lvl uint8) {
		out := FormatVCD([]busdrv.LogicEdge{{TimestampNs: ts, Channel: ch, Level: lvl}}, nil, time.Unix(0, 0).UTC())
		if !strings.Contains(out, "$timescale 1us $end") {
			t.Fatalf("missing VCD header")
		}
	})
}
