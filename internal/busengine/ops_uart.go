package busengine

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
)

// autoBaudCandidates defines the canonical Auto-Baud Hunt probe order.
var autoBaudCandidates = [...]int{
	115200, 74880, 9600, 57600, 38400, 19200, 230400, 460800, 921600,
}

// RefreshUARTPorts discovers available UART TTY devices and updates the snapshot.
func (e *Engine) RefreshUARTPorts() ([]busdrv.UARTPortInfo, error) {
	if e.deps.tr == nil {
		return nil, errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	ports, err := e.deps.tr.ListUARTPorts()
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.uart.snap.LastErr = err.Error()
		return nil, err
	}
	e.uart.snap.Ports = ports
	e.uart.snap.LastErr = ""
	e.syncESPPortsLocked()
	return slices.Clone(ports), nil
}

// OpenUART opens port at baud (defaulting empty/zero values from Settings).
func (e *Engine) OpenUART(port string, baud int) error {
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	e.mu.Lock()
	if strings.TrimSpace(port) == "" {
		port = e.uart.snap.Port
		if port == "" {
			port = e.life.settings.DefaultUARTPort
		}
	}
	if baud <= 0 {
		baud = e.uart.snap.Baud
		if baud <= 0 {
			baud = e.life.settings.DefaultUARTBaud
		}
	}
	e.mu.Unlock()

	e.hwMu.Lock()
	err := e.deps.tr.OpenUART(port, baud)
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.uart.snap.LastErr = err.Error()
		return err
	}
	e.uart.snap.Port = port
	e.uart.snap.Baud = baud
	e.uart.snap.Open = true
	e.uart.snap.LastErr = ""
	return nil
}

// CloseUART closes the active UART port and updates snapshot state.
func (e *Engine) CloseUART() error {
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	err := e.deps.tr.CloseUART()
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	e.uart.snap.Open = false
	if err != nil {
		e.uart.snap.LastErr = err.Error()
	}
	return err
}

// SendUART writes up to MaxUARTSendBytes (256 B) to the active UART port and logs a TX line.
func (e *Engine) SendUART(data []byte) (int, error) {
	if e.deps.tr == nil {
		return 0, errors.New("busengine: nil transport")
	}
	if len(data) > MaxUARTSendBytes {
		return 0, fmt.Errorf("busengine: UART write %d bytes exceeds %d-byte safety cap", len(data), MaxUARTSendBytes)
	}
	e.hwMu.Lock()
	n, err := e.deps.tr.WriteUART(data)
	e.hwMu.Unlock()
	if err != nil {
		return n, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now().UTC()
	e.uart.snap.TotalTxBytes += uint64(n)
	e.uart.winTxBytes += n
	e.appendUARTLineLocked(UARTLine{
		Timestamp: now.Format("15:04:05"),
		Dir:       "TX",
		Text:      sanitizeDisplayText(data[:n]),
		Hex:       hex.EncodeToString(data[:min(n, 16)]),
	})
	return n, nil
}

// AutoBaudHunt sweeps standard baud rates, scores each with ScoreBaudCandidate + BusStreamNet-1D,
// and locks onto the cleanest serial rate.
func (e *Engine) AutoBaudHunt() (int, busml.StreamResult, error) {
	if e.deps.tr == nil {
		return 0, busml.StreamResult{}, errors.New("busengine: nil transport")
	}
	port, origBaud := e.beginAutoBaud()
	defer e.finishAutoBaud()

	bestBaud := origBaud
	bestScore := float32(-1e9)
	var bestML busml.StreamResult
	var bestSample []byte
	isSim := e.deps.tr.IsSim()

	for _, baud := range autoBaudCandidates {
		sample, err := e.probeBaudCandidateHW(port, baud, isSim)
		if err != nil {
			continue
		}
		e.mu.Lock()
		e.uart.snap.AutoBaudTried = append(e.uart.snap.AutoBaudTried, baud)
		qual, mlRes, score := e.scoreBaudCandidateLocked(sample)
		e.mu.Unlock()

		if score > bestScore {
			bestScore, bestBaud, bestML, bestSample = score, baud, mlRes, sample
		}
		if qual.LikelyValid && qual.Score >= 85 && mlRes.WrongBaudProb < 0.25 {
			break
		}
	}

	if err := e.OpenUART(port, bestBaud); err != nil {
		return 0, busml.StreamResult{}, err
	}
	e.mu.Lock()
	e.uart.snap.RawTail = nil
	e.uart.snap.FramingErrors = 0
	if len(bestSample) > 0 {
		e.ingestUARTBytesLocked(bestSample, time.Now().UTC())
	} else {
		e.uart.snap.StreamML = bestML
	}
	res := e.uart.snap.StreamML
	e.mu.Unlock()
	return bestBaud, res, nil
}

func (e *Engine) beginAutoBaud() (string, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.uart.snap.AutoBaudBusy = true
	e.uart.snap.AutoBaudTried = nil
	port := e.uart.snap.Port
	if port == "" {
		port = e.life.settings.DefaultUARTPort
	}
	baud := e.uart.snap.Baud
	if baud <= 0 {
		baud = e.life.settings.DefaultUARTBaud
	}
	return port, baud
}

func (e *Engine) finishAutoBaud() {
	e.mu.Lock()
	e.uart.snap.AutoBaudBusy = false
	e.mu.Unlock()
}

func (e *Engine) probeBaudCandidateHW(port string, baud int, isSim bool) ([]byte, error) {
	e.hwMu.Lock()
	defer e.hwMu.Unlock()
	if err := e.deps.tr.OpenUART(port, baud); err != nil {
		return nil, err
	}
	if !isSim {
		time.Sleep(35 * time.Millisecond)
	}
	buf, err := e.deps.tr.ReadUART(256)
	if err != nil {
		return nil, err
	}
	if len(buf) < 64 {
		more, _ := e.deps.tr.ReadUART(256)
		buf = append(buf, more...)
	}
	return buf, nil
}

func (e *Engine) scoreBaudCandidateLocked(sample []byte) (busdsp.BaudQuality, busml.StreamResult, float32) {
	qual := busdsp.ScoreBaudCandidate(sample)
	framing := countHighBitBytes(sample)
	mlRes := e.inferStreamLocked(sample, framing)
	score := qual.Score + (1.0-mlRes.WrongBaudProb)*35.0
	if qual.LikelyValid {
		score += 20.0
	}
	if isWrongBaudLabel(mlRes.Label) {
		score -= 40.0
	}
	return qual, mlRes, score
}

func (e *Engine) ingestUARTBytesLocked(data []byte, now time.Time) {
	u := &e.uart
	u.snap.TotalRxBytes += uint64(len(data))
	u.winRxBytes += len(data)
	if !u.lastRateAt.IsZero() {
		if dt := now.Sub(u.lastRateAt).Seconds(); dt >= 0.5 {
			u.snap.RxBytesPerSec = float32(float64(u.winRxBytes) / dt)
			u.snap.TxBytesPerSec = float32(float64(u.winTxBytes) / dt)
			u.winRxBytes, u.winTxBytes = 0, 0
			u.lastRateAt = now
		}
	} else {
		u.lastRateAt = now
	}

	u.snap.FramingErrors += countHighBitBytes(data)
	u.snap.RawTail = append(u.snap.RawTail, data...)
	if len(u.snap.RawTail) > MaxUARTRawTail {
		u.snap.RawTail = u.snap.RawTail[len(u.snap.RawTail)-MaxUARTRawTail:]
	}
	u.snap.StreamML = e.inferStreamLocked(u.snap.RawTail, u.snap.FramingErrors)
	e.splitUARTLinesLocked(data, now)
}

func (e *Engine) splitUARTLinesLocked(data []byte, now time.Time) {
	ts := now.Format("15:04:05")
	e.uart.lineBuf += sanitizeDisplayText(data)
	for {
		idx := strings.IndexByte(e.uart.lineBuf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(e.uart.lineBuf[:idx], "\r")
		e.uart.lineBuf = e.uart.lineBuf[idx+1:]
		if line == "" {
			continue
		}
		e.appendUARTLineLocked(UARTLine{Timestamp: ts, Dir: "RX", Text: line})
		e.checkUARTKeywordLocked(line)
		e.observeESPUARTLineLocked(now, line)
	}
	if len(e.uart.lineBuf) > 120 {
		chunk := e.uart.lineBuf[:120]
		e.uart.lineBuf = e.uart.lineBuf[120:]
		e.appendUARTLineLocked(UARTLine{
			Timestamp: ts, Dir: "RX", Text: chunk,
			Hex: hex.EncodeToString(data[:min(len(data), 16)]),
		})
	}
}

func (e *Engine) appendUARTLineLocked(line UARTLine) {
	e.uart.snap.Lines = append(e.uart.snap.Lines, line)
	if len(e.uart.snap.Lines) > MaxUARTLines {
		e.uart.snap.Lines = e.uart.snap.Lines[len(e.uart.snap.Lines)-MaxUARTLines:]
	}
}

func (e *Engine) checkUARTKeywordLocked(line string) {
	tag, ok := busdsp.DetectStreamKeywords(line)
	if !ok {
		return
	}
	if !e.uart.keywordSet[tag] {
		e.uart.keywordSet[tag] = true
		e.uart.snap.DetectedKeywords = append(e.uart.snap.DetectedKeywords, tag)
	}
	e.deps.events.Emit(BusEvent{
		Kind:        EventUARTKeyword,
		Severity:    SevInfo,
		Detail:      fmt.Sprintf("UART keyword [%s]: %s", tag, line),
		UARTKeyword: tag,
	})
}

func countHighBitBytes(data []byte) int {
	n := 0
	for _, b := range data {
		if b >= 0x80 {
			n++
		}
	}
	return n
}

func sanitizeDisplayText(data []byte) string {
	var sb strings.Builder
	sb.Grow(len(data))
	for _, b := range data {
		if (b >= 0x20 && b <= 0x7E) || b == '\n' || b == '\r' || b == '\t' {
			sb.WriteByte(b)
		} else {
			sb.WriteByte('.')
		}
	}
	return sb.String()
}
