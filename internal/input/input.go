package input

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// KeyAction represents a high-level CardputerZero keyboard action.
type KeyAction int

const (
	KeyNone KeyAction = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyBack
	KeyQuit
	KeyTab
	KeySoft4
	KeySoft5
	KeySoft6
	KeySoft7
	KeySoft8
	KeyR
	KeyH
	KeySpace
	KeyDel
	Key1
)

const (
	evKey          uint16 = 0x01
	keyValPress    int32  = 1
	keyValRepeat   int32  = 2
	evdevEventSize        = 24
	evdevChanBuf          = 32

	codeEsc       uint16 = 1
	code1         uint16 = 2
	code4         uint16 = 5
	code5         uint16 = 6
	code6         uint16 = 7
	code7         uint16 = 8
	code8         uint16 = 9
	code9         uint16 = 10
	code0         uint16 = 11
	codeBackspace uint16 = 14
	codeTab       uint16 = 15
	codeQ         uint16 = 16
	codeR         uint16 = 19
	codeEnter     uint16 = 28
	codeD         uint16 = 32
	codeF         uint16 = 33
	codeH         uint16 = 35
	codeZ         uint16 = 44
	codeX         uint16 = 45
	codeC         uint16 = 46
	codeSpace     uint16 = 57
	codeUp        uint16 = 103
	codeLeft      uint16 = 105
	codeRight     uint16 = 106
	codeDown      uint16 = 108
	codeDelete    uint16 = 111
)

// KeyEvent carries both navigation KeyAction and raw text-mode character/navigation fields.
type KeyEvent struct {
	Action  KeyAction
	TextNav KeyAction
	Rune    rune
}

// Reader provides an event channel of keyboard actions and a cleanup method.
type Reader interface {
	Events() <-chan KeyAction
	Close() error
}

// EventReader is an optional interface implemented by readers supporting full QWERTY text input.
type EventReader interface {
	Reader
	KeyEvents() <-chan KeyEvent
}

// MapLinuxKeyCode converts a Linux evdev keycode into a CardputerZero KeyAction.
func MapLinuxKeyCode(code uint16) KeyAction {
	switch code {
	case codeEsc:
		return KeyBack
	case codeQ:
		return KeyQuit
	case codeTab, code9, code0:
		return KeyTab
	case codeEnter:
		return KeyEnter
	case codeSpace:
		return KeySpace
	case codeUp, codeF:
		return KeyUp
	case codeDown, codeX:
		return KeyDown
	case codeLeft, codeZ:
		return KeyLeft
	case codeRight, codeC:
		return KeyRight
	case code4:
		return KeySoft4
	case code5:
		return KeySoft5
	case code6:
		return KeySoft6
	case code7:
		return KeySoft7
	case code8:
		return KeySoft8
	case codeR:
		return KeyR
	case codeH:
		return KeyH
	case codeDelete, codeBackspace:
		return KeyDel
	case code1, codeD:
		return Key1
	default:
		return KeyNone
	}
}

// ParseEvdevEvent decodes a 24-byte Linux input_event buffer into a KeyAction.
func ParseEvdevEvent(buf []byte) (KeyAction, bool) {
	if len(buf) < evdevEventSize {
		return KeyNone, false
	}
	evType := binary.LittleEndian.Uint16(buf[16:18])
	evCode := binary.LittleEndian.Uint16(buf[18:20])
	evVal := int32(binary.LittleEndian.Uint32(buf[20:24]))
	if evType != evKey || (evVal != keyValPress && evVal != keyValRepeat) {
		return KeyNone, false
	}
	act := MapLinuxKeyCode(evCode)
	return act, act != KeyNone
}

// ParseEvdevKeyEvent decodes a 24-byte Linux input_event buffer into a full KeyEvent,
// updating shiftState on Shift press/release.
func ParseEvdevKeyEvent(buf []byte, shiftState *bool) (KeyEvent, bool) {
	if len(buf) < evdevEventSize {
		return KeyEvent{}, false
	}
	evType := binary.LittleEndian.Uint16(buf[16:18])
	evCode := binary.LittleEndian.Uint16(buf[18:20])
	evVal := int32(binary.LittleEndian.Uint32(buf[20:24]))
	if evType != evKey {
		return KeyEvent{}, false
	}
	if IsShiftKeyCode(evCode) {
		if shiftState != nil {
			*shiftState = evVal != 0
		}
		return KeyEvent{}, false
	}
	if evVal != keyValPress && evVal != keyValRepeat {
		return KeyEvent{}, false
	}
	shift := shiftState != nil && *shiftState
	ev := KeyEvent{
		Action:  MapLinuxKeyCode(evCode),
		TextNav: MapTextNavKeyCode(evCode),
		Rune:    MapLinuxKeyCodeToRune(evCode, shift),
	}
	if ev.Action == KeyNone && ev.TextNav == KeyNone && ev.Rune == 0 {
		return KeyEvent{}, false
	}
	return ev, true
}

// EvdevReader reads CardputerZero TCA8418 keyboard events from /dev/input/event*.
type EvdevReader struct {
	ch    chan KeyAction
	evCh  chan KeyEvent
	done  chan struct{}
	files []*os.File
	once  sync.Once
}

// StartEvdevReader opens CardputerZero keyboard evdev nodes and starts background readers.
func StartEvdevReader() *EvdevReader {
	r := &EvdevReader{
		ch:   make(chan KeyAction, evdevChanBuf),
		evCh: make(chan KeyEvent, evdevChanBuf),
		done: make(chan struct{}),
	}
	for _, p := range findKeyboardEvdevPaths() {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		r.files = append(r.files, f)
		go readEvdevLoop(f, r.ch, r.evCh, r.done)
	}
	return r
}

// Events returns the read-only KeyAction stream.
func (r *EvdevReader) Events() <-chan KeyAction { return r.ch }

// KeyEvents returns the full KeyEvent stream (navigation + Shift-aware printable runes).
func (r *EvdevReader) KeyEvents() <-chan KeyEvent { return r.evCh }

// Close stops all evdev reader goroutines and closes opened device files.
func (r *EvdevReader) Close() error {
	r.once.Do(func() {
		close(r.done)
		for _, f := range r.files {
			_ = f.Close()
		}
	})
	return nil
}

func readEvdevLoop(dev *os.File, ch chan<- KeyAction, evCh chan<- KeyEvent, done <-chan struct{}) {
	buf := make([]byte, evdevEventSize)
	shift := false
	for {
		select {
		case <-done:
			return
		default:
		}
		n, err := dev.Read(buf)
		if err != nil || n < evdevEventSize {
			return
		}
		if ev, ok := ParseEvdevKeyEvent(buf[:n], &shift); ok {
			select {
			case evCh <- ev:
			default:
			}
			if ev.Action != KeyNone {
				select {
				case ch <- ev.Action:
				default:
				}
			}
		}
	}
}

func findKeyboardEvdevPaths() []string {
	var candidates []string
	for _, pat := range []string{
		"/dev/input/by-path/*i2c*-event",
		"/dev/input/by-id/*kbd*",
		"/dev/input/event*",
	} {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			real, err := filepath.EvalSymlinks(m)
			if err != nil {
				real = m
			}
			if !strings.Contains(real, "mouse") && !slices.Contains(candidates, real) {
				candidates = append(candidates, real)
			}
		}
	}
	return candidates
}
