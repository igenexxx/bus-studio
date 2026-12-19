package busml

const (
	// ESPAuditNumClasses is the canonical ESPFirmwareAuditNet-1D firmware region taxonomy size (Domain 28).
	ESPAuditNumClasses = 10
	// ESPAuditChannels is the 2-channel firmware byte histogram + structure feature channel count.
	ESPAuditChannels = 2
	// ESPAuditSeqLen is the 64-element sequence width per input channel.
	ESPAuditSeqLen = 64

	espAuditL0OutLen = ESPAuditSeqLen / 2 // 32 after stride-2 Conv1D(k=5, s=2, d=1, p=2)
	espAuditL1OutLen = ESPAuditSeqLen / 4 // 16 after stride-2 DWConv1D(k=3, s=2, d=1, p=1)
)

// ESPAuditWorkspace holds pre-allocated scratch buffers for 0-alloc ESPFirmwareAuditNet-1D inference.
type ESPAuditWorkspace struct {
	qBuf       [20 * espAuditL0OutLen]int8
	h0         [20 * espAuditL0OutLen]float32
	h1         [20 * espAuditL1OutLen]float32
	h2         [28 * espAuditL1OutLen]float32
	h3         [28 * espAuditL1OutLen]float32
	h4         [32 * espAuditL1OutLen]float32
	pooled     [64]float32
	neck       [24]float32
	logits     [ESPAuditNumClasses]float32
	secretRisk [1]float32
}

// ESPAuditResult holds one zero-allocation ESPFirmwareAuditNet-1D classification and secret-leak risk score.
type ESPAuditResult struct {
	ClassIdx   int                         `json:"class_idx"`
	Label      string                      `json:"label"`
	Confidence float32                     `json:"confidence"`
	SecretRisk float32                     `json:"secret_risk"`
	Logits     [ESPAuditNumClasses]float32 `json:"-"`
	Valid      bool                        `json:"valid"`
}

var espAuditLayerSpecs = [...]layerSpec{
	{opConv1D, ESPAuditChannels, 20, 5, 2, 1, 2, true},
	{opDepthwiseConv1D, 20, 20, 3, 2, 1, 1, true},
	{opPointwiseConv1D, 20, 28, 1, 1, 1, 0, false},
	{opDepthwiseConv1D, 28, 28, 3, 1, 2, 2, true},
	{opPointwiseConv1D, 28, 32, 1, 1, 1, 0, false},
	{opLinear, 64, 24, 1, 1, 1, 0, false},
	{opLinear, 24, ESPAuditNumClasses, 1, 1, 1, 0, false},
	{opLinear, 24, 1, 1, 1, 1, 0, false},
}

// ValidateESPAuditNet verifies the canonical 8-layer Domain 28 ESPFirmwareAuditNet-1D topology.
func ValidateESPAuditNet(m *CZMLModel) error {
	return validateLayerSpecs(m, "ESPFirmwareAuditNet", ESPAuditNumClasses, espAuditLayerSpecs[:])
}

// InferESPAudit executes zero-allocation INT8 ESPFirmwareAuditNet-1D inference on [2][64] firmware features (Domain 28).
func InferESPAudit(m *CZMLModel, ws *ESPAuditWorkspace, x *[ESPAuditChannels * ESPAuditSeqLen]float32) ESPAuditResult {
	var res ESPAuditResult
	if m == nil || ws == nil || x == nil || len(m.Layers) != len(espAuditLayerSpecs) || len(m.Labels) != ESPAuditNumClasses {
		return res
	}
	ls := m.Layers
	runConv1D(ws.h0[:], x[:], ws.qBuf[:], ESPAuditSeqLen, &ls[0])
	runDepthwiseConv1D(ws.h1[:], ws.h0[:], ws.qBuf[:], espAuditL0OutLen, &ls[1])
	runPointwiseConv1D(ws.h2[:], ws.h1[:], ws.qBuf[:], espAuditL1OutLen, &ls[2])
	runDepthwiseConv1D(ws.h3[:], ws.h2[:], ws.qBuf[:], espAuditL1OutLen, &ls[3])
	runPointwiseConv1D(ws.h4[:], ws.h3[:], ws.qBuf[:], espAuditL1OutLen, &ls[4])
	poolAvgMax1D(ws.pooled[:], ws.h4[:], 32, espAuditL1OutLen)
	runLinear(ws.neck[:], ws.pooled[:], ws.qBuf[:], &ls[5])
	runLinear(ws.logits[:], ws.neck[:], ws.qBuf[:], &ls[6])
	runLinear(ws.secretRisk[:], ws.neck[:], ws.qBuf[:], &ls[7])

	clsIdx, conf := softmaxArgmaxTemp(ws.logits[:], m.TempFine)
	res.ClassIdx = clsIdx
	res.Label = m.Labels[clsIdx]
	res.Confidence = conf
	res.SecretRisk = sigmoid32(ws.secretRisk[0])
	res.Logits = ws.logits
	res.Valid = true
	return res
}
