package busdrv

import "time"

func simLogicEdgesForScene(sc SimScene, lines []int, duration time.Duration, maxEdges int, tick uint64) []LogicEdge {
	durNs := duration.Nanoseconds()
	edges := make([]LogicEdge, 0, min(maxEdges, 512))
	for chIdx, line := range lines {
		ch := uint8(chIdx)
		switch sc {
		case SceneLogicServoPWM:
			edges = appendServoSceneChannel(edges, ch, line, durNs)
		case SceneLogicFloating:
			edges = appendFloatingSceneChannel(edges, ch, line, durNs, tick)
		default:
			edges = append(edges, LogicEdge{TimestampNs: 0, Channel: ch, Level: 0})
		}
	}
	return edges
}

func appendServoSceneChannel(dst []LogicEdge, ch uint8, line int, durNs int64) []LogicEdge {
	switch line {
	case 16: // 50 Hz (20 ms period), 1.50 ms high RC Servo PWM
		const period = int64(20_000_000)
		const high = int64(1_500_000)
		for t := int64(0); t < durNs; t += period {
			dst = append(dst, LogicEdge{TimestampNs: t, Channel: ch, Level: 1})
			if t+high < durNs {
				dst = append(dst, LogicEdge{TimestampNs: t + high, Channel: ch, Level: 0})
			}
		}
	case 5: // 115200 bps 8N1 UART burst ("OK\r\n")
		dst = appendUARTBitEdges(dst, ch, 500_000, 8_680, []byte("OK\r\n"), durNs)
	case 22, 26: // 1 kHz (1 ms period) LED PWM at 35% duty
		const period = int64(1_000_000)
		const high = int64(350_000)
		for t := int64(0); t < durNs; t += period {
			dst = append(dst, LogicEdge{TimestampNs: t, Channel: ch, Level: 1})
			if t+high < durNs {
				dst = append(dst, LogicEdge{TimestampNs: t + high, Channel: ch, Level: 0})
			}
		}
	case 23: // Mechanical button press with 200..900 us contact bounce bursts
		bounceTimes := [...]int64{
			2_000_000, 2_250_000, 2_480_000, 2_900_000, 3_150_000, 3_800_000,
			4_100_000, 35_000_000, 35_320_000, 35_710_000, 36_200_000,
		}
		lvl := uint8(1)
		for _, ts := range bounceTimes {
			if ts < durNs {
				dst = append(dst, LogicEdge{TimestampNs: ts, Channel: ch, Level: lvl})
				lvl ^= 1
			}
		}
	}
	return dst
}

func appendUARTBitEdges(dst []LogicEdge, ch uint8, startNs, bitNs int64, payload []byte, durNs int64) []LogicEdge {
	t := startNs
	cur := uint8(1) // UART idle high
	dst = append(dst, LogicEdge{TimestampNs: 0, Channel: ch, Level: 1})
	for _, b := range payload {
		bits := [10]uint8{
			0, b & 1, (b >> 1) & 1, (b >> 2) & 1, (b >> 3) & 1,
			(b >> 4) & 1, (b >> 5) & 1, (b >> 6) & 1, (b >> 7) & 1, 1,
		}
		for _, bit := range bits {
			if t >= durNs {
				return dst
			}
			if bit != cur {
				dst = append(dst, LogicEdge{TimestampNs: t, Channel: ch, Level: bit})
				cur = bit
			}
			t += bitNs
		}
		t += bitNs * 2
	}
	return dst
}

func appendFloatingSceneChannel(dst []LogicEdge, ch uint8, line int, durNs int64, tick uint64) []LogicEdge {
	switch line {
	case 16: // 50 Hz floating mains hum (20 ms period, slight jitter)
		const period = int64(20_000_000)
		for i, t := int64(0), int64(0); t < durNs; i, t = i+1, t+period {
			jitter := int64(((uint64(i) + tick) % 5)) * 120_000
			dst = append(dst, LogicEdge{TimestampNs: t + jitter, Channel: ch, Level: 1})
			if fall := t + 10_000_000 + jitter/2; fall < durNs {
				dst = append(dst, LogicEdge{TimestampNs: fall, Channel: ch, Level: 0})
			}
		}
	case 22: // Sharp 15..60 us EMI glitch bursts
		for t := int64(1_200_000); t < durNs; t += 4_500_000 {
			width := int64(20_000 + ((t/1000)%40)*1000)
			dst = append(dst, LogicEdge{TimestampNs: t, Channel: ch, Level: 1})
			if t+width < durNs {
				dst = append(dst, LogicEdge{TimestampNs: t + width, Channel: ch, Level: 0})
			}
		}
	}
	return dst
}

func simProtectedConsumer(line int) string {
	switch line {
	case 2, 3:
		return "i2c-bcm2835"
	case 7, 9, 10, 11:
		return "spi-bcm2835"
	case 8, 24, 25:
		return "fb_st7789"
	case 12, 13:
		return "gpio-ir"
	case 14, 15:
		return "serial0"
	case 18, 19, 20, 21:
		return "es8390-i2s"
	default:
		return "kernel-sys"
	}
}
