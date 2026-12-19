package busdrv

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// ReadGPIOPins returns all 28 BCM2837 pin states with Protected flags accurately set.
func (s *SimTransport) ReadGPIOPins() ([]GPIOPinState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pins := make([]GPIOPinState, NumBCMUserBankLines)
	for line := range NumBCMUserBankLines {
		safe := IsSafeUserGPIO(line)
		consumer := ""
		if !safe {
			consumer = simProtectedConsumer(line)
		} else if s.gpio.isOut[line] {
			consumer = "bus-studio-out"
		}
		pins[line] = GPIOPinState{
			Chip:      "gpiochip0",
			Line:      line,
			Name:      GPIOPinName(line),
			Value:     s.gpio.outVal[line],
			IsOutput:  s.gpio.isOut[line],
			Consumer:  consumer,
			Protected: !safe,
		}
	}
	return pins, nil
}

// SetGPIOPin enforces the Protected Pin Safety Invariant and updates simulated user GPIO state.
func (s *SimTransport) SetGPIOPin(line int, high bool) error {
	if err := ValidateWritableGPIO(line); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gpio.isOut[line] = true
	if high {
		s.gpio.outVal[line] = 1
	} else {
		s.gpio.outVal[line] = 0
	}
	return nil
}

// CaptureLogicEdges synthesizes deterministic nanosecond logic analyzer edge traces.
func (s *SimTransport) CaptureLogicEdges(lines []int, duration time.Duration, maxEdges int) ([]LogicEdge, error) {
	if len(lines) == 0 || len(lines) > maxLogicCaptureLines {
		return nil, fmt.Errorf("busdrv: logic capture requires 1..%d lines", maxLogicCaptureLines)
	}
	for _, line := range lines {
		if line < 0 || line >= NumBCMUserBankLines {
			return nil, fmt.Errorf("%w: GPIO%d", ErrProtectedPin, line)
		}
	}
	if duration <= 0 {
		duration = 100 * time.Millisecond
	}
	if maxEdges <= 0 {
		maxEdges = 4096
	}
	s.mu.Lock()
	sc := s.scene
	s.tick++
	tick := s.tick
	s.mu.Unlock()

	edges := simLogicEdgesForScene(sc, lines, duration, maxEdges, tick)
	slices.SortFunc(edges, func(a, b LogicEdge) int {
		if c := cmp.Compare(a.TimestampNs, b.TimestampNs); c != 0 {
			return c
		}
		return cmp.Compare(a.Channel, b.Channel)
	})
	if len(edges) > maxEdges {
		edges = edges[:maxEdges]
	}
	return edges, nil
}

// SetPWM updates simulated PWM channel ch (0..3).
func (s *SimTransport) SetPWM(ch int, enabled bool, freqHz int, dutyPct float32) error {
	if ch < 0 || ch >= NumPWMChannels {
		return fmt.Errorf("%w: %d", ErrInvalidPWMChannel, ch)
	}
	if freqHz <= 0 {
		freqHz = 1000
	}
	freqHz = min(max(freqHz, pwmMinFreqHz), pwmMaxFreqHz)
	dutyPct = min(max(dutyPct, 0), 100)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pwm[ch] = PWMState{Channel: ch, Enabled: enabled, FreqHz: freqHz, DutyPct: dutyPct}
	return nil
}

// GetPWM returns simulated PWM channel state.
func (s *SimTransport) GetPWM(ch int) PWMState {
	if ch < 0 || ch >= NumPWMChannels {
		return PWMState{Channel: ch}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pwm[ch]
}

// ReadPower returns realistic BQ27220 + thermal + M5IOE1 ADC telemetry for the active scene.
func (s *SimTransport) ReadPower() (PowerSample, error) {
	s.mu.Lock()
	sc := s.scene
	s.tick++
	tick := s.tick
	rails := s.rails
	s.mu.Unlock()
	return simPowerForScene(sc, tick, rails), nil
}

// ReadRails returns the current simulated Grove/EXT power rail states.
func (s *SimTransport) ReadRails() RailState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rails
}

// SetRail toggles a simulated Grove/EXT power rail.
func (s *SimTransport) SetRail(name string, on bool) error {
	canon, _, err := ResolveRailName(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch canon {
	case RailGrove5V:
		s.rails.Grove5V = on
	case RailGroveFunc:
		s.rails.GroveFunc = on
	case RailExt5V:
		s.rails.Ext5V = on
	case RailExtUSBFunc:
		s.rails.ExtUSBFunc = on
	}
	return nil
}

// SafeShutdown disables all simulated PWM channels, resets user GPIO outputs,
// closes UART, and powers off 5V output rails.
func (s *SimTransport) SafeShutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range NumPWMChannels {
		s.pwm[ch].Enabled = false
		s.pwm[ch].DutyPct = 0
	}
	clear(s.gpio.outVal[:])
	clear(s.gpio.isOut[:])
	s.uart.open = false
	s.uart.echoBuf = nil
	s.rails.Grove5V = false
	s.rails.Ext5V = false
	return nil
}
