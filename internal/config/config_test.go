package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultSettingsSafetyInvariants(t *testing.T) {
	def := DefaultSettings()
	if def.MCPEnabled {
		t.Fatal("MCPEnabled MUST default to false")
	}
	if !def.AutoRailOffOnExit {
		t.Fatal("AutoRailOffOnExit MUST default to true")
	}
	if def.ExpertMode {
		t.Fatal("ExpertMode MUST default to false (Simple Mode first)")
	}
	if !def.BlackBoxAuto {
		t.Fatal("BlackBoxAuto MUST default to true")
	}
	if def.DefaultUARTBaud != 115200 || def.DefaultI2CBus != 1 {
		t.Errorf("unexpected bus defaults: %+v", def)
	}
}

func TestSettingsSanitizeEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   Settings
		want Settings
	}{
		{
			name: "zero_struct_recovers_safe_bus_defaults",
			in:   Settings{},
			want: Settings{
				DefaultI2CBus:     0,
				DefaultUARTPort:   DefaultUARTPort,
				DefaultUARTBaud:   DefaultUARTBaud,
				DefaultSPIDev:     DefaultSPIDev,
				DefaultSPISpeedHz: DefaultSPISpeed,
			},
		},
		{
			name: "negative_and_overflow_clamped",
			in: Settings{
				DefaultI2CBus:     -5,
				DefaultUARTBaud:   12345,
				DefaultSPISpeedHz: 999999999,
			},
			want: Settings{
				DefaultI2CBus:     DefaultI2CBus,
				DefaultUARTPort:   DefaultUARTPort,
				DefaultUARTBaud:   DefaultUARTBaud,
				DefaultSPIDev:     DefaultSPIDev,
				DefaultSPISpeedHz: DefaultSPISpeed,
			},
		},
		{
			name: "valid_custom_values_preserved",
			in: Settings{
				ExpertMode:        true,
				DefaultI2CBus:     2,
				DefaultUARTPort:   "/dev/ttyUSB0",
				DefaultUARTBaud:   74880,
				DefaultSPIDev:     "/dev/spidev0.1",
				DefaultSPISpeedHz: 4000000,
				AutoRailOffOnExit: false,
				MCPEnabled:        true,
			},
			want: Settings{
				ExpertMode:        true,
				DefaultI2CBus:     2,
				DefaultUARTPort:   "/dev/ttyUSB0",
				DefaultUARTBaud:   74880,
				DefaultSPIDev:     "/dev/spidev0.1",
				DefaultSPISpeedHz: 4000000,
				AutoRailOffOnExit: false,
				MCPEnabled:        true,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.Sanitize()
			if got != tc.want {
				t.Errorf("Sanitize() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLoadSaveRoundTripAndErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")

	// Missing file returns defaults without error.
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load(missing) error = %v", err)
	}
	if got != DefaultSettings() {
		t.Errorf("Load(missing) = %+v, want defaults", got)
	}
	if _, err := Load(""); err != nil {
		t.Errorf("Load('') error = %v", err)
	}
	if err := Save("", got); err == nil {
		t.Error("Save('') expected error")
	}

	// Save & reload roundtrip with 0600 permissions.
	want := DefaultSettings()
	want.ExpertMode = true
	want.MCPEnabled = true
	want.DefaultUARTBaud = 74880
	if err := Save(path, want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file perm = %04o, want 0600", perm)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if reloaded != want {
		t.Errorf("reloaded = %+v, want %+v", reloaded, want)
	}

	// Corrupt JSON returns error + safe defaults.
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := Load(path)
	if err == nil {
		t.Error("Load(corrupt) expected parse error")
	}
	if corrupt != DefaultSettings() {
		t.Errorf("Load(corrupt) should fall back to defaults, got %+v", corrupt)
	}

	if p, err := DefaultConfigPath(); err != nil || p == "" {
		t.Errorf("DefaultConfigPath() = %q, %v", p, err)
	}
	if p, err := DefaultDataDir(); err != nil || p == "" {
		t.Errorf("DefaultDataDir() = %q, %v", p, err)
	}
	if p, err := DefaultModelOverrideDir(); err != nil || p == "" {
		t.Errorf("DefaultModelOverrideDir() = %q, %v", p, err)
	}
}
