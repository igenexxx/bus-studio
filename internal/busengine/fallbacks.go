package busengine

import (
	"bytes"
	"math"

	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
)

// fallbackSignalInfer provides deterministic physics-based protocol classification and a
// stable L2-normalized 16D embedding when the BusSignalNet-1D .czml model is absent.
func fallbackSignalInfer(
	m busdsp.ChannelMetrics,
	feat *[busdsp.SignalChannels * busdsp.SignalSeqLen]float32,
) busml.SignalResult {
	clsIdx, label, conf := classifySignalPhysics(m)
	emb := synthSignalEmbedding(m, feat)
	return busml.SignalResult{
		ClassIdx:   clsIdx,
		Label:      label,
		Confidence: conf,
		Embedding:  emb,
		Valid:      true,
	}
}

func classifySignalPhysics(m busdsp.ChannelMetrics) (int, string, float32) {
	if m.EdgeCount < 2 || m.MaxPulseUs <= 0 {
		return 0, "Idle_DC", 0.99
	}
	if m.FreqHz >= 45 && m.FreqHz <= 55 && m.MeanHighUs >= 800 && m.MeanHighUs <= 2300 {
		return 5, "RC_Servo_50Hz", 0.96
	}
	if m.FreqHz >= 45 && m.FreqHz <= 65 && m.DutyPct >= 35 && m.DutyPct <= 65 && m.MeanHighUs >= 4000 {
		return 9, "Floating_50_60Hz_Hum", 0.94
	}
	if isBouncePattern(m) {
		return 8, "Switch_Button_Bounce", 0.91
	}
	if m.MaxPulseUs >= 420 && m.MaxPulseUs <= 900 && m.MinPulseUs >= 2 && m.MinPulseUs <= 100 && m.MeanLowUs >= 80 {
		return 7, "OneWire_Bus", 0.90
	}
	if m.MinPulseUs < 100 && m.DutyPct < 10 && m.MaxPulseUs > 1000 {
		return 9, "EMI_Glitch_Burst", 0.89
	}
	if m.MinPulseUs >= 6 && m.MinPulseUs <= 115 && m.MaxPulseUs > m.MinPulseUs*2.5 {
		return 2, "UART_Serial", 0.92
	}
	if m.FreqHz >= 100 && m.FreqHz <= 100000 {
		return 6, "PWM_Signal", 0.92
	}
	return 4, "Digital_Pulse_Train", 0.80
}

func isBouncePattern(m busdsp.ChannelMetrics) bool {
	return m.EdgeCount >= 4 && m.EdgeCount <= 30 &&
		m.MinPulseUs >= 80 && m.MinPulseUs <= 1500 &&
		m.MaxPulseUs >= 5000 && m.MaxPulseUs > m.MinPulseUs*10
}

func synthSignalEmbedding(
	m busdsp.ChannelMetrics,
	feat *[busdsp.SignalChannels * busdsp.SignalSeqLen]float32,
) [busml.SignalEmbedDim]float32 {
	var v [busml.SignalEmbedDim]float32
	v[0] = float32(math.Log1p(max(m.FreqHz, 0)) / 12.0)
	v[1] = m.DutyPct / 100.0
	v[2] = float32(math.Log1p(max(m.MinPulseUs, 0)) / 12.0)
	v[3] = float32(math.Log1p(max(m.MaxPulseUs, 0)) / 12.0)
	v[4] = float32(math.Log1p(max(m.MeanHighUs, 0)) / 12.0)
	v[5] = float32(math.Log1p(max(m.MeanLowUs, 0)) / 12.0)
	v[6] = float32(min(m.EdgeCount, 512)) / 512.0
	v[7] = 0.25 // baseline non-zero anchor so idle signals remain normalizable
	if feat != nil {
		for i := range 8 {
			var acc float32
			base := i * 8
			for j := range 8 {
				acc += feat[base+j]
			}
			v[8+i] = acc / 8.0
		}
	}
	return l2NormEmbed16(v)
}

func l2NormEmbed16(v [busml.SignalEmbedDim]float32) [busml.SignalEmbedDim]float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum <= 1e-12 {
		v[0] = 1
		return v
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i := range v {
		v[i] *= inv
	}
	return v
}

// fallbackStreamInfer classifies a UART/SPI byte buffer using deterministic DSP heuristics
// when BusStreamNet-1D is absent.
func fallbackStreamInfer(data []byte, framingErrs int) busml.StreamResult {
	if len(data) == 0 {
		return busml.StreamResult{ClassIdx: 0, Label: "Empty_Stream", Confidence: 0.99, Valid: true}
	}
	fw := busdsp.InspectFirmwareHeader(data)
	if fw.Kind == "Erased_FF" || fw.Kind == "Zero_Filled" {
		return busml.StreamResult{ClassIdx: 9, Label: fw.Kind, Confidence: 0.98, Valid: true}
	}
	if fw.Kind == "UBoot_Magic" || fw.Kind == "SquashFS" || fw.Kind == "ELF" || fw.Kind == "ESP_Image" {
		return busml.StreamResult{ClassIdx: 6, Label: fw.Kind, Confidence: 0.95, Valid: true}
	}

	qual := busdsp.ScoreBaudCandidate(data)
	if isWrongBaudStream(qual, framingErrs) {
		prob := min(max(qual.HighBitRatio*1.1+0.45, 0.72), 0.98)
		return busml.StreamResult{
			ClassIdx:      8,
			Label:         "Wrong_Baud_Garbled",
			Confidence:    prob,
			WrongBaudProb: prob,
			Valid:         true,
		}
	}
	return classifyCleanStream(data, qual, fw)
}

func isWrongBaudStream(qual busdsp.BaudQuality, framingErrs int) bool {
	if qual.HighBitRatio > 0.25 && qual.PrintableRatio < 0.75 {
		return true
	}
	return framingErrs > 2 && !qual.LikelyValid
}

func classifyCleanStream(data []byte, qual busdsp.BaudQuality, fw busdsp.FirmwareSummary) busml.StreamResult {
	switch {
	case bytes.Contains(data, []byte("$GP")) || bytes.Contains(data, []byte("$GN")):
		return busml.StreamResult{ClassIdx: 2, Label: "NMEA_GPS_Stream", Confidence: 0.96, WrongBaudProb: 0.02, Valid: true}
	case bytes.Contains(data, []byte("U-Boot")) || bytes.Contains(data, []byte("ets ")) ||
		bytes.Contains(data, []byte("rst:")) || bytes.Contains(data, []byte("ESP-IDF")):
		return busml.StreamResult{ClassIdx: 1, Label: "Bootloader_Log", Confidence: 0.95, WrongBaudProb: 0.03, Valid: true}
	case bytes.Contains(data, []byte("{")) && bytes.Contains(data, []byte(":")):
		return busml.StreamResult{ClassIdx: 3, Label: "JSON_Telemetry", Confidence: 0.93, WrongBaudProb: 0.03, Valid: true}
	case fw.Entropy >= 7.2:
		return busml.StreamResult{ClassIdx: 7, Label: "Encrypted_Compressed", Confidence: 0.90, WrongBaudProb: 0.10, Valid: true}
	case qual.LikelyValid || qual.PrintableRatio >= 0.80:
		return busml.StreamResult{ClassIdx: 4, Label: "ASCII_Text", Confidence: 0.90, WrongBaudProb: 0.04, Valid: true}
	default:
		return busml.StreamResult{ClassIdx: 5, Label: "Binary_Stream", Confidence: 0.82, WrongBaudProb: 0.15, Valid: true}
	}
}

// fallbackPowerAE computes a deterministic physics anomaly Z-score and fault group
// when the BusPowerAE .czml autoencoder is absent.
func fallbackPowerAE(in *busml.PowerFeatureInput) busml.PowerAnomalyResult {
	if in == nil {
		return busml.PowerAnomalyResult{Valid: true}
	}
	voltZ := computeVoltageStressZ(in)
	currZ := computeCurrentStressZ(in)
	thermZ := computeThermalStressZ(in)
	railZ := computeRailStressZ(in)

	scores := [4]float32{voltZ, currZ, thermZ, railZ}
	reasons := [4]string{
		"Voltage_Sag_Brownout",
		"Overcurrent_Surge",
		"Thermal_Battery_Stress",
		"Ripple_Rail_Fault",
	}
	bestIdx := 0
	for i := 1; i < len(scores); i++ {
		if scores[i] > scores[bestIdx] {
			bestIdx = i
		}
	}
	z := scores[bestIdx]
	mse := (z * z) * 0.0025
	return busml.PowerAnomalyResult{
		MSE:         mse,
		AnomalyZ:    z,
		IsAnomaly:   z >= busml.PowerAnomalyZThreshold,
		FaultIdx:    bestIdx,
		FaultReason: reasons[bestIdx],
		Valid:       true,
	}
}

func computeVoltageStressZ(in *busml.PowerFeatureInput) float32 {
	var z float32
	if in.VoltageMV > 0 && in.VoltageMV < 3600 {
		z += (3600 - in.VoltageMV) / 45.0
	}
	if in.SagMV > 120 {
		z += (in.SagMV - 120) / 60.0
	}
	return z
}

func computeCurrentStressZ(in *busml.PowerFeatureInput) float32 {
	if in.CurrentMA <= 650 {
		return 0
	}
	return (in.CurrentMA - 650) / 140.0
}

func computeThermalStressZ(in *busml.PowerFeatureInput) float32 {
	if in.TempC <= 42 {
		return 0
	}
	return (in.TempC - 42) / 3.0
}

func computeRailStressZ(in *busml.PowerFeatureInput) float32 {
	var z float32
	if in.RailFaultFlag {
		z += 4.5
	}
	if in.RippleMV > 80 {
		z += (in.RippleMV - 80) / 40.0
	}
	return z
}
