package busdrv

import (
	"errors"
	"strings"
	"time"
)

// Sentinel errors returned by hardware and simulated bus drivers.
var (
	// ErrProtectedPin is returned when attempting to drive a system-reserved BCM2837 GPIO line.
	ErrProtectedPin = errors.New("protected system GPIO pin")
	// ErrInvalidRail is returned when an unknown power rail identifier is requested.
	ErrInvalidRail = errors.New("busdrv: unknown power rail")
	// ErrInvalidPWMChannel is returned when a PWM channel index is outside 0..3.
	ErrInvalidPWMChannel = errors.New("busdrv: invalid PWM channel")
	// ErrUARTClosed is returned when reading or writing a closed UART port.
	ErrUARTClosed = errors.New("busdrv: UART port not open")
	// ErrSPITransferTooLarge is returned when an SPI flash read exceeds the 16 MiB safety cap.
	ErrSPITransferTooLarge = errors.New("busdrv: SPI flash read exceeds 16 MiB safety cap")
	// ErrInvalidI2CAddr is returned when an I2C 7-bit address is outside 0x03..0x77.
	ErrInvalidI2CAddr = errors.New("busdrv: invalid I2C 7-bit address")
)

// SimScene identifies one of the 13 deterministic hardware-bench simulation scenes.
type SimScene int

const (
	SceneBenchIdle SimScene = iota
	SceneGroveBME280
	SceneUARTESPBoot
	SceneUARTWrongBaud
	SceneSPIWinbond
	SceneLogicServoPWM
	SceneLogicFloating
	ScenePowerBrownout
	SceneUARTGPS
	SceneESP32S3Healthy
	SceneESP32S3CrashLeak
	SceneESP32S3PSRAMBootloop
	SceneESP32S3NVSAudit
)

var simSceneNames = [...]string{
	SceneBenchIdle:            "idle",
	SceneGroveBME280:          "bme280",
	SceneUARTESPBoot:          "esp",
	SceneUARTWrongBaud:        "wrongbaud",
	SceneSPIWinbond:           "spi",
	SceneLogicServoPWM:        "servo",
	SceneLogicFloating:        "floating",
	ScenePowerBrownout:        "brownout",
	SceneUARTGPS:              "gps",
	SceneESP32S3Healthy:       "esp32s3_ok",
	SceneESP32S3CrashLeak:     "esp32s3_crash",
	SceneESP32S3PSRAMBootloop: "esp32s3_psram",
	SceneESP32S3NVSAudit:      "esp32s3_nvs",
}

// String returns the canonical CLI/MCP slug for the simulation scene.
func (s SimScene) String() string {
	if s < 0 || int(s) >= len(simSceneNames) {
		return "idle"
	}
	return simSceneNames[s]
}

// AllSimScenes returns all 13 simulation scenes in canonical order.
func AllSimScenes() []SimScene {
	out := make([]SimScene, len(simSceneNames))
	for i := range simSceneNames {
		out[i] = SimScene(i)
	}
	return out
}

// ParseSimScene parses a scene name (case-insensitive) into its SimScene value.
func ParseSimScene(s string) (SimScene, bool) {
	norm := strings.ToLower(strings.TrimSpace(s))
	for i, name := range simSceneNames {
		if norm == name {
			return SimScene(i), true
		}
	}
	return SceneBenchIdle, false
}

// I2CBusInfo describes an available Linux I2C controller bus.
type I2CBusInfo struct {
	BusNum int    `json:"bus_num"`
	Name   string `json:"name"`
	Path   string `json:"path"`
}

// I2CScanEntry describes one detected or kernel-bound 7-bit I2C address.
type I2CScanEntry struct {
	Addr         uint8  `json:"addr"`
	Present      bool   `json:"present"`
	KernelBound  bool   `json:"kernel_bound"`
	KernelDriver string `json:"kernel_driver,omitempty"`
}

// SPIJedecInfo holds the 3-byte JEDEC ID (0x9F) and status register (0x05) of an SPI NOR flash.
type SPIJedecInfo struct {
	ManufacturerID uint8   `json:"manufacturer_id"`
	MemoryType     uint8   `json:"memory_type"`
	CapacityCode   uint8   `json:"capacity_code"`
	RawID          [3]byte `json:"raw_id"`
	StatusReg      uint8   `json:"status_reg"`
	Valid          bool    `json:"valid"`
}

// UARTPortInfo describes a discovered serial TTY device.
type UARTPortInfo struct {
	Path            string `json:"path"`
	Name            string `json:"name"`
	IsUSB           bool   `json:"is_usb"`
	USBVID          string `json:"usb_vid,omitempty"`
	USBPID          string `json:"usb_pid,omitempty"`
	Product         string `json:"product,omitempty"`
	IsESP32S3Native bool   `json:"is_esp32s3_native,omitempty"`
}

// LogicEdge is a pure value type representing a single nanosecond GPIO edge transition.
type LogicEdge struct {
	TimestampNs int64 `json:"timestamp_ns"`
	Channel     uint8 `json:"channel"`
	Level       uint8 `json:"level"`
}

// GPIOPinState captures the live configuration, value, and safety protection of a BCM2837 pin.
type GPIOPinState struct {
	Chip      string `json:"chip"`
	Line      int    `json:"line"`
	Name      string `json:"name"`
	Value     uint8  `json:"value"`
	IsOutput  bool   `json:"is_output"`
	Consumer  string `json:"consumer,omitempty"`
	Protected bool   `json:"protected"`
}

// PWMState holds the configuration of one hardware PWM channel (0..3).
type PWMState struct {
	Channel int     `json:"channel"`
	Enabled bool    `json:"enabled"`
	FreqHz  int     `json:"freq_hz"`
	DutyPct float32 `json:"duty_pct"`
}

// PowerSample captures one CardputerZero BQ27220 battery, thermal, and M5IOE1 ADC snapshot.
type PowerSample struct {
	Timestamp     time.Time  `json:"timestamp"`
	BatteryMV     float32    `json:"battery_mv"`
	CurrentMA     float32    `json:"current_ma"`
	PowerMW       float32    `json:"power_mw"`
	CapacityPct   int        `json:"capacity_pct"`
	ChargeNowMAh  float32    `json:"charge_now_mah"`
	ChargeFullMAh float32    `json:"charge_full_mah"`
	DesignMAh     float32    `json:"design_mah"`
	CycleCount    int        `json:"cycle_count"`
	BatTempC      float32    `json:"bat_temp_c"`
	CPUTempC      float32    `json:"cpu_temp_c"`
	IOETempC      float32    `json:"ioe_temp_c"`
	Status        string     `json:"status"`
	Health        string     `json:"health"`
	ADCMV         [6]float32 `json:"adc_mv"`
}

// RailState reports the on/off state of CardputerZero's 4 controllable Grove/EXT power rails.
type RailState struct {
	Grove5V    bool `json:"grove_5v"`
	GroveFunc  bool `json:"grove_fun"`
	Ext5V      bool `json:"ext_5v"`
	ExtUSBFunc bool `json:"ext_usb_fun"`
}

// I2CDriver provides non-root I2C bus discovery, scanning, and register reads.
type I2CDriver interface {
	ListI2CBuses() ([]I2CBusInfo, error)
	ScanI2C(bus int) ([]I2CScanEntry, error)
	ReadI2CReg(bus int, addr uint8, reg uint8, n int) ([]byte, error)
}

// SPIDriver provides read-only SPI NOR flash JEDEC identification and bounded memory dumps.
type SPIDriver interface {
	ReadSPIJedec(dev string, speedHz int) (SPIJedecInfo, error)
	ReadSPIFlash(dev string, speedHz int, offset uint32, n int) ([]byte, error)
}

// UARTDriver provides non-blocking raw 8N1 serial port I/O with custom baud rate and modem control.
type UARTDriver interface {
	ListUARTPorts() ([]UARTPortInfo, error)
	OpenUART(port string, baud int) error
	CloseUART() error
	ReadUART(maxBytes int) ([]byte, error)
	WriteUART(data []byte) (int, error)
	SetUARTModemLines(dtr, rts bool) error
}

// GPIOLogicDriver provides protected GPIO control and nanosecond logic edge capture.
type GPIOLogicDriver interface {
	ReadGPIOPins() ([]GPIOPinState, error)
	SetGPIOPin(line int, high bool) error
	CaptureLogicEdges(lines []int, duration time.Duration, maxEdges int) ([]LogicEdge, error)
}

// PWMDriver provides 4-channel sysfs PWM waveform generation.
type PWMDriver interface {
	SetPWM(ch int, enabled bool, freqHz int, dutyPct float32) error
	GetPWM(ch int) PWMState
}

// PowerRailDriver provides BQ27220/IIO power telemetry and Grove/EXT rail switching.
type PowerRailDriver interface {
	ReadPower() (PowerSample, error)
	ReadRails() RailState
	SetRail(name string, on bool) error
}

// Transport is the unified CardputerZero hardware/simulation Anti-Corruption Layer.
type Transport interface {
	IsSim() bool
	SceneName() string
	SetScene(s SimScene)
	I2CDriver
	SPIDriver
	UARTDriver
	GPIOLogicDriver
	PWMDriver
	PowerRailDriver
	SafeShutdown() error
}
