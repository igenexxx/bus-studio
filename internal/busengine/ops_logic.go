package busengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
)

const (
	defaultLogicDuration = 100 * time.Millisecond
	maxLogicDuration     = 2 * time.Second
	maxLogicEdges        = 8192
)

// CaptureLogic captures nanosecond GPIO edges across up to 4 lines, rasterizes 128-bin waveforms,
// decodes PWM/Servo/UART/I2C/1-Wire protocols, runs BusSignalNet-1D, and matches 16D fingerprints.
func (e *Engine) CaptureLogic(lines []int, duration time.Duration) (LogicSnapshot, error) {
	if e.deps.tr == nil {
		return LogicSnapshot{}, errors.New("busengine: nil transport")
	}
	useLines, dur := e.prepareLogicCapture(lines, duration)

	e.hwMu.Lock()
	edges, err := e.deps.tr.CaptureLogicEdges(useLines, dur, maxLogicEdges)
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	e.logic.snap.Capturing = false
	if err != nil {
		return cloneLogicSnapshot(e.logic.snap), err
	}
	e.analyzeLogicEdgesLocked(useLines, dur, edges)
	return cloneLogicSnapshot(e.logic.snap), nil
}

func (e *Engine) prepareLogicCapture(lines []int, duration time.Duration) ([]int, time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(lines) == 0 {
		lines = slices.Clone(e.logic.snap.Channels[:])
	}
	if len(lines) > 4 {
		lines = lines[:4]
	}
	if duration <= 0 {
		duration = defaultLogicDuration
	}
	if duration > maxLogicDuration {
		duration = maxLogicDuration
	}
	e.logic.snap.Capturing = true
	return lines, duration
}

func (e *Engine) analyzeLogicEdgesLocked(lines []int, dur time.Duration, edges []busdrv.LogicEdge) {
	e.logic.lastEdges = edges
	snap := &e.logic.snap
	for i := range 4 {
		if i < len(lines) {
			snap.Channels[i] = lines[i]
		}
		snap.Waveforms[i] = [128]uint8{}
		snap.ChannelMetrics[i] = busdsp.ChannelMetrics{}
		snap.SignalML[i] = busml.SignalResult{}
	}
	snap.DurationMs = int(dur.Milliseconds())
	snap.EdgeCount = len(edges)
	snap.DecodedTokens = nil
	snap.MatchedFingerprint = ""
	snap.MatchedSim = 0

	dspEdges := toDSPEdges(edges)
	startNs, spanNs := computeEdgeSpan(dspEdges, dur.Nanoseconds())
	activeCh := 0
	foundActive := false

	for ch := range len(lines) {
		chU8 := uint8(ch)
		m := busdsp.AnalyzeChannelTiming(dspEdges, chU8)
		snap.ChannelMetrics[ch] = m
		busdsp.QuantizeWaveform(dspEdges, chU8, startNs, spanNs, snap.Waveforms[ch][:])
		busdsp.ExtractSignalTensor(dspEdges, chU8, &e.ws.sigFeat)
		sigRes := e.inferSignalLocked(m)
		snap.SignalML[ch] = sigRes
		if !foundActive && m.EdgeCount > 1 {
			activeCh, foundActive = ch, true
		}
		snap.DecodedTokens = appendChannelProtocolTokens(snap.DecodedTokens, dspEdges, ch, m, sigRes)
		e.matchSignalFingerprintLocked(ch, sigRes)
	}
	snap.DecodedTokens = appendI2CLogicTokens(snap.DecodedTokens, dspEdges, len(lines))
	snap.ActiveChannel = activeCh
	if e.deps.fps != nil {
		snap.Fingerprints = e.deps.fps.List()
	}
}

func (e *Engine) inferSignalLocked(m busdsp.ChannelMetrics) busml.SignalResult {
	if e.deps.suite != nil && e.deps.suite.SignalNet != nil {
		return busml.InferSignal(e.deps.suite.SignalNet, &e.ws.sigWS, &e.ws.sigFeat)
	}
	return fallbackSignalInfer(m, &e.ws.sigFeat)
}

func (e *Engine) matchSignalFingerprintLocked(ch int, res busml.SignalResult) {
	if e.deps.fps == nil || !res.Valid || e.logic.snap.ChannelMetrics[ch].EdgeCount < 2 {
		return
	}
	match, ok := e.deps.fps.Match(res.Embedding, SignalMatchThreshold)
	if !ok || match.Similarity <= e.logic.snap.MatchedSim {
		return
	}
	e.logic.snap.MatchedFingerprint = match.Fingerprint.Name
	e.logic.snap.MatchedSim = match.Similarity
	e.deps.events.Emit(BusEvent{
		Kind:     EventSignalMatch,
		Severity: SevInfo,
		Detail:   fmt.Sprintf("CH%d matched fingerprint %q (%.0f%%)", ch, match.Fingerprint.Name, match.Similarity*100),
		Value:    match.Similarity,
		Signal:   match.Fingerprint.Name,
	})
}

// EnrollSignalFingerprint saves the latest 16D signal embedding from channel ch into FingerprintStore.
func (e *Engine) EnrollSignalFingerprint(name string, ch int) (busstore.SignalFingerprint, error) {
	if e.deps.fps == nil {
		return busstore.SignalFingerprint{}, errors.New("busengine: fingerprint store not configured")
	}
	if ch < 0 || ch >= 4 {
		return busstore.SignalFingerprint{}, fmt.Errorf("busengine: invalid logic channel %d", ch)
	}
	e.mu.Lock()
	sig := e.logic.snap.SignalML[ch]
	m := e.logic.snap.ChannelMetrics[ch]
	e.mu.Unlock()
	if !sig.Valid {
		return busstore.SignalFingerprint{}, errors.New("busengine: capture logic signal before enrolling")
	}
	fp, err := e.deps.fps.Enroll(busstore.SignalFingerprint{
		Name:      name,
		Label:     sig.Label,
		Embedding: sig.Embedding,
		FreqHz:    float32(m.FreqHz),
		DutyPct:   m.DutyPct,
	})
	if err != nil {
		return busstore.SignalFingerprint{}, err
	}
	e.mu.Lock()
	e.logic.snap.Fingerprints = e.deps.fps.List()
	e.mu.Unlock()
	return fp, nil
}

// ClearSignalFingerprints removes all enrolled 16D logic signal fingerprints.
func (e *Engine) ClearSignalFingerprints() error {
	if e.deps.fps == nil {
		return errors.New("busengine: fingerprint store not configured")
	}
	if err := e.deps.fps.Clear(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logic.snap.Fingerprints = nil
	e.logic.snap.MatchedFingerprint = ""
	e.logic.snap.MatchedSim = 0
	return nil
}

// ExportLogicVCD writes the most recent logic capture as an IEEE 1364 .vcd inside captures/.
func (e *Engine) ExportLogicVCD(filename string) (string, error) {
	if e.deps.store == nil {
		return "", errors.New("busengine: store not configured")
	}
	edges, names := e.snapshotLogicExportData()
	dst, _, err := busstore.ExportVCD(e.deps.store.CapturesDir(), filename, edges, names)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	e.logic.snap.LastVCDFile = dst
	e.mu.Unlock()
	return dst, nil
}

// ExportLogicCSV writes the most recent logic capture as a PulseView-compatible .csv inside captures/.
func (e *Engine) ExportLogicCSV(filename string) (string, error) {
	if e.deps.store == nil {
		return "", errors.New("busengine: store not configured")
	}
	edges, names := e.snapshotLogicExportData()
	dst, _, err := busstore.ExportLogicCSV(e.deps.store.CapturesDir(), filename, edges, names)
	return dst, err
}

func (e *Engine) snapshotLogicExportData() ([]busdrv.LogicEdge, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	edges := slices.Clone(e.logic.lastEdges)
	names := make([]string, 4)
	for i, pin := range e.logic.snap.Channels {
		names[i] = fmt.Sprintf("CH%d_GPIO%d", i, pin)
	}
	return edges, names
}

func toDSPEdges(edges []busdrv.LogicEdge) []busdsp.EdgeEvent {
	out := make([]busdsp.EdgeEvent, len(edges))
	for i, ed := range edges {
		out[i] = busdsp.EdgeEvent{TimestampNs: ed.TimestampNs, Channel: ed.Channel, Level: ed.Level}
	}
	return out
}

func computeEdgeSpan(edges []busdsp.EdgeEvent, durNs int64) (int64, int64) {
	if len(edges) == 0 {
		return 0, max(durNs, 1)
	}
	start := edges[0].TimestampNs
	end := edges[len(edges)-1].TimestampNs
	return start, max(end-start, durNs, 1)
}

func appendChannelProtocolTokens(
	tokens []DecodedToken,
	edges []busdsp.EdgeEvent,
	ch int,
	m busdsp.ChannelMetrics,
	sig busml.SignalResult,
) []DecodedToken {
	if m.EdgeCount < 2 {
		return tokens
	}
	chU8 := uint8(ch)
	if servo := busdsp.DecodePWMServo(edges, chU8); servo.Valid && (m.FreqHz >= 45 && m.FreqHz <= 55 && servo.PulseUs >= 800 && servo.PulseUs <= 2300) {
		tokens = append(tokens, DecodedToken{
			Protocol: "SERVO", Channel: ch,
			Summary: fmt.Sprintf("%.1fHz %.2fms %.0fdeg", servo.FreqHz, servo.PulseUs/1000.0, servo.AngleDeg),
			EndFrac: 1,
		})
	} else if servo.Valid && m.FreqHz >= 100 && m.FreqHz <= 100000 {
		tokens = append(tokens, DecodedToken{
			Protocol: "PWM", Channel: ch,
			Summary: fmt.Sprintf("%.0fHz %.1f%% duty", servo.FreqHz, servo.DutyPct),
			EndFrac: 1,
		})
	}

	if strings.Contains(strings.ToLower(m.ProtocolHint), "uart") ||
		strings.Contains(strings.ToLower(sig.Label), "uart") ||
		(m.MinPulseUs >= 6 && m.MinPulseUs <= 115 && m.MaxPulseUs > m.MinPulseUs*2.5) {
		if tok, ok := decodeChannelUARTToken(edges, ch); ok {
			tokens = append(tokens, tok)
		}
	}
	var owBuf [16]byte
	if ow := busdsp.DecodeOneWire(edges, chU8, owBuf[:]); ow.ResetDetected && ow.PresenceDetected {
		tokens = append(tokens, DecodedToken{
			Protocol: "1-WIRE", Channel: ch,
			Summary: fmt.Sprintf("RESET %.0fus PRES=%.0fus (%dB)", ow.ResetUs, ow.PresenceUs, ow.BytesRead),
			EndFrac: 1,
		})
	}
	return tokens
}

func decodeChannelUARTToken(edges []busdsp.EdgeEvent, ch int) (DecodedToken, bool) {
	var chEdges []busdsp.EdgeEvent
	for _, ed := range edges {
		if ed.Channel == uint8(ch) {
			chEdges = append(chEdges, ed)
		}
	}
	baud := busdsp.EstimateBaudFromEdges(chEdges)
	if baud <= 0 {
		return DecodedToken{}, false
	}
	var frames [32]busdsp.UARTFrame
	n := busdsp.DecodeUARTFrames(chEdges, uint8(ch), baud, frames[:])
	if n == 0 {
		return DecodedToken{}, false
	}
	raw := make([]byte, n)
	for i := range n {
		raw[i] = frames[i].Data
	}
	txt := strings.TrimSpace(sanitizeDisplayText(raw))
	return DecodedToken{
		Protocol: "UART", Channel: ch,
		Summary: fmt.Sprintf("%d bps %q", baud, txt),
		EndFrac: 1,
	}, true
}

func appendI2CLogicTokens(tokens []DecodedToken, edges []busdsp.EdgeEvent, nCh int) []DecodedToken {
	if nCh < 2 {
		return tokens
	}
	var frames [32]busdsp.I2CFrame
	n := busdsp.DecodeI2CBytes(edges, 0, 1, frames[:])
	byteCnt := 0
	for i := range n {
		if frames[i].Kind == busdsp.I2CByte {
			byteCnt++
		}
	}
	if byteCnt > 0 {
		tokens = append(tokens, DecodedToken{
			Protocol: "I2C", Channel: 0,
			Summary: fmt.Sprintf("I2C decoded %d bytes", byteCnt),
			EndFrac: 1,
		})
	}
	return tokens
}
