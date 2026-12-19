package busengine

import (
	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
)

const (
	// Verdict and Advisor risk levels.
	LevelOK    = "OK"
	LevelWarn  = "WARN"
	LevelAlert = "ALERT"

	// Advisor hint and BusEvent severities.
	SevInfo     = "INFO"
	SevWarn     = "WARN"
	SevCritical = "CRITICAL"

	// Black-box recorder phases.
	BlackBoxIdle      = "IDLE"
	BlackBoxCapturing = "CAPTURING"

	// MaxHistoryPoints bounds rolling sparkline and telemetry histories in RAM.
	MaxHistoryPoints = 120
	// MaxUARTLines bounds retained decoded UART console lines in RAM.
	MaxUARTLines = 120
	// MaxUARTRawTail bounds retained raw UART tail bytes for ML stream inference.
	MaxUARTRawTail = 512
	// MaxUARTSendBytes enforces the single-write UART safety cap.
	MaxUARTSendBytes = 256
	// SignalMatchThreshold is the cosine similarity threshold for custom 16D fingerprints.
	SignalMatchThreshold float32 = 0.85
)

// DefaultLogicChannels is the SSOT default 4-channel safe BCM2837 pin set for the logic analyzer.
// GPIO22 is avoided by default because spi0-spidev2-gpio22 claims it as ST25R3916 CS2.
var DefaultLogicChannels = [4]int{5, 16, 26, 23}

// EngineSnapshot is an immutable, JSON-serializable view of all bus-studio subsystems.
type EngineSnapshot struct {
	Verdict  HomeVerdict       `json:"verdict"`
	Advisor  AdvisorReport     `json:"advisor"`
	I2C      I2CSnapshot       `json:"i2c"`
	SPI      SPISnapshot       `json:"spi"`
	UART     UARTSnapshot      `json:"uart"`
	Logic    LogicSnapshot     `json:"logic"`
	Power    PowerSnapshot     `json:"power"`
	GPIO     GPIOSnapshot      `json:"gpio"`
	PWM      PWMSnapshot       `json:"pwm"`
	Rails    busdrv.RailState  `json:"rails"`
	BlackBox BlackBoxSnapshot  `json:"blackbox"`
	ESP      ESPSnapshot       `json:"esp"`
	Models   []busml.ModelInfo `json:"models,omitempty"`
	SimMode  bool              `json:"sim_mode"`
	SimScene string            `json:"sim_scene,omitempty"`
	Settings config.Settings   `json:"settings"`
}

// HomeVerdict summarizes overall workbench health for the top banner and home dashboard.
type HomeVerdict struct {
	Level       string `json:"level"`
	Headline    string `json:"headline"`
	Subline     string `json:"subline"`
	BatteryText string `json:"battery_text"`
	I2CText     string `json:"i2c_text"`
	RailText    string `json:"rail_text"`
	TempText    string `json:"temp_text"`
}

// AdvisorHint represents one actionable plain-English hardware diagnostic recommendation.
type AdvisorHint struct {
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	Title       string `json:"title"`
	Explanation string `json:"explanation"`
	ActionKey   string `json:"action_key,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
}

// AdvisorReport aggregates contextual hardware diagnostics across all buses and power rails.
type AdvisorReport struct {
	Summary    string        `json:"summary"`
	NextAction string        `json:"next_action"`
	Hints      []AdvisorHint `json:"hints,omitempty"`
	RiskLevel  string        `json:"risk_level"`
}

// I2CDeviceView describes one scanned I2C peripheral enriched with I2CChipDB & KnownI2C diffing.
type I2CDeviceView struct {
	Addr         uint8            `json:"addr"`
	Present      bool             `json:"present"`
	KernelBound  bool             `json:"kernel_bound"`
	KernelDriver string           `json:"kernel_driver,omitempty"`
	Onboard      bool             `json:"onboard"`
	IsNew        bool             `json:"is_new"`
	ChipMatch    busdsp.ChipMatch `json:"chip_match"`
	WhoAmIVal    uint8            `json:"who_am_i_val,omitempty"`
	Verified     bool             `json:"verified"`
}

// I2CSnapshot captures live I2C bus radar, 256-byte register bank, diff heat, and register sparkline.
type I2CSnapshot struct {
	BusNum       int                 `json:"bus_num"`
	Buses        []busdrv.I2CBusInfo `json:"buses,omitempty"`
	Entries      []I2CDeviceView     `json:"entries,omitempty"`
	SelectedAddr uint8               `json:"selected_addr"`
	Regs         [256]byte           `json:"regs"`
	RegsValid    bool                `json:"regs_valid"`
	DiffHeat     [256]uint8          `json:"diff_heat"`
	DiffChanges  [256]uint32         `json:"diff_changes"`
	PlotReg      uint8               `json:"plot_reg"`
	PlotHistory  []float32           `json:"plot_history,omitempty"`
	KnownCount   int                 `json:"known_count"`
	NewCount     int                 `json:"new_count"`
	ScanError    string              `json:"scan_error,omitempty"`
}

// SPISnapshot captures read-only SPI NOR Flash JEDEC identity, status register, and entropy scan.
type SPISnapshot struct {
	Dev          string                 `json:"dev"`
	SpeedHz      int                    `json:"speed_hz"`
	Jedec        busdrv.SPIJedecInfo    `json:"jedec"`
	Decoded      busdsp.JEDECInfo       `json:"decoded"`
	Status       busdsp.SPIStatusFlags  `json:"status"`
	SampleBytes  []byte                 `json:"sample_bytes,omitempty"`
	Entropy      float32                `json:"entropy"`
	Firmware     busdsp.FirmwareSummary `json:"firmware"`
	StreamML     busml.StreamResult     `json:"stream_ml"`
	LastDumpFile string                 `json:"last_dump_file,omitempty"`
	LastErr      string                 `json:"last_err,omitempty"`
}

// UARTLine holds one timestamped RX or TX console entry with optional hex summary.
type UARTLine struct {
	Timestamp string `json:"timestamp"`
	Dir       string `json:"dir"`
	Text      string `json:"text"`
	Hex       string `json:"hex,omitempty"`
}

// UARTSnapshot captures serial port state, Auto-Baud progress, live lines, and BusStreamNet-1D verdict.
type UARTSnapshot struct {
	Ports            []busdrv.UARTPortInfo `json:"ports,omitempty"`
	Port             string                `json:"port"`
	Baud             int                   `json:"baud"`
	Open             bool                  `json:"open"`
	AutoBaudBusy     bool                  `json:"auto_baud_busy"`
	AutoBaudTried    []int                 `json:"auto_baud_tried,omitempty"`
	Lines            []UARTLine            `json:"lines,omitempty"`
	RawTail          []byte                `json:"raw_tail,omitempty"`
	RxBytesPerSec    float32               `json:"rx_bytes_per_sec"`
	TxBytesPerSec    float32               `json:"tx_bytes_per_sec"`
	TotalRxBytes     uint64                `json:"total_rx_bytes"`
	TotalTxBytes     uint64                `json:"total_tx_bytes"`
	FramingErrors    int                   `json:"framing_errors"`
	StreamML         busml.StreamResult    `json:"stream_ml"`
	DetectedKeywords []string              `json:"detected_keywords,omitempty"`
	LastErr          string                `json:"last_err,omitempty"`
}

// DecodedToken describes one protocol-decoded logic analyzer span across normalized [0,1] window time.
type DecodedToken struct {
	Protocol  string  `json:"protocol"`
	Channel   int     `json:"channel"`
	Summary   string  `json:"summary"`
	StartFrac float32 `json:"start_frac"`
	EndFrac   float32 `json:"end_frac"`
}

// LogicSnapshot captures 4-channel GPIO_V2 waveforms, protocol tokens, BusSignalNet-1D, and 16D fingerprints.
type LogicSnapshot struct {
	Channels           [4]int                       `json:"channels"`
	Capturing          bool                         `json:"capturing"`
	DurationMs         int                          `json:"duration_ms"`
	EdgeCount          int                          `json:"edge_count"`
	ChannelMetrics     [4]busdsp.ChannelMetrics     `json:"channel_metrics"`
	Waveforms          [4][128]uint8                `json:"waveforms"`
	DecodedTokens      []DecodedToken               `json:"decoded_tokens,omitempty"`
	SignalML           [4]busml.SignalResult        `json:"signal_ml"`
	ActiveChannel      int                          `json:"active_channel"`
	MatchedFingerprint string                       `json:"matched_fingerprint,omitempty"`
	MatchedSim         float32                      `json:"matched_sim,omitempty"`
	Fingerprints       []busstore.SignalFingerprint `json:"fingerprints,omitempty"`
	LastVCDFile        string                       `json:"last_vcd_file,omitempty"`
}

// PowerSnapshot captures BQ27220 battery/thermal telemetry, power grading, BusPowerAE, and ring histories.
type PowerSnapshot struct {
	Sample      busdrv.PowerSample       `json:"sample"`
	Health      busdsp.PowerMetrics      `json:"health"`
	PowerAE     busml.PowerAnomalyResult `json:"power_ae"`
	VoltHist    []float32                `json:"volt_hist,omitempty"`
	CurrHist    []float32                `json:"curr_hist,omitempty"`
	PowerHist   []float32                `json:"power_hist,omitempty"`
	ADCHist     [4][]float32             `json:"adc_hist"`
	SampleCount int                      `json:"sample_count"`
}

// GPIOSnapshot captures all 28 BCM2837 pin states and selection cursor.
type GPIOSnapshot struct {
	Pins         []busdrv.GPIOPinState `json:"pins,omitempty"`
	SelectedLine int                   `json:"selected_line"`
	LastErr      string                `json:"last_err,omitempty"`
}

// PWMSnapshot captures all 4 hardware PWM channels and active preset state.
type PWMSnapshot struct {
	Channels   [4]busdrv.PWMState `json:"channels"`
	ActiveCh   int                `json:"active_ch"`
	PresetName string             `json:"preset_name,omitempty"`
	LastErr    string             `json:"last_err,omitempty"`
}

// BlackBoxSnapshot reports PreTriggerPowerRing auto-recorder state and saved capture path.
type BlackBoxSnapshot struct {
	AutoEnabled   bool   `json:"auto_enabled"`
	Phase         string `json:"phase"`
	Reason        string `json:"reason,omitempty"`
	ProgressPct   int    `json:"progress_pct"`
	AutoSaveCount int    `json:"auto_save_count"`
	LastSavedFile string `json:"last_saved_file,omitempty"`
}
