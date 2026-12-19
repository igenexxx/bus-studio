package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
)

func newTestEnv(t *testing.T, scene busdrv.SimScene) (*Server, *busengine.Engine, *busdrv.SimTransport) {
	t.Helper()
	tmp := t.TempDir()
	suite, err := busml.LoadDefaultSuite("")
	if err != nil {
		t.Fatalf("LoadDefaultSuite: %v", err)
	}
	tr := busdrv.NewSimTransport(scene)
	store := busstore.NewStore(filepath.Join(tmp, "data"))
	known := busstore.NewKnownI2CEnvStore(filepath.Join(tmp, "known_i2c.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(tmp, "fingerprints.json"))
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := config.DefaultSettings()
	cfg.MCPEnabled = true
	eng := busengine.NewEngine(tr, suite, store, known, fps, cfgPath, cfg)
	t.Cleanup(eng.Stop)
	srv := NewServer(eng, filepath.Join(tmp, "models"))
	return srv, eng, tr
}

func callTool(t *testing.T, srv *Server, name string, args map[string]any) (map[string]any, bool, string) {
	t.Helper()
	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal args: %v", err)
		}
		rawArgs = b
	}
	reqBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": rawArgs,
		},
	})
	if err != nil {
		t.Fatalf("marshal req: %v", err)
	}
	resp, notify := srv.handleLine(context.Background(), reqBytes)
	if notify {
		t.Fatalf("unexpected notification for tools/call %s", name)
	}
	if resp.Error != nil {
		return nil, true, resp.Error.Message
	}
	resMap, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type %T", resp.Result)
	}
	isErr, _ := resMap["isError"].(bool)
	content, _ := resMap["content"].([]map[string]any)
	text := ""
	if len(content) > 0 {
		text, _ = content[0]["text"].(string)
	}
	if isErr {
		return nil, true, text
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("unmarshal tool %s response JSON: %v (raw=%q)", name, err, text)
	}
	return payload, false, text
}

func TestCheckOptIn(t *testing.T) {
	if err := CheckOptIn(false); !errors.Is(err, ErrMCPDisabled) {
		t.Fatalf("CheckOptIn(false) = %v, want ErrMCPDisabled", err)
	}
	if err := CheckOptIn(true); err != nil {
		t.Fatalf("CheckOptIn(true) = %v, want nil", err)
	}
}

func TestSchemaAndHandlerParity38(t *testing.T) {
	srv, _, _ := newTestEnv(t, busdrv.SceneBenchIdle)
	schemas := ToolSchemas()
	if len(schemas) != 38 {
		t.Fatalf("len(ToolSchemas()) = %d, want exactly 38", len(schemas))
	}
	if len(srv.handlers) != 38 {
		t.Fatalf("len(srv.handlers) = %d, want exactly 38", len(srv.handlers))
	}

	wantNames := []string{
		"bus_status", "bus_advisor_diagnose", "bus_neural_suite", "bus_events_poll",
		"bus_i2c_list", "bus_i2c_scan", "bus_i2c_identify", "bus_i2c_read_regs",
		"bus_i2c_diff_watch", "bus_i2c_known_env", "bus_spi_jedec", "bus_spi_read_dump",
		"bus_spi_entropy_scan", "bus_uart_ports", "bus_uart_autobaud", "bus_uart_read_log",
		"bus_uart_send", "bus_logic_capture", "bus_logic_decode", "bus_logic_fingerprint",
		"bus_logic_export_vcd", "bus_gpio_read_all", "bus_gpio_set", "bus_pwm_control",
		"bus_rails_status", "bus_rails_set", "bus_power_status", "bus_adc_read",
		"bus_blackbox_control", "bus_captures_manage",
		"esp_chip_info", "esp_efuse_audit", "esp_partitions_inspect", "esp_crash_diagnose",
		"esp_heap_watch", "esp_power_profile", "esp_flash_backup", "esp_flash_write",
	}
	seen := make(map[string]bool, 38)
	for _, sc := range schemas {
		if seen[sc.Name] {
			t.Fatalf("duplicate schema tool name %q", sc.Name)
		}
		seen[sc.Name] = true
		if strings.TrimSpace(sc.Description) == "" {
			t.Fatalf("empty description for %q", sc.Name)
		}
		if sc.InputSchema["type"] != "object" {
			t.Fatalf("schema %q inputSchema.type = %v, want object", sc.Name, sc.InputSchema["type"])
		}
		if _, ok := srv.handlers[sc.Name]; !ok {
			t.Fatalf("schema tool %q missing handler", sc.Name)
		}
	}
	for _, want := range wantNames {
		if !seen[want] {
			t.Fatalf("expected canonical tool %q missing from ToolSchemas()", want)
		}
	}
}

func TestJSONRPCProtocolAndStdio(t *testing.T) {
	srv, _, _ := newTestEnv(t, busdrv.SceneBenchIdle)
	input := strings.Join([]string{
		"",
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":"bad"}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"nonexistent_tool"}}`,
		`{not-json}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("got %d responses, want 7 (notification & blank line skipped): %v", len(lines), lines)
	}

	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	if initResp.Result.ServerInfo.Name != "bus-studio" || initResp.Result.ServerInfo.Version != "0.2.1" {
		t.Fatalf("serverInfo = %+v, want bus-studio 0.2.1", initResp.Result.ServerInfo)
	}

	var listResp struct {
		Result struct {
			Tools []ToolSchema `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listResp.Result.Tools) != 38 {
		t.Fatalf("tools/list count = %d, want 38", len(listResp.Result.Tools))
	}

	// Nil engine returns tool error cleanly, and cancelled context exits early.
	nilSrv := NewServer(nil)
	_, isErr, msg := callTool(t, nilSrv, "bus_status", nil)
	if !isErr || !strings.Contains(msg, "unavailable") {
		t.Fatalf("nil engine = (%v, %q), want unavailable error", isErr, msg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var canceledOut bytes.Buffer
	if err := srv.ServeStdio(ctx, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"ping"}`+"\n"), &canceledOut); err != nil {
		t.Fatalf("ServeStdio cancelled: %v", err)
	}
	if canceledOut.Len() != 0 {
		t.Fatalf("expected no output on pre-cancelled context, got %q", canceledOut.String())
	}
}

func TestStatusAdvisorNeuralEventsAndStore(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.ScenePowerBrownout)

	st, isErr, msg := callTool(t, srv, "bus_status", nil)
	if isErr {
		t.Fatalf("bus_status failed: %s", msg)
	}
	if st["server"] != "bus-studio" || st["version"] != "0.2.1" || int(st["model_count"].(float64)) != 6 {
		t.Fatalf("unexpected bus_status: %v", st)
	}

	// Advisor diagnose with all, power focus, esp focus, and invalid focus.
	adv, isErr, msg := callTool(t, srv, "bus_advisor_diagnose", map[string]any{"focus": "power"})
	if isErr || int(adv["hint_count"].(float64)) == 0 {
		t.Fatalf("bus_advisor_diagnose(power) = (%v, %v, %s)", adv, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_advisor_diagnose", map[string]any{"focus": "all"}); isErr {
		t.Fatalf("bus_advisor_diagnose(all) failed")
	}
	if _, isErr, _ := callTool(t, srv, "bus_advisor_diagnose", map[string]any{"focus": "esp"}); isErr {
		t.Fatalf("bus_advisor_diagnose(esp) failed")
	}
	if _, isErr, _ := callTool(t, srv, "bus_advisor_diagnose", map[string]any{"focus": "bogus"}); !isErr {
		t.Fatalf("expected error for unsupported advisor focus")
	}

	// Neural suite Domains 23-28 (6 models).
	ns, isErr, msg := callTool(t, srv, "bus_neural_suite", nil)
	if isErr {
		t.Fatalf("bus_neural_suite failed: %s", msg)
	}
	if int(ns["model_count"].(float64)) != 6 || int(ns["total_byte_size"].(float64)) <= 0 {
		t.Fatalf("unexpected bus_neural_suite: %v", ns)
	}
	if ns["override_dir"] == "" {
		t.Fatalf("expected non-empty override_dir")
	}

	// Events poll.
	ev, isErr, msg := callTool(t, srv, "bus_events_poll", map[string]any{"since_id": 0, "limit": 10})
	if isErr || int(ev["count"].(float64)) == 0 {
		t.Fatalf("bus_events_poll = (%v, %v, %s)", ev, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_events_poll", map[string]any{"limit": -1}); !isErr {
		t.Fatalf("expected error on negative limit")
	}

	// Black-Box control: status, set_auto, dump_now, invalid action.
	if _, isErr, msg := callTool(t, srv, "bus_blackbox_control", map[string]any{"action": "status"}); isErr {
		t.Fatalf("blackbox status: %s", msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_blackbox_control", map[string]any{"action": "set_auto", "enabled": false}); isErr {
		t.Fatalf("blackbox set_auto: %s", msg)
	}
	bb, isErr, msg := callTool(t, srv, "bus_blackbox_control", map[string]any{"action": "dump_now", "reason": "bench_test"})
	if isErr {
		t.Fatalf("blackbox dump_now: %s", msg)
	}
	savedFile, _ := bb["saved_file"].(string)
	if savedFile == "" {
		t.Fatalf("expected saved_file from dump_now")
	}
	if _, isErr, _ := callTool(t, srv, "bus_blackbox_control", map[string]any{"action": "bogus"}); !isErr {
		t.Fatalf("expected error for invalid blackbox action")
	}

	// Captures manage: list, adversarial guards (no confirm, path traversal, invalid subdir), then valid delete.
	listed, isErr, msg := callTool(t, srv, "bus_captures_manage", map[string]any{"action": "list"})
	if isErr || int(listed["count"].(float64)) == 0 {
		t.Fatalf("captures list = (%v, %v, %s)", listed, isErr, msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_captures_manage", map[string]any{"action": "list", "subdir": "captures"}); isErr {
		t.Fatalf("captures list subdir: %s", msg)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"invalid_action", map[string]any{"action": "wipe"}},
		{"invalid_subdir_list", map[string]any{"action": "list", "subdir": "../etc"}},
		{"delete_missing_confirm", map[string]any{"action": "delete", "subdir": "captures", "filename": savedFile}},
		{"delete_traversal", map[string]any{"action": "delete", "subdir": "captures", "filename": "../../etc/passwd", "confirm": true}},
		{"delete_empty_name", map[string]any{"action": "delete", "subdir": "captures", "confirm": true}},
		{"delete_bad_subdir", map[string]any{"action": "delete", "subdir": "bad", "filename": savedFile, "confirm": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, isErr, _ := callTool(t, srv, "bus_captures_manage", tc.args); !isErr {
				t.Fatalf("expected refusal for %s", tc.name)
			}
		})
	}
	if _, isErr, msg := callTool(t, srv, "bus_captures_manage", map[string]any{
		"action": "delete", "subdir": "captures", "filename": savedFile, "confirm": true,
	}); isErr {
		t.Fatalf("valid delete failed: %s", msg)
	}
	_ = eng
}

func TestI2CAndSPITools(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneGroveBME280)

	if res, isErr, msg := callTool(t, srv, "bus_i2c_list", nil); isErr || int(res["count"].(float64)) == 0 {
		t.Fatalf("bus_i2c_list = (%v, %v, %s)", res, isErr, msg)
	}
	scanAll, isErr, msg := callTool(t, srv, "bus_i2c_scan", map[string]any{"bus": 1})
	if isErr || int(scanAll["new_count"].(float64)) == 0 {
		t.Fatalf("bus_i2c_scan = (%v, %v, %s)", scanAll, isErr, msg)
	}
	scanNew, isErr, msg := callTool(t, srv, "bus_i2c_scan", map[string]any{"new_only": true})
	if isErr || int(scanNew["count"].(float64)) == 0 {
		t.Fatalf("bus_i2c_scan(new_only) = (%v, %v, %s)", scanNew, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_scan", map[string]any{"bus": -1}); !isErr {
		t.Fatalf("expected error on negative I2C bus")
	}

	// Identify BME280 via hex string, decimal string, and integer.
	for _, addrVal := range []any{"0x76", "118", 0x76} {
		idRes, isErr, msg := callTool(t, srv, "bus_i2c_identify", map[string]any{"bus": 1, "addr": addrVal})
		if isErr || idRes["verified"] != true {
			t.Fatalf("bus_i2c_identify(%v) = (%v, %v, %s)", addrVal, idRes, isErr, msg)
		}
	}
	// Bare hex with a-f digits also parses cleanly (0x3c = SSD1306 in SceneGroveBME280).
	if idRes, isErr, msg := callTool(t, srv, "bus_i2c_identify", map[string]any{"bus": 1, "addr": "3c"}); isErr || idRes["addr_hex"] != "0x3C" {
		t.Fatalf("bus_i2c_identify(3c) = (%v, %v, %s)", idRes, isErr, msg)
	}
	for _, badAddr := range []any{0x01, 0x78, "zz", "", nil, true} {
		if _, isErr, _ := callTool(t, srv, "bus_i2c_identify", map[string]any{"addr": badAddr}); !isErr {
			t.Fatalf("expected error for invalid addr %v", badAddr)
		}
	}

	// Read regs & bounds checks.
	regs, isErr, msg := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"addr": "0x76", "start_reg": 0xD0, "length": 1})
	if isErr || regs["hex"] != "60" {
		t.Fatalf("bus_i2c_read_regs(0xD0) = (%v, %v, %s)", regs, isErr, msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"addr": 0x76}); isErr {
		t.Fatalf("bus_i2c_read_regs default length failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"addr": 0x76, "start_reg": 256}); !isErr {
		t.Fatalf("expected start_reg out-of-range error")
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"addr": 0x76, "length": 257}); !isErr {
		t.Fatalf("expected length out-of-range error")
	}

	// Diff watch on BME280 fluctuating registers.
	diffRes, isErr, msg := callTool(t, srv, "bus_i2c_diff_watch", map[string]any{"bus": 1, "addr": "0x76", "steps": 4})
	if isErr || int(diffRes["changed_count"].(float64)) == 0 {
		t.Fatalf("bus_i2c_diff_watch = (%v, %v, %s)", diffRes, isErr, msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_i2c_diff_watch", nil); isErr {
		t.Fatalf("bus_i2c_diff_watch default args failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_diff_watch", map[string]any{"bus": -1}); !isErr {
		t.Fatalf("expected negative bus error")
	}

	// KnownEnv: status, learn, clear without confirm refused, clear with confirm succeeds.
	if _, isErr, msg := callTool(t, srv, "bus_i2c_known_env", map[string]any{"action": "status"}); isErr {
		t.Fatalf("known_env status: %s", msg)
	}
	learned, isErr, msg := callTool(t, srv, "bus_i2c_known_env", map[string]any{"action": "learn"})
	if isErr || int(learned["new_count"].(float64)) != 0 {
		t.Fatalf("known_env learn = (%v, %v, %s)", learned, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_known_env", map[string]any{"action": "clear"}); !isErr {
		t.Fatalf("expected refusal for known_env clear without confirm")
	}
	if _, isErr, msg := callTool(t, srv, "bus_i2c_known_env", map[string]any{"action": "clear", "confirm": true}); isErr {
		t.Fatalf("known_env clear failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_known_env", map[string]any{"action": "invalid"}); !isErr {
		t.Fatalf("expected invalid known_env action error")
	}

	// SPI Flash lab on Winbond W25Q64 scene.
	eng.SetScene(busdrv.SceneSPIWinbond)
	jedec, isErr, msg := callTool(t, srv, "bus_spi_jedec", map[string]any{"dev": "/dev/spidev0.1", "speed_hz": 2000000})
	if isErr {
		t.Fatalf("bus_spi_jedec failed: %s", msg)
	}
	decoded, _ := jedec["decoded"].(map[string]any)
	if decoded["valid"] != true || decoded["manufacturer"] != "Winbond" {
		t.Fatalf("unexpected JEDEC decoded: %v", decoded)
	}

	dumpRes, isErr, msg := callTool(t, srv, "bus_spi_read_dump", map[string]any{"length": 4096, "filename": "w25q_head.bin"})
	if isErr || dumpRes["read_only"] != true {
		t.Fatalf("bus_spi_read_dump = (%v, %v, %s)", dumpRes, isErr, msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_spi_read_dump", nil); isErr {
		t.Fatalf("bus_spi_read_dump default args failed: %s", msg)
	}
	// Adversarial SPI guards: > 16 MiB, negative length, path traversal.
	if _, isErr, msg := callTool(t, srv, "bus_spi_read_dump", map[string]any{"length": busdrv.MaxSPIFlashReadBytes + 1}); !isErr || !strings.Contains(msg, "16 MiB") {
		t.Fatalf("expected 16 MiB cap refusal, got (%v, %q)", isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_spi_read_dump", map[string]any{"length": -10}); !isErr {
		t.Fatalf("expected negative SPI length error")
	}
	if _, isErr, _ := callTool(t, srv, "bus_spi_read_dump", map[string]any{"filename": "../escape.bin"}); !isErr {
		t.Fatalf("expected SPI filename traversal refusal")
	}

	entRes, isErr, msg := callTool(t, srv, "bus_spi_entropy_scan", map[string]any{"length": 8192})
	if isErr || len(entRes["blocks"].([]any)) == 0 {
		t.Fatalf("bus_spi_entropy_scan = (%v, %v, %s)", entRes, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_spi_entropy_scan", map[string]any{"length": busdrv.MaxSPIFlashReadBytes + 1}); !isErr {
		t.Fatalf("expected entropy scan >16 MiB refusal")
	}
}

func TestUARTAndLogicTools(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneUARTWrongBaud)

	ports, isErr, msg := callTool(t, srv, "bus_uart_ports", nil)
	if isErr || int(ports["count"].(float64)) == 0 {
		t.Fatalf("bus_uart_ports = (%v, %v, %s)", ports, isErr, msg)
	}
	ab, isErr, msg := callTool(t, srv, "bus_uart_autobaud", map[string]any{"port": "/dev/ttyS0"})
	if isErr || int(ab["baud"].(float64)) != 74880 {
		t.Fatalf("bus_uart_autobaud = (%v, %v, %s), want 74880", ab, isErr, msg)
	}

	eng.SetScene(busdrv.SceneUARTESPBoot)
	logRes, isErr, msg := callTool(t, srv, "bus_uart_read_log", map[string]any{"port": "/dev/ttyS0", "baud": 115200, "limit": 20})
	if isErr || int(logRes["count"].(float64)) == 0 {
		t.Fatalf("bus_uart_read_log = (%v, %v, %s)", logRes, isErr, msg)
	}

	// Adversarial UART TX guards.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"missing_confirm_hw", map[string]any{"data": "AT\r\n"}},
		{"empty_data", map[string]any{"data": "", "confirm_hw": true}},
		{"exceeds_256B", map[string]any{"data": strings.Repeat("A", 257), "confirm_hw": true}},
		{"invalid_hex", map[string]any{"data": "ZZZZ", "hex": true, "confirm_hw": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, isErr, _ := callTool(t, srv, "bus_uart_send", tc.args); !isErr {
				t.Fatalf("expected UART send refusal for %s", tc.name)
			}
		})
	}
	if res, isErr, msg := callTool(t, srv, "bus_uart_send", map[string]any{"data": "AT\r\n", "confirm_hw": true}); isErr || int(res["bytes_sent"].(float64)) != 4 {
		t.Fatalf("bus_uart_send ASCII = (%v, %v, %s)", res, isErr, msg)
	}
	if res, isErr, msg := callTool(t, srv, "bus_uart_send", map[string]any{"data": "DE AD BE EF", "hex": true, "confirm_hw": true}); isErr || res["hex"] != "deadbeef" {
		t.Fatalf("bus_uart_send HEX = (%v, %v, %s)", res, isErr, msg)
	}

	// 4-CH Logic Analyzer on Servo PWM scene.
	eng.SetScene(busdrv.SceneLogicServoPWM)
	// Decode auto-captures in sim mode if no edges yet.
	if _, isErr, msg := callTool(t, srv, "bus_logic_decode", nil); isErr {
		t.Fatalf("bus_logic_decode auto-capture failed: %s", msg)
	}
	capRes, isErr, msg := callTool(t, srv, "bus_logic_capture", map[string]any{"lines": []int{5, 16, 22, 23}, "duration_ms": 9999})
	if isErr || int(capRes["requested_ms"].(float64)) != 5000 || int(capRes["edge_count"].(float64)) == 0 {
		t.Fatalf("bus_logic_capture = (%v, %v, %s)", capRes, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_capture", map[string]any{"duration_ms": -5}); !isErr {
		t.Fatalf("expected negative duration_ms error")
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_capture", map[string]any{"lines": []int{99}}); !isErr {
		t.Fatalf("expected out-of-range GPIO line error")
	}

	if _, isErr, msg := callTool(t, srv, "bus_logic_decode", map[string]any{"channel": 0}); isErr {
		t.Fatalf("bus_logic_decode ch0 failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_decode", map[string]any{"channel": 5}); !isErr {
		t.Fatalf("expected invalid channel error")
	}

	// Fingerprints: list, enroll (missing name refused, valid succeeds), clear (confirm required).
	if _, isErr, msg := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "list"}); isErr {
		t.Fatalf("fingerprint list failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "enroll"}); !isErr {
		t.Fatalf("expected enroll missing name error")
	}
	if _, isErr, msg := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "enroll", "name": "servo_50hz", "channel": 0}); isErr {
		t.Fatalf("fingerprint enroll failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "clear"}); !isErr {
		t.Fatalf("expected fingerprint clear refusal without confirm")
	}
	if _, isErr, msg := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "clear", "confirm": true}); isErr {
		t.Fatalf("fingerprint clear failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "bogus"}); !isErr {
		t.Fatalf("expected invalid fingerprint action error")
	}

	// Logic export VCD & CSV + adversarial checks.
	if _, isErr, msg := callTool(t, srv, "bus_logic_export_vcd", map[string]any{"format": "vcd", "filename": "servo_trace.vcd"}); isErr {
		t.Fatalf("export vcd failed: %s", msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_logic_export_vcd", map[string]any{"format": "csv"}); isErr {
		t.Fatalf("export csv auto-name failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_export_vcd", map[string]any{"format": "json"}); !isErr {
		t.Fatalf("expected unsupported format error")
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_export_vcd", map[string]any{"format": "vcd", "filename": "../pwn.vcd"}); !isErr {
		t.Fatalf("expected path traversal refusal on VCD export")
	}
}

func TestGPIOPWMRailsPowerAndADCTools(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneBenchIdle)

	pins, isErr, msg := callTool(t, srv, "bus_gpio_read_all", nil)
	if isErr || int(pins["count"].(float64)) != busdrv.NumBCMUserBankLines {
		t.Fatalf("bus_gpio_read_all = (%v, %v, %s)", pins, isErr, msg)
	}

	// Adversarial GPIO guards: missing confirm_hw, missing line, protected system pins.
	if _, isErr, _ := callTool(t, srv, "bus_gpio_set", map[string]any{"line": 5, "high": true}); !isErr {
		t.Fatalf("expected confirm_hw refusal for bus_gpio_set")
	}
	if _, isErr, _ := callTool(t, srv, "bus_gpio_set", map[string]any{"confirm_hw": true}); !isErr {
		t.Fatalf("expected missing line refusal")
	}
	for _, protectedPin := range []int{0, 2, 8, 14, 18, 24, 25} {
		_, isErr, msg := callTool(t, srv, "bus_gpio_set", map[string]any{"line": protectedPin, "high": true, "confirm_hw": true})
		if !isErr || !strings.Contains(msg, busdrv.ErrProtectedPin.Error()) {
			t.Fatalf("protected pin %d = (%v, %q), want ErrProtectedPin", protectedPin, isErr, msg)
		}
	}
	if res, isErr, msg := callTool(t, srv, "bus_gpio_set", map[string]any{"line": 5, "high": true, "confirm_hw": true}); isErr || int(res["value"].(float64)) != 1 {
		t.Fatalf("safe pin GPIO5 high = (%v, %v, %s)", res, isErr, msg)
	}

	// PWM control: enabling requires confirm_hw, disabling does not.
	if _, isErr, _ := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "enabled": true, "freq_hz": 50, "duty_pct": 7.5}); !isErr {
		t.Fatalf("expected confirm_hw refusal when enabling PWM")
	}
	if _, isErr, _ := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "preset": "servo_mid"}); !isErr {
		t.Fatalf("expected confirm_hw refusal for non-off PWM preset")
	}
	if _, isErr, _ := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 4, "enabled": false}); !isErr {
		t.Fatalf("expected invalid PWM channel error")
	}
	if _, isErr, msg := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "preset": "servo_mid", "confirm_hw": true}); isErr {
		t.Fatalf("PWM preset servo_mid failed: %s", msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 1, "enabled": true, "duty_pct": 50, "confirm_hw": true}); isErr {
		t.Fatalf("PWM manual enable failed: %s", msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "preset": "off"}); isErr {
		t.Fatalf("PWM preset off without confirm_hw failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "preset": "unknown", "confirm_hw": true}); !isErr {
		t.Fatalf("expected unknown PWM preset error")
	}

	// Rails: status, confirm_hw guard, unknown rail guard, toggle ON/OFF.
	if _, isErr, msg := callTool(t, srv, "bus_rails_status", nil); isErr {
		t.Fatalf("bus_rails_status failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_rails_set", map[string]any{"rail": "grove_5v", "on": true}); !isErr {
		t.Fatalf("expected confirm_hw refusal for bus_rails_set")
	}
	if _, isErr, _ := callTool(t, srv, "bus_rails_set", map[string]any{"rail": "", "on": true, "confirm_hw": true}); !isErr {
		t.Fatalf("expected empty rail refusal")
	}
	if _, isErr, _ := callTool(t, srv, "bus_rails_set", map[string]any{"rail": "invalid_rail", "on": true, "confirm_hw": true}); !isErr {
		t.Fatalf("expected unknown rail refusal")
	}
	if _, isErr, msg := callTool(t, srv, "bus_rails_set", map[string]any{"rail": "grove_5v", "on": true, "confirm_hw": true}); isErr {
		t.Fatalf("bus_rails_set grove_5v ON failed: %s", msg)
	}

	// Power status & ADC read (idle + brownout).
	pwr, isErr, msg := callTool(t, srv, "bus_power_status", nil)
	if isErr || pwr["power_alert"] != false {
		t.Fatalf("bus_power_status idle = (%v, %v, %s)", pwr, isErr, msg)
	}
	adc, isErr, msg := callTool(t, srv, "bus_adc_read", nil)
	if isErr || len(adc["channels"].([]any)) != 6 {
		t.Fatalf("bus_adc_read = (%v, %v, %s)", adc, isErr, msg)
	}
	eng.SetScene(busdrv.ScenePowerBrownout)
	eng.TickOnce(eng.Snapshot().Power.Sample.Timestamp)
	pwrBad, isErr, msg := callTool(t, srv, "bus_power_status", nil)
	if isErr || pwrBad["power_alert"] != true {
		t.Fatalf("bus_power_status brownout = (%v, %v, %s)", pwrBad, isErr, msg)
	}
}

func TestConcurrentToolCallsRaceFree(t *testing.T) {
	srv, _, _ := newTestEnv(t, busdrv.SceneGroveBME280)
	tools := []struct {
		name string
		args map[string]any
	}{
		{"bus_status", nil},
		{"bus_advisor_diagnose", map[string]any{"focus": "all"}},
		{"bus_neural_suite", nil},
		{"bus_events_poll", map[string]any{"since_id": 0, "limit": 16}},
		{"bus_i2c_scan", map[string]any{"bus": 1}},
		{"bus_gpio_read_all", nil},
		{"bus_power_status", nil},
		{"bus_logic_capture", map[string]any{"duration_ms": 50}},
	}

	var wg sync.WaitGroup
	errs := make(chan string, len(tools)*6)
	for i := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := range 6 {
				tc := tools[(worker+j)%len(tools)]
				reqBytes, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      worker*100 + j,
					"method":  "tools/call",
					"params":  map[string]any{"name": tc.name, "arguments": tc.args},
				})
				resp, _ := srv.handleLine(context.Background(), reqBytes)
				if resp.Error != nil {
					errs <- fmt.Sprintf("%s: %s", tc.name, resp.Error.Message)
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent tool call failed: %s", e)
	}
}

func TestAdversarialInvalidJSONAndNilDeps(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneGroveBME280)

	// 1. Malformed JSON arguments across all parameterized tools must return isError cleanly.
	paramTools := []string{
		"bus_advisor_diagnose", "bus_events_poll", "bus_blackbox_control", "bus_captures_manage",
		"bus_i2c_scan", "bus_i2c_identify", "bus_i2c_read_regs", "bus_i2c_diff_watch", "bus_i2c_known_env",
		"bus_spi_jedec", "bus_spi_read_dump", "bus_spi_entropy_scan",
		"bus_uart_autobaud", "bus_uart_read_log", "bus_uart_send",
		"bus_logic_capture", "bus_logic_decode", "bus_logic_fingerprint", "bus_logic_export_vcd",
		"bus_gpio_set", "bus_pwm_control", "bus_rails_set",
	}
	for _, name := range paramTools {
		reqBytes := []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":"bad"}}`, name))
		resp, _ := srv.handleLine(context.Background(), reqBytes)
		resMap, _ := resp.Result.(map[string]any)
		if isErr, _ := resMap["isError"].(bool); !isErr {
			t.Fatalf("tool %s accepted malformed JSON arguments", name)
		}
	}

	// 2. Targeted branch coverage on healthy sim engine.
	if _, isErr, _ := callTool(t, srv, "bus_i2c_identify", map[string]any{"bus": -1, "addr": "0x76"}); !isErr {
		t.Fatalf("expected negative bus error on identify")
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"bus": -1, "addr": "0x76"}); !isErr {
		t.Fatalf("expected negative bus error on read_regs")
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_read_regs", map[string]any{"bus": 1, "addr": "0x44"}); !isErr {
		t.Fatalf("expected NACK error on absent I2C addr 0x44")
	}
	if _, isErr, _ := callTool(t, srv, "bus_i2c_diff_watch", map[string]any{"addr": "0x01"}); !isErr {
		t.Fatalf("expected invalid addr error on diff_watch")
	}
	// Diff watch with auto-scan when SelectedAddr == 0, and learn before scan.
	freshSrv, _, _ := newTestEnv(t, busdrv.SceneGroveBME280)
	if _, isErr, msg := callTool(t, freshSrv, "bus_i2c_known_env", map[string]any{"action": "learn"}); isErr {
		t.Fatalf("learn before scan failed: %s", msg)
	}
	freshSrv2, _, _ := newTestEnv(t, busdrv.SceneGroveBME280)
	if _, isErr, msg := callTool(t, freshSrv2, "bus_i2c_diff_watch", nil); isErr {
		t.Fatalf("diff_watch auto-scan failed: %s", msg)
	}
	if _, isErr, _ := callTool(t, srv, "bus_uart_read_log", map[string]any{"baud": 10}); !isErr {
		t.Fatalf("expected invalid baud error on read_log")
	}
	if _, isErr, _ := callTool(t, srv, "bus_uart_send", map[string]any{"data": "   ", "hex": true, "confirm_hw": true}); !isErr {
		t.Fatalf("expected empty hex payload error")
	}
	if _, isErr, _ := callTool(t, srv, "bus_uart_send", map[string]any{"baud": 10, "data": "hi", "confirm_hw": true}); !isErr {
		t.Fatalf("expected invalid baud error on uart_send")
	}
	if _, isErr, _ := callTool(t, srv, "bus_logic_fingerprint", map[string]any{"action": "enroll", "name": "before_cap"}); !isErr {
		t.Fatalf("expected enroll before capture error")
	}
	if _, isErr, msg := callTool(t, srv, "bus_gpio_set", map[string]any{"line": 5, "high": false, "confirm_hw": true}); isErr {
		t.Fatalf("gpio low failed: %s", msg)
	}
	if _, isErr, msg := callTool(t, srv, "bus_pwm_control", map[string]any{"channel": 0, "enabled": false}); isErr {
		t.Fatalf("pwm disable without confirm_hw failed: %s", msg)
	}
	// UART log limit truncation when multiple lines are buffered.
	eng.SetScene(busdrv.SceneUARTESPBoot)
	_, _, _ = callTool(t, srv, "bus_uart_read_log", map[string]any{"port": "/dev/ttyS0", "baud": 115200, "limit": 50})
	if res, isErr, msg := callTool(t, srv, "bus_uart_read_log", map[string]any{"limit": 1}); isErr || int(res["count"].(float64)) != 1 {
		t.Fatalf("uart_read_log limit=1 = (%v, %v, %s)", res, isErr, msg)
	}

	// 3. Engine with nil transport/store/known/fps returns errors gracefully (no panics).
	bareEng := busengine.NewEngine(nil, nil, nil, nil, nil, "", config.DefaultSettings())
	bareSrv := NewServer(bareEng)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"bus_i2c_list", nil},
		{"bus_i2c_scan", nil},
		{"bus_i2c_identify", map[string]any{"addr": "0x76"}},
		{"bus_i2c_read_regs", map[string]any{"addr": "0x76"}},
		{"bus_i2c_known_env", map[string]any{"action": "learn"}},
		{"bus_i2c_known_env", map[string]any{"action": "clear", "confirm": true}},
		{"bus_spi_jedec", nil},
		{"bus_spi_read_dump", map[string]any{"length": 512}},
		{"bus_spi_entropy_scan", map[string]any{"length": 512}},
		{"bus_uart_ports", nil},
		{"bus_uart_autobaud", map[string]any{"port": "/dev/ttyS0"}},
		{"bus_uart_read_log", nil},
		{"bus_uart_send", map[string]any{"data": "ok", "confirm_hw": true}},
		{"bus_logic_capture", nil},
		{"bus_logic_fingerprint", map[string]any{"action": "clear", "confirm": true}},
		{"bus_logic_export_vcd", map[string]any{"format": "vcd"}},
		{"bus_gpio_read_all", nil},
		{"bus_gpio_set", map[string]any{"line": 5, "high": true, "confirm_hw": true}},
		{"bus_pwm_control", map[string]any{"channel": 0, "enabled": false}},
		{"bus_rails_set", map[string]any{"rail": "grove_5v", "on": true, "confirm_hw": true}},
		{"bus_blackbox_control", map[string]any{"action": "dump_now"}},
		{"bus_captures_manage", map[string]any{"action": "list"}},
	} {
		if _, isErr, _ := callTool(t, bareSrv, tc.name, tc.args); !isErr {
			t.Fatalf("bare engine tool %s(%v) unexpectedly succeeded", tc.name, tc.args)
		}
	}
}
