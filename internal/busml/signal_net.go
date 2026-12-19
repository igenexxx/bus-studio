package busml

const (
	// SignalNumClasses is the canonical BusSignalNet-1D digital protocol taxonomy size (Domain 23).
	SignalNumClasses = 10
	// SignalEmbedDim is the L2-normalized digital signal fingerprint embedding dimension.
	SignalEmbedDim = 16
	// SignalChannels is the 3-channel pulse duration / polarity / ratio input count.
	SignalChannels = 3
	// SignalSeqLen is the 64-pulse temporal length per input channel.
	SignalSeqLen = 64

	signalL0OutLen = SignalSeqLen / 2 // 32 after stride-2 Conv1D(k=5, s=2, d=1, p=2)
	signalL1OutLen = SignalSeqLen / 4 // 16 after stride-2 DWConv1D(k=3, s=2, d=1, p=1)
)

// SignalWorkspace holds pre-allocated scratch buffers for 0-alloc BusSignalNet-1D inference.
type SignalWorkspace struct {
	qBuf   [20 * signalL0OutLen]int8
	h0     [20 * signalL0OutLen]float32
	h1     [20 * signalL1OutLen]float32
	h2     [28 * signalL1OutLen]float32
	h3     [28 * signalL1OutLen]float32
	h4     [32 * signalL1OutLen]float32
	pooled [64]float32
	neck   [32]float32
	emb    [SignalEmbedDim]float32
	logits [SignalNumClasses]float32
}

// SignalResult holds one zero-allocation BusSignalNet-1D protocol classification and 16D embedding.
type SignalResult struct {
	ClassIdx   int                       `json:"class_idx"`
	Label      string                    `json:"label"`
	Confidence float32                   `json:"confidence"`
	Embedding  [SignalEmbedDim]float32   `json:"-"`
	Logits     [SignalNumClasses]float32 `json:"-"`
	Valid      bool                      `json:"valid"`
}

var signalLayerSpecs = [...]layerSpec{
	{opConv1D, SignalChannels, 20, 5, 2, 1, 2, true},
	{opDepthwiseConv1D, 20, 20, 3, 2, 1, 1, true},
	{opPointwiseConv1D, 20, 28, 1, 1, 1, 0, false},
	{opDepthwiseConv1D, 28, 28, 3, 1, 2, 2, true},
	{opPointwiseConv1D, 28, 32, 1, 1, 1, 0, false},
	{opLinear, 64, 32, 1, 1, 1, 0, false},
	{opLinear, 32, SignalEmbedDim, 1, 1, 1, 0, false},
	{opLinear, 32, SignalNumClasses, 1, 1, 1, 0, false},
}

// ValidateBusSignalNet verifies the canonical 8-layer Domain 23 BusSignalNet-1D topology.
func ValidateBusSignalNet(m *CZMLModel) error {
	return validateLayerSpecs(m, "BusSignalNet", SignalNumClasses, signalLayerSpecs[:])
}

// InferSignal executes zero-allocation INT8 BusSignalNet-1D inference on [3][64] pulse features (Domain 23).
func InferSignal(m *CZMLModel, ws *SignalWorkspace, x *[SignalChannels * SignalSeqLen]float32) SignalResult {
	var res SignalResult
	if m == nil || ws == nil || x == nil || len(m.Layers) != len(signalLayerSpecs) || len(m.Labels) != SignalNumClasses {
		return res
	}
	ls := m.Layers
	runConv1D(ws.h0[:], x[:], ws.qBuf[:], SignalSeqLen, &ls[0])
	runDepthwiseConv1D(ws.h1[:], ws.h0[:], ws.qBuf[:], signalL0OutLen, &ls[1])
	runPointwiseConv1D(ws.h2[:], ws.h1[:], ws.qBuf[:], signalL1OutLen, &ls[2])
	runDepthwiseConv1D(ws.h3[:], ws.h2[:], ws.qBuf[:], signalL1OutLen, &ls[3])
	runPointwiseConv1D(ws.h4[:], ws.h3[:], ws.qBuf[:], signalL1OutLen, &ls[4])
	poolAvgMax1D(ws.pooled[:], ws.h4[:], 32, signalL1OutLen)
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
