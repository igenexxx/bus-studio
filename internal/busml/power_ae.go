package busml

import (
	"fmt"
	"math"
)

const (
	// PowerFeatDim is the canonical 24D power/bus telemetry feature vector length (Domain 25).
	PowerFeatDim = 24
	// PowerAnomalyZThreshold is the calibrated reconstruction-error Z-score threshold.
	PowerAnomalyZThreshold float32 = 3.2
	// PowerFaultGroups is the number of fault attribution groups in BusPowerAE.
	PowerFaultGroups = 4

	powerDefaultNominalMV = float32(3700.0)
)

// SSOT mapping of each of the 24 power features to its fault attribution group (0..3):
//   - Group 0: [0..5]   (Voltage / Sag / Undervoltage)
//   - Group 1: [6..11]  (Current / Surge / Overcurrent)
//   - Group 2: [12..17] (Thermal / Battery / Internal Resistance)
//   - Group 3: [18..23] (Ripple / Bus Errors / Rail Fault)
var (
	powerFeatureGroup = [PowerFeatDim]uint8{
		0, 0, 0, 0, 0, 0,
		1, 1, 1, 1, 1, 1,
		2, 2, 2, 2, 2, 2,
		3, 3, 3, 3, 3, 3,
	}
	powerGroupCounts = [PowerFaultGroups]float64{6, 6, 6, 6}
)

// PowerVoltageInput holds rail voltage, sag, nominal reference, and stability telemetry (features 0..5).
type PowerVoltageInput struct {
	VoltageMV, NominalMV, SagMV     float32
	MinVoltageMV, VoltageStdMV      float32
	VoltageSlopeMVs                 float32
}

// PowerCurrentInput holds load current, surge, power draw, and duty telemetry (features 6..11).
type PowerCurrentInput struct {
	CurrentMA, PeakCurrentMA       float32
	CurrentStdMA, CurrentDeltaMA   float32
	PowerMW, LoadDutyRatio         float32
}

// PowerThermalBatteryInput holds battery temperature, SoC, ESR, and aging telemetry (features 12..17).
type PowerThermalBatteryInput struct {
	TempC, TempRiseC               float32
	SocPct, InternalResMOhm        float32
	SocDropPerMin, BatteryHealthPct float32
}

// PowerRailInput holds ripple, bus error rates, and rail protection flags (features 18..23).
type PowerRailInput struct {
	RippleMV, I2CNackRate          float32
	UARTFrameErrRate, BusActivityPct float32
	Ext5VEnabled, RailFaultFlag    bool
}

// PowerFeatureInput aggregates all power-rail, battery, and bus context telemetry for BusPowerAE.
// Embedded domain sub-structs allow Go 1.27 promoted field literals directly on PowerFeatureInput.
type PowerFeatureInput struct {
	PowerVoltageInput
	PowerCurrentInput
	PowerThermalBatteryInput
	PowerRailInput
}

// PowerWorkspace holds pre-allocated scratch buffers for 0-alloc BusPowerAE inference.
type PowerWorkspace struct {
	qBuf  [36]int8
	b36a  [36]float32
	b18a  [18]float32
	b8    [8]float32
	b18b  [18]float32
	b36b  [36]float32
	recon [PowerFeatDim]float32
}

// PowerAnomalyResult holds zero-allocation autoencoder anomaly scoring and fault group attribution.
type PowerAnomalyResult struct {
	MSE         float32               `json:"mse"`
	AnomalyZ    float32               `json:"anomaly_z"`
	IsAnomaly   bool                  `json:"is_anomaly"`
	FaultIdx    int                   `json:"fault_idx"`
	FaultReason string                `json:"fault_reason,omitempty"`
	Recon       [PowerFeatDim]float32 `json:"-"`
	Valid       bool                  `json:"valid"`
}

// ExtractPowerFeatures normalizes raw power/bus telemetry into [24]float32 with 0 allocations.
func ExtractPowerFeatures(in *PowerFeatureInput, out *[PowerFeatDim]float32) {
	if out == nil {
		return
	}
	clear(out[:])
	if in == nil {
		return
	}
	nom := in.NominalMV
	if nom <= 0 {
		nom = powerDefaultNominalMV
	}
	powerMW := in.PowerMW
	if powerMW <= 0 && in.VoltageMV > 0 && in.CurrentMA > 0 {
		powerMW = (in.VoltageMV * in.CurrentMA) / 1000.0
	}

	out[0] = clamp01(in.VoltageMV / 5500.0)
	out[1] = clamp01(in.SagMV / 1000.0)
	out[2] = clampSym01(in.VoltageMV-nom, 1000.0)
	out[3] = clamp01(in.MinVoltageMV / 5500.0)
	out[4] = clamp01(in.VoltageStdMV / 300.0)
	out[5] = clamp01(float32(math.Abs(float64(in.VoltageSlopeMVs))) / 500.0)

	out[6] = clamp01(in.CurrentMA / 2500.0)
	out[7] = clamp01(in.PeakCurrentMA / 3000.0)
	out[8] = clamp01(in.CurrentStdMA / 500.0)
	out[9] = clamp01(float32(math.Abs(float64(in.CurrentDeltaMA))) / 1000.0)
	out[10] = clamp01(powerMW / 12000.0)
	out[11] = clamp01(in.LoadDutyRatio)

	out[12] = clamp01(in.TempC / 85.0)
	out[13] = clamp01(float32(math.Abs(float64(in.TempRiseC))) / 30.0)
	out[14] = clamp01(in.SocPct / 100.0)
	out[15] = clamp01(in.InternalResMOhm / 500.0)
	out[16] = clamp01(float32(math.Abs(float64(in.SocDropPerMin))) / 10.0)
	out[17] = clamp01(in.BatteryHealthPct / 100.0)

	out[18] = clamp01(in.RippleMV / 300.0)
	out[19] = clamp01(in.I2CNackRate)
	out[20] = clamp01(in.UARTFrameErrRate)
	out[21] = clamp01(in.BusActivityPct / 100.0)
	out[22] = boolF32(in.Ext5VEnabled)
	out[23] = boolF32(in.RailFaultFlag)
}

// ValidateBusPowerAE verifies the canonical 6-layer symmetric autoencoder (24->36->18->8->18->36->24).
func ValidateBusPowerAE(m *CZMLModel) error {
	if m == nil || len(m.Layers) != 6 || len(m.Labels) != PowerFaultGroups {
		return fmt.Errorf("%w: expected 6 BusPowerAE layers and %d labels", ErrInvalidCZML, PowerFaultGroups)
	}
	dims := [6][2]uint16{
		{PowerFeatDim, 36}, {36, 18}, {18, 8},
		{8, 18}, {18, 36}, {36, PowerFeatDim},
	}
	for i, d := range dims {
		ly := m.Layers[i]
		if ly.OpType != opLinear || ly.InChannels != d[0] || ly.OutChannels != d[1] {
			return fmt.Errorf("%w: unexpected BusPowerAE layer %d dims", ErrInvalidCZML, i)
		}
	}
	return nil
}

// InferPowerAnomaly executes zero-allocation INT8 BusPowerAE inference and fault attribution (Domain 25).
func InferPowerAnomaly(m *CZMLModel, ws *PowerWorkspace, feat *[PowerFeatDim]float32) PowerAnomalyResult {
	var res PowerAnomalyResult
	if m == nil || ws == nil || feat == nil || len(m.Layers) != 6 || len(m.Labels) != PowerFaultGroups {
		return res
	}
	ls := m.Layers
	runLinear(ws.b36a[:], feat[:], ws.qBuf[:], &ls[0])
	runLinear(ws.b18a[:], ws.b36a[:], ws.qBuf[:], &ls[1])
	runLinear(ws.b8[:], ws.b18a[:], ws.qBuf[:], &ls[2])
	runLinear(ws.b18b[:], ws.b8[:], ws.qBuf[:], &ls[3])
	runLinear(ws.b36b[:], ws.b18b[:], ws.qBuf[:], &ls[4])
	runLinear(ws.recon[:], ws.b36b[:], ws.qBuf[:], &ls[5])

	var totalSq float64
	var groupSq [PowerFaultGroups]float64
	for i := range PowerFeatDim {
		d := float64(feat[i] - ws.recon[i])
		sq := d * d
		totalSq += sq
		groupSq[powerFeatureGroup[i]] += sq
	}

	mse64 := totalSq / float64(PowerFeatDim)
	mu := float64(m.TempFine)
	sigma := max(float64(m.TempCoarse), 1e-4)
	z64 := (mse64 - mu) / sigma

	faultIdx := bestPowerFaultGroup(&groupSq)
	res.MSE = float32(mse64)
	res.AnomalyZ = float32(z64)
	res.IsAnomaly = res.AnomalyZ >= PowerAnomalyZThreshold
	res.FaultIdx = faultIdx
	res.FaultReason = m.Labels[faultIdx]
	res.Recon = ws.recon
	res.Valid = true
	return res
}

func bestPowerFaultGroup(groupSq *[PowerFaultGroups]float64) int {
	bestIdx := 0
	bestMean := -1.0
	for g := range PowerFaultGroups {
		meanSq := groupSq[g] / powerGroupCounts[g]
		if meanSq > bestMean {
			bestMean = meanSq
			bestIdx = g
		}
	}
	return bestIdx
}
