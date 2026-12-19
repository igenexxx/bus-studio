package busdsp

import "math"

const (
	// SignalChannels is the 3-channel BusSignalNet-1D input channel count (Domain 23).
	SignalChannels = 3
	// SignalSeqLen is the 64-pulse sequence width per channel for BusSignalNet-1D.
	SignalSeqLen = 64

	// WaveLow, WaveHigh, and WaveEdge are quantized raster cell values for QuantizeWaveform.
	WaveLow  uint8 = 0
	WaveHigh uint8 = 1
	WaveEdge uint8 = 2
)

// EdgeEvent records one timestamped logic transition on a GPIO channel.
type EdgeEvent struct {
	TimestampNs int64 `json:"timestamp_ns"`
	Channel     uint8 `json:"channel"`
	Level       uint8 `json:"level"`
}

// ChannelMetrics summarizes single-channel timing, duty cycle, and protocol heuristics.
type ChannelMetrics struct {
	EdgeCount    int     `json:"edge_count"`
	FreqHz       float64 `json:"freq_hz"`
	DutyPct      float32 `json:"duty_pct"`
	MinPulseUs   float64 `json:"min_pulse_us"`
	MaxPulseUs   float64 `json:"max_pulse_us"`
	MeanHighUs   float64 `json:"mean_high_us"`
	MeanLowUs    float64 `json:"mean_low_us"`
	ProtocolHint string  `json:"protocol_hint"`
}

// ExtractSignalTensor encodes up to 64 consecutive pulses on channel ch into the canonical
// [3, 64] BusSignalNet-1D tensor (Domain 23) with zero heap allocations:
//   - ch0: clamp01(log1p(pulse_us) / 12.0)
//   - ch1: polarity (0.0 for low, 1.0 for high)
//   - ch2: clamp01(log1p(|ratio|) / 4.0) where ratio = pulse_us / max(prev_pulse_us, 1.0)
func ExtractSignalTensor(edges []EdgeEvent, ch uint8, out *[SignalChannels * SignalSeqLen]float32) {
	if out == nil {
		return
	}
	clear(out[:])

	var prevTs int64
	var prevLevel uint8
	var prevPulseUs float64
	hasPrevEdge, count := false, 0

	for _, e := range edges {
		if e.Channel != ch {
			continue
		}
		if !hasPrevEdge {
			prevTs, prevLevel, hasPrevEdge = e.TimestampNs, e.Level&1, true
			continue
		}
		dtNs, pol := e.TimestampNs-prevTs, prevLevel
		prevTs, prevLevel = e.TimestampNs, e.Level&1
		if dtNs <= 0 {
			continue
		}
		pulseUs := float64(dtNs) / 1000.0
		ratio := 1.0
		if count > 0 {
			ratio = pulseUs / max(prevPulseUs, 1.0)
		}
		prevPulseUs = pulseUs
		out[count] = clamp01(float32(math.Log1p(pulseUs) / 12.0))
		out[SignalSeqLen+count] = float32(pol)
		out[2*SignalSeqLen+count] = clamp01(float32(math.Log1p(math.Abs(ratio)) / 4.0))
		if count++; count >= SignalSeqLen {
			break
		}
	}
}

type timingAccum struct {
	edgeCnt, highCnt, lowCnt, risingCnt int
	firstTs, prevTs, firstRise, lastRise int64
	prevLevel                           uint8
	highSum, lowSum, minPulse, maxPulse float64
}

func (a *timingAccum) observe(ts int64, lvl uint8) {
	if a.edgeCnt == 0 {
		a.firstTs, a.prevTs, a.prevLevel, a.edgeCnt = ts, ts, lvl, 1
		if lvl == 1 {
			a.firstRise, a.lastRise, a.risingCnt = ts, ts, 1
		}
		return
	}
	if dtNs := ts - a.prevTs; dtNs > 0 {
		dtUs := float64(dtNs) / 1000.0
		a.minPulse = min(a.minPulse, dtUs)
		a.maxPulse = max(a.maxPulse, dtUs)
		if a.prevLevel == 1 {
			a.highSum += dtUs
			a.highCnt++
		} else {
			a.lowSum += dtUs
			a.lowCnt++
		}
	}
	if a.prevLevel == 0 && lvl == 1 {
		if a.risingCnt == 0 {
			a.firstRise = ts
		}
		a.lastRise = ts
		a.risingCnt++
	}
	a.prevTs, a.prevLevel = ts, lvl
	a.edgeCnt++
}

// AnalyzeChannelTiming computes frequency, duty cycle, pulse bounds, and a plain-English
// protocol hint for channel ch with zero heap allocations.
func AnalyzeChannelTiming(edges []EdgeEvent, ch uint8) ChannelMetrics {
	acc := timingAccum{minPulse: math.MaxFloat64}
	for _, e := range edges {
		if e.Channel == ch {
			acc.observe(e.TimestampNs, e.Level&1)
		}
	}
	m := ChannelMetrics{EdgeCount: acc.edgeCnt}
	if acc.edgeCnt < 2 || acc.maxPulse == 0 {
		m.ProtocolHint = "Idle / DC"
		return m
	}
	m.MinPulseUs, m.MaxPulseUs = acc.minPulse, acc.maxPulse
	if acc.highCnt > 0 {
		m.MeanHighUs = acc.highSum / float64(acc.highCnt)
	}
	if acc.lowCnt > 0 {
		m.MeanLowUs = acc.lowSum / float64(acc.lowCnt)
	}
	if totalActive := acc.highSum + acc.lowSum; totalActive > 0 {
		m.DutyPct = clampRange(float32(acc.highSum/totalActive*100.0), 0, 100)
	}
	if acc.risingCnt >= 2 && acc.lastRise > acc.firstRise {
		m.FreqHz = float64(acc.risingCnt-1) * 1e9 / float64(acc.lastRise-acc.firstRise)
	} else if acc.prevTs > acc.firstTs {
		m.FreqHz = float64(acc.edgeCnt-1) * 0.5e9 / float64(acc.prevTs-acc.firstTs)
	}
	m.ProtocolHint = classifyChannelHint(m)
	return m
}

func classifyChannelHint(m ChannelMetrics) string {
	if m.FreqHz >= 45 && m.FreqHz <= 55 && m.MeanHighUs >= 800 && m.MeanHighUs <= 2300 {
		return "RC Servo PWM (50 Hz)"
	}
	if m.MaxPulseUs >= 420 && m.MaxPulseUs <= 900 && m.MinPulseUs >= 2 && m.MinPulseUs <= 100 {
		return "1-Wire / Reset Pulse"
	}
	if m.MinPulseUs >= 0.8 && m.MinPulseUs <= 120 && m.MaxPulseUs > m.MinPulseUs*2.5 {
		if m.MinPulseUs >= 6 && m.MinPulseUs <= 115 {
			return "UART / Async Serial"
		}
		return "SPI / I2C / Fast Serial"
	}
	if m.FreqHz >= 10 && m.DutyPct >= 42 && m.DutyPct <= 58 && m.MaxPulseUs <= m.MinPulseUs*1.35 {
		return "Clock / Square Wave"
	}
	if m.FreqHz >= 100 && m.FreqHz <= 100000 {
		return "PWM Signal"
	}
	return "Digital Pulse Train"
}

// QuantizeWaveform rasterizes channel ch edges across [startNs, startNs+spanNs) into dst
// (0=low, 1=high, 2=edge transition) with zero heap allocations for 320x170 LCD rendering.
func QuantizeWaveform(edges []EdgeEvent, ch uint8, startNs, spanNs int64, dst []uint8) {
	w := len(dst)
	if w == 0 {
		return
	}
	clear(dst)
	if spanNs <= 0 || len(edges) == 0 {
		return
	}
	idx, curLevel := seekWaveformStart(edges, ch, startNs)
	endNs := startNs + spanNs
	for x := range w {
		binEnd := startNs + (int64(x+1)*spanNs)/int64(w)
		if x == w-1 {
			binEnd = endNs
		}
		sawEdge := false
		for ; idx < len(edges) && edges[idx].TimestampNs < binEnd; idx++ {
			if edges[idx].Channel == ch {
				curLevel, sawEdge = edges[idx].Level&1, true
			}
		}
		if sawEdge {
			dst[x] = WaveEdge
		} else {
			dst[x] = curLevel
		}
	}
}

func seekWaveformStart(edges []EdgeEvent, ch uint8, startNs int64) (int, uint8) {
	curLevel := WaveLow
	idx := 0
	for ; idx < len(edges); idx++ {
		if edges[idx].Channel == ch {
			if edges[idx].TimestampNs > startNs {
				break
			}
			curLevel = edges[idx].Level & 1
		}
	}
	return idx, curLevel
}
