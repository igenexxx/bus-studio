package busml

const (
	// StreamNumClasses is the canonical BusStreamNet-1D UART/stream protocol taxonomy size (Domain 24).
	StreamNumClasses = 10
	// StreamChannels is the 2-channel byte histogram + metadata/prefix tensor channel count.
	StreamChannels = 2
	// StreamSeqLen is the 64-element sequence width per input channel.
	StreamSeqLen = 64

	streamL0OutLen = StreamSeqLen / 2 // 32 after stride-2 Conv1D(k=5, s=2, d=1, p=2)
	streamL1OutLen = StreamSeqLen / 4 // 16 after stride-2 DWConv1D(k=3, s=2, d=1, p=1)
)

// StreamWorkspace holds pre-allocated scratch buffers for 0-alloc BusStreamNet-1D inference.
type StreamWorkspace struct {
	qBuf      [20 * streamL0OutLen]int8
	h0        [20 * streamL0OutLen]float32
	h1        [20 * streamL1OutLen]float32
	h2        [28 * streamL1OutLen]float32
	h3        [28 * streamL1OutLen]float32
	h4        [32 * streamL1OutLen]float32
	pooled    [64]float32
	neck      [24]float32
	logits    [StreamNumClasses]float32
	wrongBaud [1]float32
}

// StreamResult holds one zero-allocation BusStreamNet-1D classification and wrong-baud probability.
type StreamResult struct {
	ClassIdx      int                       `json:"class_idx"`
	Label         string                    `json:"label"`
	Confidence    float32                   `json:"confidence"`
	WrongBaudProb float32                   `json:"wrong_baud_prob"`
	Logits        [StreamNumClasses]float32 `json:"-"`
	Valid         bool                      `json:"valid"`
}

var streamLayerSpecs = [...]layerSpec{
	{opConv1D, StreamChannels, 20, 5, 2, 1, 2, true},
	{opDepthwiseConv1D, 20, 20, 3, 2, 1, 1, true},
	{opPointwiseConv1D, 20, 28, 1, 1, 1, 0, false},
	{opDepthwiseConv1D, 28, 28, 3, 1, 2, 2, true},
	{opPointwiseConv1D, 28, 32, 1, 1, 1, 0, false},
	{opLinear, 64, 24, 1, 1, 1, 0, false},
	{opLinear, 24, StreamNumClasses, 1, 1, 1, 0, false},
	{opLinear, 24, 1, 1, 1, 1, 0, false},
}

// ValidateBusStreamNet verifies the canonical 8-layer Domain 24 BusStreamNet-1D topology.
func ValidateBusStreamNet(m *CZMLModel) error {
	return validateLayerSpecs(m, "BusStreamNet", StreamNumClasses, streamLayerSpecs[:])
}

// InferStream executes zero-allocation INT8 BusStreamNet-1D inference on [2][64] stream features (Domain 24).
func InferStream(m *CZMLModel, ws *StreamWorkspace, x *[StreamChannels * StreamSeqLen]float32) StreamResult {
	var res StreamResult
	if m == nil || ws == nil || x == nil || len(m.Layers) != len(streamLayerSpecs) || len(m.Labels) != StreamNumClasses {
		return res
	}
	ls := m.Layers
	runConv1D(ws.h0[:], x[:], ws.qBuf[:], StreamSeqLen, &ls[0])
	runDepthwiseConv1D(ws.h1[:], ws.h0[:], ws.qBuf[:], streamL0OutLen, &ls[1])
	runPointwiseConv1D(ws.h2[:], ws.h1[:], ws.qBuf[:], streamL1OutLen, &ls[2])
	runDepthwiseConv1D(ws.h3[:], ws.h2[:], ws.qBuf[:], streamL1OutLen, &ls[3])
	runPointwiseConv1D(ws.h4[:], ws.h3[:], ws.qBuf[:], streamL1OutLen, &ls[4])
	poolAvgMax1D(ws.pooled[:], ws.h4[:], 32, streamL1OutLen)
	runLinear(ws.neck[:], ws.pooled[:], ws.qBuf[:], &ls[5])
	runLinear(ws.logits[:], ws.neck[:], ws.qBuf[:], &ls[6])
	runLinear(ws.wrongBaud[:], ws.neck[:], ws.qBuf[:], &ls[7])

	clsIdx, conf := softmaxArgmaxTemp(ws.logits[:], m.TempFine)
	res.ClassIdx = clsIdx
	res.Label = m.Labels[clsIdx]
	res.Confidence = conf
	res.WrongBaudProb = sigmoid32(ws.wrongBaud[0])
	res.Logits = ws.logits
	res.Valid = true
	return res
}
