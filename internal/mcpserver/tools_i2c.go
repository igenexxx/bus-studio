package mcpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bus-studio/internal/busdsp"
	"bus-studio/internal/busengine"
)

const (
	defaultI2CRegLen = 16
	maxI2CRegLen     = 256
	defaultDiffSteps = 3
	maxDiffSteps     = 20
)

func (s *Server) registerI2CTools() {
	s.handlers["bus_i2c_list"] = s.toolI2CList
	s.handlers["bus_i2c_scan"] = s.toolI2CScan
	s.handlers["bus_i2c_identify"] = s.toolI2CIdentify
	s.handlers["bus_i2c_read_regs"] = s.toolI2CReadRegs
	s.handlers["bus_i2c_diff_watch"] = s.toolI2CDiffWatch
	s.handlers["bus_i2c_known_env"] = s.toolI2CKnownEnv
}

func (s *Server) toolI2CList(_ context.Context, _ json.RawMessage) (any, error) {
	tr := s.engine.Transport()
	if tr == nil {
		return nil, errors.New("bus-studio transport unavailable")
	}
	buses, err := tr.ListI2CBuses()
	if err != nil {
		return nil, err
	}
	snap := s.engine.Snapshot()
	return map[string]any{
		"buses":       nonNilSlice(buses),
		"count":       len(buses),
		"active_bus":  snap.I2C.BusNum,
		"default_bus": snap.Settings.DefaultI2CBus,
	}, nil
}

func (s *Server) toolI2CScan(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Bus     *int `json:"bus"`
		NewOnly bool `json:"new_only"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	bus := -1
	if args.Bus != nil {
		if *args.Bus < 0 {
			return nil, fmt.Errorf("invalid i2c bus %d", *args.Bus)
		}
		bus = *args.Bus
	}
	i2cSnap, err := s.engine.ScanI2C(bus)
	if err != nil {
		return nil, err
	}
	entries := filterI2CEntries(i2cSnap.Entries, args.NewOnly)
	return map[string]any{
		"bus_num":       i2cSnap.BusNum,
		"new_only":      args.NewOnly,
		"count":         len(entries),
		"known_count":   i2cSnap.KnownCount,
		"new_count":     i2cSnap.NewCount,
		"selected_addr": i2cSnap.SelectedAddr,
		"entries":       entries,
	}, nil
}

func filterI2CEntries(entries []busengine.I2CDeviceView, newOnly bool) []busengine.I2CDeviceView {
	if !newOnly {
		return nonNilSlice(entries)
	}
	out := make([]busengine.I2CDeviceView, 0, len(entries))
	for _, e := range entries {
		if e.IsNew {
			out = append(out, e)
		}
	}
	return out
}

func (s *Server) toolI2CIdentify(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Bus  *int            `json:"bus"`
		Addr json.RawMessage `json:"addr"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	addr, err := parseI2CAddr(args.Addr)
	if err != nil {
		return nil, err
	}
	bus, err := s.resolveI2CBus(args.Bus)
	if err != nil {
		return nil, err
	}
	tr := s.engine.Transport()
	if tr == nil {
		return nil, errors.New("bus-studio transport unavailable")
	}
	readReg := func(reg uint8) (byte, error) {
		b, err := tr.ReadI2CReg(bus, addr, reg, 1)
		if err != nil || len(b) == 0 {
			return 0, fmt.Errorf("read reg 0x%02x: %w", reg, err)
		}
		return b[0], nil
	}
	onboardName, onboard := busdsp.IsOnboardCardputerZero(bus, addr)
	match := busdsp.ResolveI2CChipWithHint(addr, readReg, onboardName)
	return map[string]any{
		"bus":          bus,
		"addr":         addr,
		"addr_hex":     fmt.Sprintf("0x%02X", addr),
		"onboard":      onboard,
		"onboard_name": onboardName,
		"chip_match":   match,
		"who_am_i_val": match.WhoAmIObserved,
		"verified":     match.Verified,
	}, nil
}

func (s *Server) toolI2CReadRegs(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Bus      *int            `json:"bus"`
		Addr     json.RawMessage `json:"addr"`
		StartReg int             `json:"start_reg"`
		Length   int             `json:"length"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	addr, err := parseI2CAddr(args.Addr)
	if err != nil {
		return nil, err
	}
	bus, err := s.resolveI2CBus(args.Bus)
	if err != nil {
		return nil, err
	}
	if args.StartReg < 0 || args.StartReg > 255 {
		return nil, fmt.Errorf("start_reg %d out of range [0..255]", args.StartReg)
	}
	length := args.Length
	if length == 0 {
		length = defaultI2CRegLen
	}
	if length < 1 || length > maxI2CRegLen {
		return nil, fmt.Errorf("length %d out of range [1..%d]", length, maxI2CRegLen)
	}
	tr := s.engine.Transport()
	if tr == nil {
		return nil, errors.New("bus-studio transport unavailable")
	}
	data, err := tr.ReadI2CReg(bus, addr, uint8(args.StartReg), length)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"bus":           bus,
		"addr":          addr,
		"addr_hex":      fmt.Sprintf("0x%02X", addr),
		"start_reg":     args.StartReg,
		"start_reg_hex": fmt.Sprintf("0x%02X", args.StartReg),
		"length":        len(data),
		"hex":           hex.EncodeToString(data),
		"bytes":         bytesToInts(data),
	}, nil
}

func (s *Server) toolI2CDiffWatch(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Bus   *int            `json:"bus"`
		Addr  json.RawMessage `json:"addr"`
		Steps int             `json:"steps"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	if err := s.prepareI2CDiffTarget(args.Bus, args.Addr); err != nil {
		return nil, err
	}
	steps := args.Steps
	if steps <= 0 {
		steps = defaultDiffSteps
	}
	steps = min(steps, maxDiffSteps)
	for range steps {
		if err := s.engine.StepI2CDiffWatch(); err != nil {
			return nil, err
		}
	}
	snap := s.engine.Snapshot().I2C
	changed := collectChangedRegs(snap)
	return map[string]any{
		"bus":           snap.BusNum,
		"addr":          snap.SelectedAddr,
		"addr_hex":      fmt.Sprintf("0x%02X", snap.SelectedAddr),
		"steps":         steps,
		"changed_count": len(changed),
		"changed_regs":  changed,
		"plot_reg":      snap.PlotReg,
		"plot_history":  nonNilSlice(snap.PlotHistory),
	}, nil
}

func (s *Server) prepareI2CDiffTarget(busArg *int, addrRaw json.RawMessage) error {
	snap := s.engine.Snapshot().I2C
	if busArg != nil {
		if *busArg < 0 {
			return fmt.Errorf("invalid i2c bus %d", *busArg)
		}
		if *busArg != snap.BusNum || len(snap.Entries) == 0 {
			if _, err := s.engine.ScanI2C(*busArg); err != nil {
				return err
			}
		}
	}
	if len(strings.TrimSpace(string(addrRaw))) > 0 && string(addrRaw) != "null" {
		addr, err := parseI2CAddr(addrRaw)
		if err != nil {
			return err
		}
		s.engine.SelectI2CAddr(addr)
		return nil
	}
	if s.engine.Snapshot().I2C.SelectedAddr == 0 {
		_, err := s.engine.ScanI2C(-1)
		return err
	}
	return nil
}

func collectChangedRegs(snap busengine.I2CSnapshot) []map[string]any {
	out := make([]map[string]any, 0)
	for i := range 256 {
		if snap.DiffChanges[i] > 0 || snap.DiffHeat[i] > 0 {
			out = append(out, map[string]any{
				"offset":     i,
				"offset_hex": fmt.Sprintf("0x%02X", i),
				"value":      snap.Regs[i],
				"value_hex":  fmt.Sprintf("0x%02X", snap.Regs[i]),
				"heat":       snap.DiffHeat[i],
				"changes":    snap.DiffChanges[i],
			})
		}
	}
	return out
}

func (s *Server) toolI2CKnownEnv(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if err := unmarshalArgs(raw, &args); err != nil {
		return nil, err
	}
	switch normalizeAction(args.Action, "status") {
	case "status":
		snap := s.engine.Snapshot().I2C
		return map[string]any{
			"action": "status", "bus_num": snap.BusNum,
			"known_count": snap.KnownCount, "new_count": snap.NewCount,
			"entries": nonNilSlice(snap.Entries),
		}, nil
	case "learn":
		if len(s.engine.Snapshot().I2C.Entries) == 0 {
			if _, err := s.engine.ScanI2C(-1); err != nil {
				return nil, err
			}
		}
		if err := s.engine.LearnKnownI2C(); err != nil {
			return nil, err
		}
		snap := s.engine.Snapshot().I2C
		return map[string]any{
			"action": "learn", "learned": true, "bus_num": snap.BusNum,
			"known_count": snap.KnownCount, "new_count": snap.NewCount,
		}, nil
	case "clear":
		if !args.Confirm {
			return nil, errors.New("confirm=true is required to clear learned I2C baseline")
		}
		if err := s.engine.ClearKnownI2C(); err != nil {
			return nil, err
		}
		snap := s.engine.Snapshot().I2C
		return map[string]any{
			"action": "clear", "cleared": true, "bus_num": snap.BusNum,
			"known_count": snap.KnownCount, "new_count": snap.NewCount,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q: expected status | learn | clear", args.Action)
	}
}

func (s *Server) resolveI2CBus(busArg *int) (int, error) {
	if busArg == nil {
		return s.engine.Snapshot().I2C.BusNum, nil
	}
	if *busArg < 0 {
		return 0, fmt.Errorf("invalid i2c bus %d", *busArg)
	}
	return *busArg, nil
}

func bytesToInts(b []byte) []int {
	out := make([]int, len(b))
	for i, v := range b {
		out[i] = int(v)
	}
	return out
}
