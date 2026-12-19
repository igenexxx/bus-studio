package busstore

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestESPPowerProfileStoreEnrollMatchClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "esp_power_profiles.json")
	st := NewESPPowerProfileStore(path)

	// Invalid inputs must return ErrInvalidPowerProfile.
	if _, err := st.Enroll(ESPPowerProfile{Name: "   "}); !errors.Is(err, ErrInvalidPowerProfile) {
		t.Errorf("empty name err = %v, want ErrInvalidPowerProfile", err)
	}
	if _, err := st.Enroll(ESPPowerProfile{Name: "zero"}); !errors.Is(err, ErrInvalidPowerProfile) {
		t.Errorf("zero embedding err = %v, want ErrInvalidPowerProfile", err)
	}
	var nanEmb [EmbeddingDim]float32
	nanEmb[0] = float32(math.NaN())
	if _, err := st.Enroll(ESPPowerProfile{Name: "nan", Embedding: nanEmb}); !errors.Is(err, ErrInvalidPowerProfile) {
		t.Errorf("NaN embedding err = %v, want ErrInvalidPowerProfile", err)
	}
	if name, sim, delta := st.Match([EmbeddingDim]float32{1}, 100); name != "" || sim != 0 || delta != 0 {
		t.Fatalf("empty Match = (%q, %f, %f)", name, sim, delta)
	}

	// Enroll two ESP32-S3 profiles and verify L2 normalization + 0600 permissions.
	p1, err := st.Enroll(ESPPowerProfile{
		Name:       "S3_DeepSleep_OK",
		ChipFamily: "ESP32-S3",
		MeanMA:     50.0,
		PeakMA:     210.0,
		MinMV:      4120.0,
		Embedding:  [EmbeddingDim]float32{3, 4, 0},
	})
	if err != nil {
		t.Fatalf("Enroll p1: %v", err)
	}
	if math.Abs(float64(p1.Embedding[0]-0.6)) > 1e-5 || p1.CreatedAt == "" {
		t.Fatalf("unexpected enrolled p1: %+v", p1)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %o (err=%v), want 0600", info.Mode().Perm(), err)
	}
	if _, err := st.Enroll(ESPPowerProfile{
		Name:       "S3_WiFi_TX",
		ChipFamily: "ESP32-S3",
		MeanMA:     200.0,
		PeakMA:     380.0,
		MinMV:      3980.0,
		Embedding:  [EmbeddingDim]float32{0, 0, 1},
	}); err != nil {
		t.Fatalf("Enroll p2: %v", err)
	}
	// Case-insensitive upsert updates existing profile without duplicating.
	if _, err := st.Enroll(ESPPowerProfile{
		Name:       "s3_deepsleep_ok",
		ChipFamily: "ESP32-S3",
		MeanMA:     50.0,
		Embedding:  [EmbeddingDim]float32{3, 4, 0},
	}); err != nil {
		t.Fatalf("upsert p1: %v", err)
	}

	reloaded := NewESPPowerProfileStore(path)
	if len(reloaded.List()) != 2 {
		t.Fatalf("reloaded List len = %d, want 2", len(reloaded.List()))
	}

	// Match against deep sleep profile at 60 mA (+20% delta).
	best, sim, delta := reloaded.Match([EmbeddingDim]float32{0.6, 0.8, 0}, 60.0)
	if best != "s3_deepsleep_ok" || sim < 0.999 || math.Abs(float64(delta-20.0)) > 1e-3 {
		t.Fatalf("Match = (%q, %.4f, %.2f%%), want (s3_deepsleep_ok, ~1.0, +20%%)", best, sim, delta)
	}
	// Zero-norm query returns empty match.
	if name, _, _ := reloaded.Match([EmbeddingDim]float32{}, 50.0); name != "" {
		t.Errorf("zero query Match = %q, want empty", name)
	}

	if err := reloaded.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(reloaded.List()) != 0 {
		t.Error("expected empty profile list after Clear")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected backing file removed after Clear, got err=%v", err)
	}
}

func TestESPPowerProfileStoreEdgeCases(t *testing.T) {
	// In-memory store (empty path).
	mem := NewESPPowerProfileStore("")
	if err := mem.Load(); err != nil {
		t.Fatalf("in-memory Load: %v", err)
	}
	if _, err := mem.Enroll(ESPPowerProfile{Name: "ZeroMean", MeanMA: 0, Embedding: [EmbeddingDim]float32{1}}); err != nil {
		t.Fatal(err)
	}
	if name, sim, delta := mem.Match([EmbeddingDim]float32{1}, 120); name != "ZeroMean" || sim < 0.99 || delta != 0 {
		t.Errorf("zero MeanMA Match = (%q, %f, %f)", name, sim, delta)
	}
	if err := mem.Clear(); err != nil {
		t.Fatal(err)
	}

	// Empty and corrupt JSON files.
	p := filepath.Join(t.TempDir(), "profiles.json")
	_ = os.WriteFile(p, []byte("  \n"), 0o600)
	if err := NewESPPowerProfileStore(p).Load(); err != nil {
		t.Errorf("whitespace file load err: %v", err)
	}
	_ = os.WriteFile(p, []byte("{corrupt"), 0o600)
	if err := NewESPPowerProfileStore(p).Load(); err == nil {
		t.Error("corrupt JSON should error")
	}
}

func TestStoreESPSandboxedSubdirectories(t *testing.T) {
	base := t.TempDir()
	st := NewStore(base)
	if err := st.EnsureESPDirs(); err != nil {
		t.Fatalf("EnsureESPDirs: %v", err)
	}
	for _, dir := range []string{st.ESPBackupsDir(), st.FirmwareDir(), st.SymbolsDir()} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("expected dir %s to exist: err=%v", dir, err)
		}
	}

	// Reject invalid categories and path traversal attempts.
	if _, err := st.SaveESPFile(CategoryCaptures, "x.bin", []byte{1}); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("non-ESP category err = %v, want ErrInvalidCategory", err)
	}
	if _, err := st.LoadESPFile(Category("bad"), "x.bin"); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("LoadESPFile bad cat = %v", err)
	}
	if _, err := st.ListESPFiles(Category("bad")); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("ListESPFiles bad cat = %v", err)
	}
	if err := st.DeleteESPFile(Category("bad"), "x.bin"); !errors.Is(err, ErrInvalidCategory) {
		t.Errorf("DeleteESPFile bad cat = %v", err)
	}
	for _, bad := range []string{"../escape.bin", "sub/a.bin", `sub\a.bin`, "", "a\x00b"} {
		if _, err := st.SaveESPFile(CategoryESPBackups, bad, []byte{1}); !errors.Is(err, ErrInvalidName) {
			t.Errorf("SaveESPFile(%q) = %v, want ErrInvalidName", bad, err)
		}
	}

	// Round-trip save, load, list, delete across all 3 ESP categories.
	for _, tc := range []struct {
		cat  Category
		name string
		data []byte
	}{
		{CategoryESPBackups, "s3_backup_0x8000.bin", []byte{0xAA, 0x50, 0x01, 0x02}},
		{CategoryFirmware, "app_v1.bin", []byte{0xE9, 0x04, 0x02, 0x3F}},
		{CategorySymbols, "firmware.map", []byte("0x42008400 app_main\n")},
	} {
		dst, err := st.SaveESPFile(tc.cat, tc.name, tc.data)
		if err != nil {
			t.Fatalf("SaveESPFile(%s): %v", tc.cat, err)
		}
		if info, err := os.Stat(dst); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("file %s perm = %o, want 0600", dst, info.Mode().Perm())
		}
		got, err := st.LoadESPFile(tc.cat, tc.name)
		if err != nil || string(got) != string(tc.data) {
			t.Fatalf("LoadESPFile(%s) = (%x, %v)", tc.cat, got, err)
		}
		list, err := st.ListESPFiles(tc.cat)
		if err != nil || len(list) != 1 || list[0].Name != tc.name {
			t.Fatalf("ListESPFiles(%s) = (%+v, %v)", tc.cat, list, err)
		}
		if err := st.DeleteESPFile(tc.cat, tc.name); err != nil {
			t.Fatalf("DeleteESPFile(%s): %v", tc.cat, err)
		}
	}

	// Missing directory lists cleanly as empty slice.
	missingSt := NewStore(filepath.Join(t.TempDir(), "none"))
	if list, err := missingSt.ListESPFiles(CategoryFirmware); err != nil || len(list) != 0 {
		t.Errorf("missing ListESPFiles = (%v, %v)", list, err)
	}
	if _, err := missingSt.LoadESPFile(CategoryFirmware, "absent.bin"); err == nil {
		t.Error("expected error reading absent firmware file")
	}
}

func TestESPPowerProfilesConcurrentRace(t *testing.T) {
	dir := t.TempDir()
	ps := NewESPPowerProfileStore(filepath.Join(dir, "esp_profiles.json"))
	st := NewStore(dir)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var emb [EmbeddingDim]float32
			emb[id] = 1
			for range 10 {
				_, _ = ps.Enroll(ESPPowerProfile{Name: "prof_" + string(rune('a'+id)), MeanMA: 100, Embedding: emb})
				_, _, _ = ps.Match(emb, 110)
				_ = ps.List()
				_, _ = st.SaveESPFile(CategoryESPBackups, "b.bin", []byte{1, 2, 3})
				_, _ = st.ListESPFiles(CategoryESPBackups)
			}
		}(g)
	}
	wg.Wait()
}

func FuzzResolveESPPath(f *testing.F) {
	f.Add("firmware.bin")
	f.Add("../etc/passwd")
	f.Add("sub/dir.map")
	f.Fuzz(func(t *testing.T, name string) {
		st := NewStore("/tmp/bus-studio-test")
		p, err := st.ResolveESPPath(CategoryFirmware, name)
		if err == nil {
			if !strings.HasPrefix(p, st.FirmwareDir()+string(os.PathSeparator)) {
				t.Fatalf("escaped sandbox: %q", p)
			}
		}
	})
}
