package esp32

import (
	"fmt"
	"strings"
	"time"
)

// ResetMode selects the DTR/RTS pulse sequence used to enter ROM bootloader or normal run mode.
type ResetMode int

const (
	ResetAuto ResetMode = iota
	ResetS3NativeUSB
	ResetClassicUART
	ResetNormal
)

var resetModeNames = [...]string{
	ResetAuto:        "auto",
	ResetS3NativeUSB: "s3_usb_jtag",
	ResetClassicUART: "classic_uart",
	ResetNormal:      "normal",
}

// String returns the canonical slug for ResetMode.
func (m ResetMode) String() string {
	if m < 0 || int(m) >= len(resetModeNames) {
		return "auto"
	}
	return resetModeNames[m]
}

// ParseResetMode parses a case-insensitive ResetMode name.
func ParseResetMode(s string) (ResetMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "auto", "":
		return ResetAuto, true
	case "s3", "s3_usb_jtag", "usb_jtag", "native_usb":
		return ResetS3NativeUSB, true
	case "classic", "classic_uart", "uart", "cp2102", "ch340":
		return ResetClassicUART, true
	case "normal", "run", "hard":
		return ResetNormal, true
	default:
		return ResetAuto, false
	}
}

// ResolveResetMode maps ResetAuto to ResetS3NativeUSB or ResetClassicUART based on USB VID/PID.
func ResolveResetMode(mode ResetMode, isS3Native bool) ResetMode {
	if mode != ResetAuto {
		return mode
	}
	if isS3Native {
		return ResetS3NativeUSB
	}
	return ResetClassicUART
}

// EnterBootloader drives the exact Espressif DTR/RTS sequence to place an ESP32/ESP32-S3 into ROM download mode.
// Pass stepDelay == 0 for the default 50 ms step delay, or stepDelay < 0 to skip sleeping in tests.
func EnterBootloader(link SerialLink, mode ResetMode, stepDelay time.Duration) error {
	if link == nil {
		return ErrNilLink
	}
	delay := normalizeStepDelay(stepDelay)
	switch mode {
	case ResetAuto, ResetS3NativeUSB:
		return enterS3NativeUSBBootloader(link, delay)
	case ResetClassicUART:
		return enterClassicUARTBootloader(link, delay)
	case ResetNormal:
		return HardReset(link, stepDelay)
	default:
		return fmt.Errorf("esp32: unknown reset mode %d", mode)
	}
}

// HardReset pulses EN (RTS) low then high with DTR deasserted to boot user flash firmware normally.
func HardReset(link SerialLink, stepDelay time.Duration) error {
	if link == nil {
		return ErrNilLink
	}
	delay := normalizeStepDelay(stepDelay)
	steps := [...]struct{ dtr, rts bool }{
		{false, true},  // EN low (reset asserted)
		{false, false}, // EN high (normal SPI flash boot)
	}
	return runModemSteps(link, steps[:], delay)
}

func enterS3NativeUSBBootloader(link SerialLink, delay time.Duration) error {
	// Espressif USB-Serial/JTAG (303a:1001): Idle -> Latch IO0 -> Reset -> Release.
	steps := [...]struct{ dtr, rts bool }{
		{false, false},
		{true, false},
		{false, true},
		{false, false},
	}
	return runModemSteps(link, steps[:], delay)
}

func enterClassicUARTBootloader(link SerialLink, delay time.Duration) error {
	// Classic CP2102/CH340 dual-transistor auto-reset: EN=0 -> IO0=0 -> Release.
	steps := [...]struct{ dtr, rts bool }{
		{false, true},
		{true, false},
		{false, false},
	}
	return runModemSteps(link, steps[:], delay)
}

func runModemSteps(link SerialLink, steps []struct{ dtr, rts bool }, delay time.Duration) error {
	for i, st := range steps {
		if err := link.SetUARTModemLines(st.dtr, st.rts); err != nil {
			return fmt.Errorf("esp32: reset step %d (dtr=%v rts=%v): %w", i, st.dtr, st.rts, err)
		}
		if delay > 0 && i < len(steps)-1 {
			time.Sleep(delay)
		}
	}
	return nil
}

func normalizeStepDelay(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d == 0 {
		return 50 * time.Millisecond
	}
	return d
}
