package busml

import (
	json "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Synthetic .czml v1 builders for v0.2.0 ESP Domains 26, 27, 28 ---

func buildSynthESPCrashBytes() []byte {
	labels := []string{
		"Normal_Boot_OK", "Brownout_Reset", "Task_WDT_Timeout", "Interrupt_WDT",
		"LoadProhibited_Panic", "StoreProhibited_Panic", "InstrFetch_Panic",
		"Stack_Overflow", "Heap_Corrupt_Abort", "Flash_Read_Err",
		"Boot_Mode_Strap", "Stub_Or_Garbled",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opConv1D, actReLU6, ESPCrashChannels, 20, 5, 2, 1, 2, 30),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 31),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 32),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 33),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 34),
		makeLayerSpec(opLinear, actReLU6, 64, 24, 1, 1, 1, 0, 35),
		makeLayerSpec(opLinear, actNone, 24, ESPCrashNumClasses, 1, 1, 1, 0, 36),
		makeLayerSpec(opLinear, actNone, 24, 1, 1, 1, 1, 0, 37),
	}
	return buildSynthCZML(DomainESPCrashNet, 200, 0, 0.91, 1.0, labels, layers)
}

func buildSynthESPPowerBytes() []byte {
	labels := []string{
		"Deep_Sleep_uA", "Light_Sleep_mA", "Idle_Modem_Sleep", "CPU_Active_Burst",
		"WiFi_TX_Peak", "BLE_Advertising", "Flash_Write_Spike", "Brownout_Sag_Loop",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opConv1D, actReLU6, ESPPowerChannels, 20, 5, 2, 1, 2, 40),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 41),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 42),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 43),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 44),
		makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 45),
		makeLayerSpec(opLinear, actNone, 32, ESPPowerEmbedDim, 1, 1, 1, 0, 46),
		makeLayerSpec(opLinear, actNone, 32, ESPPowerNumClasses, 1, 1, 1, 0, 47),
	}
	return buildSynthCZML(DomainESPPowerNet, 200, 0, 0.88, 1.0, labels, layers)
}

func buildSynthESPAuditBytes() []byte {
	labels := []string{
		"Bootloader_Header", "Partition_Table", "App_Code_Text", "NVS_Plain_Secrets",
		"NVS_Encrypted", "SPIFFS_LittleFS", "TLS_Cert_PEM", "WiFi_Creds_Blob",
		"OTA_Data_Slot", "Erased_FF_Padding",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opConv1D, actReLU6, ESPAuditChannels, 20, 5, 2, 1, 2, 50),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 51),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 52),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 53),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 54),
		makeLayerSpec(opLinear, actReLU6, 64, 24, 1, 1, 1, 0, 55),
		makeLayerSpec(opLinear, actNone, 24, ESPAuditNumClasses, 1, 1, 1, 0, 56),
		makeLayerSpec(opLinear, actNone, 24, 1, 1, 1, 1, 0, 57),
	}
	return buildSynthCZML(DomainESPAuditNet, 200, 0, 0.93, 1.0, labels, layers)
}

// --- Validation, Suite Loading & Synthetic Inference Tests (Domains 26, 27, 28) ---

func TestValidateESPDomainTopologiesAndGuards(t *testing.T) {
	if !errors.Is(ValidateESPCrashNet(nil), ErrInvalidCZML) ||
		!errors.Is(ValidateESPPowerNet(nil), ErrInvalidCZML) ||
		!errors.Is(ValidateESPAuditNet(nil), ErrInvalidCZML) {
		t.Fatal("nil ESP model validators must return ErrInvalidCZML")
	}

	if _, err := LoadCZMLBytes(buildSynthESPCrashBytes(), DomainESPPowerNet); !errors.Is(err, ErrDomain) {
		t.Fatalf("expected ErrDomain on cross-domain load, got %v", err)
	}

	badCases := []struct {
		name   string
		domain uint16
		labels []string
		layers []synthLayerSpec
	}{
		{
			name:   "ESPCrash wrong label count",
			domain: DomainESPCrashNet,
			labels: make([]string, 10), // 10 != 12
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, ESPCrashChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 24, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 24, ESPCrashNumClasses, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 24, 1, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "ESPCrash wrong severity head dim",
			domain: DomainESPCrashNet,
			labels: make([]string, ESPCrashNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, ESPCrashChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 24, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 24, ESPCrashNumClasses, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 24, 2, 1, 1, 1, 0, 8), // 2 != 1
			},
		},
		{
			name:   "ESPPower wrong conv dilation",
			domain: DomainESPPowerNet,
			labels: make([]string, ESPPowerNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, ESPPowerChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 1, 2, 4), // d=1 != 2
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 32, ESPPowerEmbedDim, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 32, ESPPowerNumClasses, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "ESPPower wrong embed dim",
			domain: DomainESPPowerNet,
			labels: make([]string, ESPPowerNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, ESPPowerChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 32, 12, 1, 1, 1, 0, 7), // 12 != 16
				makeLayerSpec(opLinear, actNone, 32, ESPPowerNumClasses, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "ESPAudit wrong neck dim",
			domain: DomainESPAuditNet,
			labels: make([]string, ESPAuditNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, ESPAuditChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6), // 32 != 24
				makeLayerSpec(opLinear, actNone, 32, ESPAuditNumClasses, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 32, 1, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "ESPAudit wrong layer count",
			domain: DomainESPAuditNet,
			labels: make([]string, ESPAuditNumClasses),
			layers: []synthLayerSpec{makeLayerSpec(opLinear, actNone, 4, 4, 1, 1, 1, 0, 1)},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			blob := buildSynthCZML(tc.domain, 200, 0, 1.0, 1.0, tc.labels, tc.layers)
			if _, err := LoadCZMLBytes(blob, tc.domain); !errors.Is(err, ErrInvalidCZML) {
				t.Fatalf("got err=%v want ErrInvalidCZML", err)
			}
		})
	}
}

func TestLoadSuiteAll6ModelsOverrideAndInfos(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"bus_signal_v1.czml":   buildSynthBusSignalBytes(),
		"bus_stream_v1.czml":   buildSynthBusStreamBytes(),
		"bus_power_ae_v1.czml": buildSynthBusPowerAEBytes(0.01, 0.005),
		"esp_crash_v1.czml":    buildSynthESPCrashBytes(),
		"esp_power_v1.czml":    buildSynthESPPowerBytes(),
		"esp_audit_v1.czml":    buildSynthESPAuditBytes(),
	}
	for name, blob := range files {
		if err := os.WriteFile(filepath.Join(dir, name), blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	suite, err := LoadSuiteFromFS(nil, dir)
	if err != nil {
		t.Fatalf("LoadSuiteFromFS all 6 models failed: %v", err)
	}
	if suite.SignalNet == nil || suite.StreamNet == nil || suite.PowerAE == nil ||
		suite.ESPCrashNet == nil || suite.ESPPowerNet == nil || suite.ESPAuditNet == nil {
		t.Fatalf("expected all 6 models loaded, got %+v", suite)
	}
	infos := suite.Infos()
	wantNames := []string{
		"BusSignalNet-1D",
		"BusStreamNet-1D",
		"BusPowerAE",
		"ESPBootCrashNet-1D",
		"ESPPowerProfileNet-1D",
		"ESPFirmwareAuditNet-1D",
	}
	if len(infos) != len(wantNames) {
		t.Fatalf("expected %d ModelInfos, got %d", len(wantNames), len(infos))
	}
	for i, wn := range wantNames {
		if infos[i].Name != wn || !strings.HasPrefix(infos[i].Source, "override:") {
			t.Fatalf("infos[%d]=%+v want name=%q override source", i, infos[i], wn)
		}
	}

	// Corrupt ESP override MUST fail with ErrChecksum.
	corrupt := append([]byte(nil), files["esp_audit_v1.czml"]...)
	corrupt[len(corrupt)-1] ^= 0x55
	if err := os.WriteFile(filepath.Join(dir, "esp_audit_v1.czml"), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSuiteFromFS(nil, dir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("expected ErrChecksum for corrupt esp_audit_v1.czml, got %v", err)
	}
}

func TestSyntheticInferenceESP3Models(t *testing.T) {
	crashM, err := LoadCZMLBytes(buildSynthESPCrashBytes(), DomainESPCrashNet)
	if err != nil {
		t.Fatal(err)
	}
	powerM, err := LoadCZMLBytes(buildSynthESPPowerBytes(), DomainESPPowerNet)
	if err != nil {
		t.Fatal(err)
	}
	auditM, err := LoadCZMLBytes(buildSynthESPAuditBytes(), DomainESPAuditNet)
	if err != nil {
		t.Fatal(err)
	}

	var crashX [ESPCrashChannels * ESPCrashSeqLen]float32
	for i := range crashX {
		crashX[i] = float32((i%13)+1) * 0.06
	}
	var crashWS ESPCrashWorkspace
	crashRes := InferESPCrash(crashM, &crashWS, &crashX)
	if !crashRes.Valid || crashRes.Label == "" || crashRes.Confidence <= 0 || crashRes.Confidence > 1.0001 ||
		crashRes.Severity < 0 || crashRes.Severity > 1 {
		t.Fatalf("unexpected ESPCrashResult: %+v", crashRes)
	}

	var powerX [ESPPowerChannels * ESPPowerSeqLen]float32
	for i := range powerX {
		powerX[i] = float32((i%11)+1) * 0.07
	}
	var powerWS ESPPowerWorkspace
	powerRes := InferESPPower(powerM, &powerWS, &powerX)
	if !powerRes.Valid || powerRes.Label == "" || powerRes.Confidence <= 0 || powerRes.Confidence > 1.0001 {
		t.Fatalf("unexpected ESPPowerResult: %+v", powerRes)
	}
	assertNear(t, "esp_power self cosine", CosineSimilarity16(powerRes.Embedding, powerRes.Embedding), 1.0, 1e-4)

	var auditX [ESPAuditChannels * ESPAuditSeqLen]float32
	for i := range auditX {
		auditX[i] = float32((i%7)+1) * 0.09
	}
	var auditWS ESPAuditWorkspace
	auditRes := InferESPAudit(auditM, &auditWS, &auditX)
	if !auditRes.Valid || auditRes.Label == "" || auditRes.Confidence <= 0 || auditRes.Confidence > 1.0001 ||
		auditRes.SecretRisk < 0 || auditRes.SecretRisk > 1 {
		t.Fatalf("unexpected ESPAuditResult: %+v", auditRes)
	}

	// Nil and malformed model safety guards.
	badM := &CZMLModel{}
	if InferESPCrash(nil, nil, nil).Valid || InferESPCrash(badM, &crashWS, &crashX).Valid ||
		InferESPPower(nil, nil, nil).Valid || InferESPPower(badM, &powerWS, &powerX).Valid ||
		InferESPAudit(nil, nil, nil).Valid || InferESPAudit(badM, &auditWS, &auditX).Valid {
		t.Fatal("nil or malformed inputs must return Valid=false")
	}
}

func TestExtractESPPowerTensor(t *testing.T) {
	var out [ESPPowerChannels * ESPPowerSeqLen]float32

	// Short trace with clamping at bounds and both positive/negative dI steps.
	curr := []float32{-50, 250, 1500, 1000}
	volt := []float32{4500, 3800, 3000}
	ExtractESPPowerTensor(curr, volt, &out)

	assertNear(t, "ch0[0] clamp low", out[0], 0.0, 1e-6)
	assertNear(t, "ch0[1] 250mA", out[1], 0.25, 1e-6)
	assertNear(t, "ch0[2] clamp high", out[2], 1.0, 1e-6)
	assertNear(t, "ch0[3] 1000mA", out[3], 1.0, 1e-6)
	assertNear(t, "ch0[4] zero pad", out[4], 0.0, 1e-6)

	assertNear(t, "ch1[0] 4500mV clamp low", out[ESPPowerSeqLen+0], 0.0, 1e-6)
	assertNear(t, "ch1[1] 3800mV", out[ESPPowerSeqLen+1], 0.5, 1e-6)
	assertNear(t, "ch1[2] 3000mV clamp high", out[ESPPowerSeqLen+2], 1.0, 1e-6)
	assertNear(t, "ch1[3] zero pad", out[ESPPowerSeqLen+3], 0.0, 1e-6)

	assertNear(t, "ch2[0] first sample dI=0", out[2*ESPPowerSeqLen+0], 0.0, 1e-6)
	assertNear(t, "ch2[1] |250-(-50)|/500", out[2*ESPPowerSeqLen+1], 0.6, 1e-6)
	assertNear(t, "ch2[2] |1500-250|/500 clamp", out[2*ESPPowerSeqLen+2], 1.0, 1e-6)
	assertNear(t, "ch2[3] |1000-1500|/500 neg dI", out[2*ESPPowerSeqLen+3], 1.0, 1e-6)

	// Long trace (>64 samples) MUST take the trailing 64 samples.
	longCurr := make([]float32, 80)
	longVolt := make([]float32, 80)
	for i := range 80 {
		longCurr[i] = float32(i * 10)
		longVolt[i] = 4300.0 - float32(i*10)
	}
	ExtractESPPowerTensor(longCurr, longVolt, &out)
	// Index 0 of trailing 64 corresponds to original index 16 (160 mA, 4140 mV).
	assertNear(t, "long ch0[0]", out[0], 0.16, 1e-6)
	assertNear(t, "long ch1[0]", out[ESPPowerSeqLen], 0.16, 1e-6)
	assertNear(t, "long ch2[0]", out[2*ESPPowerSeqLen], 0.0, 1e-6)
	assertNear(t, "long ch2[1]", out[2*ESPPowerSeqLen+1], 10.0/500.0, 1e-6)
	// Index 63 corresponds to original index 79 (790 mA, 3510 mV).
	assertNear(t, "long ch0[63]", out[63], 0.79, 1e-6)
	assertNear(t, "long ch1[63]", out[ESPPowerSeqLen+63], 0.79, 1e-6)

	// Empty and nil safety.
	ExtractESPPowerTensor(nil, nil, &out)
	assertNear(t, "nil slices clear", out[0], 0.0, 1e-6)
	ExtractESPPowerTensor(curr, volt, nil)
}

// --- Parity Tests for Domains 26, 27, 28 (skip cleanly until Subagent A fixtures land) ---

func TestParityESPCrashNet(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "esp_crash_parity.json", "esp_crash_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.ESPCrashNet == nil {
		t.Fatalf("embedded models/esp_crash_v1.czml missing or invalid: err=%v", err)
	}
	type sample struct {
		X          []float32 `json:"x"`
		Input      []float32 `json:"input"`
		Logits     []float32 `json:"expected_logits"`
		Severity   *float32  `json:"expected_severity"`
		ClassIdx   int       `json:"expected_class"`
		Label      string    `json:"expected_label"`
		Confidence float32   `json:"expected_conf"`
	}
	var fx struct {
		SHA256  string   `json:"sha256"`
		Cases   []sample `json:"cases"`
		Samples []sample `json:"samples"`
	}
	if err := json.Unmarshal(rawJSON, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.SHA256 != suite.ESPCrashNet.SHA256Hex {
		t.Fatalf("ESPBootCrashNet sha256 mismatch: model=%s fixture=%s", suite.ESPCrashNet.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("esp_crash parity fixture has zero samples")
	}
	var ws ESPCrashWorkspace
	for idx, s := range samples {
		var x [ESPCrashChannels * ESPCrashSeqLen]float32
		if len(s.X) > 0 {
			copy(x[:], s.X)
		} else {
			copy(x[:], s.Input)
		}
		got := InferESPCrash(suite.ESPCrashNet, &ws, &x)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		assertFloatSliceClose(t, "esp_crash logits", idx, got.Logits[:len(s.Logits)], s.Logits, 1e-4)
		if got.ClassIdx != s.ClassIdx {
			t.Fatalf("sample %d class_idx=%d want %d", idx, got.ClassIdx, s.ClassIdx)
		}
		if s.Label != "" && got.Label != s.Label {
			t.Fatalf("sample %d label=%q want %q", idx, got.Label, s.Label)
		}
		assertNear(t, "esp_crash conf", got.Confidence, s.Confidence, 1e-4)
		if s.Severity != nil {
			assertNear(t, "esp_crash severity", got.Severity, *s.Severity, 1e-4)
		}
	}
}

func TestParityESPPowerNet(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "esp_power_parity.json", "esp_power_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.ESPPowerNet == nil {
		t.Fatalf("embedded models/esp_power_v1.czml missing or invalid: err=%v", err)
	}
	type sample struct {
		X          []float32 `json:"x"`
		Input      []float32 `json:"input"`
		Logits     []float32 `json:"expected_logits"`
		Embedding  []float32 `json:"expected_embedding"`
		ClassIdx   int       `json:"expected_class"`
		Label      string    `json:"expected_label"`
		Confidence float32   `json:"expected_conf"`
	}
	var fx struct {
		SHA256  string   `json:"sha256"`
		Cases   []sample `json:"cases"`
		Samples []sample `json:"samples"`
	}
	if err := json.Unmarshal(rawJSON, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.SHA256 != suite.ESPPowerNet.SHA256Hex {
		t.Fatalf("ESPPowerProfileNet sha256 mismatch: model=%s fixture=%s", suite.ESPPowerNet.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("esp_power parity fixture has zero samples")
	}
	var ws ESPPowerWorkspace
	for idx, s := range samples {
		var x [ESPPowerChannels * ESPPowerSeqLen]float32
		if len(s.X) > 0 {
			copy(x[:], s.X)
		} else {
			copy(x[:], s.Input)
		}
		got := InferESPPower(suite.ESPPowerNet, &ws, &x)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		assertFloatSliceClose(t, "esp_power logits", idx, got.Logits[:len(s.Logits)], s.Logits, 1e-4)
		assertFloatSliceClose(t, "esp_power emb", idx, got.Embedding[:len(s.Embedding)], s.Embedding, 1e-4)
		if got.ClassIdx != s.ClassIdx {
			t.Fatalf("sample %d class_idx=%d want %d", idx, got.ClassIdx, s.ClassIdx)
		}
		if s.Label != "" && got.Label != s.Label {
			t.Fatalf("sample %d label=%q want %q", idx, got.Label, s.Label)
		}
		assertNear(t, "esp_power conf", got.Confidence, s.Confidence, 1e-4)
	}
}

func TestParityESPAuditNet(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "esp_audit_parity.json", "esp_audit_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.ESPAuditNet == nil {
		t.Fatalf("embedded models/esp_audit_v1.czml missing or invalid: err=%v", err)
	}
	type sample struct {
		X          []float32 `json:"x"`
		Input      []float32 `json:"input"`
		Logits     []float32 `json:"expected_logits"`
		SecretRisk *float32  `json:"expected_secret_risk"`
		ClassIdx   int       `json:"expected_class"`
		Label      string    `json:"expected_label"`
		Confidence float32   `json:"expected_conf"`
	}
	var fx struct {
		SHA256  string   `json:"sha256"`
		Cases   []sample `json:"cases"`
		Samples []sample `json:"samples"`
	}
	if err := json.Unmarshal(rawJSON, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.SHA256 != suite.ESPAuditNet.SHA256Hex {
		t.Fatalf("ESPFirmwareAuditNet sha256 mismatch: model=%s fixture=%s", suite.ESPAuditNet.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("esp_audit parity fixture has zero samples")
	}
	var ws ESPAuditWorkspace
	for idx, s := range samples {
		var x [ESPAuditChannels * ESPAuditSeqLen]float32
		if len(s.X) > 0 {
			copy(x[:], s.X)
		} else {
			copy(x[:], s.Input)
		}
		got := InferESPAudit(suite.ESPAuditNet, &ws, &x)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		assertFloatSliceClose(t, "esp_audit logits", idx, got.Logits[:len(s.Logits)], s.Logits, 1e-4)
		if got.ClassIdx != s.ClassIdx {
			t.Fatalf("sample %d class_idx=%d want %d", idx, got.ClassIdx, s.ClassIdx)
		}
		if s.Label != "" && got.Label != s.Label {
			t.Fatalf("sample %d label=%q want %q", idx, got.Label, s.Label)
		}
		assertNear(t, "esp_audit conf", got.Confidence, s.Confidence, 1e-4)
		if s.SecretRisk != nil {
			assertNear(t, "esp_audit secret_risk", got.SecretRisk, *s.SecretRisk, 1e-4)
		}
	}
}

// --- Zero-Allocation Assertions & Benchmarks across ALL 6 Models ---

func loadAll6SynthModels(tb testing.TB) (*CZMLModel, *CZMLModel, *CZMLModel, *CZMLModel, *CZMLModel, *CZMLModel) {
	tb.Helper()
	must := func(blob []byte, dom uint16) *CZMLModel {
		m, err := LoadCZMLBytes(blob, dom)
		if err != nil {
			tb.Fatal(err)
		}
		return m
	}
	return must(buildSynthBusSignalBytes(), DomainBusSignalNet),
		must(buildSynthBusStreamBytes(), DomainBusStreamNet),
		must(buildSynthBusPowerAEBytes(0.01, 0.005), DomainBusPowerAE),
		must(buildSynthESPCrashBytes(), DomainESPCrashNet),
		must(buildSynthESPPowerBytes(), DomainESPPowerNet),
		must(buildSynthESPAuditBytes(), DomainESPAuditNet)
}

func TestAll6BusMLHotPathsZeroAlloc(t *testing.T) {
	sigM, strM, pwrM, crashM, espPwrM, auditM := loadAll6SynthModels(t)

	var (
		sigX     [SignalChannels * SignalSeqLen]float32
		sigWS    SignalWorkspace
		strX     [StreamChannels * StreamSeqLen]float32
		strWS    StreamWorkspace
		pwrX     [PowerFeatDim]float32
		pwrWS    PowerWorkspace
		crashX   [ESPCrashChannels * ESPCrashSeqLen]float32
		crashWS  ESPCrashWorkspace
		espPwrX  [ESPPowerChannels * ESPPowerSeqLen]float32
		espPwrWS ESPPowerWorkspace
		auditX   [ESPAuditChannels * ESPAuditSeqLen]float32
		auditWS  ESPAuditWorkspace
	)
	for i := range sigX {
		sigX[i] = float32(i%9) * 0.1
	}
	for i := range strX {
		strX[i] = float32(i%7) * 0.11
	}
	for i := range crashX {
		crashX[i] = float32(i%11) * 0.08
	}
	for i := range auditX {
		auditX[i] = float32(i%13) * 0.07
	}
	currTrace := make([]float32, ESPPowerSeqLen)
	voltTrace := make([]float32, ESPPowerSeqLen)
	for i := range ESPPowerSeqLen {
		currTrace[i] = 120 + float32(i%16)*20
		voltTrace[i] = 3950 - float32(i%8)*15
	}
	ExtractESPPowerTensor(currTrace, voltTrace, &espPwrX)
	pwrIn := PowerFeatureInput{
		PowerVoltageInput:        PowerVoltageInput{VoltageMV: 3710, NominalMV: 3700},
		PowerCurrentInput:        PowerCurrentInput{CurrentMA: 180},
		PowerThermalBatteryInput: PowerThermalBatteryInput{TempC: 31, SocPct: 85},
	}
	embRef := InferESPPower(espPwrM, &espPwrWS, &espPwrX).Embedding

	checks := []struct {
		name string
		fn   func()
	}{
		{"InferSignal", func() { _ = InferSignal(sigM, &sigWS, &sigX) }},
		{"InferStream", func() { _ = InferStream(strM, &strWS, &strX) }},
		{"ExtractPowerFeatures", func() { ExtractPowerFeatures(&pwrIn, &pwrX) }},
		{"InferPowerAnomaly", func() { _ = InferPowerAnomaly(pwrM, &pwrWS, &pwrX) }},
		{"InferESPCrash", func() { _ = InferESPCrash(crashM, &crashWS, &crashX) }},
		{"ExtractESPPowerTensor", func() { ExtractESPPowerTensor(currTrace, voltTrace, &espPwrX) }},
		{"InferESPPower", func() { _ = InferESPPower(espPwrM, &espPwrWS, &espPwrX) }},
		{"CosineSimilarity16", func() { _ = CosineSimilarity16(embRef, embRef) }},
		{"InferESPAudit", func() { _ = InferESPAudit(auditM, &auditWS, &auditX) }},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if allocs := testing.AllocsPerRun(50, c.fn); allocs != 0 {
				t.Fatalf("%s allocated %.1f allocs/run, want 0", c.name, allocs)
			}
		})
	}
}

func BenchmarkAll6BusModelsZeroAlloc(b *testing.B) {
	sigM, strM, pwrM, crashM, espPwrM, auditM := loadAll6SynthModels(b)

	var (
		sigX     [SignalChannels * SignalSeqLen]float32
		sigWS    SignalWorkspace
		strX     [StreamChannels * StreamSeqLen]float32
		strWS    StreamWorkspace
		pwrX     [PowerFeatDim]float32
		pwrWS    PowerWorkspace
		crashX   [ESPCrashChannels * ESPCrashSeqLen]float32
		crashWS  ESPCrashWorkspace
		espPwrX  [ESPPowerChannels * ESPPowerSeqLen]float32
		espPwrWS ESPPowerWorkspace
		auditX   [ESPAuditChannels * ESPAuditSeqLen]float32
		auditWS  ESPAuditWorkspace
	)
	for i := range sigX {
		sigX[i] = float32(i%9) * 0.1
	}
	for i := range strX {
		strX[i] = float32(i%7) * 0.11
	}
	for i := range crashX {
		crashX[i] = float32(i%11) * 0.08
	}
	for i := range auditX {
		auditX[i] = float32(i%13) * 0.07
	}
	currTrace := make([]float32, ESPPowerSeqLen)
	voltTrace := make([]float32, ESPPowerSeqLen)
	for i := range ESPPowerSeqLen {
		currTrace[i] = 120 + float32(i%16)*20
		voltTrace[i] = 3950 - float32(i%8)*15
	}
	ExtractESPPowerTensor(currTrace, voltTrace, &espPwrX)
	pwrIn := PowerFeatureInput{
		PowerVoltageInput:        PowerVoltageInput{VoltageMV: 3710, NominalMV: 3700},
		PowerCurrentInput:        PowerCurrentInput{CurrentMA: 180},
		PowerThermalBatteryInput: PowerThermalBatteryInput{TempC: 31, SocPct: 85},
	}
	ExtractPowerFeatures(&pwrIn, &pwrX)
	embRef := InferESPPower(espPwrM, &espPwrWS, &espPwrX).Embedding

	b.Run("BusSignalNet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = InferSignal(sigM, &sigWS, &sigX)
		}
	})
	b.Run("BusStreamNet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = InferStream(strM, &strWS, &strX)
		}
	})
	b.Run("BusPowerAE", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ExtractPowerFeatures(&pwrIn, &pwrX)
			_ = InferPowerAnomaly(pwrM, &pwrWS, &pwrX)
		}
	})
	b.Run("ESPBootCrashNet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = InferESPCrash(crashM, &crashWS, &crashX)
		}
	})
	b.Run("ESPPowerProfileNet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ExtractESPPowerTensor(currTrace, voltTrace, &espPwrX)
			r := InferESPPower(espPwrM, &espPwrWS, &espPwrX)
			_ = CosineSimilarity16(r.Embedding, embRef)
		}
	})
	b.Run("ESPFirmwareAuditNet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = InferESPAudit(auditM, &auditWS, &auditX)
		}
	})
	b.Run("CombinedAll6", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			sr := InferSignal(sigM, &sigWS, &sigX)
			_ = CosineSimilarity16(sr.Embedding, embRef)
			_ = InferStream(strM, &strWS, &strX)
			ExtractPowerFeatures(&pwrIn, &pwrX)
			_ = InferPowerAnomaly(pwrM, &pwrWS, &pwrX)
			_ = InferESPCrash(crashM, &crashWS, &crashX)
			ExtractESPPowerTensor(currTrace, voltTrace, &espPwrX)
			pr := InferESPPower(espPwrM, &espPwrWS, &espPwrX)
			_ = CosineSimilarity16(pr.Embedding, embRef)
			_ = InferESPAudit(auditM, &auditWS, &auditX)
		}
	})
}
