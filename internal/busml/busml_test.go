package busml

import (
	"crypto/sha256"
	"encoding/binary"
	json "encoding/json/v2"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Synthetic .czml v1 builders for Domains 23, 24, 25 ---

type synthLayerSpec struct {
	op, act        uint8
	ic, oc         uint16
	k, s, d, pad   uint8
	scales, biases []float32
	weights        []int8
}

func makeLayerSpec(op, act uint8, ic, oc uint16, k, s, d, pad uint8, seed int) synthLayerSpec {
	var wCnt int
	switch op {
	case opConv1D:
		wCnt = int(oc) * int(ic) * int(k)
	case opDepthwiseConv1D:
		wCnt = int(oc) * int(k)
	default:
		wCnt = int(oc) * int(ic)
	}
	scales := make([]float32, oc)
	biases := make([]float32, oc)
	weights := make([]int8, wCnt)
	for i := range oc {
		scales[i] = 0.004 + float32((int(i)+seed)%7)*0.0005
		biases[i] = float32(((int(i)+seed)%5)-2) * 0.05
	}
	for i := range wCnt {
		weights[i] = int8(((i*31 + seed*17) % 19) - 9)
	}
	return synthLayerSpec{
		op: op, act: act, ic: ic, oc: oc, k: k, s: s, d: d, pad: pad,
		scales: scales, biases: biases, weights: weights,
	}
}

func buildSynthCZML(
	domain, mver, flags uint16,
	tempFine, tempCoarse float32,
	labels []string,
	layers []synthLayerSpec,
) []byte {
	var body []byte
	for _, lbl := range labels {
		body = append(body, byte(len(lbl)))
		body = append(body, lbl...)
	}
	var hdr [czmlLayerHdr]byte
	var f4 [4]byte
	for _, ly := range layers {
		hdr[0] = ly.op
		hdr[1] = ly.act
		binary.LittleEndian.PutUint16(hdr[2:4], ly.ic)
		binary.LittleEndian.PutUint16(hdr[4:6], ly.oc)
		hdr[6] = ly.k
		hdr[7] = ly.s
		hdr[8] = ly.d
		hdr[9] = ly.pad
		binary.LittleEndian.PutUint32(hdr[10:14], math.Float32bits(1.0))
		binary.LittleEndian.PutUint32(hdr[14:18], math.Float32bits(0.0))
		body = append(body, hdr[:]...)
		for _, sc := range ly.scales {
			binary.LittleEndian.PutUint32(f4[:], math.Float32bits(sc))
			body = append(body, f4[:]...)
		}
		for _, bi := range ly.biases {
			binary.LittleEndian.PutUint32(f4[:], math.Float32bits(bi))
			body = append(body, f4[:]...)
		}
		for _, w := range ly.weights {
			body = append(body, byte(w))
		}
	}
	sum := sha256.Sum256(body)
	var fileHdr [czmlHeaderSize]byte
	copy(fileHdr[0:4], czmlMagic)
	binary.LittleEndian.PutUint16(fileHdr[4:6], czmlVersion)
	binary.LittleEndian.PutUint16(fileHdr[6:8], domain)
	binary.LittleEndian.PutUint16(fileHdr[8:10], mver)
	binary.LittleEndian.PutUint16(fileHdr[10:12], flags)
	binary.LittleEndian.PutUint32(fileHdr[12:16], uint32(len(body)))
	copy(fileHdr[16:48], sum[:])
	binary.LittleEndian.PutUint32(fileHdr[48:52], math.Float32bits(tempFine))
	binary.LittleEndian.PutUint32(fileHdr[52:56], math.Float32bits(tempCoarse))
	binary.LittleEndian.PutUint32(fileHdr[56:60], 0)
	binary.LittleEndian.PutUint16(fileHdr[60:62], uint16(len(labels)))
	binary.LittleEndian.PutUint16(fileHdr[62:64], uint16(len(layers)))
	return append(fileHdr[:], body...)
}

func buildSynthBusSignalBytes() []byte {
	labels := []string{
		"Idle_DC", "UART_9600", "UART_115200", "I2C_Traffic", "SPI_Clock",
		"PWM_Servo", "PWM_Motor", "OneWire_Bus", "IR_Remote", "Floating_Noise",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opConv1D, actReLU6, SignalChannels, 20, 5, 2, 1, 2, 1),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
		makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6),
		makeLayerSpec(opLinear, actNone, 32, SignalEmbedDim, 1, 1, 1, 0, 7),
		makeLayerSpec(opLinear, actNone, 32, SignalNumClasses, 1, 1, 1, 0, 8),
	}
	return buildSynthCZML(DomainBusSignalNet, 100, 0, 0.9, 1.0, labels, layers)
}

func buildSynthBusStreamBytes() []byte {
	labels := []string{
		"Linux_Boot_Shell", "UBoot_Console", "ESP_Boot_Log", "NMEA_GPS", "AT_Modem",
		"JSON_Telemetry", "ASCII_Logs", "Binary_Frame", "Encrypted_Noise", "Wrong_Baud_Garbled",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opConv1D, actReLU6, StreamChannels, 20, 5, 2, 1, 2, 10),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 11),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 12),
		makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 13),
		makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 14),
		makeLayerSpec(opLinear, actReLU6, 64, 24, 1, 1, 1, 0, 15),
		makeLayerSpec(opLinear, actNone, 24, StreamNumClasses, 1, 1, 1, 0, 16),
		makeLayerSpec(opLinear, actNone, 24, 1, 1, 1, 1, 0, 17),
	}
	return buildSynthCZML(DomainBusStreamNet, 100, 0, 0.92, 1.0, labels, layers)
}

func buildSynthBusPowerAEBytes(mu, sigma float32) []byte {
	labels := []string{
		"Voltage sag / brownout anomaly",
		"Current surge / overcurrent load",
		"Thermal / battery ESR degradation",
		"Rail ripple / bus communication fault",
	}
	layers := []synthLayerSpec{
		makeLayerSpec(opLinear, actReLU6, PowerFeatDim, 36, 1, 1, 1, 0, 20),
		makeLayerSpec(opLinear, actReLU6, 36, 18, 1, 1, 1, 0, 21),
		makeLayerSpec(opLinear, actReLU6, 18, 8, 1, 1, 1, 0, 22),
		makeLayerSpec(opLinear, actReLU6, 8, 18, 1, 1, 1, 0, 23),
		makeLayerSpec(opLinear, actReLU6, 18, 36, 1, 1, 1, 0, 24),
		makeLayerSpec(opLinear, actNone, 36, PowerFeatDim, 1, 1, 1, 0, 25),
	}
	return buildSynthCZML(DomainBusPowerAE, 100, 0, mu, sigma, labels, layers)
}

// --- Adversarial .czml Loader & Geometry Validation Tests ---

func TestLoadCZMLAdversarialErrors(t *testing.T) {
	valid := buildSynthBusPowerAEBytes(0.01, 0.005)

	badMagic := append([]byte(nil), valid...)
	badMagic[0] = 'X'

	badVer := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(badVer[4:6], 99)

	badReserved := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badReserved[56:60], 1)

	badBodyLen := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badBodyLen[12:16], 10)

	badSHA := append([]byte(nil), valid...)
	badSHA[len(badSHA)-1] ^= 0xFF

	// Trailing byte with recomputed length + SHA-256.
	trailingBody := append(append([]byte(nil), valid[czmlHeaderSize:]...), 0xAA)
	trailingSum := sha256.Sum256(trailingBody)
	withTrailing := append([]byte(nil), valid[:czmlHeaderSize]...)
	binary.LittleEndian.PutUint32(withTrailing[12:16], uint32(len(trailingBody)))
	copy(withTrailing[16:48], trailingSum[:])
	withTrailing = append(withTrailing, trailingBody...)

	// Truncated label with valid SHA-256.
	truncLblBody := []byte{10, 'A', 'B'}
	truncLblSum := sha256.Sum256(truncLblBody)
	var truncLblHdr [czmlHeaderSize]byte
	copy(truncLblHdr[0:4], czmlMagic)
	binary.LittleEndian.PutUint16(truncLblHdr[4:6], czmlVersion)
	binary.LittleEndian.PutUint16(truncLblHdr[6:8], 99)
	binary.LittleEndian.PutUint32(truncLblHdr[12:16], uint32(len(truncLblBody)))
	copy(truncLblHdr[16:48], truncLblSum[:])
	binary.LittleEndian.PutUint16(truncLblHdr[60:62], 1)
	truncLbl := append(truncLblHdr[:], truncLblBody...)

	// Truncated layer header with valid SHA-256.
	truncLyBody := []byte{1, 'A', 4, 0, 2}
	truncLySum := sha256.Sum256(truncLyBody)
	var truncLyHdr [czmlHeaderSize]byte
	copy(truncLyHdr[0:4], czmlMagic)
	binary.LittleEndian.PutUint16(truncLyHdr[4:6], czmlVersion)
	binary.LittleEndian.PutUint16(truncLyHdr[6:8], 99)
	binary.LittleEndian.PutUint32(truncLyHdr[12:16], uint32(len(truncLyBody)))
	copy(truncLyHdr[16:48], truncLySum[:])
	binary.LittleEndian.PutUint16(truncLyHdr[60:62], 1)
	binary.LittleEndian.PutUint16(truncLyHdr[62:64], 1)
	truncLy := append(truncLyHdr[:], truncLyBody...)

	// Truncated layer weights with valid SHA-256.
	truncWBody := make([]byte, czmlLayerHdr+4)
	truncWBody[0] = opLinear
	binary.LittleEndian.PutUint16(truncWBody[2:4], 4)
	binary.LittleEndian.PutUint16(truncWBody[4:6], 4)
	truncWSum := sha256.Sum256(truncWBody)
	var truncWHdr [czmlHeaderSize]byte
	copy(truncWHdr[0:4], czmlMagic)
	binary.LittleEndian.PutUint16(truncWHdr[4:6], czmlVersion)
	binary.LittleEndian.PutUint16(truncWHdr[6:8], 99)
	binary.LittleEndian.PutUint32(truncWHdr[12:16], uint32(len(truncWBody)))
	copy(truncWHdr[16:48], truncWSum[:])
	binary.LittleEndian.PutUint16(truncWHdr[62:64], 1)
	truncW := append(truncWHdr[:], truncWBody...)

	cases := []struct {
		name    string
		blob    []byte
		domain  uint16
		wantErr error
	}{
		{"empty input", nil, 0, ErrInvalidCZML},
		{"truncated header", make([]byte, 16), 0, ErrInvalidCZML},
		{"oversized >2MiB", make([]byte, czmlMaxBytes+1), 0, ErrModelTooHuge},
		{"bad magic", badMagic, 0, ErrInvalidCZML},
		{"unsupported version", badVer, 0, ErrInvalidCZML},
		{"non-zero reserved", badReserved, 0, ErrInvalidCZML},
		{"body length mismatch", badBodyLen, DomainBusPowerAE, ErrInvalidCZML},
		{"domain mismatch", valid, DomainBusSignalNet, ErrDomain},
		{"bad sha256", badSHA, DomainBusPowerAE, ErrChecksum},
		{"trailing bytes", withTrailing, DomainBusPowerAE, ErrInvalidCZML},
		{"truncated label", truncLbl, 0, ErrInvalidCZML},
		{"truncated layer header", truncLy, 0, ErrInvalidCZML},
		{"truncated layer weights", truncW, 0, ErrInvalidCZML},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadCZMLBytes(tc.blob, tc.domain)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err=%v want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateDomainTopologiesAndOps(t *testing.T) {
	if !errors.Is(ValidateBusSignalNet(nil), ErrInvalidCZML) ||
		!errors.Is(ValidateBusStreamNet(nil), ErrInvalidCZML) ||
		!errors.Is(ValidateBusPowerAE(nil), ErrInvalidCZML) {
		t.Fatal("nil model validators must return ErrInvalidCZML")
	}

	badCases := []struct {
		name   string
		domain uint16
		labels []string
		layers []synthLayerSpec
	}{
		{
			name:   "SignalNet wrong layer count",
			domain: DomainBusSignalNet,
			labels: make([]string, SignalNumClasses),
			layers: []synthLayerSpec{makeLayerSpec(opLinear, actNone, 4, 4, 1, 1, 1, 0, 1)},
		},
		{
			name:   "SignalNet wrong L0 kernel",
			domain: DomainBusSignalNet,
			labels: make([]string, SignalNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, SignalChannels, 20, 3, 2, 1, 2, 1), // k=3 != 5
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 32, SignalEmbedDim, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 32, SignalNumClasses, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "SignalNet wrong embed dim",
			domain: DomainBusSignalNet,
			labels: make([]string, SignalNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, SignalChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6),
				makeLayerSpec(opLinear, actNone, 32, 8, 1, 1, 1, 0, 7), // 8 != 16
				makeLayerSpec(opLinear, actNone, 32, SignalNumClasses, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "StreamNet wrong neck dim",
			domain: DomainBusStreamNet,
			labels: make([]string, StreamNumClasses),
			layers: []synthLayerSpec{
				makeLayerSpec(opConv1D, actReLU6, StreamChannels, 20, 5, 2, 1, 2, 1),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 20, 20, 3, 2, 1, 1, 2),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 20, 28, 1, 1, 1, 0, 3),
				makeLayerSpec(opDepthwiseConv1D, actReLU6, 28, 28, 3, 1, 2, 2, 4),
				makeLayerSpec(opPointwiseConv1D, actReLU6, 28, 32, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actReLU6, 64, 32, 1, 1, 1, 0, 6), // 32 != 24
				makeLayerSpec(opLinear, actNone, 32, StreamNumClasses, 1, 1, 1, 0, 7),
				makeLayerSpec(opLinear, actNone, 32, 1, 1, 1, 1, 0, 8),
			},
		},
		{
			name:   "PowerAE wrong label count",
			domain: DomainBusPowerAE,
			labels: []string{"OnlyOne"},
			layers: []synthLayerSpec{
				makeLayerSpec(opLinear, actReLU6, PowerFeatDim, 36, 1, 1, 1, 0, 1),
				makeLayerSpec(opLinear, actReLU6, 36, 18, 1, 1, 1, 0, 2),
				makeLayerSpec(opLinear, actReLU6, 18, 8, 1, 1, 1, 0, 3),
				makeLayerSpec(opLinear, actReLU6, 8, 18, 1, 1, 1, 0, 4),
				makeLayerSpec(opLinear, actReLU6, 18, 36, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actNone, 36, PowerFeatDim, 1, 1, 1, 0, 6),
			},
		},
		{
			name:   "PowerAE wrong bottleneck",
			domain: DomainBusPowerAE,
			labels: []string{"A", "B", "C", "D"},
			layers: []synthLayerSpec{
				makeLayerSpec(opLinear, actReLU6, PowerFeatDim, 36, 1, 1, 1, 0, 1),
				makeLayerSpec(opLinear, actReLU6, 36, 18, 1, 1, 1, 0, 2),
				makeLayerSpec(opLinear, actReLU6, 18, 12, 1, 1, 1, 0, 3), // 12 != 8
				makeLayerSpec(opLinear, actReLU6, 12, 18, 1, 1, 1, 0, 4),
				makeLayerSpec(opLinear, actReLU6, 18, 36, 1, 1, 1, 0, 5),
				makeLayerSpec(opLinear, actNone, 36, PowerFeatDim, 1, 1, 1, 0, 6),
			},
		},
		{
			name:   "unsupported op",
			domain: 99,
			layers: []synthLayerSpec{{op: 99, ic: 2, oc: 2, k: 1, scales: []float32{1, 1}, biases: []float32{0, 0}, weights: make([]int8, 4)}},
		},
		{
			name:   "conv1d k=0",
			domain: 99,
			layers: []synthLayerSpec{{op: opConv1D, ic: 2, oc: 2, k: 0, scales: []float32{1, 1}, biases: []float32{0, 0}}},
		},
		{
			name:   "dwconv ic!=oc",
			domain: 99,
			layers: []synthLayerSpec{{op: opDepthwiseConv1D, ic: 2, oc: 3, k: 3, scales: []float32{1, 1, 1}, biases: []float32{0, 0, 0}, weights: make([]int8, 9)}},
		},
		{
			name:   "invalid activation",
			domain: 99,
			layers: []synthLayerSpec{{op: opLinear, act: 9, ic: 2, oc: 2, k: 1, scales: []float32{1, 1}, biases: []float32{0, 0}, weights: make([]int8, 4)}},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			blob := buildSynthCZML(tc.domain, 100, 0, 1.0, 1.0, tc.labels, tc.layers)
			if _, err := LoadCZMLBytes(blob, tc.domain); !errors.Is(err, ErrInvalidCZML) {
				t.Fatalf("got err=%v want ErrInvalidCZML", err)
			}
		})
	}
}

func TestLoadSuiteOverrideFallbackAndTempSanitization(t *testing.T) {
	s, err := LoadDefaultSuite("")
	if err != nil {
		t.Fatalf("LoadDefaultSuite failed: %v", err)
	}
	_ = s.Infos()
	if sEmpty, err := LoadSuiteFromFS(nil, ""); err != nil || len(sEmpty.Infos()) != 0 {
		t.Fatalf("LoadSuiteFromFS(nil) got %+v err=%v", sEmpty, err)
	}

	dir := t.TempDir()
	files := map[string][]byte{
		"bus_signal_v1.czml":   buildSynthBusSignalBytes(),
		"bus_stream_v1.czml":   buildSynthBusStreamBytes(),
		"bus_power_ae_v1.czml": buildSynthBusPowerAEBytes(0.0, 0.004),
	}
	for name, blob := range files {
		if err := os.WriteFile(filepath.Join(dir, name), blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s2, err := LoadSuite(dir)
	if err != nil {
		t.Fatalf("LoadSuite override failed: %v", err)
	}
	if s2.SignalNet == nil || s2.StreamNet == nil || s2.PowerAE == nil {
		t.Fatalf("expected all 3 models loaded, got %+v", s2)
	}
	if s2.PowerAE.TempFine != 0 {
		t.Fatalf("expected PowerAE TempFine=0 preserved, got %v", s2.PowerAE.TempFine)
	}
	infos := s2.Infos()
	wantNames := []string{"BusSignalNet-1D", "BusStreamNet-1D", "BusPowerAE"}
	if len(infos) < len(wantNames) {
		t.Fatalf("expected at least %d ModelInfos, got %d", len(wantNames), len(infos))
	}
	for i, wn := range wantNames {
		if infos[i].Name != wn || !strings.HasPrefix(infos[i].Source, "override:") {
			t.Fatalf("infos[%d]=%+v want name=%q override source", i, infos[i], wn)
		}
	}

	// Corrupt override MUST return ErrChecksum.
	corrupt := append([]byte(nil), files["bus_stream_v1.czml"]...)
	corrupt[len(corrupt)-1] ^= 0xAA
	if err := os.WriteFile(filepath.Join(dir, "bus_stream_v1.czml"), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSuite(dir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("expected ErrChecksum for corrupt override, got %v", err)
	}

	// Sanitize temp for unknown domain and PowerAE.
	unk := buildSynthCZML(99, 1, 0, -2.0, float32(math.NaN()), []string{"A"}, []synthLayerSpec{
		makeLayerSpec(opLinear, actNone, 4, 2, 1, 1, 1, 0, 1),
	})
	mUnk, err := LoadCZMLBytes(unk, 0)
	if err != nil {
		t.Fatal(err)
	}
	if mUnk.Info().Name != "CZML-99" || mUnk.TempFine != 1.0 || mUnk.TempCoarse != 1.0 {
		t.Fatalf("unexpected unknown domain metadata: %+v", mUnk)
	}
	aeNeg := buildSynthBusPowerAEBytes(-0.5, float32(math.Inf(1)))
	mAE, err := LoadCZMLBytes(aeNeg, DomainBusPowerAE)
	if err != nil {
		t.Fatal(err)
	}
	if mAE.TempFine != 0 || mAE.TempCoarse != 0 {
		t.Fatalf("expected PowerAE invalid temps clamped to 0, got %v %v", mAE.TempFine, mAE.TempCoarse)
	}

	var nilModel *CZMLModel
	var nilSuite *Suite
	if nilModel.Info().Name != "" || nilSuite.Infos() != nil {
		t.Fatal("expected zero info for nil model/suite")
	}
}

func TestConv1DKernelsSoftmaxAndHelpers(t *testing.T) {
	if got := conv1DOutLen(64, 5, 2, 1, 2); got != 32 {
		t.Fatalf("conv1DOutLen L0=%d want 32", got)
	}
	if got := conv1DOutLen(2, 5, 1, 1, 0); got != 0 {
		t.Fatalf("conv1DOutLen empty=%d want 0", got)
	}

	src := []float32{1, 2, 3, 4, -1, 0, 1, 2}
	var qBuf [16]int8
	dw := Layer{
		OpType: opDepthwiseConv1D, Activation: actReLU6, InChannels: 2, OutChannels: 2,
		KernelSize: 3, Stride: 2, Dilation: 1, Pad: 1,
		WeightScales: []float32{1, 1}, Biases: []float32{0, 0},
		Weights: []int8{1, 1, 1, 1, 1, 1},
	}
	dwOut := make([]float32, 4)
	runDepthwiseConv1D(dwOut, src, qBuf[:], 4, &dw)
	assertFloatSliceClose(t, "dw_stride2", 0, dwOut, []float32{3, 6, 0, 3}, 0.1)

	pw := Layer{
		OpType: opPointwiseConv1D, Activation: actTanh, InChannels: 2, OutChannels: 1,
		KernelSize: 1, Stride: 1, Dilation: 1, Pad: 0,
		WeightScales: []float32{1}, Biases: []float32{0},
		Weights: []int8{1, -1},
	}
	pwOut := make([]float32, 4)
	runPointwiseConv1D(pwOut, src, qBuf[:], 4, &pw)
	wantTanh := float32(math.Tanh(2.0))
	assertFloatSliceClose(t, "pw_tanh", 0, pwOut, []float32{wantTanh, wantTanh, wantTanh, wantTanh}, 0.02)

	// Zero quantization & empty conv1d/pool early returns.
	if sc := quantizeDynAct(make([]float32, 8), qBuf[:], 8); sc != 0 {
		t.Fatalf("zero quant scale=%v want 0", sc)
	}
	convTooWide := Layer{
		OpType: opConv1D, InChannels: 2, OutChannels: 1, KernelSize: 5, Stride: 1, Dilation: 1,
		WeightScales: []float32{1}, Biases: []float32{0}, Weights: make([]int8, 10),
	}
	runConv1D(pwOut, src, qBuf[:], 2, &convTooWide)
	dwTooWide := Layer{
		OpType: opDepthwiseConv1D, InChannels: 2, OutChannels: 2, KernelSize: 5, Stride: 1, Dilation: 1,
		WeightScales: []float32{1, 1}, Biases: []float32{0, 0}, Weights: make([]int8, 10),
	}
	runDepthwiseConv1D(dwOut, src, qBuf[:], 2, &dwTooWide)

	var poolOut [4]float32
	poolAvgMax1D(poolOut[:], src, 2, 4)
	assertFloatSliceClose(t, "pool", 0, poolOut[:], []float32{2.5, 0.5, 4.0, 2.0}, 1e-6)
	poolAvgMax1D(poolOut[:], src, 2, 0)
	assertFloatSliceClose(t, "pool_empty", 0, poolOut[:], []float32{0, 0, 0, 0}, 1e-6)

	if idx, conf := softmaxArgmaxTemp(nil, 1.0); idx != 0 || conf != 0 {
		t.Fatalf("empty softmaxArgmaxTemp=%d,%v", idx, conf)
	}
	if _, conf := softmaxArgmaxTemp([]float32{1, 3}, -1); conf <= 0.5 {
		t.Fatalf("negative temp fallback failed: %v", conf)
	}
	var p [6]float32
	if idx, conf := softmaxProbsTemp(nil, p[:], 1.0); idx != 0 || conf != 0 {
		t.Fatalf("empty softmaxProbsTemp=%d,%v", idx, conf)
	}
	bigL := make([]float32, 36)
	bigP := make([]float32, 36)
	bigL[35] = 5.0
	if idx, conf := softmaxProbsTemp(bigL, bigP, 1.0); idx != 35 || conf <= 0.5 {
		t.Fatalf("36-class softmaxProbsTemp=%d,%v", idx, conf)
	}
	assertNear(t, "sigmoid(0)", sigmoid32(0), 0.5, 1e-6)
	assertNear(t, "sigmoid(500)", sigmoid32(500), 1.0, 1e-6)
	assertNear(t, "sigmoid(-500)", sigmoid32(-500), 0.0, 1e-6)
	if boolF32(false) != 0 || boolF32(true) != 1 {
		t.Fatal("boolF32 mismatch")
	}
}

func TestExtractPowerFeatures(t *testing.T) {
	in := PowerFeatureInput{
		PowerVoltageInput: PowerVoltageInput{
			VoltageMV: 4200, NominalMV: 3700, SagMV: 250,
			MinVoltageMV: 2750, VoltageStdMV: 150, VoltageSlopeMVs: -250,
		},
		PowerCurrentInput: PowerCurrentInput{
			CurrentMA: 1250, PeakCurrentMA: 1500, CurrentStdMA: 250,
			CurrentDeltaMA: -500, PowerMW: 6000, LoadDutyRatio: 0.75,
		},
		PowerThermalBatteryInput: PowerThermalBatteryInput{
			TempC: 42.5, TempRiseC: -15, SocPct: 80,
			InternalResMOhm: 250, SocDropPerMin: -5, BatteryHealthPct: 90,
		},
		PowerRailInput: PowerRailInput{
			RippleMV: 150, I2CNackRate: 0.25, UARTFrameErrRate: 0.1,
			BusActivityPct: 60, Ext5VEnabled: true, RailFaultFlag: false,
		},
	}
	var feat [PowerFeatDim]float32
	ExtractPowerFeatures(&in, &feat)
	want := [PowerFeatDim]float32{
		4200.0 / 5500.0, 0.25, 0.75, 0.5, 0.5, 0.5,
		0.5, 0.5, 0.5, 0.5, 0.5, 0.75,
		0.5, 0.5, 0.8, 0.5, 0.5, 0.9,
		0.5, 0.25, 0.1, 0.6, 1.0, 0.0,
	}
	assertFloatSliceClose(t, "power_feat", 0, feat[:], want[:], 1e-6)

	// Derived PowerMW and default NominalMV fallback + nil safety.
	edge := PowerFeatureInput{
		PowerVoltageInput: PowerVoltageInput{VoltageMV: 4000, NominalMV: 0},
		PowerCurrentInput: PowerCurrentInput{CurrentMA: 1500, PowerMW: 0}, // 6000 mW -> 0.5
	}
	ExtractPowerFeatures(&edge, &feat)
	assertNear(t, "derived PowerMW", feat[10], 0.5, 1e-6)
	ExtractPowerFeatures(nil, &feat)
	assertNear(t, "nil input clears", feat[0], 0.0, 1e-6)
	ExtractPowerFeatures(&edge, nil)
}

func TestSyntheticInferenceAll3ModelsAndFaultGroups(t *testing.T) {
	sigM, err := LoadCZMLBytes(buildSynthBusSignalBytes(), DomainBusSignalNet)
	if err != nil {
		t.Fatal(err)
	}
	strM, err := LoadCZMLBytes(buildSynthBusStreamBytes(), DomainBusStreamNet)
	if err != nil {
		t.Fatal(err)
	}
	pwrM, err := LoadCZMLBytes(buildSynthBusPowerAEBytes(0.001, 0.0005), DomainBusPowerAE)
	if err != nil {
		t.Fatal(err)
	}

	var sigX [SignalChannels * SignalSeqLen]float32
	for i := range sigX {
		sigX[i] = float32((i%11)+1) * 0.07
	}
	var sigWS SignalWorkspace
	sigRes := InferSignal(sigM, &sigWS, &sigX)
	if !sigRes.Valid || sigRes.Label == "" || sigRes.Confidence <= 0 || sigRes.Confidence > 1.0001 {
		t.Fatalf("unexpected SignalResult: %+v", sigRes)
	}
	assertNear(t, "self cosine", CosineSimilarity16(sigRes.Embedding, sigRes.Embedding), 1.0, 1e-4)
	assertNear(t, "zero cosine", CosineSimilarity16([SignalEmbedDim]float32{}, sigRes.Embedding), 0.0, 1e-6)

	var strX [StreamChannels * StreamSeqLen]float32
	for i := range strX {
		strX[i] = float32((i%9)+1) * 0.08
	}
	var strWS StreamWorkspace
	strRes := InferStream(strM, &strWS, &strX)
	if !strRes.Valid || strRes.Label == "" || strRes.Confidence <= 0 || strRes.WrongBaudProb < 0 || strRes.WrongBaudProb > 1 {
		t.Fatalf("unexpected StreamResult: %+v", strRes)
	}

	var pwrX [PowerFeatDim]float32
	for i := range pwrX {
		pwrX[i] = 0.4
	}
	var pwrWS PowerWorkspace
	pwrRes := InferPowerAnomaly(pwrM, &pwrWS, &pwrX)
	if !pwrRes.Valid || pwrRes.MSE <= 0 || !pwrRes.IsAnomaly || pwrRes.FaultReason == "" {
		t.Fatalf("unexpected PowerAnomalyResult: %+v", pwrRes)
	}

	// Nil safety.
	if InferSignal(nil, nil, nil).Valid || InferStream(nil, nil, nil).Valid || InferPowerAnomaly(nil, nil, nil).Valid {
		t.Fatal("nil inputs must return Valid=false")
	}

	// Verify all 4 BusPowerAE fault groups (0..5, 6..11, 12..17, 18..23).
	zeroLayers := []synthLayerSpec{
		{op: opLinear, act: actReLU6, ic: PowerFeatDim, oc: 36, k: 1, s: 1, d: 1, scales: make([]float32, 36), biases: make([]float32, 36), weights: make([]int8, 36*PowerFeatDim)},
		{op: opLinear, act: actReLU6, ic: 36, oc: 18, k: 1, s: 1, d: 1, scales: make([]float32, 18), biases: make([]float32, 18), weights: make([]int8, 18*36)},
		{op: opLinear, act: actReLU6, ic: 18, oc: 8, k: 1, s: 1, d: 1, scales: make([]float32, 8), biases: make([]float32, 8), weights: make([]int8, 8*18)},
		{op: opLinear, act: actReLU6, ic: 8, oc: 18, k: 1, s: 1, d: 1, scales: make([]float32, 18), biases: make([]float32, 18), weights: make([]int8, 18*8)},
		{op: opLinear, act: actReLU6, ic: 18, oc: 36, k: 1, s: 1, d: 1, scales: make([]float32, 36), biases: make([]float32, 36), weights: make([]int8, 36*18)},
		{op: opLinear, act: actNone, ic: 36, oc: PowerFeatDim, k: 1, s: 1, d: 1, scales: make([]float32, PowerFeatDim), biases: make([]float32, PowerFeatDim), weights: make([]int8, PowerFeatDim*36)},
	}
	zeroAE, err := LoadCZMLBytes(buildSynthCZML(DomainBusPowerAE, 100, 0, 0.001, 0.0005, []string{"G0", "G1", "G2", "G3"}, zeroLayers), DomainBusPowerAE)
	if err != nil {
		t.Fatal(err)
	}
	for featIdx := range PowerFeatDim {
		var spike [PowerFeatDim]float32
		spike[featIdx] = 1.0
		r := InferPowerAnomaly(zeroAE, &pwrWS, &spike)
		wantG := featIdx / 6
		if !r.Valid || r.FaultIdx != wantG {
			t.Fatalf("spike[%d] got group=%d want %d", featIdx, r.FaultIdx, wantG)
		}
	}
}

// --- Parity Test Harness (executes automatically once models/*.czml & testdata/*_parity.json exist) ---

func readParityFixture(t *testing.T, names ...string) ([]byte, string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join("testdata", name)
		raw, err := os.ReadFile(p)
		if err == nil {
			return raw, p
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read %s: %v", p, err)
		}
	}
	t.Skipf("parity fixture %v not generated yet", names)
	return nil, ""
}

func TestParityBusSignalNet(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "signal_parity.json", "bus_signal_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.SignalNet == nil {
		t.Fatalf("embedded models/bus_signal_v1.czml missing or invalid: err=%v", err)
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
	if fx.SHA256 != suite.SignalNet.SHA256Hex {
		t.Fatalf("BusSignalNet sha256 mismatch: model=%s fixture=%s", suite.SignalNet.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("signal parity fixture has zero samples")
	}
	var ws SignalWorkspace
	for idx, s := range samples {
		var x [SignalChannels * SignalSeqLen]float32
		if len(s.X) > 0 {
			copy(x[:], s.X)
		} else {
			copy(x[:], s.Input)
		}
		got := InferSignal(suite.SignalNet, &ws, &x)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		assertFloatSliceClose(t, "bus_signal logits", idx, got.Logits[:len(s.Logits)], s.Logits, 1e-4)
		assertFloatSliceClose(t, "bus_signal emb", idx, got.Embedding[:len(s.Embedding)], s.Embedding, 1e-4)
		if got.ClassIdx != s.ClassIdx {
			t.Fatalf("sample %d class_idx=%d want %d", idx, got.ClassIdx, s.ClassIdx)
		}
		if s.Label != "" && got.Label != s.Label {
			t.Fatalf("sample %d label=%q want %q", idx, got.Label, s.Label)
		}
		assertNear(t, "bus_signal conf", got.Confidence, s.Confidence, 1e-4)
	}
}

func TestParityBusStreamNet(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "stream_parity.json", "bus_stream_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.StreamNet == nil {
		t.Fatalf("embedded models/bus_stream_v1.czml missing or invalid: err=%v", err)
	}
	type sample struct {
		X          []float32 `json:"x"`
		Input      []float32 `json:"input"`
		Logits     []float32 `json:"expected_logits"`
		WrongBaud  *float32  `json:"expected_wrong_baud"`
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
	if fx.SHA256 != suite.StreamNet.SHA256Hex {
		t.Fatalf("BusStreamNet sha256 mismatch: model=%s fixture=%s", suite.StreamNet.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("stream parity fixture has zero samples")
	}
	var ws StreamWorkspace
	for idx, s := range samples {
		var x [StreamChannels * StreamSeqLen]float32
		if len(s.X) > 0 {
			copy(x[:], s.X)
		} else {
			copy(x[:], s.Input)
		}
		got := InferStream(suite.StreamNet, &ws, &x)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		assertFloatSliceClose(t, "bus_stream logits", idx, got.Logits[:len(s.Logits)], s.Logits, 1e-4)
		if got.ClassIdx != s.ClassIdx {
			t.Fatalf("sample %d class_idx=%d want %d", idx, got.ClassIdx, s.ClassIdx)
		}
		if s.Label != "" && got.Label != s.Label {
			t.Fatalf("sample %d label=%q want %q", idx, got.Label, s.Label)
		}
		assertNear(t, "bus_stream conf", got.Confidence, s.Confidence, 1e-4)
		if s.WrongBaud != nil {
			assertNear(t, "bus_stream wrong_baud", got.WrongBaudProb, *s.WrongBaud, 1e-4)
		}
	}
}

func TestParityBusPowerAE(t *testing.T) {
	rawJSON, _ := readParityFixture(t, "power_parity.json", "bus_power_ae_v1_parity.json")
	suite, err := LoadDefaultSuite("")
	if err != nil || suite.PowerAE == nil {
		t.Fatalf("embedded models/bus_power_ae_v1.czml missing or invalid: err=%v", err)
	}
	type sample struct {
		X           []float32 `json:"x"`
		Input       []float32 `json:"input"`
		Recon       []float32 `json:"recon"`
		MSE         float32   `json:"expected_mse"`
		AnomalyZ    float32   `json:"expected_z"`
		IsAnomaly   bool      `json:"expected_is_anomaly"`
		FaultIdx    *int      `json:"expected_fault_idx"`
		FaultReason string    `json:"expected_fault_reason"`
	}
	var fx struct {
		SHA256  string   `json:"sha256"`
		Cases   []sample `json:"cases"`
		Samples []sample `json:"samples"`
	}
	if err := json.Unmarshal(rawJSON, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.SHA256 != suite.PowerAE.SHA256Hex {
		t.Fatalf("BusPowerAE sha256 mismatch: model=%s fixture=%s", suite.PowerAE.SHA256Hex, fx.SHA256)
	}
	samples := fx.Cases
	if len(samples) == 0 {
		samples = fx.Samples
	}
	if len(samples) == 0 {
		t.Fatal("power parity fixture has zero samples")
	}
	var ws PowerWorkspace
	for idx, s := range samples {
		var feat [PowerFeatDim]float32
		if len(s.X) > 0 {
			copy(feat[:], s.X)
		} else {
			copy(feat[:], s.Input)
		}
		got := InferPowerAnomaly(suite.PowerAE, &ws, &feat)
		if !got.Valid {
			t.Fatalf("sample %d returned Valid=false", idx)
		}
		if len(s.Recon) > 0 {
			assertFloatSliceClose(t, "bus_power recon", idx, got.Recon[:len(s.Recon)], s.Recon, 1e-4)
		}
		assertNear(t, "bus_power mse", got.MSE, s.MSE, 1e-4)
		assertNear(t, "bus_power anomaly_z", got.AnomalyZ, s.AnomalyZ, 1e-4)
		if got.IsAnomaly != s.IsAnomaly {
			t.Fatalf("sample %d is_anomaly=%v want %v", idx, got.IsAnomaly, s.IsAnomaly)
		}
		if s.FaultIdx != nil && got.FaultIdx != *s.FaultIdx {
			t.Fatalf("sample %d fault_idx=%d want %d", idx, got.FaultIdx, *s.FaultIdx)
		}
		if s.FaultReason != "" && got.FaultReason != s.FaultReason {
			t.Fatalf("sample %d fault_reason=%q want %q", idx, got.FaultReason, s.FaultReason)
		}
	}
}

// --- Zero-Allocation Assertions, Fuzzing & Benchmarks ---

func TestAllBusMLHotPathsZeroAlloc(t *testing.T) {
	sigM, err := LoadCZMLBytes(buildSynthBusSignalBytes(), DomainBusSignalNet)
	if err != nil {
		t.Fatal(err)
	}
	strM, err := LoadCZMLBytes(buildSynthBusStreamBytes(), DomainBusStreamNet)
	if err != nil {
		t.Fatal(err)
	}
	pwrM, err := LoadCZMLBytes(buildSynthBusPowerAEBytes(0.01, 0.005), DomainBusPowerAE)
	if err != nil {
		t.Fatal(err)
	}

	var (
		sigX  [SignalChannels * SignalSeqLen]float32
		sigWS SignalWorkspace
		strX  [StreamChannels * StreamSeqLen]float32
		strWS StreamWorkspace
		pwrX  [PowerFeatDim]float32
		pwrWS PowerWorkspace
	)
	for i := range sigX {
		sigX[i] = float32(i%9) * 0.1
	}
	for i := range strX {
		strX[i] = float32(i%7) * 0.11
	}
	pwrIn := PowerFeatureInput{
		PowerVoltageInput:        PowerVoltageInput{VoltageMV: 3710, NominalMV: 3700},
		PowerCurrentInput:        PowerCurrentInput{CurrentMA: 180},
		PowerThermalBatteryInput: PowerThermalBatteryInput{TempC: 31, SocPct: 85},
	}
	embRef := InferSignal(sigM, &sigWS, &sigX).Embedding

	checks := []struct {
		name string
		fn   func()
	}{
		{"InferSignal", func() { _ = InferSignal(sigM, &sigWS, &sigX) }},
		{"CosineSimilarity16", func() { _ = CosineSimilarity16(embRef, embRef) }},
		{"InferStream", func() { _ = InferStream(strM, &strWS, &strX) }},
		{"ExtractPowerFeatures", func() { ExtractPowerFeatures(&pwrIn, &pwrX) }},
		{"InferPowerAnomaly", func() { _ = InferPowerAnomaly(pwrM, &pwrWS, &pwrX) }},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if allocs := testing.AllocsPerRun(50, c.fn); allocs != 0 {
				t.Fatalf("%s allocated %.1f allocs/run, want 0", c.name, allocs)
			}
		})
	}
}

func BenchmarkAll3BusModelsZeroAlloc(b *testing.B) {
	sigM, err := LoadCZMLBytes(buildSynthBusSignalBytes(), DomainBusSignalNet)
	if err != nil {
		b.Fatal(err)
	}
	strM, err := LoadCZMLBytes(buildSynthBusStreamBytes(), DomainBusStreamNet)
	if err != nil {
		b.Fatal(err)
	}
	pwrM, err := LoadCZMLBytes(buildSynthBusPowerAEBytes(0.01, 0.005), DomainBusPowerAE)
	if err != nil {
		b.Fatal(err)
	}

	var (
		sigX  [SignalChannels * SignalSeqLen]float32
		sigWS SignalWorkspace
		strX  [StreamChannels * StreamSeqLen]float32
		strWS StreamWorkspace
		pwrX  [PowerFeatDim]float32
		pwrWS PowerWorkspace
	)
	for i := range sigX {
		sigX[i] = float32(i%9) * 0.1
	}
	for i := range strX {
		strX[i] = float32(i%7) * 0.11
	}
	pwrIn := PowerFeatureInput{
		PowerVoltageInput:        PowerVoltageInput{VoltageMV: 3710, NominalMV: 3700},
		PowerCurrentInput:        PowerCurrentInput{CurrentMA: 180},
		PowerThermalBatteryInput: PowerThermalBatteryInput{TempC: 31, SocPct: 85},
	}
	embRef := InferSignal(sigM, &sigWS, &sigX).Embedding

	b.ReportAllocs()
	for b.Loop() {
		sr := InferSignal(sigM, &sigWS, &sigX)
		_ = CosineSimilarity16(sr.Embedding, embRef)
		_ = InferStream(strM, &strWS, &strX)
		ExtractPowerFeatures(&pwrIn, &pwrX)
		_ = InferPowerAnomaly(pwrM, &pwrWS, &pwrX)
	}
}

func FuzzLoadCZMLBytes(f *testing.F) {
	f.Add(buildSynthBusSignalBytes())
	f.Add(buildSynthBusStreamBytes())
	f.Add(buildSynthBusPowerAEBytes(0.01, 0.005))
	f.Add([]byte("CZML"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = LoadCZMLBytes(data, 0)
	})
}

func assertFloatSliceClose(t *testing.T, label string, sampleIdx int, got, want []float32, tol float64) {
	t.Helper()
	for i, w := range want {
		if diff := math.Abs(float64(got[i] - w)); diff > tol {
			t.Fatalf("%s sample %d idx %d diff=%.6f got=%.6f want=%.6f", label, sampleIdx, i, diff, got[i], w)
		}
	}
}

func assertNear(t *testing.T, label string, got, want float32, tol float64) {
	t.Helper()
	if diff := math.Abs(float64(got - want)); diff > tol {
		t.Fatalf("%s diff=%.6f got=%.6f want=%.6f", label, diff, got, want)
	}
}
