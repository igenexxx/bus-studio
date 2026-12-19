package busml

const (
	// ESPPowerNumClasses is the canonical ESPPowerProfileNet-1D power state taxonomy size (Domain 27).
	ESPPowerNumClasses = 8
	// ESPPowerEmbedDim is the L2-normalized ESP power profile fingerprint embedding dimension.
	ESPPowerEmbedDim = 16
	// ESPPowerChannels is the 3-channel current / voltage-droop / |dI| input count.
	ESPPowerChannels = 3
	// ESPPowerSeqLen is the 64-sample temporal length per input channel.
	ESPPowerSeqLen = 64

	espPowerL0OutLen     = ESPPowerSeqLen / 2 // 32 after stride-2 Conv1D(k=5, s=2, d=1, p=2)
	espPowerL1OutLen     = ESPPowerSeqLen / 4 // 16 after stride-2 DWConv1D(k=3, s=2, d=1, p=1)
	espPowerCurrNormMA   = float32(1000.0)
	espPowerVoltRefMV    = float32(4300.0)
	espPowerVoltSpanMV   = float32(1000.0)
	espPowerDeltaNormMA  = float32(500.0)
)

// ESPPowerWorkspace holds pre-allocated scratch buffers for 0-alloc ESPPowerProfileNet-1D inference.
type ESPPowerWorkspace struct {
	qBuf   [20 * espPowerL0OutLen]int8
	h0     [20 * espPowerL0OutLen]float32
	h1     [20 * espPowerL1OutLen]float32
	h2     [28 * espPowerL1OutLen]float32
	h3     [28 * espPowerL1OutLen]float32
	h4     [32 * espPowerL1OutLen]float32
	pooled [64]float32
	neck   [32]float32
	emb    [ESPPowerEmbedDim]float32
	logits [ESPPowerNumClasses]float32
}

// ESPPowerResult holds one zero-allocation ESPPowerProfileNet-1D classification and 16D embedding.
type ESPPowerResult struct {
	ClassIdx   int                         `json:"class_idx"`
	Label      string                      `json:"label"`
	Confidence float32                     `json:"confidence"`
	Embedding  [ESPPowerEmbedDim]float32   `json:"-"`
	Logits     [ESPPowerNumClasses]float32 `json:"-"`
	Valid      bool                        `json:"valid"`
}

var espPowerLayerSpecs = [...]layerSpec{
	{opConv1D, ESPPowerChannels, 20, 5, 2, 1, 2, true},
	{opDepthwiseConv1D, 20, 20, 3, 2, 1, 1, true},
	{opPointwiseConv1D, 20, 28, 1, 1, 1, 0, false},
	{opDepthwiseConv1D, 28, 28, 3, 1, 2, 2, true},
	{opPointwiseConv1D, 28, 32, 1, 1, 1, 0, false},
	{opLinear, 64, 32, 1, 1, 1, 0, false},
	{opLinear, 32, ESPPowerEmbedDim, 1, 1, 1, 0, false},
	{opLinear, 32, ESPPowerNumClasses, 1, 1, 1, 0, false},
}

// ValidateESPPowerNet verifies the canonical 8-layer Domain 27 ESPPowerProfileNet-1D topology.
func ValidateESPPowerNet(m *CZMLModel) error {
	return validateLayerSpecs(m, "ESPPowerProfileNet", ESPPowerNumClasses, espPowerLayerSpecs[:])
}

// ExtractESPPowerTensor normalizes current (mA) and voltage (mV) traces into a [3][64] tensor (0 allocs):
// ch0 = clamp01(curr/1000), ch1 = clamp01((4300-volt)/1000), ch2 = clamp01(abs(dI)/500).
func ExtractESPPowerTensor(currMA, voltMV []float32, out *[ESPPowerChannels * ESPPowerSeqLen]float32) {
	if out == nil {
		return
	}
	clear(out[:])
	if len(currMA) > ESPPowerSeqLen {
		currMA = currMA[len(currMA)-ESPPowerSeqLen:]
	}
	if len(voltMV) > ESPPowerSeqLen {
		voltMV = voltMV[len(voltMV)-ESPPowerSeqLen:]
	}
	for i, c := range currMA {
		out[i] = clamp01(c / espPowerCurrNormMA)
		if i > 0 {
			di := c - currMA[i-1]
			if di < 0 {
				di = -di
			}
			out[2*ESPPowerSeqLen+i] = clamp01(di / espPowerDeltaNormMA)
		}
	}
	for i, v := range voltMV {
		out[ESPPowerSeqLen+i] = clamp01((espPowerVoltRefMV - v) / espPowerVoltSpanMV)
	}
}

// InferESPPower executes zero-allocation INT8 ESPPowerProfileNet-1D inference on [3][64] power traces (Domain 27).
func InferESPPower(m *CZMLModel, ws *ESPPowerWorkspace, x *[ESPPowerChannels * ESPPowerSeqLen]float32) ESPPowerResult {
	var res ESPPowerResult
	if m == nil || ws == nil || x == nil || len(m.Layers) != len(espPowerLayerSpecs) || len(m.Labels) != ESPPowerNumClasses {
		return res
	}
	ls := m.Layers
	runConv1D(ws.h0[:], x[:], ws.qBuf[:], ESPPowerSeqLen, &ls[0])
	runDepthwiseConv1D(ws.h1[:], ws.h0[:], ws.qBuf[:], espPowerL0OutLen, &ls[1])
	runPointwiseConv1D(ws.h2[:], ws.h1[:], ws.qBuf[:], espPowerL1OutLen, &ls[2])
	runDepthwiseConv1D(ws.h3[:], ws.h2[:], ws.qBuf[:], espPowerL1OutLen, &ls[3])
	runPointwiseConv1D(ws.h4[:], ws.h3[:], ws.qBuf[:], espPowerL1OutLen, &ls[4])
	poolAvgMax1D(ws.pooled[:], ws.h4[:], 32, espPowerL1OutLen)
	runLinear(ws.neck[:], ws.pooled[:], ws.qBuf[:], &ls[5])
	runLinear(ws.emb[:], ws.neck[:], ws.qBuf[:], &ls[6])
	normalizeEmbed16(&ws.emb)
	runLinear(ws.logits[:], ws.neck[:], ws.qBuf[:], &ls[7])

	clsIdx, conf := softmaxArgmaxTemp(ws.logits[:], m.TempFine)
	res.ClassIdx = clsIdx
	res.Label = m.Labels[clsIdx]
	res.Confidence = conf
	res.Embedding = ws.emb
	res.Logits = ws.logits
	res.Valid = true
	return res
}
