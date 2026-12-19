package busdsp

import (
	"bytes"
	"math"
	"strings"
)

const (
	// StreamChannels is the 2-channel BusStreamNet-1D input channel count (Domain 24).
	StreamChannels = 2
	// StreamSeqLen is the 64-element sequence width per channel for BusStreamNet-1D.
	StreamSeqLen = 64
)

// StandardBaudRates is the canonical ordered list of hardware UART baud rates.
var StandardBaudRates = [...]int{
	9600, 19200, 38400, 57600, 74880, 115200, 230400, 460800, 921600,
}

// LogicEdgeSample is an alias for EdgeEvent used by logic-edge auto-baud estimation.
type LogicEdgeSample = EdgeEvent

// BaudQuality summarizes heuristic framing and ASCII legibility for a UART baud candidate.
type BaudQuality struct {
	Score          float32 `json:"score"`
	PrintableRatio float32 `json:"printable_ratio"`
	HighBitRatio   float32 `json:"high_bit_ratio"`
	LineCount      int     `json:"line_count"`
	Entropy        float32 `json:"entropy"`
	LikelyValid    bool    `json:"likely_valid"`
	Verdict        string  `json:"verdict"`
}

// ExtractStreamFeatures encodes a raw UART/bus byte capture into the canonical [2, 64]
// BusStreamNet-1D tensor (Domain 24) with zero heap allocations.
func ExtractStreamFeatures(data []byte, framingErrs int, out *[StreamChannels * StreamSeqLen]float32) {
	if out == nil {
		return
	}
	clear(out[:])
	n := len(data)
	if n == 0 {
		if framingErrs > 0 {
			out[StreamSeqLen+15] = clamp01(float32(framingErrs))
		}
		return
	}

	var hist64 [64]uint32
	var seen [256]bool
	stats := scanStreamBytes(data, &hist64, &seen)
	invN := float32(1.0) / float32(n)
	for i := range 64 {
		out[i] = float32(hist64[i]) * invN
	}
	fillStreamScalarStats(data, framingErrs, stats, invN, out[StreamSeqLen:])
	for i := range min(n, 48) {
		out[StreamSeqLen+16+i] = float32(data[i]) / 255.0
	}
}

func fillStreamScalarStats(data []byte, framingErrs int, st byteStreamStats, invN float32, ch1 []float32) {
	ch1[0] = ShannonEntropy(data) / 8.0
	ch1[1] = float32(st.printable) * invN
	ch1[2] = float32(st.newlines) * invN
	ch1[3] = float32(st.zeros) * invN
	ch1[4] = float32(st.ffs) * invN
	ch1[5] = float32(st.highBit) * invN
	ch1[6] = float32(st.digits) * invN
	ch1[7] = float32(st.alphas) * invN
	ch1[8] = float32(st.puncts) * invN
	ch1[9] = float32(st.unique) / 256.0
	if len(data) > 1 {
		ch1[10] = clamp01(float32(st.absDiffSum) / (float32(len(data)-1) * 128.0))
	}
	ch1[11] = boolF32(hasNMEAMarker(data))
	ch1[12] = boolF32(hasATMarker(data))
	ch1[13] = boolF32(hasJSONCSVMarker(data))
	ch1[14] = boolF32(hasBootMarker(data))
	ch1[15] = clamp01(float32(max(framingErrs, 0)) * invN)
}

type byteStreamStats struct {
	printable, newlines, zeros, ffs, highBit int
	digits, alphas, puncts, unique           int
	absDiffSum                               int
}

func scanStreamBytes(data []byte, hist64 *[64]uint32, seen *[256]bool) byteStreamStats {
	var st byteStreamStats
	for i, b := range data {
		hist64[b>>2]++
		if !seen[b] {
			seen[b] = true
			st.unique++
		}
		if b >= 0x20 && b <= 0x7E {
			st.printable++
		}
		if b == '\n' || b == '\r' {
			st.newlines++
		}
		if b == 0x00 {
			st.zeros++
		} else if b == 0xFF {
			st.ffs++
		}
		if b >= 0x80 {
			st.highBit++
		}
		if b >= '0' && b <= '9' {
			st.digits++
		} else if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') {
			st.alphas++
		} else if isASCIIPunct(b) {
			st.puncts++
		}
		if i > 0 {
			d := int(b) - int(data[i-1])
			if d < 0 {
				d = -d
			}
			st.absDiffSum += d
		}
	}
	return st
}

func hasNMEAMarker(data []byte) bool {
	return bytes.IndexByte(data, '$') >= 0 || bytes.IndexByte(data, '*') >= 0
}

func hasATMarker(data []byte) bool {
	return bytesContainsASCII(data, "AT") ||
		bytesContainsASCII(data, "OK\r") ||
		bytesContainsASCII(data, "OK\n") ||
		bytesContainsASCII(data, "+C") ||
		bytesContainsASCII(data, "ERROR")
}

func hasJSONCSVMarker(data []byte) bool {
	if bytes.IndexByte(data, '{') >= 0 || bytes.IndexByte(data, '}') >= 0 {
		return true
	}
	return bytes.IndexByte(data, ',') >= 0 && bytes.IndexByte(data, '\n') >= 0 && bytes.IndexByte(data, '$') < 0
}

func hasBootMarker(data []byte) bool {
	return bytesContainsASCII(data, "U-Boot") ||
		bytesContainsASCII(data, "Linux") ||
		bytesContainsASCII(data, "ets ") ||
		bytesContainsASCII(data, "rst:") ||
		bytesContainsASCII(data, "boot:") ||
		bytesContainsASCII(data, "ESP") ||
		bytesContainsASCII(data, "[    ") ||
		bytesContainsASCII(data, "login:") ||
		bytesContainsASCII(data, "# ")
}

// bytesContainsASCII performs a zero-allocation substring search for an ASCII string in data.
func bytesContainsASCII(data []byte, sub string) bool {
	m := len(sub)
	if m == 0 || m > len(data) {
		return false
	}
	first := sub[0]
	limit := len(data) - m
	for i := 0; i <= limit; i++ {
		if data[i] != first {
			continue
		}
		matched := true
		for j := 1; j < m; j++ {
			if data[i+j] != sub[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// ScoreBaudCandidate rates how closely data resembles clean serial output at the current baud rate (0 allocs).
func ScoreBaudCandidate(data []byte) BaudQuality {
	if len(data) == 0 {
		return BaudQuality{Verdict: "No data"}
	}
	var printCnt, highCnt, lines, ctrlBad int
	for _, b := range data {
		if isPrintableASCII(b) {
			printCnt++
		} else if b < 0x20 && b != 0x00 {
			ctrlBad++
		}
		if b >= 0x80 {
			highCnt++
		}
		if b == '\n' {
			lines++
		}
	}
	inv := float32(1.0) / float32(len(data))
	printRatio, highRatio, badCtrlRatio := float32(printCnt)*inv, float32(highCnt)*inv, float32(ctrlBad)*inv
	ent := ShannonEntropy(data)
	score := computeBaudScore(printRatio, highRatio, badCtrlRatio, lines, ent)
	valid := score >= 65.0 && printRatio >= 0.78 && highRatio <= 0.12
	return BaudQuality{
		Score: score, PrintableRatio: printRatio, HighBitRatio: highRatio,
		LineCount: lines, Entropy: ent, LikelyValid: valid,
		Verdict: baudVerdict(valid, highRatio, ent),
	}
}

func computeBaudScore(printRatio, highRatio, badCtrlRatio float32, lines int, ent float32) float32 {
	score := printRatio*72.0 - highRatio*45.0 - badCtrlRatio*25.0
	if lines > 0 {
		score += min(float32(lines)*4.0, 14.0)
	}
	if ent >= 2.0 && ent <= 6.2 {
		score += 14.0
	} else if ent > 7.2 {
		score -= 15.0
	}
	return clampRange(score, 0, 100)
}

func baudVerdict(valid bool, highRatio, ent float32) string {
	switch {
	case valid:
		return "Clean ASCII stream (likely correct baud)"
	case highRatio > 0.35:
		return "High-bit garbage (likely wrong baud or inverted)"
	case ent > 7.0:
		return "Binary / high-entropy stream"
	default:
		return "Uncertain / noisy framing"
	}
}

// EstimateBaudFromEdges snaps the minimum valid pulse width in edges to the nearest standard baud rate (0 allocs).
func EstimateBaudFromEdges(edges []LogicEdgeSample) int {
	if len(edges) < 2 {
		return 0
	}
	var minDt int64 = math.MaxInt64
	for i := 1; i < len(edges); i++ {
		if edges[i].Channel != edges[0].Channel {
			continue
		}
		dt := edges[i].TimestampNs - edges[i-1].TimestampNs
		if dt >= 800 && dt < minDt { // ignore sub-800ns EMI spikes (above 921600 baud bit time 1085ns)
			minDt = dt
		}
	}
	if minDt == math.MaxInt64 {
		return 0
	}
	estBaud := 1e9 / float64(minDt)
	bestBaud := StandardBaudRates[0]
	bestErr := math.MaxFloat64
	for _, b := range StandardBaudRates {
		relErr := math.Abs(estBaud-float64(b)) / float64(b)
		if relErr < bestErr {
			bestErr = relErr
			bestBaud = b
		}
	}
	return bestBaud
}

var streamKeywordTags = [...]struct {
	needle string
	tag    string
}{
	{"U-Boot", "UBOOT"},
	{"root@", "SHELL"},
	{"login:", "LOGIN"},
	{"rst:0x", "ESP_BOOT"},
	{"$GPGGA", "NMEA_GPS"},
	{"$GPRMC", "NMEA_GPS"},
	{"$GNGGA", "NMEA_GPS"},
	{"ERROR", "ERROR"},
	{"FAIL", "FAIL"},
	{"PASS", "PASS"},
}

// DetectStreamKeywords flags high-value embedded boot/diagnostic keywords in a UART line (0 allocs).
func DetectStreamKeywords(line string) (string, bool) {
	for _, kw := range streamKeywordTags {
		if strings.Contains(line, kw.needle) {
			return kw.tag, true
		}
	}
	return "", false
}

func isPrintableASCII(b byte) bool {
	return (b >= 0x20 && b <= 0x7E) || b == '\r' || b == '\n' || b == '\t'
}

func isASCIIPunct(b byte) bool {
	return (b >= 0x21 && b <= 0x2F) ||
		(b >= 0x3A && b <= 0x40) ||
		(b >= 0x5B && b <= 0x60) ||
		(b >= 0x7B && b <= 0x7E)
}

func clamp01(v float32) float32 {
	return clampRange(v, 0, 1)
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func boolF32(b bool) float32 {
	if b {
		return 1.0
	}
	return 0.0
}
