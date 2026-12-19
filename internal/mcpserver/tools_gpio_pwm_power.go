package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
)

const (
	adcOverVoltageMV = 3200.0
	defaultPWMFreqHz = 1000
)

func (s *Server) registerGPIOPWMPowerTools() {
	s.handlers["bus_gpio_read_all"] = s.toolGPIOReadAll
	s.handlers["bus_gpio_set"] = s.toolGPIOSet
	s.handlers["bus_pwm_control"] = s.toolPWMControl
	s.handlers["bus_rails_status"] = s.toolRailsStatus
	s.handlers["bus_rails_set"] = s.toolRailsSet
	s.handlers["bus_power_status"] = s.toolPowerStatus
	s.handlers["bus_adc_read"] = s.toolADCRead
}

func (s *Server) toolGPIOReadAll(_ context.Context, _ json.RawMessage) (any, error) {
	snap, err := s.engine.RefreshGPIO()
	if err != nil {
		return nil, err
	}
	pins := nonNilSlice(snap.Pins)
	return map[string]any{
		"pins":                pins,
		"count":               len(pins),
		"selected_line":       snap.SelectedLine,
		"safe_writable_lines": busdrv.SafeUserGPIOLines,
	}, nil
}

func (s *Server) toolGPIOSet(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Line      *int `json:"line"`
		High      bool `json:"high"`
		ConfirmHW bool `json:"confirm_hw"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if !args.ConfirmHW {
		return nil, errors.New("confirm_hw=true is required to drive a GPIO output pin")
	}
	if args.Line == nil {
		return nil, errors.New("line is required (BCM2837 GPIO line number)")
	}
	line := *args.Line
	if err := s.engine.SetGPIOPin(line, args.High); err != nil {
		return nil, err
	}
	val := 0
	if args.High {
		val = 1
	}
	return map[string]any{
		"line":     line,
		"pin_name": busdrv.GPIOPinName(line),
		"high":     args.High,
		"value":    val,
	}, nil
}

func (s *Server) toolPWMControl(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Channel   int     `json:"channel"`
		Enabled   bool    `json:"enabled"`
		FreqHz    int     `json:"freq_hz"`
		DutyPct   float32 `json:"duty_pct"`
		Preset    string  `json:"preset"`
		ConfirmHW bool    `json:"confirm_hw"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.Channel < 0 || args.Channel >= busdrv.NumPWMChannels {
		return nil, fmt.Errorf("%w: %d (must be 0..3)", busdrv.ErrInvalidPWMChannel, args.Channel)
	}
	preset := strings.ToLower(strings.TrimSpace(args.Preset))
	enabling := args.Enabled
	if preset != "" {
		enabling = preset != "off"
	}
	if enabling && !args.ConfirmHW {
		return nil, errors.New("confirm_hw=true is required to enable hardware PWM output")
	}
	if preset != "" {
		if err := s.engine.ApplyPWMPreset(args.Channel, preset); err != nil {
			return nil, err
		}
	} else {
		freq := args.FreqHz
		if freq <= 0 {
			freq = defaultPWMFreqHz
		}
		if err := s.engine.SetPWM(args.Channel, args.Enabled, freq, args.DutyPct); err != nil {
			return nil, err
		}
	}
	pwmSnap := s.engine.Snapshot().PWM
	return map[string]any{
		"channel":     pwmSnap.Channels[args.Channel],
		"preset_name": pwmSnap.PresetName,
		"active_ch":   pwmSnap.ActiveCh,
	}, nil
}

func (s *Server) toolRailsStatus(_ context.Context, _ json.RawMessage) (any, error) {
	snap := s.ensureTicked()
	return map[string]any{
		"rails":                 snap.Rails,
		"auto_rail_off_on_exit": snap.Settings.AutoRailOffOnExit,
		"battery_mv":            snap.Power.Sample.BatteryMV,
		"current_ma":            snap.Power.Sample.CurrentMA,
	}, nil
}

func (s *Server) toolRailsSet(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Rail      string `json:"rail"`
		On        bool   `json:"on"`
		ConfirmHW bool   `json:"confirm_hw"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if !args.ConfirmHW {
		return nil, errors.New("confirm_hw=true is required to toggle external power rails")
	}
	if strings.TrimSpace(args.Rail) == "" {
		return nil, errors.New("rail is required (grove_5v | grove_fun | ext_5v | ext_usb_fun)")
	}
	if err := s.engine.SetRail(args.Rail, args.On); err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot()
	return map[string]any{
		"rail":                  args.Rail,
		"on":                    args.On,
		"rails":                 snap.Rails,
		"auto_rail_off_on_exit": snap.Settings.AutoRailOffOnExit,
	}, nil
}

func (s *Server) toolPowerStatus(_ context.Context, _ json.RawMessage) (any, error) {
	snap := s.ensureTicked()
	alert := busengine.IsPowerAlert(snap.Power.Sample, snap.Power.Health, snap.Power.PowerAE)
	return map[string]any{
		"sample":       snap.Power.Sample,
		"health":       snap.Power.Health,
		"power_ae":     snap.Power.PowerAE,
		"power_alert":  alert,
		"rails":        snap.Rails,
		"sample_count": snap.Power.SampleCount,
		"blackbox":     snap.BlackBox,
	}, nil
}

func (s *Server) toolADCRead(_ context.Context, _ json.RawMessage) (any, error) {
	snap := s.ensureTicked()
	sample := snap.Power.Sample
	channels := make([]map[string]any, len(sample.ADCMV))
	for i, mv := range sample.ADCMV {
		channels[i] = map[string]any{
			"channel":          i,
			"mv":               mv,
			"volts":            mv / 1000.0,
			"overvoltage_warn": mv >= adcOverVoltageMV,
		}
	}
	return map[string]any{
		"channels":   channels,
		"ioe_temp_c": sample.IOETempC,
		"battery_mv": sample.BatteryMV,
		"timestamp":  sample.Timestamp,
	}, nil
}
