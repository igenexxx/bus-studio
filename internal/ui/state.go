package ui

import (
	"bus-studio/internal/busstore"
	"bus-studio/internal/fb"
)

// Tab identifies one screen in bus-studio (8 Simple Mode + 6 Expert Mode = 14 total).
type Tab int

const (
	TabHome Tab = iota
	TabMissions
	TabI2C
	TabUART
	TabLogic
	TabPower
	TabESP
	TabSettings
	TabSPI
	TabGPIO
	TabPWM
	TabWiring
	TabSaved
	TabAI
	tabCount
)

type tabMeta struct {
	title  string
	short  string
	expert bool
}

var tabCatalog = [tabCount]tabMeta{
	TabHome:     {title: "BUS STUDIO", short: "HOME"},
	TabMissions: {title: "MISSIONS", short: "MISS"},
	TabI2C:      {title: "I2C RADAR", short: "I2C"},
	TabUART:     {title: "UART CONSOLE", short: "UART"},
	TabLogic:    {title: "LOGIC 4-CH", short: "LOGC"},
	TabPower:    {title: "POWER SCOPE", short: "PWR"},
	TabESP:      {title: "ESP32-S3", short: "ESP"},
	TabSettings: {title: "SETTINGS", short: "SET"},
	TabSPI:      {title: "SPI FLASH", short: "SPI", expert: true},
	TabGPIO:     {title: "GPIO MATRIX", short: "GPIO", expert: true},
	TabPWM:      {title: "PWM GEN", short: "PWM", expert: true},
	TabWiring:   {title: "WIRING REF", short: "WIRE", expert: true},
	TabSaved:    {title: "SAVED REPLAY", short: "SAVE", expert: true},
	TabAI:       {title: "AI ADVISOR", short: "AI", expert: true},
}

// Title returns the header bar title for tab t.
func (t Tab) Title() string {
	if t >= 0 && t < tabCount {
		return tabCatalog[t].title
	}
	return "BUS STUDIO"
}

// Short returns a compact 4-char tab label.
func (t Tab) Short() string {
	if t >= 0 && t < tabCount {
		return tabCatalog[t].short
	}
	return "BUS"
}

// IsExpert reports whether tab t is only shown in Expert Mode.
func (t Tab) IsExpert() bool {
	if t >= 0 && t < tabCount {
		return tabCatalog[t].expert
	}
	return false
}

// VisibleTabs returns the ordered list of tabs available for expert mode flag.
func VisibleTabs(expert bool) []Tab {
	out := make([]Tab, 0, tabCount)
	for i := range tabCount {
		if expert || !tabCatalog[i].expert {
			out = append(out, i)
		}
	}
	return out
}

// MissionKind identifies one of the 9 guided 3-step physical hardware missions.
type MissionKind int

const (
	MissionProbeI2C MissionKind = iota
	MissionAutoBaudUART
	MissionIDSPIFlash
	MissionAnalyzeSignal
	MissionPowerAudit
	MissionPWMTester
	MissionESPChip
	MissionESPCrash
	MissionESPPower
	missionCount
)

const espViewCount = 3

// MissionStage tracks the 3-step mission wizard progress.
type MissionStage int

const (
	StageMenu MissionStage = iota
	StageWire
	StageRun
	StageDone
)

// ActionItem defines one selectable entry in the Enter Smart Action Sheet.
type ActionItem struct {
	Label string
	Hint  string
	Col   uint16
	Run   func()
}

type navState struct {
	Tab          Tab
	HelpOpen     bool
	HelpPage     int
	ActionOpen   bool
	ActionCursor int
	ExitConfirm  bool
	ToastText    string
	ToastCol     uint16
	ToastTicks   int
	SimMode      bool
}

type missionState struct {
	Cursor   int
	Active   MissionKind
	Stage    MissionStage
	Progress int
	Verdict  string
	Headline string
	Detail   string
	Subline  string
}

type i2cUIState struct {
	GridAddr  uint8
	PlotMode  bool
	RegPage   int
	AutoWatch bool
	TickDiv   int
}

type uartUIState struct {
	HexMode  bool
	MacroIdx int
	Scroll   int
}

type logicUIState struct {
	SelectedCh  int
	DurationIdx int
	EnrollSeq   int
}

type powerUIState struct {
	ADCMode bool
}

type espUIState struct {
	SubView   int // 0=Chip & Security X-Ray, 1=Crash Doctor & Heap Leak, 2=Power & Sleep Profiler
	EnrollSeq int
}

type spiUIState struct {
	SpeedIdx  int
	DumpOff   int
	DumpCount int
}

type gpioPWMState struct {
	GPIOCursor   int
	PWMCh        int
	PWMPresetIdx int
}

type wiringUIState struct {
	Page int
}

type savedUIState struct {
	Items      []busstore.FileEntry
	Cursor     int
	CatIdx     int
	ReplayOpen bool
	ReplayRec  busstore.CaptureRecord
	ReplayName string
	ConfirmDel bool
}

type aiUIState struct {
	HintCursor int
	ModelFocus bool
}

type settingsUIState struct {
	Cursor  int
	CfgPath string
}

var logicChanCols = [4]uint16{fb.ColCyan, fb.ColEmerald, fb.ColAmber, fb.ColMagenta}
