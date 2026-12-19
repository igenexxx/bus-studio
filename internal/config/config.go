package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	AppDirName       = "bus-studio"
	DefaultI2CBus    = 1
	DefaultUARTPort  = "/dev/ttyS0"
	DefaultUARTBaud  = 115200
	DefaultSPIDev    = "/dev/spidev0.1"
	DefaultSPISpeed  = 1000000
	DefaultLogicRate = 10000
)

// Settings holds persisted user-configurable bus-studio options stored at
// $HOME/.config/bus-studio/config.json (0600).
// Domain invariant: MCPEnabled MUST default to false (explicit opt-in) and
// AutoRailOffOnExit MUST default to true for hardware safety.
type Settings struct {
	ExpertMode        bool   `json:"expert_mode"`
	DefaultI2CBus     int    `json:"default_i2c_bus"`
	DefaultUARTPort   string `json:"default_uart_port"`
	DefaultUARTBaud   int    `json:"default_uart_baud"`
	DefaultSPIDev     string `json:"default_spi_dev"`
	DefaultSPISpeedHz int    `json:"default_spi_speed_hz"`
	AutoRailOffOnExit bool   `json:"auto_rail_off_on_exit"`
	BlackBoxAuto      bool   `json:"blackbox_auto"`
	MCPEnabled        bool   `json:"mcp_enabled"`
}

// DefaultSettings returns the canonical safe-by-default bus-studio settings.
func DefaultSettings() Settings {
	return Settings{
		ExpertMode:        false,
		DefaultI2CBus:     DefaultI2CBus,
		DefaultUARTPort:   DefaultUARTPort,
		DefaultUARTBaud:   DefaultUARTBaud,
		DefaultSPIDev:     DefaultSPIDev,
		DefaultSPISpeedHz: DefaultSPISpeed,
		AutoRailOffOnExit: true,
		BlackBoxAuto:      true,
		MCPEnabled:        false,
	}
}

// Sanitize clamps out-of-range fields to valid hardware-safe values.
func (s Settings) Sanitize() Settings {
	if s.DefaultI2CBus < 0 || s.DefaultI2CBus > 16 {
		s.DefaultI2CBus = DefaultI2CBus
	}
	if s.DefaultUARTPort == "" {
		s.DefaultUARTPort = DefaultUARTPort
	}
	if !IsValidBaud(s.DefaultUARTBaud) {
		s.DefaultUARTBaud = DefaultUARTBaud
	}
	if s.DefaultSPIDev == "" {
		s.DefaultSPIDev = DefaultSPIDev
	}
	if s.DefaultSPISpeedHz < 100000 || s.DefaultSPISpeedHz > 10000000 {
		s.DefaultSPISpeedHz = DefaultSPISpeed
	}
	return s
}

// StandardBaudRates is the SSOT ordered list of supported UART baud rates.
var StandardBaudRates = []int{9600, 19200, 38400, 57600, 74880, 115200, 230400, 460800, 921600}

// IsValidBaud reports whether baud is a supported hardware serial speed.
func IsValidBaud(baud int) bool {
	for _, b := range StandardBaudRates {
		if b == baud {
			return true
		}
	}
	return false
}

// DefaultConfigPath returns $HOME/.config/bus-studio/config.json.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", AppDirName, "config.json"), nil
}

// DefaultDataDir returns $HOME/bus-studio for sandboxed captures, dumps, and logs.
func DefaultDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, AppDirName), nil
}

// DefaultModelOverrideDir returns $HOME/.config/bus-studio/models for hot-swap .czml overrides.
func DefaultModelOverrideDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", AppDirName, "models"), nil
}

// Load reads settings from path; missing files return DefaultSettings with nil error.
func Load(path string) (Settings, error) {
	def := DefaultSettings()
	if path == "" {
		return def, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return def, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := def
	if err := json.Unmarshal(data, &cfg); err != nil {
		return def, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg.Sanitize(), nil
}

// Save atomically persists settings with strict 0600 permissions.
func Save(path string, cfg Settings) error {
	if path == "" {
		return errors.New("config path is empty")
	}
	cfg = cfg.Sanitize()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir %s: %w", dir, err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write temp config %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename temp config: %w", err)
	}
	return nil
}
