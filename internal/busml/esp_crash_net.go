package busml

const (
	// ESPCrashNumClasses is the canonical ESPBootCrashNet-1D crash taxonomy size (Domain 26).
	ESPCrashNumClasses = 12
	// ESPCrashChannels is the 2-channel boot/panic log feature tensor channel count.
	ESPCrashChannels = 2
	// ESPCrashSeqLen is the 64-element sequence width per input channel.
	ESPCrashSeqLen = 64

	espCrashL0OutLen = ESPCrashSeqLen / 2 // 32 after stride-2 Conv1D(k=5, s=2, d=1, p=2)
	espCrashL1OutLen = ESPCrashSeqLen / 4 // 16 after stride-2 DWConv1D(k=3, s=2, d=1, p=1)
)

// ESPCrashWorkspace holds pre-allocated scratch buffers for 0-alloc ESPBootCrashNet-1D inference.
type ESPCrashWorkspace struct {
	qBuf     [20 * espCrashL0OutLen]int8
	h0       [20 * espCrashL0OutLen]float32
	h1       [20 * espCrashL1OutLen]float32
	h2       [28 * espCrashL1OutLen]float32
	h3       [28 * espCrashL1OutLen]float32
	h4       [32 * espCrashL1OutLen]float32
	pooled   [64]float32
	neck     [24]float32
	logits   [ESPCrashNumClasses]float32
	severity [1]float32
}

// ESPCrashResult holds one zero-allocation ESPBootCrashNet-1D classification and severity score.
type ESPCrashResult struct {
	ClassIdx   int                         `json:"class_idx"`
	Label      string                      `json:"label"`
	Confidence float32                     `json:"confidence"`
	Severity   float32                     `json:"severity"`
	Logits     [ESPCrashNumClasses]float32 `json:"-"`
	Valid      bool                        `json:"valid"`
}

var espCrashLayerSpecs = [...]layerSpec{
	{opConv1D, ESPCrashChannels, 20, 5, 2, 1, 2, true},
	{opDepthwiseConv1D, 20, 20, 3, 2, 1, 1, true},
	{opPointwiseConv1D, 20, 28, 1, 1, 1, 0, false},
	{opDepthwiseConv1D, 28, 28, 3, 1, 2, 2, true},
	{opPointwiseConv1D, 28, 32, 1, 1, 1, 0, false},
	{opLinear, 64, 24, 1, 1, 1, 0, false},
	{opLinear, 24, ESPCrashNumClasses, 1, 1, 1, 0, false},
	{opLinear, 24, 1, 1, 1, 1, 0, false},
}

// ValidateESPCrashNet verifies the canonical 8-layer Domain 26 ESPBootCrashNet-1D topology.
func ValidateESPCrashNet(m *CZMLModel) error {
	return validateLayerSpecs(m, "ESPBootCrashNet", ESPCrashNumClasses, espCrashLayerSpecs[:])
}

// InferESPCrash executes zero-allocation INT8 ESPBootCrashNet-1D inference on [2][64] log features (Domain 26).
func InferESPCrash(m *CZMLModel, ws *ESPCrashWorkspace, x *[ESPCrashChannels * ESPCrashSeqLen]float32) ESPCrashResult {
	var res ESPCrashResult
	if m == nil || ws == nil || x == nil || len(m.Layers) != len(espCrashLayerSpecs) || len(m.Labels) != ESPCrashNumClasses {
		return res
	}
	ls := m.Layers
	runConv1D(ws.h0[:], x[:], ws.qBuf[:], ESPCrashSeqLen, &ls[0])
	runDepthwiseConv1D(ws.h1[:], ws.h0[:], ws.qBuf[:], espCrashL0OutLen, &ls[1])
	runPointwiseConv1D(ws.h2[:], ws.h1[:], ws.qBuf[:], espCrashL1OutLen, &ls[2])
	runDepthwiseConv1D(ws.h3[:], ws.h2[:], ws.qBuf[:], espCrashL1OutLen, &ls[3])
	runPointwiseConv1D(ws.h4[:], ws.h3[:], ws.qBuf[:], espCrashL1OutLen, &ls[4])
	poolAvgMax1D(ws.pooled[:], ws.h4[:], 32, espCrashL1OutLen)
	runLinear(ws.neck[:], ws.pooled[:], ws.qBuf[:], &ls[5])
	runLinear(ws.logits[:], ws.neck[:], ws.qBuf[:], &ls[6])
	runLinear(ws.severity[:], ws.neck[:], ws.qBuf[:], &ls[7])

	clsIdx, conf := softmaxArgmaxTemp(ws.logits[:], m.TempFine)
	res.ClassIdx = clsIdx
	res.Label = m.Labels[clsIdx]
	res.Confidence = conf
	res.Severity = sigmoid32(ws.severity[0])
	res.Logits = ws.logits
	res.Valid = true
	return res
}
