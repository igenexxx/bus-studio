package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/config"
	"bus-studio/internal/mcpserver"
)

func TestMCPDefaultDenyOptIn(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	var out bytes.Buffer
	err := Run(context.Background(), Options{
		SimMode:    true,
		MCPMode:    true,
		ConfigPath: cfgPath,
		DataDir:    filepath.Join(tmp, "data"),
		Stdin:      strings.NewReader(""),
		Stdout:     &out,
	})
	if !errors.Is(err, mcpserver.ErrMCPDisabled) {
		t.Fatalf("Run(--mcp with default config) = %v, want ErrMCPDisabled", err)
	}
	if !strings.Contains(err.Error(), "enable 'MCP Server (--mcp)' in Bus Studio Settings first") {
		t.Fatalf("unexpected error message: %q", err.Error())
	}
}

func TestMCPEnabledInitializeAndList38(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := config.DefaultSettings()
	cfg.MCPEnabled = true
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	req := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	err := Run(context.Background(), Options{
		SimMode:          true,
		SimScene:         "esp32s3_ok",
		MCPMode:          true,
		ConfigPath:       cfgPath,
		DataDir:          filepath.Join(tmp, "data"),
		ModelOverrideDir: filepath.Join(tmp, "models"),
		Stdin:            strings.NewReader(req),
		Stdout:           &out,
	})
	if err != nil {
		t.Fatalf("Run(--mcp enabled): %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d responses, want 2: %q", len(lines), out.String())
	}

	var initResp struct {
		Result struct {
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("unmarshal init: %v", err)
	}
	if initResp.Result.ServerInfo.Name != "bus-studio" || initResp.Result.ServerInfo.Version != "0.2.1" {
		t.Fatalf("serverInfo = %+v, want bus-studio 0.2.1", initResp.Result.ServerInfo)
	}

	var listResp struct {
		Result struct {
			Tools []mcpserver.ToolSchema `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listResp.Result.Tools) != 38 {
		t.Fatalf("tools/list = %d tools, want 38", len(listResp.Result.Tools))
	}
}

func TestProbeSimAll13ScenesAnd6Models(t *testing.T) {
	scenes := []string{
		"idle", "bme280", "esp", "wrongbaud", "spi", "servo", "floating", "brownout", "gps",
		"esp32s3_ok", "esp32s3_crash", "esp32s3_psram", "esp32s3_nvs",
	}
	if len(scenes) != len(busdrv.AllSimScenes()) {
		t.Fatalf("scene list length mismatch: %d vs %d", len(scenes), len(busdrv.AllSimScenes()))
	}

	wantDomains := []int{23, 24, 25, 26, 27, 28}
	for _, sc := range scenes {
		t.Run(sc, func(t *testing.T) {
			if parsed, ok := busdrv.ParseSimScene(sc); !ok || parsed.String() != sc {
				t.Fatalf("ParseSimScene(%q) = (%v, %v), want exact match", sc, parsed, ok)
			}
			tmp := t.TempDir()
			var out bytes.Buffer
			err := Run(context.Background(), Options{
				SimMode:          true,
				SimScene:         sc,
				ProbeMode:        true,
				ConfigPath:       filepath.Join(tmp, "config.json"),
				DataDir:          filepath.Join(tmp, "data"),
				ModelOverrideDir: filepath.Join(tmp, "models"),
				Stdout:           &out,
			})
			if err != nil {
				t.Fatalf("Run(--probe --sim --scene %s): %v", sc, err)
			}
			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("unmarshal probe JSON (%s): %v", sc, err)
			}
			if int(payload["model_count"].(float64)) != 6 {
				t.Fatalf("scene %s: model_count = %v, want 6", sc, payload["model_count"])
			}
			if payload["sim_mode"] != true || payload["sim_scene"] != sc {
				t.Fatalf("scene %s: sim_mode=%v sim_scene=%v", sc, payload["sim_mode"], payload["sim_scene"])
			}
			for _, key := range []string{"models", "verdict", "advisor", "i2c", "power", "rails", "gpio", "uart", "esp", "blackbox", "settings"} {
				if _, ok := payload[key]; !ok {
					t.Fatalf("scene %s: missing probe JSON key %q", sc, key)
				}
			}
			models, _ := payload["models"].([]any)
			if len(models) != 6 {
				t.Fatalf("scene %s: len(models) = %d, want 6", sc, len(models))
			}
			for i, rawModel := range models {
				m, _ := rawModel.(map[string]any)
				if dom := int(m["domain"].(float64)); dom != wantDomains[i] {
					t.Fatalf("scene %s: model[%d] domain = %d, want %d", sc, i, dom, wantDomains[i])
				}
				if sha, _ := m["sha256"].(string); len(sha) != 64 {
					t.Fatalf("scene %s: model %v missing 64-hex sha256", sc, m["name"])
				}
			}
			if strings.HasPrefix(sc, "esp32s3_") {
				espMap, _ := payload["esp"].(map[string]any)
				if espMap["connected"] != true || espMap["is_s3_native"] != true || espMap["port"] != "/dev/ttyACM0" {
					t.Fatalf("scene %s: unexpected esp probe snapshot: %v", sc, espMap)
				}
			}
		})
	}
}

func TestInteractiveUIExitsCleanlyOnCancel(t *testing.T) {
	tmp := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Run(ctx, Options{
		SimMode:          true,
		SimScene:         "idle",
		ConfigPath:       filepath.Join(tmp, "config.json"),
		DataDir:          filepath.Join(tmp, "data"),
		ModelOverrideDir: filepath.Join(tmp, "models"),
		FBPath:           filepath.Join(tmp, "nonexistent_fb0"),
	})
	if err != nil {
		t.Fatalf("Run(interactive UI with cancelled ctx) = %v, want nil", err)
	}
}

func TestRunInvalidConfigFails(t *testing.T) {
	tmp := t.TempDir()
	badDir := filepath.Join(tmp, "bad_config_dir")
	// Use a directory path as ConfigPath so config.Load returns a read error.
	err := Run(context.Background(), Options{
		SimMode:    true,
		ProbeMode:  true,
		ConfigPath: tmp,
		DataDir:    badDir,
	})
	if err == nil {
		t.Fatalf("expected error when ConfigPath is a directory")
	}
}
