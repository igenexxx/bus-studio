package busdrv

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
	"unsafe"
)

const (
	gpioV2NameSize       = 32
	gpioV2LinesMax       = 64
	gpioV2LineNumAttrs   = 10
	gpioV2EventBytes     = 48
	maxLogicCaptureLines = 8

	// Linux GPIO character device v2 ioctl codes (_IOWR(0xB4, nr, sizeof)).
	gpioV2GetLineInfoIoctl   = 0xC100B405
	gpioV2GetLineIoctl       = 0xC250B407
	gpioV2LineGetValuesIoctl = 0xC010B40E
	gpioV2LineSetValuesIoctl = 0xC010B40F

	gpioV2LineFlagUsed        = uint64(1 << 0)
	gpioV2LineFlagInput       = uint64(1 << 2)
	gpioV2LineFlagOutput      = uint64(1 << 3)
	gpioV2LineFlagEdgeRising  = uint64(1 << 4)
	gpioV2LineFlagEdgeFalling = uint64(1 << 5)
	gpioV2LineFlagEdgeBoth    = gpioV2LineFlagEdgeRising | gpioV2LineFlagEdgeFalling

	gpioV2EventRisingEdge  = 1
	gpioV2EventFallingEdge = 2
)

type gpioV2LineAttribute struct {
	id      uint32
	padding uint32
	val     uint64
}

type gpioV2LineConfigAttribute struct {
	attr gpioV2LineAttribute
	mask uint64
}

type gpioV2LineConfig struct {
	flags    uint64
	numAttrs uint32
	padding  [5]uint32
	attrs    [gpioV2LineNumAttrs]gpioV2LineConfigAttribute
}

type gpioV2LineRequest struct {
	offsets         [gpioV2LinesMax]uint32
	consumer        [gpioV2NameSize]byte
	config          gpioV2LineConfig
	numLines        uint32
	eventBufferSize uint32
	padding         [5]uint32
	fd              int32
}

type gpioV2LineInfo struct {
	name     [gpioV2NameSize]byte
	consumer [gpioV2NameSize]byte
	offset   uint32
	numAttrs uint32
	flags    uint64
	attrs    [gpioV2LineNumAttrs]gpioV2LineAttribute
	padding  [4]uint32
}

type gpioV2LineValues struct {
	bits uint64
	mask uint64
}

// ReadGPIOPins queries GPIO_V2_GET_LINEINFO_IOCTL across BCM2837 lines 0..27 on /dev/gpiochip0.
func (t *LinuxTransport) ReadGPIOPins() ([]GPIOPinState, error) {
	t.gpio.mu.Lock()
	defer t.gpio.mu.Unlock()

	chipPath := filepath.Join(t.paths.DevRoot, "gpiochip0")
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("busdrv: open %s: %w", chipPath, err)
	}
	defer chip.Close()

	pins := make([]GPIOPinState, 0, NumBCMUserBankLines)
	for line := range NumBCMUserBankLines {
		info := gpioV2LineInfo{offset: uint32(line)}
		if errno := t.ioctl(chip.Fd(), gpioV2GetLineInfoIoctl, unsafe.Pointer(&info), 0); errno != 0 {
			return nil, fmt.Errorf("busdrv: gpio lineinfo %d: %w", line, errno)
		}
		st := GPIOPinState{
			Chip:      "gpiochip0",
			Line:      line,
			Name:      cStringOrDefault(info.name[:], GPIOPinName(line)),
			IsOutput:  (info.flags & gpioV2LineFlagOutput) != 0,
			Consumer:  cStringOrDefault(info.consumer[:], ""),
			Protected: !IsSafeUserGPIO(line),
		}
		st.Value = t.readLineValueLocked(chip.Fd(), line, info.flags)
		pins = append(pins, st)
	}
	return pins, nil
}

func (t *LinuxTransport) readLineValueLocked(chipFD uintptr, line int, flags uint64) uint8 {
	if v, held := t.gpio.outValue[line]; held {
		return v
	}
	if !IsSafeUserGPIO(line) || (flags&gpioV2LineFlagUsed) != 0 {
		return 0
	}
	req := gpioV2LineRequest{
		numLines: 1,
		config:   gpioV2LineConfig{flags: gpioV2LineFlagInput},
	}
	req.offsets[0] = uint32(line)
	copy(req.consumer[:], "bus-studio-rd")
	if errno := t.ioctl(chipFD, gpioV2GetLineIoctl, unsafe.Pointer(&req), 0); errno != 0 || req.fd < 0 {
		return 0
	}
	defer syscall.Close(int(req.fd))
	vals := gpioV2LineValues{mask: 1}
	if errno := t.ioctl(uintptr(req.fd), gpioV2LineGetValuesIoctl, unsafe.Pointer(&vals), 0); errno != 0 {
		return 0
	}
	return uint8(vals.bits & 1)
}

// SetGPIOPin drives one safe user BCM2837 GPIO line high or low.
// Enforces the Protected Pin Safety Invariant: only {5,16,22,23,26,27} are writable.
func (t *LinuxTransport) SetGPIOPin(line int, high bool) error {
	if err := ValidateWritableGPIO(line); err != nil {
		return err
	}
	t.gpio.mu.Lock()
	defer t.gpio.mu.Unlock()

	lineFD, err := t.ensureOutputLineFDLocked(line)
	if err != nil {
		return err
	}
	val := uint64(0)
	if high {
		val = 1
	}
	vals := gpioV2LineValues{bits: val, mask: 1}
	if errno := t.ioctl(uintptr(lineFD), gpioV2LineSetValuesIoctl, unsafe.Pointer(&vals), 0); errno != 0 {
		return fmt.Errorf("busdrv: set GPIO%d=%v: %w", line, high, errno)
	}
	t.gpio.outValue[line] = uint8(val)
	return nil
}

func (t *LinuxTransport) ensureOutputLineFDLocked(line int) (int, error) {
	if fd, ok := t.gpio.outFDs[line]; ok {
		return fd, nil
	}
	chipPath := filepath.Join(t.paths.DevRoot, "gpiochip0")
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return -1, fmt.Errorf("busdrv: open %s: %w", chipPath, err)
	}
	defer chip.Close()

	req := gpioV2LineRequest{
		numLines: 1,
		config:   gpioV2LineConfig{flags: gpioV2LineFlagOutput},
	}
	req.offsets[0] = uint32(line)
	copy(req.consumer[:], "bus-studio-out")
	if errno := t.ioctl(chip.Fd(), gpioV2GetLineIoctl, unsafe.Pointer(&req), 0); errno != 0 {
		return -1, fmt.Errorf("busdrv: request output GPIO%d: %w", line, errno)
	}
	t.gpio.outFDs[line] = int(req.fd)
	return int(req.fd), nil
}

func (t *LinuxTransport) releaseAllGPIOLines() {
	t.gpio.mu.Lock()
	defer t.gpio.mu.Unlock()
	for line, fd := range t.gpio.outFDs {
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
		delete(t.gpio.outFDs, line)
		delete(t.gpio.outValue, line)
	}
}

// CaptureLogicEdges subscribes to GPIO_V2_LINE_FLAG_EDGE_BOTH events on lines
// and collects nanosecond-timestamped LogicEdge transitions until duration or maxEdges.
func (t *LinuxTransport) CaptureLogicEdges(lines []int, duration time.Duration, maxEdges int) ([]LogicEdge, error) {
	if len(lines) == 0 || len(lines) > maxLogicCaptureLines {
		return nil, fmt.Errorf("busdrv: logic capture requires 1..%d lines", maxLogicCaptureLines)
	}
	if duration <= 0 {
		duration = 250 * time.Millisecond
	}
	if maxEdges <= 0 {
		maxEdges = 4096
	}
	lineToChan := make(map[uint32]uint8, len(lines))
	req := gpioV2LineRequest{
		numLines:        uint32(len(lines)),
		eventBufferSize: uint32(min(maxEdges, 1024)),
		config:          gpioV2LineConfig{flags: gpioV2LineFlagInput | gpioV2LineFlagEdgeBoth},
	}
	copy(req.consumer[:], "bus-studio-la")
	for i, line := range lines {
		if line < 0 || line >= NumBCMUserBankLines {
			return nil, fmt.Errorf("%w: GPIO%d", ErrProtectedPin, line)
		}
		req.offsets[i] = uint32(line)
		lineToChan[uint32(line)] = uint8(i)
	}

	t.gpio.mu.Lock()
	defer t.gpio.mu.Unlock()

	chipPath := filepath.Join(t.paths.DevRoot, "gpiochip0")
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("busdrv: open %s: %w", chipPath, err)
	}
	defer chip.Close()

	if errno := t.ioctl(chip.Fd(), gpioV2GetLineIoctl, unsafe.Pointer(&req), 0); errno != 0 {
		return nil, fmt.Errorf("busdrv: request logic lines: %w", errno)
	}
	evFD := int(req.fd)
	defer syscall.Close(evFD)
	_ = syscall.SetNonblock(evFD, true)

	return readGPIOEdgeLoop(evFD, lineToChan, duration, maxEdges)
}

func readGPIOEdgeLoop(fd int, lineToChan map[uint32]uint8, duration time.Duration, maxEdges int) ([]LogicEdge, error) {
	edges := make([]LogicEdge, 0, min(maxEdges, 256))
	buf := make([]byte, gpioV2EventBytes*32)
	deadline := time.Now().Add(duration)
	for len(edges) < maxEdges && time.Now().Before(deadline) {
		n, err := syscall.Read(fd, buf)
		if err != nil {
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
				time.Sleep(time.Millisecond)
				continue
			}
			return edges, fmt.Errorf("busdrv: read gpio edge events: %w", err)
		}
		if n == 0 {
			break
		}
		edges = decodeGPIOEdgeEvents(buf[:n], lineToChan, edges, maxEdges)
	}
	slices.SortFunc(edges, func(a, b LogicEdge) int {
		if c := cmp.Compare(a.TimestampNs, b.TimestampNs); c != 0 {
			return c
		}
		return cmp.Compare(a.Channel, b.Channel)
	})
	return edges, nil
}

func decodeGPIOEdgeEvents(raw []byte, lineToChan map[uint32]uint8, dst []LogicEdge, maxEdges int) []LogicEdge {
	for off := 0; off+gpioV2EventBytes <= len(raw) && len(dst) < maxEdges; off += gpioV2EventBytes {
		ts := binary.LittleEndian.Uint64(raw[off : off+8])
		id := binary.LittleEndian.Uint32(raw[off+8 : off+12])
		offset := binary.LittleEndian.Uint32(raw[off+12 : off+16])
		ch, ok := lineToChan[offset]
		if !ok {
			continue
		}
		var lvl uint8
		if id == gpioV2EventRisingEdge {
			lvl = 1
		}
		dst = append(dst, LogicEdge{
			TimestampNs: int64(ts),
			Channel:     ch,
			Level:       lvl,
		})
	}
	return dst
}

func cStringOrDefault(raw []byte, fallback string) string {
	if idx := bytes.IndexByte(raw, 0); idx >= 0 {
		raw = raw[:idx]
	}
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}
