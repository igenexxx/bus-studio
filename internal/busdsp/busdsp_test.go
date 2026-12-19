package busdsp

import (
	"errors"
	"math"
	"testing"
)

func TestI2CChipDBAndDisambiguation(t *testing.T) {
	if got := ChipDatabaseCount(); got < 120 {
		t.Fatalf("expected >= 120 curated I2C chips, got %d", got)
	}

	onboardAddrs := []uint8{0x10, 0x32, 0x34, 0x4F, 0x55, 0x68}
	for _, a := range onboardAddrs {
		name, ok := IsOnboardCardputerZero(1, a)
		if !ok || name == "" {
			t.Fatalf("expected 0x%02X to be CardputerZero i2c-1 on-board, got %q %v", a, name, ok)
		}
		if _, okBus0 := IsOnboardCardputerZero(0, a); okBus0 {
			t.Fatalf("0x%02X must not be flagged on-board on i2c-0", a)
		}
	}
	if _, ok := IsOnboardCardputerZero(1, 0x76); ok {
		t.Fatal("0x76 should not be flagged as CardputerZero on-board")
	}

	// Kernel-bound onboard 0x68 (EBUSY on WHO_AM_I) must resolve to BMI270 via driver/onboard hint instead of DS3231.
	hintMatch := ResolveI2CChipWithHint(0x68, func(uint8) (byte, error) {
		return 0, errors.New("device or resource busy")
	}, "bmi270")
	if hintMatch.Primary.Name != "BMI270" {
		t.Fatalf("ResolveI2CChipWithHint(0x68, bmi270) = %q, want BMI270", hintMatch.Primary.Name)
	}

	// Verify 0x68 disambiguation via WHO_AM_I register probing.
	cases := []struct {
		name     string
		addr     uint8
		regs     map[uint8]byte
		readErr  bool
		nilRead  bool
		wantName string
		wantVer  bool
	}{
		{"0x68 BMI270", 0x68, map[uint8]byte{0x00: 0x24}, false, false, "BMI270", true},
		{"0x68 MPU6050", 0x68, map[uint8]byte{0x00: 0x00, 0x75: 0x68}, false, false, "MPU6050", true},
		{"0x68 MPU9250", 0x68, map[uint8]byte{0x00: 0x00, 0x75: 0x71}, false, false, "MPU9250", true},
		{"0x68 ICM20948", 0x68, map[uint8]byte{0x00: 0xEA}, false, false, "ICM20948", true},
		{"0x68 DS3231 fallback", 0x68, map[uint8]byte{0x00: 0x12, 0x75: 0x00}, false, false, "DS3231", false},
		{"0x68 read error fallback", 0x68, nil, true, false, "DS3231", false},
		{"0x68 nil readReg", 0x68, nil, false, true, "BMI270", false},
		{"0x76 BME280", 0x76, map[uint8]byte{0xD0: 0x60}, false, false, "BME280", true},
		{"0x76 BMP280", 0x76, map[uint8]byte{0xD0: 0x58}, false, false, "BMP280", true},
		{"0x76 BMP388", 0x76, map[uint8]byte{0xD0: 0x00, 0x00: 0x50}, false, false, "BMP388", true},
		{"0x3C SSD1306 no-whoami", 0x3C, map[uint8]byte{}, false, false, "SSD1306", false},
		{"0x05 unlisted", 0x05, map[uint8]byte{}, false, false, "Unknown I2C Device", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var readFn func(uint8) (byte, error)
			if !tc.nilRead {
				readFn = func(r uint8) (byte, error) {
					if tc.readErr {
						return 0, errors.New("nack")
					}
					return tc.regs[r], nil
				}
			}
			got := ResolveI2CChip(tc.addr, readFn)
			if got.Primary.Name != tc.wantName || got.Verified != tc.wantVer {
				t.Fatalf("ResolveI2CChip(0x%02X)=%+v want name=%q verified=%v", tc.addr, got, tc.wantName, tc.wantVer)
			}
		})
	}
	if len(LookupI2CAddr(0x03)) != 0 {
		t.Fatal("reserved addr 0x03 should have no catalog candidates")
	}
}

func TestSPIJEDECStatusEntropyAndFirmware(t *testing.T) {
	jedecCases := []struct {
		mfr, mem, cap uint8
		wantMfr       string
		wantCap       uint64
		wantPart      string
		wantValid     bool
	}{
		{0xEF, 0x40, 0x17, "Winbond", 8 * 1024 * 1024, "W25Q64", true},
		{0xEF, 0x40, 0x18, "Winbond", 16 * 1024 * 1024, "W25Q128", true},
		{0xC8, 0x40, 0x17, "GigaDevice", 8 * 1024 * 1024, "GD25Q64", true},
		{0xC2, 0x20, 0x16, "Macronix", 4 * 1024 * 1024, "MX25L32", true},
		{0x20, 0xBA, 0x18, "Micron/ST", 16 * 1024 * 1024, "N25Q128", true},
		{0x01, 0x02, 0x18, "Spansion/Infineon", 16 * 1024 * 1024, "S25FL128", true},
		{0x85, 0x60, 0x15, "Puya", 2 * 1024 * 1024, "P25Q16", true},
		{0xBF, 0x25, 0x13, "Microchip/SST", 512 * 1024, "NOR-4Mbit", true},
		{0x9D, 0x60, 0x10, "ISSI", 64 * 1024, "", true},
		{0x77, 0x01, 0x05, "Unknown (0x77)", 0, "", true},
		{0x00, 0x00, 0x00, "No Chip / Bus Floating", 0, "", false},
		{0xFF, 0xFF, 0xFF, "No Chip / Bus Floating", 0, "", false},
	}
	for _, tc := range jedecCases {
		got := DecodeJEDEC(tc.mfr, tc.mem, tc.cap)
		if got.Manufacturer != tc.wantMfr || got.CapacityBytes != tc.wantCap ||
			got.PartHint != tc.wantPart || got.Valid != tc.wantValid {
			t.Fatalf("DecodeJEDEC(%02X,%02X,%02X)=%+v want mfr=%q cap=%d part=%q valid=%v",
				tc.mfr, tc.mem, tc.cap, got, tc.wantMfr, tc.wantCap, tc.wantPart, tc.wantValid)
		}
	}

	statusCases := []struct {
		sr       uint8
		wantBusy bool
		wantWEL  bool
		wantWP   bool
	}{
		{0x00, false, false, false},
		{0x01, true, false, false},
		{0x02, false, true, false},
		{0x1C, false, false, true},
		{0x1E, false, true, true},
		{0xFF, true, true, true},
	}
	for _, tc := range statusCases {
		s := DecodeSPIStatus(tc.sr)
		if s.Busy != tc.wantBusy || s.WriteEnabled != tc.wantWEL || s.WriteProtected != tc.wantWP || s.Summary == "" {
			t.Fatalf("DecodeSPIStatus(0x%02X)=%+v", tc.sr, s)
		}
	}

	if e := ShannonEntropy(nil); e != 0 {
		t.Fatalf("empty entropy=%v want 0", e)
	}
	if e := ShannonEntropy([]byte{0xAA, 0xAA, 0xAA, 0xAA}); e != 0 {
		t.Fatalf("constant entropy=%v want 0", e)
	}
	uniform := make([]byte, 256)
	for i := range 256 {
		uniform[i] = byte(i)
	}
	if e := ShannonEntropy(uniform); math.Abs(float64(e-8.0)) > 1e-4 {
		t.Fatalf("uniform 256-byte entropy=%v want 8.0", e)
	}

	allFF := make([]byte, 64)
	for i := range allFF {
		allFF[i] = 0xFF
	}
	allZero := make([]byte, 64)
	fwCases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, "Empty"},
		{"erased", allFF, "Erased_FF"},
		{"zeros", allZero, "Zero_Filled"},
		{"uboot", []byte{0x27, 0x05, 0x19, 0x56, 0, 1, 2, 3}, "UBoot_Magic"},
		{"fit", []byte{0xD0, 0x0D, 0xFE, 0xED, 0, 1, 2, 3}, "UBoot_Magic"},
		{"squashfs", []byte("hsqs\x01\x02\x03\x04"), "SquashFS"},
		{"elf", []byte{0x7F, 'E', 'L', 'F', 2, 1, 1, 0}, "ELF"},
		{"esp", []byte{0xE9, 0x04, 0x02, 0x20, 0x00, 0x40, 0x08, 0x00}, "ESP_Image"},
		{"encrypted", uniform, "High_Entropy_Encrypted"},
		{"ascii", []byte("bootargs=console=ttyS0,115200 root=/dev/mmcblk0p2\n"), "ASCII_Text"},
		{"raw", []byte{0x01, 0x02, 0x80, 0x90, 0x10, 0x20, 0xFE, 0x12}, "Raw_Binary"},
	}
	for _, tc := range fwCases {
		got := InspectFirmwareHeader(tc.data)
		if got.Kind != tc.want {
			t.Fatalf("%s: InspectFirmwareHeader kind=%q want %q (%+v)", tc.name, got.Kind, tc.want, got)
		}
	}
}

func TestUARTStreamFeaturesAutoBaudAndKeywords(t *testing.T) {
	var feat [StreamChannels * StreamSeqLen]float32
	ExtractStreamFeatures(nil, 2, &feat)
	if feat[StreamSeqLen+15] != 1.0 {
		t.Fatalf("empty framingErr feature=%v want 1.0", feat[StreamSeqLen+15])
	}
	ExtractStreamFeatures([]byte("AT+GMR\r\nOK\r\n"), 0, nil) // nil out must not panic

	payload := []byte("ets Jul 29 2019 rst:0x1\n$GPGGA,123519*47\n{\"v\":1}\nAT\r\nOK\r\n")
	ExtractStreamFeatures(payload, 3, &feat)

	// Histogram ch0 sums to 1.0.
	var histSum float64
	for i := range 64 {
		histSum += float64(feat[i])
	}
	if math.Abs(histSum-1.0) > 1e-4 {
		t.Fatalf("ch0 histogram sum=%.6f want 1.0", histSum)
	}
	ch1 := feat[StreamSeqLen:]
	if ch1[1] < 0.80 || ch1[11] != 1.0 || ch1[12] != 1.0 || ch1[13] != 1.0 || ch1[14] != 1.0 {
		t.Fatalf("expected printable & all protocol markers set: ch1[0..15]=%v", ch1[:16])
	}
	wantErrRatio := float32(3) / float32(len(payload))
	if math.Abs(float64(ch1[15]-wantErrRatio)) > 1e-5 {
		t.Fatalf("ch1[15]=%v want %v", ch1[15], wantErrRatio)
	}
	if math.Abs(float64(ch1[16]-float32(payload[0])/255.0)) > 1e-5 {
		t.Fatalf("ch1[16]=%v want %v", ch1[16], float32(payload[0])/255.0)
	}

	// ScoreBaudCandidate across clean ASCII, wrong-baud garbage, binary, noisy, empty.
	if q := ScoreBaudCandidate(nil); q.LikelyValid || q.Score != 0 {
		t.Fatalf("empty ScoreBaudCandidate=%+v", q)
	}
	if q := ScoreBaudCandidate([]byte("U-Boot 2024.04\r\nHit any key to stop autoboot: 0\r\n")); !q.LikelyValid || q.Score < 70 {
		t.Fatalf("clean ASCII should score high: %+v", q)
	}
	garbage := []byte{0xFE, 0x81, 0xF0, 0x9C, 0xE2, 0xFF, 0xA4, 0x80, 0xC3, 0xD1}
	if q := ScoreBaudCandidate(garbage); q.LikelyValid || q.HighBitRatio < 0.9 {
		t.Fatalf("garbage should be rejected: %+v", q)
	}
	uniform := make([]byte, 256)
	for i := range 256 {
		uniform[i] = byte(i)
	}
	if q := ScoreBaudCandidate(uniform); q.LikelyValid {
		t.Fatalf("high entropy binary should not be LikelyValid: %+v", q)
	}
	if q := ScoreBaudCandidate([]byte{0x01, 0x02, 0x03, 0x04, 0x05, 'A'}); q.LikelyValid {
		t.Fatalf("control chars should not be LikelyValid: %+v", q)
	}

	// EstimateBaudFromEdges snapping (115200 -> 8680ns, 9600 -> 104166ns, with 200ns EMI glitch ignored).
	edges115200 := []LogicEdgeSample{
		{TimestampNs: 0, Channel: 0, Level: 1},
		{TimestampNs: 200, Channel: 0, Level: 0},   // EMI spike < 800ns ignored
		{TimestampNs: 8880, Channel: 0, Level: 1},  // 8680ns -> 115207 baud
		{TimestampNs: 26240, Channel: 0, Level: 0}, // 2 bits
		{TimestampNs: 30000, Channel: 1, Level: 1}, // other channel ignored
	}
	if got := EstimateBaudFromEdges(edges115200); got != 115200 {
		t.Fatalf("EstimateBaudFromEdges(115200)=%d", got)
	}
	edges9600 := []LogicEdgeSample{
		{TimestampNs: 0, Channel: 0, Level: 0},
		{TimestampNs: 104167, Channel: 0, Level: 1},
	}
	if got := EstimateBaudFromEdges(edges9600); got != 9600 {
		t.Fatalf("EstimateBaudFromEdges(9600)=%d", got)
	}
	if EstimateBaudFromEdges(nil) != 0 || EstimateBaudFromEdges([]LogicEdgeSample{{TimestampNs: 0}, {TimestampNs: 100}}) != 0 {
		t.Fatal("expected 0 baud for insufficient/glitch-only edges")
	}

	// DetectStreamKeywords.
	kwCases := []struct {
		line    string
		wantTag string
		wantOK  bool
	}{
		{"U-Boot 2024.07", "UBOOT", true},
		{"root@cardputer:~#", "SHELL", true},
		{"cardputer login:", "LOGIN", true},
		{"rst:0x1 (POWERON_RESET)", "ESP_BOOT", true},
		{"$GPGGA,123519,4807.038,N*47", "NMEA_GPS", true},
		{"ERROR: timeout", "ERROR", true},
		{"SELF-TEST PASS", "PASS", true},
		{"CRC FAIL", "FAIL", true},
		{"just a normal status line", "", false},
	}
	for _, tc := range kwCases {
		tag, ok := DetectStreamKeywords(tc.line)
		if tag != tc.wantTag || ok != tc.wantOK {
			t.Fatalf("DetectStreamKeywords(%q)=(%q,%v) want (%q,%v)", tc.line, tag, ok, tc.wantTag, tc.wantOK)
		}
	}
}

func makeUARTEdges(ch uint8, baud int, data []byte, badStop bool) []EdgeEvent {
	bitNs := int64(math.Round(1e9 / float64(baud)))
	edges := []EdgeEvent{{TimestampNs: 0, Channel: ch, Level: 1}}
	t := bitNs * 2
	cur := uint8(1)
	set := func(lvl uint8) {
		if lvl != cur {
			edges = append(edges, EdgeEvent{TimestampNs: t, Channel: ch, Level: lvl})
			cur = lvl
		}
	}
	for _, b := range data {
		set(0) // start bit
		t += bitNs
		for bit := range 8 {
			set((b >> uint(bit)) & 1)
			t += bitNs
		}
		if badStop {
			set(0)
		} else {
			set(1) // stop bit
		}
		t += bitNs * 2
		set(1)
		t += bitNs
	}
	return edges
}

func TestLogicTensorTimingQuantizeAndProtocols(t *testing.T) {
	// 1. ExtractSignalTensor exact math + channel filtering + truncation.
	var sigEdges []EdgeEvent
	ts := int64(0)
	for i := range 70 {
		lvl := uint8(i & 1)
		sigEdges = append(sigEdges, EdgeEvent{TimestampNs: ts, Channel: 0, Level: lvl})
		sigEdges = append(sigEdges, EdgeEvent{TimestampNs: ts + 50, Channel: 1, Level: 1}) // other ch
		if i%2 == 0 {
			ts += 100_000 // 100us
		} else {
			ts += 200_000 // 200us
		}
	}
	var tensor [SignalChannels * SignalSeqLen]float32
	ExtractSignalTensor(sigEdges, 0, &tensor)
	wantCh0P0 := clamp01(float32(math.Log1p(100.0) / 12.0))
	wantCh2P1 := clamp01(float32(math.Log1p(2.0) / 4.0))
	if math.Abs(float64(tensor[0]-wantCh0P0)) > 1e-5 || tensor[SignalSeqLen] != 0 ||
		math.Abs(float64(tensor[2*SignalSeqLen+1]-wantCh2P1)) > 1e-5 {
		t.Fatalf("ExtractSignalTensor mismatch: ch0[0]=%v ch1[0]=%v ch2[1]=%v",
			tensor[0], tensor[SignalSeqLen], tensor[2*SignalSeqLen+1])
	}
	ExtractSignalTensor(sigEdges, 0, nil) // nil safety

	// 2. AnalyzeChannelTiming & DecodePWMServo (50 Hz, 1500us pulse -> 90 deg).
	var servoEdges []EdgeEvent
	for i := range 5 {
		base := int64(i) * 20_000_000 // 20ms period
		servoEdges = append(servoEdges,
			EdgeEvent{TimestampNs: base, Channel: 2, Level: 1},
			EdgeEvent{TimestampNs: base + 1_500_000, Channel: 2, Level: 0},
		)
	}
	cm := AnalyzeChannelTiming(servoEdges, 2)
	if cm.EdgeCount != 10 || math.Abs(cm.FreqHz-50.0) > 0.5 || cm.ProtocolHint != "RC Servo PWM (50 Hz)" {
		t.Fatalf("AnalyzeChannelTiming(servo)=%+v", cm)
	}
	pwm := DecodePWMServo(servoEdges, 2)
	if !pwm.Valid || math.Abs(pwm.PulseUs-1500) > 1 || math.Abs(float64(pwm.AngleDeg-90)) > 0.5 {
		t.Fatalf("DecodePWMServo=%+v", pwm)
	}
	if DecodePWMServo(nil, 0).Valid {
		t.Fatal("empty DecodePWMServo must be invalid")
	}

	// Clock hint + Idle hint.
	var clkEdges []EdgeEvent
	for i := range 10 {
		clkEdges = append(clkEdges, EdgeEvent{TimestampNs: int64(i) * 500_000, Channel: 0, Level: uint8(i & 1)})
	}
	if h := AnalyzeChannelTiming(clkEdges, 0).ProtocolHint; h != "Clock / Square Wave" {
		t.Fatalf("expected Clock / Square Wave, got %q", h)
	}
	if h := AnalyzeChannelTiming(nil, 0).ProtocolHint; h != "Idle / DC" {
		t.Fatalf("expected Idle / DC, got %q", h)
	}

	// 3. QuantizeWaveform.
	var wave [10]uint8
	QuantizeWaveform(clkEdges, 0, 100_000, 1_000_000, wave[:])
	sawEdge := false
	for _, v := range wave {
		if v == WaveEdge {
			sawEdge = true
		}
	}
	if !sawEdge {
		t.Fatalf("expected WaveEdge in quantized waveform: %v", wave)
	}
	QuantizeWaveform(clkEdges, 0, 0, 0, wave[:])
	QuantizeWaveform(clkEdges, 0, 0, 1000, nil)

	// 4. DecodeUARTFrames (115200 8N1 "Hi!" + framing error).
	uartEdges := makeUARTEdges(0, 115200, []byte("Hi!"), false)
	var frames [8]UARTFrame
	n := DecodeUARTFrames(uartEdges, 0, 115200, frames[:])
	if n != 3 || frames[0].Data != 'H' || frames[1].Data != 'i' || frames[2].Data != '!' || frames[0].FramingErr {
		t.Fatalf("DecodeUARTFrames got n=%d frames=%+v", n, frames[:n])
	}
	badStopEdges := makeUARTEdges(0, 115200, []byte{0x55}, true)
	nBad := DecodeUARTFrames(badStopEdges, 0, 115200, frames[:1])
	if nBad != 1 || frames[0].Data != 0x55 || !frames[0].FramingErr {
		t.Fatalf("expected framing error on bad stop bit: n=%d frame=%+v", nBad, frames[0])
	}
	if DecodeUARTFrames(uartEdges, 0, 0, frames[:]) != 0 {
		t.Fatal("baud=0 must return 0 frames")
	}

	// 5. DecodeI2CBytes: START + 0xD0 ACK + 0x24 NACK + STOP.
	var i2cEdges []EdgeEvent
	it := int64(1000)
	pushI2C := func(ch, lvl uint8) {
		i2cEdges = append(i2cEdges, EdgeEvent{TimestampNs: it, Channel: ch, Level: lvl})
		it += 1000
	}
	// START: SDA 1->0 while SCL=1.
	pushI2C(0, 0)
	pushI2C(1, 0)
	sendByte := func(b byte, ack bool) {
		for bit := 7; bit >= 0; bit-- {
			pushI2C(0, (b>>uint(bit))&1)
			pushI2C(1, 1)
			pushI2C(1, 0)
		}
		if ack {
			pushI2C(0, 0)
		} else {
			pushI2C(0, 1)
		}
		pushI2C(1, 1)
		pushI2C(1, 0)
	}
	sendByte(0xD0, true)
	sendByte(0x24, false)
	// STOP: SDA 0->1 while SCL=1.
	pushI2C(0, 0)
	pushI2C(1, 1)
	pushI2C(0, 1)

	var i2cOut [8]I2CFrame
	ni := DecodeI2CBytes(i2cEdges, 0, 1, i2cOut[:])
	if ni != 4 || i2cOut[0].Kind != I2CStart || i2cOut[1].Kind != I2CByte || i2cOut[1].Data != 0xD0 || !i2cOut[1].Ack ||
		i2cOut[2].Data != 0x24 || i2cOut[2].Ack || i2cOut[3].Kind != I2CStop {
		t.Fatalf("DecodeI2CBytes got ni=%d frames=%+v", ni, i2cOut[:ni])
	}
	if DecodeI2CBytes(i2cEdges, 0, 1, nil) != 0 {
		t.Fatal("nil dst must return 0")
	}

	// 6. DecodeOneWire: 480us reset + 70us presence + 0x33 + 0xA5.
	var owEdges []EdgeEvent
	ot := int64(0)
	owPulse := func(lowUs, highUs int64) {
		owEdges = append(owEdges,
			EdgeEvent{TimestampNs: ot, Channel: 3, Level: 0},
			EdgeEvent{TimestampNs: ot + lowUs*1000, Channel: 3, Level: 1},
		)
		ot += (lowUs + highUs) * 1000
	}
	owPulse(480, 60) // reset
	owPulse(70, 300) // presence
	for _, b := range []byte{0x33, 0xA5} {
		for bit := range 8 {
			if (b>>uint(bit))&1 == 1 {
				owPulse(6, 64) // '1'
			} else {
				owPulse(60, 10) // '0'
			}
		}
	}
	var owBuf [4]byte
	ow := DecodeOneWire(owEdges, 3, owBuf[:])
	if !ow.ResetDetected || !ow.PresenceDetected || ow.BytesRead != 2 || owBuf[0] != 0x33 || owBuf[1] != 0xA5 {
		t.Fatalf("DecodeOneWire=%+v buf=%X", ow, owBuf[:ow.BytesRead])
	}
}

func TestPowerMetricsPreTriggerRingAndByteDiff(t *testing.T) {
	gradeCases := []struct {
		name      string
		in        PowerHealthInput
		wantGrade string
	}{
		{"Grade A clean", PowerHealthInput{VoltageMV: 3720, NominalMV: 3700, IdleVoltageMV: 3728, CurrentMA: 120, IdleCurrentMA: 20, BatteryCapMAh: 1500, SocPct: 80, RippleMV: 15, TempC: 30}, "A"},
		{"Grade B minor sag", PowerHealthInput{VoltageMV: 3560, NominalMV: 3700, IdleVoltageMV: 3630, CurrentMA: 400, IdleCurrentMA: 50, RippleMV: 70, TempC: 35}, "B"},
		{"Grade C high ESR", PowerHealthInput{VoltageMV: 3350, NominalMV: 3700, IdleVoltageMV: 3650, CurrentMA: 600, IdleCurrentMA: 50, RippleMV: 130, TempC: 42}, "C"},
		{"Grade D severe sag", PowerHealthInput{VoltageMV: 3100, NominalMV: 3700, IdleVoltageMV: 3650, CurrentMA: 900, RippleMV: 220, TempC: 59}, "D"},
		{"Grade F rail fault", PowerHealthInput{VoltageMV: 3700, NominalMV: 3700, RailFault: true}, "F"},
		{"Grade F default nominal brownout", PowerHealthInput{VoltageMV: 2500}, "F"},
	}
	for _, tc := range gradeCases {
		t.Run(tc.name, func(t *testing.T) {
			m := EvaluatePowerHealth(tc.in)
			if m.Grade != tc.wantGrade || m.Summary == "" {
				t.Fatalf("EvaluatePowerHealth=%+v want grade %s", m, tc.wantGrade)
			}
		})
	}
	mA := EvaluatePowerHealth(gradeCases[0].in)
	if mA.InternalResistanceMOhm <= 0 || mA.EstRuntimeMin <= 0 {
		t.Fatalf("expected positive ESR and runtime: %+v", mA)
	}

	// PreTriggerPowerRing: push 80 pre-samples, trigger, push 60 post-samples -> 120 samples frozen.
	var ring PreTriggerPowerRing
	for i := range 80 {
		ring.Push(PowerSample{TimestampNs: int64(i), VoltageMV: 3700})
	}
	ring.Trigger()
	ring.Trigger() // idempotent
	if !ring.Triggered() || ring.Ready() || ring.Len() != PowerRingPre {
		t.Fatalf("unexpected ring state after Trigger: trig=%v ready=%v len=%d", ring.Triggered(), ring.Ready(), ring.Len())
	}
	for i := range PowerRingPost + 10 {
		ring.Push(PowerSample{TimestampNs: int64(80 + i), VoltageMV: 3500})
	}
	if !ring.Ready() || ring.Len() != PowerRingCap {
		t.Fatalf("expected frozen ring len=%d, got ready=%v len=%d", PowerRingCap, ring.Ready(), ring.Len())
	}
	var snap [PowerRingCap]PowerSample
	gotN := ring.Snapshot(&snap)
	if gotN != PowerRingCap || snap[0].TimestampNs != 20 || snap[PowerRingCap-1].TimestampNs != 139 {
		t.Fatalf("chronological snapshot mismatch: n=%d first=%d last=%d", gotN, snap[0].TimestampNs, snap[PowerRingCap-1].TimestampNs)
	}
	if ring.Snapshot(nil) != 0 {
		t.Fatal("nil snapshot dst must return 0")
	}
	ring.Reset()
	if ring.Len() != 0 || ring.Triggered() || ring.Ready() {
		t.Fatal("Reset failed")
	}

	// ByteDiffTracker.
	var diff ByteDiffTracker
	b0 := []byte{0x10, 0x20, 0x30, 0x40}
	if c := diff.Ingest(b0); c != 0 {
		t.Fatalf("initial ingest should report 0 changes, got %d", c)
	}
	b1 := []byte{0x10, 0x25, 0x30, 0x40, 0x99}
	if c := diff.Ingest(b1); c != 2 || diff.XorMask[1] != 0x05 || diff.XorMask[4] != 0xFF || diff.Heat[1] != 255 || diff.HotCount() != 2 {
		t.Fatalf("mutation diff mismatch: c=%d xor1=%02X heat1=%d hot=%d", c, diff.XorMask[1], diff.Heat[1], diff.HotCount())
	}
	for range 10 {
		diff.Ingest(b1)
	}
	if diff.Heat[1] != 0 || diff.HotCount() != 0 {
		t.Fatalf("expected heat fully decayed to 0, got heat=%d hot=%d", diff.Heat[1], diff.HotCount())
	}
	diff.Reset()
	if diff.Updates != 0 || diff.Len != 0 {
		t.Fatal("ByteDiffTracker.Reset failed")
	}
}

func TestBusDSPHotPathsZeroAlloc(t *testing.T) {
	payload := []byte("ets Jul 29 2019 rst:0x1\n$GPGGA,123519*47\n{\"v\":1}\nAT\r\nOK\r\n")
	var streamFeat [StreamChannels * StreamSeqLen]float32
	var sigFeat [SignalChannels * SignalSeqLen]float32
	uartEdges := makeUARTEdges(0, 115200, []byte("Hi!"), false)
	var uartDst [8]UARTFrame
	var waveDst [64]uint8
	var ring PreTriggerPowerRing
	var snap [PowerRingCap]PowerSample
	var diff ByteDiffTracker
	regBank := make([]byte, 128)
	for i := range regBank {
		regBank[i] = byte(i)
	}
	pwrIn := PowerHealthInput{VoltageMV: 3680, NominalMV: 3700, IdleVoltageMV: 3740, CurrentMA: 180, BatteryCapMAh: 1500, SocPct: 75}

	checks := []struct {
		name string
		fn   func()
	}{
		{"ShannonEntropy", func() { _ = ShannonEntropy(payload) }},
		{"InspectFirmwareHeader", func() { _ = InspectFirmwareHeader(payload) }},
		{"ExtractStreamFeatures", func() { ExtractStreamFeatures(payload, 1, &streamFeat) }},
		{"ScoreBaudCandidate", func() { _ = ScoreBaudCandidate(payload) }},
		{"EstimateBaudFromEdges", func() { _ = EstimateBaudFromEdges(uartEdges) }},
		{"DetectStreamKeywords", func() { _, _ = DetectStreamKeywords("U-Boot 2024.07") }},
		{"ExtractSignalTensor", func() { ExtractSignalTensor(uartEdges, 0, &sigFeat) }},
		{"AnalyzeChannelTiming", func() { _ = AnalyzeChannelTiming(uartEdges, 0) }},
		{"QuantizeWaveform", func() { QuantizeWaveform(uartEdges, 0, 0, 500_000, waveDst[:]) }},
		{"DecodeUARTFrames", func() { _ = DecodeUARTFrames(uartEdges, 0, 115200, uartDst[:]) }},
		{"EvaluatePowerHealth", func() { _ = EvaluatePowerHealth(pwrIn) }},
		{"PreTriggerPowerRing", func() { ring.Push(PowerSample{VoltageMV: 3700}); _ = ring.Snapshot(&snap) }},
		{"ByteDiffTracker.Ingest", func() { _ = diff.Ingest(regBank) }},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if allocs := testing.AllocsPerRun(50, c.fn); allocs != 0 {
				t.Fatalf("%s allocated %.1f allocs/run, want 0", c.name, allocs)
			}
		})
	}
}

func BenchmarkBusDSPZeroAlloc(b *testing.B) {
	payload := []byte("ets Jul 29 2019 rst:0x1\n$GPGGA,123519*47\n{\"v\":1}\nAT\r\nOK\r\n")
	var streamFeat [StreamChannels * StreamSeqLen]float32
	var sigFeat [SignalChannels * SignalSeqLen]float32
	uartEdges := makeUARTEdges(0, 115200, []byte("Hi!"), false)
	var uartDst [8]UARTFrame
	var waveDst [64]uint8
	var diff ByteDiffTracker
	regBank := make([]byte, 128)
	pwrIn := PowerHealthInput{VoltageMV: 3680, NominalMV: 3700, IdleVoltageMV: 3740, CurrentMA: 180, BatteryCapMAh: 1500, SocPct: 75}

	b.ReportAllocs()
	for b.Loop() {
		_ = ShannonEntropy(payload)
		ExtractStreamFeatures(payload, 0, &streamFeat)
		_ = ScoreBaudCandidate(payload)
		ExtractSignalTensor(uartEdges, 0, &sigFeat)
		_ = AnalyzeChannelTiming(uartEdges, 0)
		QuantizeWaveform(uartEdges, 0, 0, 500_000, waveDst[:])
		_ = DecodeUARTFrames(uartEdges, 0, 115200, uartDst[:])
		_ = EvaluatePowerHealth(pwrIn)
		_ = diff.Ingest(regBank)
	}
}

func FuzzBusDSP(f *testing.F) {
	f.Add([]byte("U-Boot 2024\r\n"))
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{0x7F, 'E', 'L', 'F', 0x02, 0x01})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		var feat [StreamChannels * StreamSeqLen]float32
		_ = ShannonEntropy(data)
		_ = InspectFirmwareHeader(data)
		ExtractStreamFeatures(data, 1, &feat)
		_ = ScoreBaudCandidate(data)
	})
}
