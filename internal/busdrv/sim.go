package busdrv

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
)

// ModemLineState records one (DTR, RTS) modem-control transition for deterministic verification.
type ModemLineState struct {
	DTR bool
	RTS bool
}

// SimESPSLIPHandler processes simulated ESP32 ROM SLIP TX frames written via WriteUART
// and returns raw SLIP response bytes to enqueue for subsequent ReadUART reads.
type SimESPSLIPHandler func(scene SimScene, tx []byte) []byte

type simUARTState struct {
	open         bool
	port         string
	baud         int
	readOff      int
	echoBuf      []byte
	seqCount     int
	dtr          bool
	rts          bool
	modemHistory []ModemLineState
	slipHandler  SimESPSLIPHandler
}

type simGPIOState struct {
	outVal [NumBCMUserBankLines]uint8
	isOut  [NumBCMUserBankLines]bool
}

// SimTransport is a deterministic, thread-safe 13-scene hardware bench simulator
// implementing Transport with zero external hardware dependencies.
type SimTransport struct {
	mu    sync.Mutex
	scene SimScene
	tick  uint64
	uart  simUARTState
	gpio  simGPIOState
	pwm   [NumPWMChannels]PWMState
	rails RailState
}

// NewSimTransport constructs a SimTransport initialized to scene.
func NewSimTransport(scene SimScene) *SimTransport {
	s := &SimTransport{}
	for ch := range NumPWMChannels {
		s.pwm[ch] = PWMState{Channel: ch}
	}
	s.SetScene(scene)
	return s
}

// IsSim returns true for the simulated hardware transport.
func (s *SimTransport) IsSim() bool { return true }

// SceneName returns the active simulation scene slug.
func (s *SimTransport) SceneName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scene.String()
}

// SetScene switches the active simulation scene and resets per-scene stream cursors.
func (s *SimTransport) SetScene(sc SimScene) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sc < 0 || int(sc) >= len(simSceneNames) {
		sc = SceneBenchIdle
	}
	s.scene = sc
	s.tick = 0
	s.uart.readOff = 0
	s.uart.seqCount = 0
	s.uart.echoBuf = nil
	s.rails = defaultRailsForScene(sc)
}

// ListI2CBuses returns simulated CardputerZero Linux I2C adapters.
func (s *SimTransport) ListI2CBuses() ([]I2CBusInfo, error) {
	return []I2CBusInfo{
		{BusNum: 0, Name: "i2c-gpio", Path: "/dev/i2c-0"},
		{BusNum: 1, Name: "bcm2835 (i2c@7e804000)", Path: "/dev/i2c-1"},
	}, nil
}

// ScanI2C returns the 6 on-board chips plus scene-specific external Grove I2C devices.
func (s *SimTransport) ScanI2C(bus int) ([]I2CScanEntry, error) {
	if bus < 0 {
		return nil, fmt.Errorf("busdrv: invalid i2c bus %d", bus)
	}
	s.mu.Lock()
	sc := s.scene
	s.mu.Unlock()
	if bus != 1 {
		return nil, nil
	}
	return simI2CEntriesForScene(sc), nil
}

// ReadI2CReg returns deterministic, live-fluctuating register values for simulated I2C devices.
func (s *SimTransport) ReadI2CReg(bus int, addr uint8, reg uint8, n int) ([]byte, error) {
	if bus < 0 {
		return nil, fmt.Errorf("busdrv: invalid i2c bus %d", bus)
	}
	if addr < i2cMinAddr || addr > i2cMaxAddr {
		return nil, fmt.Errorf("%w: 0x%02x", ErrInvalidI2CAddr, addr)
	}
	if n <= 0 || n > maxI2CReadSize {
		return nil, fmt.Errorf("busdrv: invalid i2c read length %d", n)
	}
	s.mu.Lock()
	sc := s.scene
	s.tick++
	tick := s.tick
	s.mu.Unlock()
	if bus != 1 {
		return nil, fmt.Errorf("busdrv: no device at bus %d addr 0x%02x", bus, addr)
	}
	return simReadI2CReg(sc, addr, reg, n, tick)
}

// ReadSPIJedec returns Winbond W25Q64JV (EF 40 17) in SceneSPIWinbond or empty bus otherwise.
func (s *SimTransport) ReadSPIJedec(dev string, speedHz int) (SPIJedecInfo, error) {
	if strings.TrimSpace(dev) == "" {
		return SPIJedecInfo{}, errors.New("busdrv: empty SPI device path")
	}
	_ = clampSPISpeed(speedHz)
	s.mu.Lock()
	sc := s.scene
	s.mu.Unlock()
	if sc == SceneSPIWinbond {
		return buildSPIJedecInfo([3]byte{0xEF, 0x40, 0x17}, 0x00), nil
	}
	return buildSPIJedecInfo([3]byte{0xFF, 0xFF, 0xFF}, 0xFF), nil
}

// ReadSPIFlash returns deterministic synthetic flash contents (U-Boot strings + squashfs tail).
func (s *SimTransport) ReadSPIFlash(dev string, speedHz int, offset uint32, n int) ([]byte, error) {
	if strings.TrimSpace(dev) == "" {
		return nil, errors.New("busdrv: empty SPI device path")
	}
	if n <= 0 {
		return nil, fmt.Errorf("busdrv: invalid SPI flash read length %d", n)
	}
	if n > MaxSPIFlashReadBytes || uint64(offset)+uint64(n) > uint64(MaxSPIFlashReadBytes) {
		return nil, fmt.Errorf("%w: offset 0x%x len %d", ErrSPITransferTooLarge, offset, n)
	}
	_ = clampSPISpeed(speedHz)
	s.mu.Lock()
	sc := s.scene
	s.mu.Unlock()
	return simReadSPIFlash(sc, offset, n), nil
}

// ListUARTPorts returns simulated Mini UART and USB-UART/USB-JTAG ports for the active scene.
func (s *SimTransport) ListUARTPorts() ([]UARTPortInfo, error) {
	s.mu.Lock()
	sc := s.scene
	s.mu.Unlock()
	return simUARTPortsForScene(sc), nil
}

// OpenUART opens a simulated UART session at port and baud.
func (s *SimTransport) OpenUART(port string, baud int) error {
	if strings.TrimSpace(port) == "" {
		return errors.New("busdrv: empty UART port path")
	}
	if baud < 300 || baud > 4_000_000 {
		return fmt.Errorf("busdrv: unsupported UART baud %d", baud)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uart.open = true
	s.uart.port = port
	s.uart.baud = baud
	s.uart.readOff = 0
	return nil
}

// CloseUART closes the active simulated UART session.
func (s *SimTransport) CloseUART() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uart.open = false
	s.uart.port = ""
	s.uart.baud = 0
	s.uart.echoBuf = nil
	return nil
}

// ReadUART returns scene-appropriate UART payload bytes (or framing-error noise on wrong baud).
func (s *SimTransport) ReadUART(maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.uart.open {
		return nil, ErrUARTClosed
	}
	if len(s.uart.echoBuf) > 0 {
		n := min(maxBytes, len(s.uart.echoBuf))
		out := append([]byte(nil), s.uart.echoBuf[:n]...)
		s.uart.echoBuf = s.uart.echoBuf[n:]
		return out, nil
	}
	s.uart.seqCount++
	chunk := simUARTChunk(s.scene, s.uart.baud, s.uart.seqCount)
	if len(chunk) > maxBytes {
		chunk = chunk[:maxBytes]
	}
	return chunk, nil
}

// WriteUART accepts TX bytes, dispatches SLIP commands when a handler is attached,
// and echoes bytes back in non-streaming bench scenes.
func (s *SimTransport) WriteUART(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.uart.open {
		return 0, ErrUARTClosed
	}
	if len(data) == 0 {
		return 0, nil
	}
	if s.uart.slipHandler != nil && data[0] == 0xC0 {
		if resp := s.uart.slipHandler(s.scene, data); len(resp) > 0 {
			s.uart.echoBuf = append(s.uart.echoBuf, resp...)
		}
		return len(data), nil
	}
	if s.scene == SceneBenchIdle || s.scene == SceneGroveBME280 {
		s.uart.echoBuf = append(s.uart.echoBuf, data...)
	}
	return len(data), nil
}

// SetUARTModemLines records the simulated DTR/RTS modem line state and transition history.
func (s *SimTransport) SetUARTModemLines(dtr, rts bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.uart.open {
		return ErrUARTClosed
	}
	s.uart.dtr = dtr
	s.uart.rts = rts
	const maxModemHistory = 512
	if len(s.uart.modemHistory) >= maxModemHistory {
		s.uart.modemHistory = s.uart.modemHistory[1:]
	}
	s.uart.modemHistory = append(s.uart.modemHistory, ModemLineState{DTR: dtr, RTS: rts})
	return nil
}

// UARTModemState returns the last recorded (dtr, rts) modem line state and total transition count.
func (s *SimTransport) UARTModemState() (dtr, rts bool, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uart.dtr, s.uart.rts, len(s.uart.modemHistory)
}

// UARTModemHistory returns a defensive copy of recorded (DTR, RTS) transitions.
func (s *SimTransport) UARTModemHistory() []ModemLineState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ModemLineState, len(s.uart.modemHistory))
	copy(out, s.uart.modemHistory)
	return out
}

// SetESPSLIPHandler registers an optional SLIP ROM responder for deterministic --sim ESP32 tools.
func (s *SimTransport) SetESPSLIPHandler(fn SimESPSLIPHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uart.slipHandler = fn
}

func simSineRipple(tick uint64, amp float32) float32 {
	return amp * float32(math.Sin(float64(tick)*0.35))
}
