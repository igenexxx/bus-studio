package busdsp

import "math"

// PWMServoDecode holds decoded RC servo / PWM timing parameters.
type PWMServoDecode struct {
	PeriodUs float64 `json:"period_us"`
	PulseUs  float64 `json:"pulse_us"`
	FreqHz   float64 `json:"freq_hz"`
	DutyPct  float32 `json:"duty_pct"`
	AngleDeg float32 `json:"angle_deg"`
	Valid    bool    `json:"valid"`
}

// UARTFrame represents one decoded 8N1 asynchronous serial byte from logic edges.
type UARTFrame struct {
	TimestampNs int64 `json:"timestamp_ns"`
	Data        byte  `json:"data"`
	FramingErr  bool  `json:"framing_err"`
}

// I2CEventKind classifies decoded I2C bus transitions.
type I2CEventKind uint8

const (
	I2CStart I2CEventKind = iota + 1
	I2CStop
	I2CByte
)

// I2CFrame represents one decoded START, STOP, or 8-bit+ACK byte on an I2C bus.
type I2CFrame struct {
	TimestampNs int64        `json:"timestamp_ns"`
	Kind        I2CEventKind `json:"kind"`
	Data        byte         `json:"data"`
	Ack         bool         `json:"ack"`
}

// OneWireResult summarizes a decoded Dallas/Maxim 1-Wire reset/presence pulse and byte payload.
type OneWireResult struct {
	ResetDetected    bool    `json:"reset_detected"`
	PresenceDetected bool    `json:"presence_detected"`
	ResetUs          float64 `json:"reset_us"`
	PresenceUs       float64 `json:"presence_us"`
	BytesRead        int     `json:"bytes_read"`
}

// DecodePWMServo extracts period, high-pulse width, duty cycle, and mapped 0–180 deg servo angle (0 allocs).
func DecodePWMServo(edges []EdgeEvent, ch uint8) PWMServoDecode {
	var haveRise, inHigh bool
	var riseTs, highStartNs int64
	var periodSum, highSum float64
	var periodCnt, highCnt int

	for _, e := range edges {
		if e.Channel != ch {
			continue
		}
		if e.Level&1 == 1 {
			if haveRise && e.TimestampNs > riseTs {
				periodSum += float64(e.TimestampNs-riseTs) / 1000.0
				periodCnt++
			}
			riseTs, highStartNs, haveRise, inHigh = e.TimestampNs, e.TimestampNs, true, true
		} else if inHigh && e.TimestampNs > highStartNs {
			highSum += float64(e.TimestampNs-highStartNs) / 1000.0
			highCnt++
			inHigh = false
		}
	}
	if periodCnt == 0 || highCnt == 0 {
		return PWMServoDecode{}
	}
	periodUs, pulseUs := periodSum/float64(periodCnt), highSum/float64(highCnt)
	if periodUs <= 0 {
		return PWMServoDecode{}
	}
	return PWMServoDecode{
		PeriodUs: periodUs,
		PulseUs:  pulseUs,
		FreqHz:   1e6 / periodUs,
		DutyPct:  clampRange(float32(pulseUs/periodUs*100.0), 0, 100),
		AngleDeg: clampRange(float32((pulseUs-1000.0)/1000.0*180.0), 0, 180),
		Valid:    true,
	}
}

// DecodeUARTFrames decodes 8N1 LSB-first UART bytes from channel ch into caller-owned dst (0 allocs).
func DecodeUARTFrames(edges []EdgeEvent, ch uint8, baud int, dst []UARTFrame) int {
	if baud <= 0 || len(dst) == 0 || len(edges) < 2 {
		return 0
	}
	bitNs := int64(math.Round(1e9 / float64(baud)))
	if bitNs <= 0 {
		return 0
	}

	written := 0
	prevLevel := uint8(1)
	var nextAllowedTs int64 = math.MinInt64

	for i, e := range edges {
		if e.Channel != ch {
			continue
		}
		lvl := e.Level & 1
		if prevLevel == 1 && lvl == 0 && e.TimestampNs >= nextAllowedTs {
			startTs := e.TimestampNs
			var val byte
			for bit := range 8 {
				sampleTs := startTs + bitNs + int64(bit)*bitNs + bitNs/2
				if sampleChannelLevel(edges, ch, i, sampleTs) == 1 {
					val |= 1 << uint(bit)
				}
			}
			stopTs := startTs + 9*bitNs + bitNs/2
			stopLvl := sampleChannelLevel(edges, ch, i, stopTs)
			dst[written] = UARTFrame{
				TimestampNs: startTs,
				Data:        val,
				FramingErr:  stopLvl == 0,
			}
			written++
			if written >= len(dst) {
				break
			}
			nextAllowedTs = startTs + 9*bitNs + bitNs/4
		}
		prevLevel = lvl
	}
	return written
}

func sampleChannelLevel(edges []EdgeEvent, ch uint8, startIdx int, sampleTs int64) uint8 {
	lvl := edges[startIdx].Level & 1
	for j := startIdx + 1; j < len(edges); j++ {
		if edges[j].TimestampNs > sampleTs {
			break
		}
		if edges[j].Channel == ch {
			lvl = edges[j].Level & 1
		}
	}
	return lvl
}

type i2cDecodeState struct {
	sda, scl uint8
	inFrame  bool
	curByte  byte
	bitPos   int
	written  int
}

func (st *i2cDecodeState) emit(dst []I2CFrame, f I2CFrame) bool {
	if st.written >= len(dst) {
		return false
	}
	dst[st.written] = f
	st.written++
	return st.written < len(dst)
}

func (st *i2cDecodeState) stepSDA(dst []I2CFrame, ts int64, lvl uint8) bool {
	prev := st.sda
	st.sda = lvl
	if st.scl == 1 && prev == 1 && lvl == 0 {
		st.inFrame, st.curByte, st.bitPos = true, 0, 0
		return st.emit(dst, I2CFrame{TimestampNs: ts, Kind: I2CStart})
	}
	if st.scl == 1 && prev == 0 && lvl == 1 {
		st.inFrame, st.bitPos = false, 0
		return st.emit(dst, I2CFrame{TimestampNs: ts, Kind: I2CStop})
	}
	return true
}

func (st *i2cDecodeState) stepSCL(dst []I2CFrame, ts int64, lvl uint8) bool {
	prev := st.scl
	st.scl = lvl
	if !st.inFrame || prev != 0 || lvl != 1 {
		return true
	}
	if st.bitPos < 8 {
		st.curByte = (st.curByte << 1) | st.sda
		st.bitPos++
		return true
	}
	ok := st.emit(dst, I2CFrame{TimestampNs: ts, Kind: I2CByte, Data: st.curByte, Ack: st.sda == 0})
	st.curByte, st.bitPos = 0, 0
	return ok
}

// DecodeI2CBytes decodes START, STOP, and 8-bit+ACK bytes from SDA and SCL channels into dst (0 allocs).
func DecodeI2CBytes(edges []EdgeEvent, sdaCh, sclCh uint8, dst []I2CFrame) int {
	if len(dst) == 0 || len(edges) == 0 {
		return 0
	}
	st := i2cDecodeState{sda: 1, scl: 1}
	for _, e := range edges {
		lvl := e.Level & 1
		if e.Channel == sdaCh && !st.stepSDA(dst, e.TimestampNs, lvl) {
			return st.written
		}
		if e.Channel == sclCh && !st.stepSCL(dst, e.TimestampNs, lvl) {
			return st.written
		}
	}
	return st.written
}

// DecodeOneWire detects a Dallas/Maxim 1-Wire reset (>400us low) + presence pulse (40–260us low)
// and decodes subsequent LSB-first bit slots into dst with zero heap allocations.
func DecodeOneWire(edges []EdgeEvent, ch uint8, dst []byte) OneWireResult {
	var res OneWireResult
	var inLow bool
	var lowStartNs int64
	var curByte byte
	var bitIdx uint

	for _, e := range edges {
		if e.Channel != ch {
			continue
		}
		if e.Level&1 == 0 {
			inLow, lowStartNs = true, e.TimestampNs
			continue
		}
		if !inLow {
			continue
		}
		inLow = false
		stepOneWireLow(&res, float64(e.TimestampNs-lowStartNs)/1000.0, &curByte, &bitIdx, dst)
	}
	return res
}

func stepOneWireLow(res *OneWireResult, lowUs float64, curByte *byte, bitIdx *uint, dst []byte) {
	if lowUs >= 400.0 {
		res.ResetDetected, res.ResetUs, res.PresenceDetected = true, lowUs, false
		*curByte, *bitIdx = 0, 0
		return
	}
	if !res.ResetDetected {
		return
	}
	if !res.PresenceDetected {
		if lowUs >= 40.0 && lowUs <= 260.0 {
			res.PresenceDetected, res.PresenceUs = true, lowUs
		}
		return
	}
	if lowUs > 0.5 && lowUs < 25.0 {
		*curByte |= 1 << *bitIdx
	}
	*bitIdx++
	if *bitIdx == 8 {
		if res.BytesRead < len(dst) {
			dst[res.BytesRead] = *curByte
			res.BytesRead++
		}
		*curByte, *bitIdx = 0, 0
	}
}
