package busengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busstore"
)

type pwmPresetSpec struct {
	enabled bool
	freqHz  int
	dutyPct float32
}

var pwmPresets = map[string]pwmPresetSpec{
	"servo_min": {enabled: true, freqHz: 50, dutyPct: 5.0},
	"servo_mid": {enabled: true, freqHz: 50, dutyPct: 7.5},
	"servo_max": {enabled: true, freqHz: 50, dutyPct: 10.0},
	"led_50":    {enabled: true, freqHz: 1000, dutyPct: 50.0},
	"fan_25k":   {enabled: true, freqHz: 25000, dutyPct: 50.0},
	"tone_440":  {enabled: true, freqHz: 440, dutyPct: 50.0},
	"off":       {enabled: false, freqHz: 1000, dutyPct: 0.0},
}

// RefreshGPIO reads all 28 BCM2837 GPIO pin states into the snapshot.
func (e *Engine) RefreshGPIO() (GPIOSnapshot, error) {
	if e.deps.tr == nil {
		return GPIOSnapshot{}, errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	pins, err := e.deps.tr.ReadGPIOPins()
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.io.gpio.LastErr = err.Error()
		return cloneGPIOSnapshot(e.io.gpio), err
	}
	e.io.gpio.Pins = pins
	e.io.gpio.LastErr = ""
	return cloneGPIOSnapshot(e.io.gpio), nil
}

// SelectGPIOLine sets the currently highlighted GPIO line index.
func (e *Engine) SelectGPIOLine(line int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if line >= 0 && line < busdrv.NumBCMUserBankLines {
		e.io.gpio.SelectedLine = line
	}
}

// SetGPIOPin enforces the ProtectedPinGuard invariant before driving any BCM2837 user GPIO line.
func (e *Engine) SetGPIOPin(line int, high bool) error {
	if err := busdrv.ValidateWritableGPIO(line); err != nil {
		e.mu.Lock()
		e.io.gpio.LastErr = err.Error()
		e.mu.Unlock()
		return err
	}
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	err := e.deps.tr.SetGPIOPin(line, high)
	var pins []busdrv.GPIOPinState
	if err == nil {
		pins, _ = e.deps.tr.ReadGPIOPins()
	}
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.io.gpio.LastErr = err.Error()
		return err
	}
	e.io.gpio.Pins = pins
	e.io.gpio.LastErr = ""
	return nil
}

// SetPWM configures hardware PWM channel ch (0..3) and updates the snapshot.
func (e *Engine) SetPWM(ch int, enabled bool, freqHz int, dutyPct float32) error {
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	err := e.deps.tr.SetPWM(ch, enabled, freqHz, dutyPct)
	var st busdrv.PWMState
	if err == nil {
		st = e.deps.tr.GetPWM(ch)
	}
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.io.pwm.LastErr = err.Error()
		return err
	}
	e.io.pwm.Channels[ch] = st
	e.io.pwm.ActiveCh = ch
	e.io.pwm.PresetName = ""
	e.io.pwm.LastErr = ""
	return nil
}

// ApplyPWMPreset configures channel ch using a named bench preset
// (servo_min, servo_mid, servo_max, led_50, fan_25k, tone_440, off).
func (e *Engine) ApplyPWMPreset(ch int, preset string) error {
	key := strings.ToLower(strings.TrimSpace(preset))
	spec, ok := pwmPresets[key]
	if !ok {
		return fmt.Errorf("busengine: unknown PWM preset %q", preset)
	}
	if err := e.SetPWM(ch, spec.enabled, spec.freqHz, spec.dutyPct); err != nil {
		return err
	}
	e.mu.Lock()
	e.io.pwm.PresetName = key
	e.mu.Unlock()
	return nil
}

// SetRail toggles one of CardputerZero's 4 controllable Grove/EXT power rails and emits EventRailChanged.
func (e *Engine) SetRail(name string, on bool) error {
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	canon, _, err := busdrv.ResolveRailName(name)
	if err != nil {
		return err
	}

	e.hwMu.Lock()
	err = e.deps.tr.SetRail(canon, on)
	rails := e.deps.tr.ReadRails()
	e.hwMu.Unlock()
	if err != nil {
		return err
	}

	e.mu.Lock()
	e.io.rails = rails
	e.mu.Unlock()

	stateLabel := "OFF"
	if on {
		stateLabel = "ON"
	}
	e.deps.events.Emit(BusEvent{
		Kind:     EventRailChanged,
		Severity: SevInfo,
		Detail:   fmt.Sprintf("Rail %s set %s", canon, stateLabel),
	})
	return nil
}

// TriggerBlackBoxDump immediately persists the current power, I2C, logic, and UART buffers
// as a sandboxed bb_<timestamp>.busjson capture and emits EventBlackBoxSaved.
func (e *Engine) TriggerBlackBoxDump(reason string) (string, error) {
	if e.deps.store == nil {
		return "", errors.New("busengine: store not configured")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "manual_dump"
	}
	now := time.Now().UTC()
	name := fmt.Sprintf("%s%s.busjson", busstore.BlackBoxPrefix, now.Format("20060102_150405"))

	e.mu.Lock()
	rec := busstore.CaptureRecord{
		Name:         name,
		Kind:         "blackbox",
		CreatedAt:    now.Format(time.RFC3339),
		Summary:      fmt.Sprintf("Black-Box dump: %s", reason),
		I2CEntries:   slices.Clone(e.i2c.lastRaw),
		Edges:        slices.Clone(e.logic.lastEdges),
		PowerSamples: slices.Clone(e.power.bbRawRing),
		UARTText:     sanitizeDisplayText(e.uart.snap.RawTail),
	}
	if e.deps.tr != nil {
		rec.Scene = e.deps.tr.SceneName()
	}
	e.mu.Unlock()

	saved, err := e.deps.store.SaveCapture(rec)
	if err != nil {
		return "", err
	}

	e.mu.Lock()
	e.power.bbSnap.LastSavedFile = saved.Name
	e.power.bbSnap.Reason = reason
	e.mu.Unlock()

	e.deps.events.Emit(BusEvent{
		Kind:       EventBlackBoxSaved,
		Severity:   SevInfo,
		Detail:     fmt.Sprintf("Saved Black-Box %s (%s)", saved.Name, reason),
		PowerFault: reason,
	})
	return saved.Name, nil
}
