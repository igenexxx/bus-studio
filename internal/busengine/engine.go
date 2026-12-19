package busengine

import (
	"context"
	"slices"
	"sync"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
)

type engineDeps struct {
	tr      busdrv.Transport
	suite   *busml.Suite
	store   *busstore.Store
	known   *busstore.KnownI2CEnvStore
	fps     *busstore.FingerprintStore
	cfgPath string
	events  *BusEventBus
}

type engineWorkspaces struct {
	sigWS   busml.SignalWorkspace
	strWS   busml.StreamWorkspace
	pwrWS   busml.PowerWorkspace
	sigFeat [busdsp.SignalChannels * busdsp.SignalSeqLen]float32
	strFeat [busdsp.StreamChannels * busdsp.StreamSeqLen]float32
	pwrFeat [busml.PowerFeatDim]float32
}

type i2cState struct {
	snap       I2CSnapshot
	diff       busdsp.ByteDiffTracker
	lastRaw    []busdrv.I2CScanEntry
	emittedNew map[uint8]bool
}

type spiState struct {
	snap SPISnapshot
}

type uartState struct {
	snap       UARTSnapshot
	lineBuf    string
	lastRateAt time.Time
	winRxBytes int
	winTxBytes int
	keywordSet map[string]bool
}

type logicState struct {
	snap      LogicSnapshot
	lastEdges []busdrv.LogicEdge
}

type powerState struct {
	snap          PowerSnapshot
	ring          busdsp.PreTriggerPowerRing
	bbSnap        BlackBoxSnapshot
	bbRawRing     []busdrv.PowerSample
	idleMV        float32
	idleMA        float32
	lastAnomalyAt time.Time
	alertActive   bool
}

type gpioPWMState struct {
	gpio  GPIOSnapshot
	pwm   PWMSnapshot
	rails busdrv.RailState
}

type lifecycleState struct {
	cancel   context.CancelFunc
	done     chan struct{}
	running  bool
	settings config.Settings
}

// Engine coordinates hardware bus transport, DSP/protocol decoders, INT8 .czml ML models,
// Smart Hardware Advisor, Black-Box power recorder, and BusEventBus via constructor DI.
type Engine struct {
	hwMu  sync.Mutex
	mu    sync.Mutex
	deps  engineDeps
	ws    engineWorkspaces
	i2c   i2cState
	spi   spiState
	uart  uartState
	logic logicState
	power powerState
	io    gpioPWMState
	esp   espState
	life  lifecycleState
}

// NewEngine wires all bus-studio subsystems cleanly via constructor dependency injection.
func NewEngine(
	tr busdrv.Transport,
	suite *busml.Suite,
	store *busstore.Store,
	known *busstore.KnownI2CEnvStore,
	fps *busstore.FingerprintStore,
	cfgPath string,
	cfg config.Settings,
) *Engine {
	cfg = cfg.Sanitize()
	e := &Engine{
		deps: engineDeps{
			tr:      tr,
			suite:   suite,
			store:   store,
			known:   known,
			fps:     fps,
			cfgPath: cfgPath,
			events:  NewBusEventBus(),
		},
		i2c: i2cState{
			snap:       I2CSnapshot{BusNum: cfg.DefaultI2CBus, PlotReg: 0xFA},
			emittedNew: make(map[uint8]bool),
		},
		spi: spiState{
			snap: SPISnapshot{Dev: cfg.DefaultSPIDev, SpeedHz: cfg.DefaultSPISpeedHz},
		},
		uart: uartState{
			snap:       UARTSnapshot{Port: cfg.DefaultUARTPort, Baud: cfg.DefaultUARTBaud},
			keywordSet: make(map[string]bool),
		},
		logic: logicState{
			snap: LogicSnapshot{Channels: DefaultLogicChannels, DurationMs: 100},
		},
		power: powerState{
			bbSnap: BlackBoxSnapshot{AutoEnabled: cfg.BlackBoxAuto, Phase: BlackBoxIdle},
		},
		io: gpioPWMState{
			gpio: GPIOSnapshot{SelectedLine: DefaultLogicChannels[0]},
		},
		life: lifecycleState{settings: cfg},
	}
	for ch := range busdrv.NumPWMChannels {
		e.io.pwm.Channels[ch] = busdrv.PWMState{Channel: ch}
	}
	if fps != nil {
		e.logic.snap.Fingerprints = fps.List()
	}
	if tr != nil {
		e.io.rails = tr.ReadRails()
	}
	e.initESP(espConfigDir(cfgPath))
	return e
}

// Events returns the monotonic cursor-indexed BusEventBus.
func (e *Engine) Events() *BusEventBus { return e.deps.events }

// PollEvents returns up to limit BusEvents emitted after sinceID.
func (e *Engine) PollEvents(sinceID uint64, limit int) []BusEvent {
	return e.deps.events.PollEvents(sinceID, limit)
}

// Store returns the injected sandboxed BusStore (may be nil in pure-memory tests).
func (e *Engine) Store() *busstore.Store { return e.deps.store }

// Transport returns the injected hardware or simulated bus Transport.
func (e *Engine) Transport() busdrv.Transport { return e.deps.tr }

// Snapshot returns a thread-safe deep copy of all subsystem snapshots, AdvisorReport, and HomeVerdict.
func (e *Engine) Snapshot() EngineSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()

	snap := EngineSnapshot{
		I2C:      cloneI2CSnapshot(e.i2c.snap),
		SPI:      cloneSPISnapshot(e.spi.snap),
		UART:     cloneUARTSnapshot(e.uart.snap),
		Logic:    cloneLogicSnapshot(e.logic.snap),
		Power:    clonePowerSnapshot(e.power.snap),
		GPIO:     cloneGPIOSnapshot(e.io.gpio),
		PWM:      e.io.pwm,
		Rails:    e.io.rails,
		BlackBox: e.power.bbSnap,
		ESP:      cloneESPSnapshot(e.esp.snap),
		Settings: e.life.settings,
	}
	if e.deps.suite != nil {
		snap.Models = e.deps.suite.Infos()
	}
	if e.deps.tr != nil {
		snap.SimMode = e.deps.tr.IsSim()
		snap.SimScene = e.deps.tr.SceneName()
	}
	snap.Advisor = ComputeAdvisor(snap)
	snap.Verdict = ComputeHomeVerdict(snap)
	return snap
}

// SetScene switches the simulation scene and resets stale per-scene stream/bus state.
func (e *Engine) SetScene(s busdrv.SimScene) {
	e.hwMu.Lock()
	var rails busdrv.RailState
	var ports []busdrv.UARTPortInfo
	if e.deps.tr != nil {
		e.deps.tr.SetScene(s)
		rails = e.deps.tr.ReadRails()
		ports, _ = e.deps.tr.ListUARTPorts()
	}
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	e.io.rails = rails
	clear(e.i2c.emittedNew)
	e.i2c.diff.Reset()
	e.i2c.snap.PlotHistory = nil
	e.uart.snap.Lines = nil
	e.uart.snap.RawTail = nil
	e.uart.snap.StreamML = busml.StreamResult{}
	e.uart.snap.FramingErrors = 0
	e.uart.snap.DetectedKeywords = nil
	e.uart.lineBuf = ""
	clear(e.uart.keywordSet)
	e.spi.snap.Jedec = busdrv.SPIJedecInfo{}
	e.spi.snap.Decoded = busdsp.JEDECInfo{}
	e.spi.snap.SampleBytes = nil
	e.spi.snap.StreamML = busml.StreamResult{}
	e.logic.snap.SignalML = [4]busml.SignalResult{}
	e.logic.snap.DecodedTokens = nil
	e.logic.snap.MatchedFingerprint = ""
	e.logic.snap.MatchedSim = 0
	e.power.ring.Reset()
	e.power.bbSnap.Phase = BlackBoxIdle
	e.power.bbSnap.ProgressPct = 0
	e.power.bbSnap.Reason = ""
	e.power.alertActive = false
	e.power.idleMV = 0
	e.power.idleMA = 0
	e.resetESPForSceneLocked(s, ports)
}

// UpdateSettings sanitizes, applies, and optionally persists updated user settings.
func (e *Engine) UpdateSettings(s config.Settings) error {
	s = s.Sanitize()
	if e.deps.cfgPath != "" {
		if err := config.Save(e.deps.cfgPath, s); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.life.settings = s
	e.power.bbSnap.AutoEnabled = s.BlackBoxAuto
	return nil
}

func cloneI2CSnapshot(s I2CSnapshot) I2CSnapshot {
	s.Buses = slices.Clone(s.Buses)
	s.Entries = slices.Clone(s.Entries)
	s.PlotHistory = slices.Clone(s.PlotHistory)
	return s
}

func cloneSPISnapshot(s SPISnapshot) SPISnapshot {
	s.SampleBytes = slices.Clone(s.SampleBytes)
	return s
}

func cloneUARTSnapshot(s UARTSnapshot) UARTSnapshot {
	s.Ports = slices.Clone(s.Ports)
	s.AutoBaudTried = slices.Clone(s.AutoBaudTried)
	s.Lines = slices.Clone(s.Lines)
	s.RawTail = slices.Clone(s.RawTail)
	s.DetectedKeywords = slices.Clone(s.DetectedKeywords)
	return s
}

func cloneLogicSnapshot(s LogicSnapshot) LogicSnapshot {
	s.DecodedTokens = slices.Clone(s.DecodedTokens)
	s.Fingerprints = slices.Clone(s.Fingerprints)
	return s
}

func clonePowerSnapshot(s PowerSnapshot) PowerSnapshot {
	s.VoltHist = slices.Clone(s.VoltHist)
	s.CurrHist = slices.Clone(s.CurrHist)
	s.PowerHist = slices.Clone(s.PowerHist)
	for i := range s.ADCHist {
		s.ADCHist[i] = slices.Clone(s.ADCHist[i])
	}
	return s
}

func cloneGPIOSnapshot(s GPIOSnapshot) GPIOSnapshot {
	s.Pins = slices.Clone(s.Pins)
	return s
}

func appendBoundedF32(hist []float32, v float32, capLen int) []float32 {
	hist = append(hist, v)
	if len(hist) > capLen {
		hist = hist[len(hist)-capLen:]
	}
	return hist
}
