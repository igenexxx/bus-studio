package busengine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/config"
)

func TestBusEventBusWrapAroundAndCursors(t *testing.T) {
	bus := NewBusEventBus()
	if bus.LatestID() != 0 {
		t.Fatalf("empty LatestID = %d, want 0", bus.LatestID())
	}
	if got := bus.PollEvents(0, 10); len(got) != 0 {
		t.Fatalf("empty PollEvents = %+v, want nil", got)
	}

	const total = busEventRingCap + 25
	for i := range total {
		bus.Emit(BusEvent{Kind: EventNewI2C, Detail: fmt.Sprintf("evt-%d", i)})
	}
	if bus.LatestID() != total {
		t.Fatalf("LatestID = %d, want %d", bus.LatestID(), total)
	}

	// Requesting with limit <= 0 uses default; limit > cap clamps to cap.
	all := bus.PollEvents(0, 999)
	if len(all) != busEventRingCap {
		t.Fatalf("wrapped ring len = %d, want %d", len(all), busEventRingCap)
	}
	if all[0].ID != 26 || all[len(all)-1].ID != total {
		t.Fatalf("unexpected wrapped IDs: first=%d last=%d", all[0].ID, all[len(all)-1].ID)
	}

	// Cursor polling returns strictly ID > sinceID.
	tail := bus.PollEvents(total-5, 0)
	if len(tail) != 5 || tail[0].ID != total-4 {
		t.Fatalf("cursor poll mismatch: %+v", tail)
	}
}

func TestPhysicsFloorGuardTable(t *testing.T) {
	cases := []struct {
		name   string
		sample busdrv.PowerSample
		health busdsp.PowerMetrics
		ae     busml.PowerAnomalyResult
		want   bool
	}{
		{
			name:   "healthy idle never alerts even with moderate AE Z",
			sample: busdrv.PowerSample{BatteryMV: 4160, CurrentMA: 185, CPUTempC: 42, BatTempC: 28},
			health: busdsp.PowerMetrics{SagMV: 10},
			ae:     busml.PowerAnomalyResult{Valid: true, IsAnomaly: true, AnomalyZ: 4.5},
			want:   false,
		},
		{
			name:   "extreme AE Z >= 6.0 alerts even without raw sag",
			sample: busdrv.PowerSample{BatteryMV: 4100, CurrentMA: 200, CPUTempC: 45, BatTempC: 30},
			health: busdsp.PowerMetrics{SagMV: 20},
			ae:     busml.PowerAnomalyResult{Valid: true, IsAnomaly: true, AnomalyZ: 6.2},
			want:   true,
		},
		{
			name:   "AE + physical undervoltage <3550mV alerts",
			sample: busdrv.PowerSample{BatteryMV: 3520, CurrentMA: 300, CPUTempC: 45, BatTempC: 30},
			health: busdsp.PowerMetrics{SagMV: 100},
			ae:     busml.PowerAnomalyResult{Valid: true, IsAnomaly: true, AnomalyZ: 3.5},
			want:   true,
		},
		{
			name:   "severe raw brownout <3450mV alerts even if AE invalid",
			sample: busdrv.PowerSample{BatteryMV: 3420, CurrentMA: 400},
			health: busdsp.PowerMetrics{},
			ae:     busml.PowerAnomalyResult{Valid: false},
			want:   true,
		},
		{
			name:   "severe raw overcurrent >1100mA alerts",
			sample: busdrv.PowerSample{BatteryMV: 3900, CurrentMA: 1200},
			health: busdsp.PowerMetrics{},
			ae:     busml.PowerAnomalyResult{Valid: false},
			want:   true,
		},
		{
			name:   "AE + thermal >75C CPU alerts",
			sample: busdrv.PowerSample{BatteryMV: 4000, CurrentMA: 300, CPUTempC: 78, BatTempC: 38},
			health: busdsp.PowerMetrics{},
			ae:     busml.PowerAnomalyResult{Valid: true, IsAnomaly: true, AnomalyZ: 3.4},
			want:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPowerAlert(tc.sample, tc.health, tc.ae); got != tc.want {
				t.Fatalf("IsPowerAlert = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFallbacksCoverAllClassifications(t *testing.T) {
	// Signal fallback taxonomy.
	sigCases := []struct {
		name string
		m    busdsp.ChannelMetrics
		want string
	}{
		{"idle", busdsp.ChannelMetrics{EdgeCount: 0}, "Idle_DC"},
		{"servo", busdsp.ChannelMetrics{EdgeCount: 10, FreqHz: 50, MeanHighUs: 1500, MaxPulseUs: 18500}, "RC_Servo_50Hz"},
		{"hum", busdsp.ChannelMetrics{EdgeCount: 10, FreqHz: 50, DutyPct: 50, MeanHighUs: 10000, MaxPulseUs: 10000}, "Floating_50_60Hz_Hum"},
		{"bounce", busdsp.ChannelMetrics{EdgeCount: 10, MinPulseUs: 200, MaxPulseUs: 25000}, "Switch_Button_Bounce"},
		{"uart", busdsp.ChannelMetrics{EdgeCount: 30, MinPulseUs: 8.7, MaxPulseUs: 45, MeanLowUs: 15}, "UART_Serial"},
		{"onewire", busdsp.ChannelMetrics{EdgeCount: 20, MinPulseUs: 15, MaxPulseUs: 500, MeanLowUs: 140}, "OneWire_Bus"},
		{"emi", busdsp.ChannelMetrics{EdgeCount: 40, MinPulseUs: 25, DutyPct: 2, MaxPulseUs: 4500}, "EMI_Glitch_Burst"},
		{"pwm", busdsp.ChannelMetrics{EdgeCount: 50, FreqHz: 1000, DutyPct: 35, MinPulseUs: 350, MaxPulseUs: 650}, "PWM_Signal"},
		{"pulse", busdsp.ChannelMetrics{EdgeCount: 50, FreqHz: 10, DutyPct: 20, MinPulseUs: 2000, MaxPulseUs: 8000}, "Digital_Pulse_Train"},
	}
	var feat [busdsp.SignalChannels * busdsp.SignalSeqLen]float32
	feat[0] = 0.5
	for _, tc := range sigCases {
		t.Run("sig/"+tc.name, func(t *testing.T) {
			res := fallbackSignalInfer(tc.m, &feat)
			if !res.Valid || res.Label != tc.want {
				t.Fatalf("got label=%q valid=%v, want %q", res.Label, res.Valid, tc.want)
			}
		})
	}
	// Zero-vector L2 norm branch.
	z := l2NormEmbed16([busml.SignalEmbedDim]float32{})
	if z[0] != 1 {
		t.Fatalf("l2NormEmbed16(zero) = %v, want [1,0,...]", z)
	}

	// Stream fallback taxonomy.
	streamCases := []struct {
		name string
		data []byte
		errs int
		want string
	}{
		{"empty", nil, 0, "Empty_Stream"},
		{"erased", []byte{0xFF, 0xFF, 0xFF, 0xFF}, 0, "Erased_FF"},
		{"zero", []byte{0x00, 0x00, 0x00, 0x00}, 0, "Zero_Filled"},
		{"elf", []byte{0x7F, 'E', 'L', 'F', 1, 2, 3, 4}, 0, "ELF"},
		{"garbled", []byte{0xFE, 0x81, 0x99, 0xC2, 0xAB, 0xF0, 0x88, 0xE1}, 5, "Wrong_Baud_Garbled"},
		{"nmea", []byte("$GPGGA,123519,4807.038,N,01131.000,E*47\r\n"), 0, "NMEA_GPS_Stream"},
		{"boot", []byte("U-Boot 2024.04-cardputer\r\n"), 0, "Bootloader_Log"},
		{"json", []byte("{\"temp\":25.1,\"ok\":true}\r\n"), 0, "JSON_Telemetry"},
		{"ascii", []byte("hello world status ready ok\r\n"), 0, "ASCII_Text"},
		{"binary", []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x10, 0x11}, 0, "Binary_Stream"},
	}
	for _, tc := range streamCases {
		t.Run("stream/"+tc.name, func(t *testing.T) {
			res := fallbackStreamInfer(tc.data, tc.errs)
			if !res.Valid || res.Label != tc.want {
				t.Fatalf("got label=%q valid=%v, want %q", res.Label, res.Valid, tc.want)
			}
		})
	}

	// PowerAE fallback taxonomy.
	if res := fallbackPowerAE(nil); !res.Valid {
		t.Fatal("fallbackPowerAE(nil) should still return Valid=true")
	}
	pwrCases := []struct {
		name string
		in   busml.PowerFeatureInput
		want string
	}{
		{
			"brownout",
			busml.PowerFeatureInput{PowerVoltageInput: busml.PowerVoltageInput{VoltageMV: 3300, SagMV: 500}},
			"Voltage_Sag_Brownout",
		},
		{
			"overcurrent",
			busml.PowerFeatureInput{PowerCurrentInput: busml.PowerCurrentInput{CurrentMA: 1400}},
			"Overcurrent_Surge",
		},
		{
			"thermal",
			busml.PowerFeatureInput{PowerThermalBatteryInput: busml.PowerThermalBatteryInput{TempC: 62}},
			"Thermal_Battery_Stress",
		},
		{
			"railfault",
			busml.PowerFeatureInput{PowerRailInput: busml.PowerRailInput{RailFaultFlag: true, RippleMV: 180}},
			"Ripple_Rail_Fault",
		},
	}
	for _, tc := range pwrCases {
		t.Run("power/"+tc.name, func(t *testing.T) {
			res := fallbackPowerAE(&tc.in)
			if !res.IsAnomaly || res.FaultReason != tc.want {
				t.Fatalf("got anomaly=%v reason=%q z=%.2f, want %q", res.IsAnomaly, res.FaultReason, res.AnomalyZ, tc.want)
			}
		})
	}
}

func TestAdvisorGrove5VOffAndUnverifiedI2CHints(t *testing.T) {
	// Grove 5V OFF + only onboard I2C devices => safe INFO hint to press [5] (OK bench).
	snap := EngineSnapshot{
		Rails: busdrv.RailState{Grove5V: false},
		I2C: I2CSnapshot{
			Entries: []I2CDeviceView{
				{Addr: 0x68, Present: true, Onboard: true},
			},
		},
	}
	adv := ComputeAdvisor(snap)
	if adv.RiskLevel != LevelOK || !strings.Contains(adv.Summary, "Grove 5V is OFF") {
		t.Fatalf("expected Grove 5V OFF INFO hint with OK risk, got %+v", adv)
	}
	verdict := ComputeHomeVerdict(snap)
	if verdict.Level != LevelOK || verdict.BatteryText != "BAT N/A" || verdict.TempText != "TEMP N/A" {
		t.Fatalf("unexpected HomeVerdict: %+v", verdict)
	}

	// Unverified NEW I2C device emits INFO hint.
	snap2 := EngineSnapshot{
		Rails: busdrv.RailState{Grove5V: true, Ext5V: true},
		I2C: I2CSnapshot{
			NewCount: 1,
			Entries: []I2CDeviceView{
				{Addr: 0x3C, Present: true, IsNew: true, Verified: false},
			},
		},
	}
	adv2 := ComputeAdvisor(snap2)
	if adv2.RiskLevel != LevelOK || len(adv2.Hints) != 1 || !strings.Contains(adv2.Hints[0].Explanation, "0x3C") {
		t.Fatalf("expected unverified new I2C hint, got %+v", adv2)
	}
	v2 := ComputeHomeVerdict(snap2)
	if v2.RailText != "G5V:ON E5V:ON" || !strings.Contains(v2.I2CText, "1 NEW") {
		t.Fatalf("unexpected verdict pills: %+v", v2)
	}
}

func TestI2CAndOneWireLogicTokenDecodingViaStub(t *testing.T) {
	// Construct synthetic 1-Wire (CH0) + I2C SDA/SCL (CH0/CH1) edges to test decoder wiring.
	var oneWireEdges []busdsp.EdgeEvent
	// Reset pulse: 500 us low, then 100 us presence low
	oneWireEdges = append(oneWireEdges,
		busdsp.EdgeEvent{TimestampNs: 0, Channel: 0, Level: 1},
		busdsp.EdgeEvent{TimestampNs: 100_000, Channel: 0, Level: 0},
		busdsp.EdgeEvent{TimestampNs: 600_000, Channel: 0, Level: 1},
		busdsp.EdgeEvent{TimestampNs: 630_000, Channel: 0, Level: 0},
		busdsp.EdgeEvent{TimestampNs: 730_000, Channel: 0, Level: 1},
	)
	m := busdsp.AnalyzeChannelTiming(oneWireEdges, 0)
	toks := appendChannelProtocolTokens(nil, oneWireEdges, 0, m, busml.SignalResult{})
	hasOW := false
	for _, tk := range toks {
		if tk.Protocol == "1-WIRE" {
			hasOW = true
		}
	}
	if !hasOW {
		t.Fatalf("expected 1-WIRE decoded token, got %+v", toks)
	}

	// Synthetic I2C START + 1 byte (0xA5) + ACK + STOP on CH0(SDA) & CH1(SCL).
	i2cEdges := []busdsp.EdgeEvent{
		{TimestampNs: 0, Channel: 0, Level: 1},
		{TimestampNs: 0, Channel: 1, Level: 1},
		{TimestampNs: 10_000, Channel: 0, Level: 0}, // START
		{TimestampNs: 20_000, Channel: 1, Level: 0},
	}
	ts := int64(30_000)
	val := byte(0xA5)
	for bit := 7; bit >= 0; bit-- {
		lvl := (val >> uint(bit)) & 1
		i2cEdges = append(i2cEdges,
			busdsp.EdgeEvent{TimestampNs: ts, Channel: 0, Level: lvl},
			busdsp.EdgeEvent{TimestampNs: ts + 5_000, Channel: 1, Level: 1},
			busdsp.EdgeEvent{TimestampNs: ts + 10_000, Channel: 1, Level: 0},
		)
		ts += 20_000
	}
	// ACK (SDA low) + STOP
	i2cEdges = append(i2cEdges,
		busdsp.EdgeEvent{TimestampNs: ts, Channel: 0, Level: 0},
		busdsp.EdgeEvent{TimestampNs: ts + 5_000, Channel: 1, Level: 1},
		busdsp.EdgeEvent{TimestampNs: ts + 10_000, Channel: 1, Level: 0},
		busdsp.EdgeEvent{TimestampNs: ts + 20_000, Channel: 1, Level: 1},
		busdsp.EdgeEvent{TimestampNs: ts + 30_000, Channel: 0, Level: 1},
	)
	i2cToks := appendI2CLogicTokens(nil, i2cEdges, 2)
	if len(i2cToks) != 1 || i2cToks[0].Protocol != "I2C" {
		t.Fatalf("expected I2C decoded token, got %+v", i2cToks)
	}
}

func TestNilDependencyGuards(t *testing.T) {
	eng := NewEngine(nil, nil, nil, nil, nil, "", config.DefaultSettings())
	eng.TickOnce(time.Now())
	eng.Stop()

	if _, err := eng.ScanI2C(1); err == nil {
		t.Fatal("expected error with nil transport on ScanI2C")
	}
	if err := eng.ReadI2CRegs(1, 0x76); err == nil {
		t.Fatal("expected error with nil transport on ReadI2CRegs")
	}
	if err := eng.LearnKnownI2C(); err == nil {
		t.Fatal("expected error with nil known store")
	}
	if err := eng.ClearKnownI2C(); err == nil {
		t.Fatal("expected error with nil known store")
	}
	if _, err := eng.ProbeSPI("", 0); err == nil {
		t.Fatal("expected error with nil transport on ProbeSPI")
	}
	if _, err := eng.DumpSPIFlash("", 0, 16, "a.bin"); err == nil {
		t.Fatal("expected error with nil store on DumpSPIFlash")
	}
	if _, err := eng.RefreshUARTPorts(); err == nil {
		t.Fatal("expected error with nil transport on RefreshUARTPorts")
	}
	if err := eng.OpenUART("", 0); err == nil {
		t.Fatal("expected error with nil transport on OpenUART")
	}
	if err := eng.CloseUART(); err == nil {
		t.Fatal("expected error with nil transport on CloseUART")
	}
	if _, err := eng.SendUART([]byte("hi")); err == nil {
		t.Fatal("expected error with nil transport on SendUART")
	}
	if _, _, err := eng.AutoBaudHunt(); err == nil {
		t.Fatal("expected error with nil transport on AutoBaudHunt")
	}
	if _, err := eng.CaptureLogic(nil, 0); err == nil {
		t.Fatal("expected error with nil transport on CaptureLogic")
	}
	if _, err := eng.EnrollSignalFingerprint("x", 0); err == nil {
		t.Fatal("expected error with nil fps store")
	}
	if err := eng.ClearSignalFingerprints(); err == nil {
		t.Fatal("expected error with nil fps store")
	}
	if _, err := eng.ExportLogicVCD("x"); err == nil {
		t.Fatal("expected error with nil store")
	}
	if _, err := eng.ExportLogicCSV("x"); err == nil {
		t.Fatal("expected error with nil store")
	}
	if _, err := eng.RefreshGPIO(); err == nil {
		t.Fatal("expected error with nil transport")
	}
	if err := eng.SetGPIOPin(16, true); err == nil {
		t.Fatal("expected error with nil transport")
	}
	if err := eng.SetPWM(0, true, 1000, 50); err == nil {
		t.Fatal("expected error with nil transport")
	}
	if err := eng.SetRail("grove_5v", true); err == nil {
		t.Fatal("expected error with nil transport")
	}
	if _, err := eng.TriggerBlackBoxDump("test"); err == nil {
		t.Fatal("expected error with nil store")
	}
}
