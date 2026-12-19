package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateAll20ScreenshotsAndIcon(t *testing.T) {
	tmp := t.TempDir()
	outDir := filepath.Join(tmp, "screenshots")
	iconPath := filepath.Join(tmp, "images", "bus-studio-icon.png")

	if err := run(outDir, iconPath); err != nil {
		t.Fatalf("run() failed: %v", err)
	}

	checkPNG(t, iconPath, 256, 256)

	expected := []string{
		"home.png", "missions.png", "mission_wiring.png", "i2c_radar.png",
		"i2c_plot.png", "uart_console.png", "logic_waves.png", "power_scope.png",
		"adc_voltmeter.png", "spi_flash.png", "gpio_matrix.png", "pwm_gen.png",
		"wiring_ref.png", "saved_replay.png", "ai_advisor.png", "settings.png",
		"esp_chip_audit.png", "esp_crash_heap.png", "esp_power_profile.png", "esp_s3_pinout.png",
	}
	for _, name := range expected {
		checkPNG(t, filepath.Join(outDir, name), 320, 170)
	}
}

func checkPNG(t *testing.T, path string, wantW, wantH int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if cfg.Width != wantW || cfg.Height != wantH {
		t.Fatalf("%s dimensions = %dx%d, want %dx%d", path, cfg.Width, cfg.Height, wantW, wantH)
	}
}
