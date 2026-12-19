package busdrv

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	pwmMinFreqHz = 1
	pwmMaxFreqHz = 1_000_000
	nsPerSecond  = int64(1_000_000_000)
)

// ReadPower collects BQ27220 battery gauge, CPU thermal zone, and M5IOE1 IIO ADC telemetry.
func (t *LinuxTransport) ReadPower() (PowerSample, error) {
	sample := PowerSample{
		Timestamp: time.Now().UTC(),
		Status:    "Unknown",
		Health:    "Unknown",
	}
	psyDir := filepath.Join(t.paths.SysRoot, "class", "power_supply", "bq27220-0")
	if _, err := os.Stat(psyDir); err != nil {
		return sample, fmt.Errorf("busdrv: power supply %s unavailable: %w", psyDir, err)
	}

	sample.BatteryMV = readFloatFile(filepath.Join(psyDir, "voltage_now")) / 1000.0
	sample.CurrentMA = readFloatFile(filepath.Join(psyDir, "current_now")) / 1000.0
	if pwrUW, ok := readOptionalFloatFile(filepath.Join(psyDir, "power_avg")); ok {
		sample.PowerMW = pwrUW / 1000.0
	} else {
		sample.PowerMW = sample.BatteryMV * sample.CurrentMA / 1000.0
	}
	sample.CapacityPct = int(readFloatFile(filepath.Join(psyDir, "capacity")))
	sample.ChargeNowMAh = readFloatFile(filepath.Join(psyDir, "charge_now")) / 1000.0
	sample.ChargeFullMAh = readFloatFile(filepath.Join(psyDir, "charge_full")) / 1000.0
	sample.DesignMAh = readFloatFile(filepath.Join(psyDir, "charge_full_design")) / 1000.0
	sample.CycleCount = int(readFloatFile(filepath.Join(psyDir, "cycle_count")))
	sample.BatTempC = readFloatFile(filepath.Join(psyDir, "temp")) / 10.0
	if st := readTrimmedString(filepath.Join(psyDir, "status")); st != "" {
		sample.Status = st
	}
	if hl := readTrimmedString(filepath.Join(psyDir, "health")); hl != "" {
		sample.Health = hl
	}

	cpuPath := filepath.Join(t.paths.SysRoot, "class", "thermal", "thermal_zone0", "temp")
	sample.CPUTempC = readFloatFile(cpuPath) / 1000.0

	t.readIOEADC(&sample)
	return sample, nil
}

func (t *LinuxTransport) readIOEADC(sample *PowerSample) {
	iioDir := filepath.Join(t.paths.SysRoot, "bus", "iio", "devices", "iio:device0")
	for _, ch := range [...]int{0, 1, 2, 3, 5} {
		raw, okRaw := readOptionalFloatFile(filepath.Join(iioDir, fmt.Sprintf("in_voltage%d_raw", ch)))
		scale, okScale := readOptionalFloatFile(filepath.Join(iioDir, fmt.Sprintf("in_voltage%d_scale", ch)))
		if okRaw {
			if !okScale || scale == 0 {
				scale = 1.0
			}
			sample.ADCMV[ch] = raw * scale
		}
	}
	if rawT, ok := readOptionalFloatFile(filepath.Join(iioDir, "in_temp4_raw")); ok {
		val := rawT
		if scale, okS := readOptionalFloatFile(filepath.Join(iioDir, "in_temp4_scale")); okS && scale != 0 {
			val = rawT * scale
		}
		switch {
		case val > 1000:
			sample.IOETempC = val / 1000.0
		case val > 200:
			sample.IOETempC = val / 10.0
		default:
			sample.IOETempC = val
		}
	}
}

// SetPWM configures channel ch (0..3) on /sys/class/pwm/pwmchip0.
func (t *LinuxTransport) SetPWM(ch int, enabled bool, freqHz int, dutyPct float32) error {
	if ch < 0 || ch >= NumPWMChannels {
		return fmt.Errorf("%w: %d", ErrInvalidPWMChannel, ch)
	}
	if freqHz <= 0 {
		freqHz = 1000
	}
	freqHz = min(max(freqHz, pwmMinFreqHz), pwmMaxFreqHz)
	dutyPct = min(max(dutyPct, 0), 100)

	t.pwm.mu.Lock()
	defer t.pwm.mu.Unlock()

	chipDir := filepath.Join(t.paths.SysRoot, "class", "pwm", "pwmchip0")
	chDir := filepath.Join(chipDir, pwmChannelDir(ch))
	if _, err := os.Stat(chDir); err != nil {
		if err := os.WriteFile(filepath.Join(chipDir, "export"), []byte(strconv.Itoa(ch)), 0o200); err != nil {
			return fmt.Errorf("busdrv: export pwm%d: %w", ch, err)
		}
	}

	periodNs := nsPerSecond / int64(freqHz)
	dutyNs := int64(float64(periodNs) * float64(dutyPct) / 100.0)
	// Disable before changing period to satisfy Linux pwm sysfs ordering constraints.
	_ = os.WriteFile(filepath.Join(chDir, "enable"), []byte("0"), 0o200)
	if err := os.WriteFile(filepath.Join(chDir, "period"), []byte(strconv.FormatInt(periodNs, 10)), 0o200); err != nil {
		return fmt.Errorf("busdrv: write pwm%d period: %w", ch, err)
	}
	if err := os.WriteFile(filepath.Join(chDir, "duty_cycle"), []byte(strconv.FormatInt(dutyNs, 10)), 0o200); err != nil {
		return fmt.Errorf("busdrv: write pwm%d duty_cycle: %w", ch, err)
	}
	enVal := "0"
	if enabled {
		enVal = "1"
	}
	if err := os.WriteFile(filepath.Join(chDir, "enable"), []byte(enVal), 0o200); err != nil {
		return fmt.Errorf("busdrv: write pwm%d enable: %w", ch, err)
	}
	t.pwm.channels[ch] = PWMState{
		Channel: ch,
		Enabled: enabled,
		FreqHz:  freqHz,
		DutyPct: dutyPct,
	}
	return nil
}

// GetPWM returns the tracked state of hardware PWM channel ch (0..3).
func (t *LinuxTransport) GetPWM(ch int) PWMState {
	if ch < 0 || ch >= NumPWMChannels {
		return PWMState{Channel: ch}
	}
	t.pwm.mu.Lock()
	defer t.pwm.mu.Unlock()
	return t.pwm.channels[ch]
}

// ReadRails reads the brightness of CardputerZero's 4 Grove/EXT power rail LEDs.
func (t *LinuxTransport) ReadRails() RailState {
	t.railMu.Lock()
	defer t.railMu.Unlock()
	ledsDir := filepath.Join(t.paths.SysRoot, "class", "leds")
	return RailState{
		Grove5V:    readFloatFile(filepath.Join(ledsDir, "grove_5v_out", "brightness")) > 0,
		GroveFunc:  readFloatFile(filepath.Join(ledsDir, "grove_fun", "brightness")) > 0,
		Ext5V:      readFloatFile(filepath.Join(ledsDir, "ext_5v_out", "brightness")) > 0,
		ExtUSBFunc: readFloatFile(filepath.Join(ledsDir, "ext_usb_gpio_fun", "brightness")) > 0,
	}
}

// SetRail toggles one CardputerZero Grove/EXT power rail via /sys/class/leds/<led>/brightness.
func (t *LinuxTransport) SetRail(name string, on bool) error {
	_, ledDir, err := ResolveRailName(name)
	if err != nil {
		return err
	}
	t.railMu.Lock()
	defer t.railMu.Unlock()

	brightPath := filepath.Join(t.paths.SysRoot, "class", "leds", ledDir, "brightness")
	val := "0"
	if on {
		val = "1"
	}
	if err := os.WriteFile(brightPath, []byte(val), 0o200); err != nil {
		return fmt.Errorf("busdrv: set rail %s=%v: %w", name, on, err)
	}
	return nil
}

func pwmChannelDir(ch int) string {
	return "pwm" + strconv.Itoa(ch)
}

func readTrimmedString(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func readFloatFile(path string) float32 {
	v, _ := readOptionalFloatFile(path)
	return v
}

func readOptionalFloatFile(path string) (float32, bool) {
	s := readTrimmedString(path)
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 32)
	if err != nil {
		return 0, false
	}
	return float32(f), true
}
