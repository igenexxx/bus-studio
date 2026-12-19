package busdsp

import "strings"

// ChipCategory classifies I2C peripherals for UI badges and diagnostic filters.
type ChipCategory string

const (
	CatSensor   ChipCategory = "Sensor"
	CatDisplay  ChipCategory = "Display"
	CatPower    ChipCategory = "Power"
	CatIOMux    ChipCategory = "IO/Mux"
	CatMemory   ChipCategory = "Memory"
	CatAudioRTC ChipCategory = "Audio/RTC"
	CatMCURF    ChipCategory = "MCU/RF"
)

// ChipCandidate describes one known 7-bit I2C peripheral entry in the curated chip DB.
type ChipCandidate struct {
	Addr        uint8        `json:"addr"`
	Name        string       `json:"name"`
	Category    ChipCategory `json:"category"`
	HasWhoAmI   bool         `json:"has_who_am_i,omitempty"`
	WhoAmIReg   uint8        `json:"who_am_i_reg,omitempty"`
	WhoAmIVal   uint8        `json:"who_am_i_val,omitempty"`
	Description string       `json:"description"`
}

// ChipMatch holds the resolved identity of an I2C device after optional WHO_AM_I probing.
type ChipMatch struct {
	Addr           uint8           `json:"addr"`
	Primary        ChipCandidate   `json:"primary"`
	Verified       bool            `json:"verified"`
	WhoAmIObserved uint8           `json:"who_am_i_observed,omitempty"`
	Candidates     []ChipCandidate `json:"candidates,omitempty"`
}

var onboardCardputerZeroI2C1 = map[uint8]string{
	0x10: "ES8390 Audio Codec",
	0x32: "RX8130 Real-Time Clock",
	0x34: "TCA8418C Keyboard Matrix",
	0x4F: "M5IOE1 IO Expander",
	0x55: "BQ27220 Fuel Gauge",
	0x68: "BMI270 6-Axis IMU",
}

// ChipDatabaseCount returns the total number of curated I2C entries in the database.
func ChipDatabaseCount() int {
	return len(i2cChipCatalog)
}

// IsOnboardCardputerZero reports whether (bus, addr) belongs to one of the 6 confirmed
// CardputerZero i2c-1 on-board peripherals (0x10, 0x32, 0x34, 0x4F, 0x55, 0x68).
func IsOnboardCardputerZero(bus int, addr uint8) (string, bool) {
	if bus != 1 {
		return "", false
	}
	name, ok := onboardCardputerZeroI2C1[addr]
	return name, ok
}

// LookupI2CAddr returns all curated chip candidates registered for 7-bit address addr.
func LookupI2CAddr(addr uint8) []ChipCandidate {
	var out []ChipCandidate
	for _, c := range i2cChipCatalog {
		if c.Addr == addr {
			out = append(out, c)
		}
	}
	return out
}

// ResolveI2CChip identifies an I2C device at addr, reading WHO_AM_I registers via readReg
// when provided so address collisions (e.g. 0x68 BMI270 vs MPU6050 vs DS3231) disambiguate cleanly.
func ResolveI2CChip(addr uint8, readReg func(reg uint8) (byte, error)) ChipMatch {
	return ResolveI2CChipWithHint(addr, readReg, "")
}

// ResolveI2CChipWithHint resolves an I2C chip using WHO_AM_I probing first, then falling
// back to a kernel-driver or onboard silicon name hint when the address is kernel-bound (EBUSY).
func ResolveI2CChipWithHint(addr uint8, readReg func(reg uint8) (byte, error), hintName string) ChipMatch {
	cands := LookupI2CAddr(addr)
	if len(cands) == 0 {
		return ChipMatch{
			Addr: addr,
			Primary: ChipCandidate{
				Addr:        addr,
				Name:        "Unknown I2C Device",
				Category:    CatIOMux,
				Description: "Unlisted 7-bit I2C peripheral",
			},
		}
	}
	if readReg != nil {
		if matched, obs, ok := probeWhoAmICandidates(cands, readReg); ok {
			return ChipMatch{
				Addr:           addr,
				Primary:        matched,
				Verified:       true,
				WhoAmIObserved: obs,
				Candidates:     cands,
			}
		}
	}
	if hint := strings.ToLower(strings.TrimSpace(hintName)); hint != "" {
		for _, c := range cands {
			cn := strings.ToLower(c.Name)
			if cn == hint || strings.Contains(cn, hint) || strings.Contains(hint, cn) {
				return ChipMatch{
					Addr:       addr,
					Primary:    c,
					Candidates: cands,
				}
			}
		}
	}
	if readReg != nil {
		if fallback, ok := firstNonWhoAmICandidate(cands); ok {
			return ChipMatch{
				Addr:       addr,
				Primary:    fallback,
				Candidates: cands,
			}
		}
	}
	return ChipMatch{
		Addr:       addr,
		Primary:    cands[0],
		Candidates: cands,
	}
}

func probeWhoAmICandidates(
	cands []ChipCandidate,
	readReg func(reg uint8) (byte, error),
) (ChipCandidate, uint8, bool) {
	var seen [256]bool
	var failed [256]bool
	var vals [256]uint8
	for _, c := range cands {
		if !c.HasWhoAmI {
			continue
		}
		r := c.WhoAmIReg
		if !seen[r] {
			seen[r] = true
			v, err := readReg(r)
			if err != nil {
				failed[r] = true
			} else {
				vals[r] = v
			}
		}
		if !failed[r] && vals[r] == c.WhoAmIVal {
			return c, vals[r], true
		}
	}
	return ChipCandidate{}, 0, false
}

func firstNonWhoAmICandidate(cands []ChipCandidate) (ChipCandidate, bool) {
	hasAnyWhoAmI := false
	for _, c := range cands {
		if c.HasWhoAmI {
			hasAnyWhoAmI = true
			break
		}
	}
	if !hasAnyWhoAmI {
		return ChipCandidate{}, false
	}
	for _, c := range cands {
		if !c.HasWhoAmI {
			return c, true
		}
	}
	return ChipCandidate{}, false
}
