package mcpserver

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
	"bus-studio/internal/esp32"
)

func TestNeuralSuite6ModelsDomains23To28(t *testing.T) {
	srv, _, _ := newTestEnv(t, busdrv.SceneESP32S3Healthy)

	ns, isErr, msg := callTool(t, srv, "bus_neural_suite", nil)
	if isErr {
		t.Fatalf("bus_neural_suite failed: %s", msg)
	}
	if int(ns["model_count"].(float64)) != 6 {
		t.Fatalf("model_count = %v, want 6", ns["model_count"])
	}
	wantDomains := []int{23, 24, 25, 26, 27, 28}
	rawDomains, _ := ns["domains"].([]any)
	if len(rawDomains) != len(wantDomains) {
		t.Fatalf("domains = %v, want %v", rawDomains, wantDomains)
	}
	for i, want := range wantDomains {
		if int(rawDomains[i].(float64)) != want {
			t.Fatalf("domains[%d] = %v, want %d", i, rawDomains[i], want)
		}
	}
	rawModels, _ := ns["models"].([]any)
	sumBytes := 0
	for _, rm := range rawModels {
		m, _ := rm.(map[string]any)
		sz := int(m["byte_size"].(float64))
		if sz <= 0 {
			t.Fatalf("model %v has non-positive byte_size %d", m["name"], sz)
		}
		if sha, _ := m["sha256"].(string); len(sha) != 64 {
			t.Fatalf("model %v has invalid sha256 %q", m["name"], sha)
		}
		sumBytes += sz
	}
	if got := int(ns["total_byte_size"].(float64)); got != sumBytes || got <= 0 {
		t.Fatalf("total_byte_size = %d, want sum %d > 0", got, sumBytes)
	}
}

func TestESPChipEFuseAndPartitionsRedaction(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneESP32S3Healthy)

	// 1. esp_chip_info across valid reset_mode values + invalid reset_mode refusal.
	for _, mode := range []string{"", "auto", "s3_usb_jtag", "classic_uart", "normal"} {
		res, isErr, msg := callTool(t, srv, "esp_chip_info", map[string]any{"reset_mode": mode})
		if isErr {
			t.Fatalf("esp_chip_info(reset_mode=%q) failed: %s", mode, msg)
		}
		if res["connected"] != true || res["is_s3_native"] != true || res["read_only"] != true {
			t.Fatalf("unexpected esp_chip_info(%q): %v", mode, res)
		}
		chip, _ := res["chip"].(map[string]any)
		if chip["family"] != "ESP32-S3" || chip["valid"] != true {
			t.Fatalf("unexpected chip info: %v", chip)
		}
	}
	if _, isErr, _ := callTool(t, srv, "esp_chip_info", map[string]any{"reset_mode": "bogus_reset"}); !isErr {
		t.Fatal("expected error for invalid reset_mode")
	}

	// 2. esp_efuse_audit strictly read-only Grade A on esp32s3_ok.
	efOk, isErr, msg := callTool(t, srv, "esp_efuse_audit", map[string]any{"port": "/dev/ttyACM0"})
	if isErr {
		t.Fatalf("esp_efuse_audit(esp32s3_ok) failed: %s", msg)
	}
	if efOk["grade"] != "A" || efOk["read_only"] != true || efOk["efuse_writes"] != false {
		t.Fatalf("unexpected esp_efuse_audit(ok): %v", efOk)
	}

	// 3. esp_partitions_inspect on esp32s3_ok (scan_nvs default true & explicit false).
	pOk, isErr, msg := callTool(t, srv, "esp_partitions_inspect", nil)
	if isErr || int(pOk["partition_count"].(float64)) != 4 || pOk["redacted_nvs"] != true {
		t.Fatalf("esp_partitions_inspect(ok) = (%v, %v, %s)", pOk, isErr, msg)
	}
	pNoNVS, isErr, msg := callTool(t, srv, "esp_partitions_inspect", map[string]any{"scan_nvs": false})
	if isErr || pNoNVS["scan_nvs"] != false {
		t.Fatalf("esp_partitions_inspect(scan_nvs=false) = (%v, %v, %s)", pNoNVS, isErr, msg)
	}

	// 4. Switch to esp32s3_nvs: Grade F eFuse + NVS high_risk with strict secret redaction.
	eng.SetScene(busdrv.SceneESP32S3NVSAudit)
	efRisk, isErr, msg := callTool(t, srv, "esp_efuse_audit", nil)
	if isErr || (efRisk["grade"] != "D" && efRisk["grade"] != "F") {
		t.Fatalf("esp_efuse_audit(nvs) = (%v, %v, %s), want Grade D or F", efRisk, isErr, msg)
	}
	pRisk, isErr, rawJSON := callTool(t, srv, "esp_partitions_inspect", map[string]any{"scan_nvs": true})
	if isErr {
		t.Fatalf("esp_partitions_inspect(nvs) failed: %s", rawJSON)
	}
	nvs, _ := pRisk["nvs_risk"].(map[string]any)
	if nvs["high_risk"] != true {
		t.Fatalf("expected nvs_risk.high_risk=true on esp32s3_nvs, got %v", nvs)
	}
	findings, _ := nvs["findings"].([]any)
	if len(findings) == 0 {
		t.Fatalf("expected >=1 redacted NVS findings on esp32s3_nvs")
	}
	for _, rf := range findings {
		f, _ := rf.(map[string]any)
		rv, _ := f["redacted_value"].(string)
		if !strings.HasPrefix(rv, "[REDACTED") {
			t.Fatalf("NVS finding leaked unredacted value: %v", f)
		}
	}
	// Privacy invariant: raw simulated secret strings must NEVER appear anywhere in MCP output.
	for _, secretSubstr := range []string{"SuperSecret", "hunter2", "sk_live", "MyHomeWiFiPass", "mqtt_pass_123"} {
		if strings.Contains(rawJSON, secretSubstr) {
			t.Fatalf("raw secret %q leaked into esp_partitions_inspect JSON!", secretSubstr)
		}
	}

	// Verify advisor focus="esp" surfaces the unencrypted NVS security hint.
	adv, isErr, msg := callTool(t, srv, "bus_advisor_diagnose", map[string]any{"focus": "esp"})
	if isErr || int(adv["hint_count"].(float64)) == 0 {
		t.Fatalf("bus_advisor_diagnose(esp) on esp32s3_nvs = (%v, %v, %s)", adv, isErr, msg)
	}

	// Direct unit check that enforceRedactedNVSAudit sanitizes any unredacted RedactedValue.
	cleaned := enforceRedactedNVSAudit(esp32.NVSAudit{
		Findings: []esp32.NVSSecretFinding{{Namespace: "wifi", Key: "sta.pswd", RedactedValue: "RAW_SECRET_LEAK"}},
	})
	if cleaned.Findings[0].RedactedValue != "[REDACTED]" {
		t.Fatalf("enforceRedactedNVSAudit failed to redact raw value: %+v", cleaned.Findings[0])
	}
}

func TestESPCrashHeapAndPowerProfileTools(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneESP32S3CrashLeak)

	// Stage a sandboxed linker symbol map under symbols/.
	mapBody := "0x42008400 sensor_read_frame\n0x42009100 mqtt_publish_loop\n"
	if _, err := eng.Store().SaveESPFile(busstore.CategorySymbols, "app.map", []byte(mapBody)); err != nil {
		t.Fatalf("SaveESPFile symbols: %v", err)
	}

	// Adversarial symbol_map checks: path traversal and nonexistent map file.
	if _, isErr, _ := callTool(t, srv, "esp_crash_diagnose", map[string]any{"symbol_map": "../escape.map"}); !isErr {
		t.Fatal("expected path traversal refusal on symbol_map")
	}
	if _, isErr, _ := callTool(t, srv, "esp_crash_diagnose", map[string]any{"symbol_map": "missing.map"}); !isErr {
		t.Fatal("expected error for missing symbol_map")
	}

	// Happy path crash diagnose with symbol resolution.
	diag, isErr, msg := callTool(t, srv, "esp_crash_diagnose", map[string]any{"symbol_map": "app.map"})
	if isErr {
		t.Fatalf("esp_crash_diagnose failed: %s", msg)
	}
	crash, _ := diag["crash"].(map[string]any)
	if crash["has_crash"] != true || crash["exception"] != "LoadProhibited" {
		t.Fatalf("unexpected crash report: %v", crash)
	}
	syms, _ := crash["resolved_symbols"].([]any)
	if len(syms) == 0 || !strings.HasPrefix(syms[0].(string), "sensor_read_frame+") {
		t.Fatalf("expected sensor_read_frame+ symbol, got %v", syms)
	}
	if diag["prescription"] == "" {
		t.Fatal("expected non-empty crash prescription")
	}

	// esp_heap_watch: status -> reset -> status + invalid action.
	hwStatus, isErr, msg := callTool(t, srv, "esp_heap_watch", map[string]any{"action": "status"})
	if isErr {
		t.Fatalf("esp_heap_watch(status) failed: %s", msg)
	}
	heapMap, _ := hwStatus["heap"].(map[string]any)
	if int(heapMap["sample_count"].(float64)) == 0 {
		t.Fatalf("expected non-zero heap sample_count before reset, got %v", heapMap)
	}
	hwReset, isErr, msg := callTool(t, srv, "esp_heap_watch", map[string]any{"action": "reset"})
	if isErr || hwReset["reset"] != true {
		t.Fatalf("esp_heap_watch(reset) = (%v, %v, %s)", hwReset, isErr, msg)
	}
	hwAfter, isErr, msg := callTool(t, srv, "esp_heap_watch", nil)
	if isErr || int(hwAfter["heap"].(map[string]any)["sample_count"].(float64)) != 0 {
		t.Fatalf("expected sample_count=0 after reset, got %v (%v, %s)", hwAfter, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "esp_heap_watch", map[string]any{"action": "bogus"}); !isErr {
		t.Fatal("expected error for invalid esp_heap_watch action")
	}

	// esp_power_profile: status, enroll_golden (missing name refused, valid succeeds), clear_golden (confirm gate).
	eng.SetScene(busdrv.SceneESP32S3Healthy)
	ppStatus, isErr, msg := callTool(t, srv, "esp_power_profile", nil)
	if isErr || int(ppStatus["golden_count"].(float64)) != 0 {
		t.Fatalf("esp_power_profile(status) = (%v, %v, %s)", ppStatus, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "esp_power_profile", map[string]any{"action": "enroll_golden"}); !isErr {
		t.Fatal("expected missing name refusal on enroll_golden")
	}
	ppEnr, isErr, msg := callTool(t, srv, "esp_power_profile", map[string]any{
		"action": "enroll_golden",
		"name":   "s3_wifi_idle",
	})
	if isErr || int(ppEnr["golden_count"].(float64)) != 1 || ppEnr["golden_match_name"] != "s3_wifi_idle" {
		t.Fatalf("esp_power_profile(enroll_golden) = (%v, %v, %s)", ppEnr, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "esp_power_profile", map[string]any{"action": "clear_golden"}); !isErr {
		t.Fatal("expected confirm=true refusal on clear_golden")
	}
	ppClr, isErr, msg := callTool(t, srv, "esp_power_profile", map[string]any{
		"action":  "clear_golden",
		"confirm": true,
	})
	if isErr || ppClr["cleared"] != true || int(ppClr["golden_count"].(float64)) != 0 {
		t.Fatalf("esp_power_profile(clear_golden) = (%v, %v, %s)", ppClr, isErr, msg)
	}
	if _, isErr, _ := callTool(t, srv, "esp_power_profile", map[string]any{"action": "bogus"}); !isErr {
		t.Fatal("expected error for invalid esp_power_profile action")
	}
}

func TestESPFlashBackupAndWriteDoubleSafetyGate(t *testing.T) {
	srv, eng, _ := newTestEnv(t, busdrv.SceneESP32S3Healthy)

	// 1. esp_flash_backup: happy paths (default & custom args) + adversarial guards.
	bkDef, isErr, msg := callTool(t, srv, "esp_flash_backup", nil)
	if isErr || bkDef["read_only"] != true || len(bkDef["sha256_hex"].(string)) != 64 {
		t.Fatalf("esp_flash_backup(default) = (%v, %v, %s)", bkDef, isErr, msg)
	}
	bkCust, isErr, msg := callTool(t, srv, "esp_flash_backup", map[string]any{
		"port":     "/dev/ttyACM0",
		"offset":   0x8000,
		"length":   4096,
		"filename": "part_table.bin",
	})
	if isErr || bkCust["filename"] != "part_table.bin" || bkCust["offset_hex"] != "0x8000" {
		t.Fatalf("esp_flash_backup(custom) = (%v, %v, %s)", bkCust, isErr, msg)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"negative_offset", map[string]any{"offset": -1, "length": 4096}},
		{"zero_length", map[string]any{"offset": 0, "length": 0}},
		{"negative_length", map[string]any{"offset": 0, "length": -16}},
		{"exceeds_16mib", map[string]any{"offset": 0, "length": esp32.MaxFlashTransferBytes + 1}},
		{"offset_plus_len_overflow", map[string]any{"offset": esp32.MaxFlashTransferBytes - 1024, "length": 4096}},
		{"path_traversal", map[string]any{"length": 4096, "filename": "../escape.bin"}},
	} {
		t.Run("backup_"+tc.name, func(t *testing.T) {
			if _, isErr, _ := callTool(t, srv, "esp_flash_backup", tc.args); !isErr {
				t.Fatalf("expected refusal for esp_flash_backup %s", tc.name)
			}
		})
	}

	// 2. Stage valid 0xE9 firmware image AND raw non-0xE9 image in sandboxed firmware/.
	validImg := make([]byte, 2048)
	validImg[0] = esp32.ESPImageMagic // 0xE9
	validImg[1] = 2
	for i := 2; i < len(validImg); i++ {
		validImg[i] = byte((i * 37) & 0xFF)
	}
	wantMD5 := md5.Sum(validImg)
	wantMD5Hex := hex.EncodeToString(wantMD5[:])
	if _, err := eng.Store().SaveESPFile(busstore.CategoryFirmware, "app_v2.bin", validImg); err != nil {
		t.Fatalf("SaveESPFile validImg: %v", err)
	}
	rawImg := []byte{0xAA, 0x50, 0x01, 0x02, 0xDE, 0xAD, 0xBE, 0xEF}
	if _, err := eng.Store().SaveESPFile(busstore.CategoryFirmware, "raw_table.bin", rawImg); err != nil {
		t.Fatalf("SaveESPFile rawImg: %v", err)
	}

	// Adversarial esp_flash_write checks: double safety gate, traversal, bounds, non-0xE9 magic.
	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantSub string
	}{
		{"missing_both_confirms", map[string]any{"filename": "app_v2.bin"}, "confirm_hw"},
		{"missing_confirm_hw", map[string]any{"filename": "app_v2.bin", "confirm_flash": true}, "confirm_hw"},
		{"missing_confirm_flash", map[string]any{"filename": "app_v2.bin", "confirm_hw": true}, "confirm_flash"},
		{"empty_filename", map[string]any{"confirm_hw": true, "confirm_flash": true}, "filename"},
		{"path_traversal", map[string]any{"filename": "../../etc/passwd", "confirm_hw": true, "confirm_flash": true}, ""},
		{"negative_offset", map[string]any{"filename": "app_v2.bin", "offset": -1, "confirm_hw": true, "confirm_flash": true}, ""},
		{"offset_too_large", map[string]any{"filename": "app_v2.bin", "offset": esp32.MaxFlashTransferBytes, "confirm_hw": true, "confirm_flash": true}, ""},
		{"non_e9_rejected", map[string]any{"filename": "raw_table.bin", "offset": 0x8000, "confirm_hw": true, "confirm_flash": true}, "0xE9"},
		{"missing_file", map[string]any{"filename": "nonexistent.bin", "confirm_hw": true, "confirm_flash": true}, ""},
	} {
		t.Run("write_"+tc.name, func(t *testing.T) {
			_, isErr, msg := callTool(t, srv, "esp_flash_write", tc.args)
			if !isErr {
				t.Fatalf("expected refusal for esp_flash_write %s", tc.name)
			}
			if tc.wantSub != "" && !strings.Contains(msg, tc.wantSub) {
				t.Fatalf("esp_flash_write %s err = %q, want substring %q", tc.name, msg, tc.wantSub)
			}
		})
	}

	// Happy path 1: Valid 0xE9 image with default offset (0x10000) and verify_md5=true.
	fwRes, isErr, msg := callTool(t, srv, "esp_flash_write", map[string]any{
		"filename":      "app_v2.bin",
		"confirm_hw":    true,
		"confirm_flash": true,
	})
	if isErr {
		t.Fatalf("esp_flash_write(app_v2.bin) failed: %s", msg)
	}
	if fwRes["flashed"] != true || fwRes["md5_hex"] != wantMD5Hex || fwRes["offset_hex"] != "0x10000" ||
		fwRes["verify_md5"] != true || fwRes["efuse_writes"] != false {
		t.Fatalf("unexpected esp_flash_write result: %v", fwRes)
	}

	// Happy path 2: Non-0xE9 raw image allowed when allow_raw=true & verify_md5=false.
	rawRes, isErr, msg := callTool(t, srv, "esp_flash_write", map[string]any{
		"filename":      "raw_table.bin",
		"offset":        0x8000,
		"verify_md5":    false,
		"allow_raw":     true,
		"confirm_hw":    true,
		"confirm_flash": true,
	})
	if isErr || rawRes["flashed"] != true || rawRes["allow_raw"] != true || rawRes["verify_md5"] != false {
		t.Fatalf("esp_flash_write(raw allow_raw=true) = (%v, %v, %s)", rawRes, isErr, msg)
	}
}

func TestESPToolsMalformedJSONBareEngineAndRaceStress(t *testing.T) {
	srv, _, _ := newTestEnv(t, busdrv.SceneESP32S3Healthy)

	espTools := []string{
		"esp_chip_info", "esp_efuse_audit", "esp_partitions_inspect", "esp_crash_diagnose",
		"esp_heap_watch", "esp_power_profile", "esp_flash_backup", "esp_flash_write",
	}
	for _, name := range espTools {
		req := []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":"bad"}}`, name))
		resp, _ := srv.handleLine(context.Background(), req)
		resMap, _ := resp.Result.(map[string]any)
		if isErr, _ := resMap["isError"].(bool); !isErr {
			t.Fatalf("ESP tool %s accepted malformed JSON arguments", name)
		}
	}

	// Bare engine with nil transport/store must return errors cleanly without panicking.
	bareEng := busengine.NewEngine(nil, nil, nil, nil, nil, "", config.DefaultSettings())
	bareSrv := NewServer(bareEng)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"esp_chip_info", nil},
		{"esp_efuse_audit", nil},
		{"esp_partitions_inspect", nil},
		{"esp_power_profile", map[string]any{"action": "enroll_golden", "name": "no_power"}},
		{"esp_flash_backup", map[string]any{"length": 4096}},
		{"esp_flash_write", map[string]any{"filename": "app.bin", "confirm_hw": true, "confirm_flash": true}},
	} {
		if _, isErr, _ := callTool(t, bareSrv, tc.name, tc.args); !isErr {
			t.Fatalf("bare engine %s unexpectedly succeeded", tc.name)
		}
	}

	// Concurrent -race stress across all read-only ESP tools + neural suite.
	concurrentCalls := []struct {
		name string
		args map[string]any
	}{
		{"esp_chip_info", map[string]any{"reset_mode": "auto"}},
		{"esp_efuse_audit", nil},
		{"esp_partitions_inspect", map[string]any{"scan_nvs": true}},
		{"esp_crash_diagnose", nil},
		{"esp_heap_watch", map[string]any{"action": "status"}},
		{"esp_power_profile", map[string]any{"action": "status"}},
		{"esp_flash_backup", map[string]any{"offset": 0x8000, "length": 1024}},
		{"bus_neural_suite", nil},
	}
	var wg sync.WaitGroup
	errs := make(chan string, len(concurrentCalls)*6)
	for w := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := range 6 {
				tc := concurrentCalls[(worker+j)%len(concurrentCalls)]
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
		}(w)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent ESP tool call failed: %s", e)
	}
}
