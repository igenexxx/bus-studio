package input

import (
	"encoding/binary"
	"os"
	"testing"
)

func makeEvdevBuf(evType, code uint16, val int32) []byte {
	buf := make([]byte, evdevEventSize)
	binary.LittleEndian.PutUint16(buf[16:18], evType)
	binary.LittleEndian.PutUint16(buf[18:20], code)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(val))
	return buf
}

func TestMapLinuxKeyCode(t *testing.T) {
	tests := []struct {
		code uint16
		want KeyAction
	}{
		{codeEsc, KeyBack},
		{codeQ, KeyQuit},
		{codeTab, KeyTab},
		{code9, KeyTab},
		{code0, KeyTab},
		{codeEnter, KeyEnter},
		{codeSpace, KeySpace},
		{codeUp, KeyUp},
		{codeF, KeyUp},
		{codeDown, KeyDown},
		{codeX, KeyDown},
		{codeLeft, KeyLeft},
		{codeZ, KeyLeft},
		{codeRight, KeyRight},
		{codeC, KeyRight},
		{code4, KeySoft4},
		{code5, KeySoft5},
		{code6, KeySoft6},
		{code7, KeySoft7},
		{code8, KeySoft8},
		{codeR, KeyR},
		{codeH, KeyH},
		{codeBackspace, KeyDel},
		{codeDelete, KeyDel},
		{code1, Key1},
		{codeD, Key1},
		{999, KeyNone},
	}
	for _, tc := range tests {
		if got := MapLinuxKeyCode(tc.code); got != tc.want {
			t.Errorf("MapLinuxKeyCode(%d) = %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestParseEvdevEventAndShiftQWERTY(t *testing.T) {
	if _, ok := ParseEvdevEvent([]byte{1, 2, 3}); ok {
		t.Fatal("short buffer must fail")
	}
	if _, ok := ParseEvdevEvent(makeEvdevBuf(evKey, codeEnter, 0)); ok {
		t.Fatal("release event must be ignored")
	}
	if _, ok := ParseEvdevEvent(makeEvdevBuf(0x00, codeEnter, 1)); ok {
		t.Fatal("non-key event must be ignored")
	}
	if act, ok := ParseEvdevEvent(makeEvdevBuf(evKey, code5, keyValPress)); !ok || act != KeySoft5 {
		t.Fatalf("ParseEvdevEvent(5) = (%v,%v)", act, ok)
	}

	var shift bool
	if _, ok := ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeLeftShift, 1), &shift); ok || !shift {
		t.Fatalf("shift press should set shift=true and emit no key, shift=%v", shift)
	}
	ev, ok := ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeSemicolon, 1), &shift)
	if !ok || ev.Rune != ':' {
		t.Fatalf("Shift+; = (%+v,%v), want ':'", ev, ok)
	}
	ev, ok = ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeA, keyValRepeat), &shift)
	if !ok || ev.Rune != 'A' {
		t.Fatalf("Shift+a = (%+v,%v), want 'A'", ev, ok)
	}
	if _, ok := ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeRightShift, 0), &shift); ok || shift {
		t.Fatalf("shift release should clear shift, shift=%v", shift)
	}
	ev, ok = ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeSlash, 1), &shift)
	if !ok || ev.Rune != '/' {
		t.Fatalf("slash = (%+v,%v), want '/'", ev, ok)
	}
	if MapTextNavKeyCode(codeF) != KeyNone || MapTextNavKeyCode(codeUp) != KeyUp {
		t.Fatal("MapTextNavKeyCode must not map letter F to KeyUp")
	}
	if _, ok := ParseEvdevKeyEvent(makeEvdevBuf(evKey, 999, 1), &shift); ok {
		t.Fatal("unknown keycode should return false")
	}
}

func TestReadEvdevLoopWithPipe(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan KeyAction, 4)
	evCh := make(chan KeyEvent, 4)
	done := make(chan struct{})
	go readEvdevLoop(pr, ch, evCh, done)

	for _, b := range [][]byte{
		makeEvdevBuf(evKey, codeLeftShift, 1),
		makeEvdevBuf(evKey, codeH, 1),
		makeEvdevBuf(evKey, codeLeftShift, 0),
		makeEvdevBuf(evKey, codeEnter, 1),
	} {
		if _, err := pw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	_ = pw.Close()

	ev1 := <-evCh
	if ev1.Rune != 'H' || ev1.Action != KeyH {
		t.Fatalf("ev1 = %+v, want Rune='H' Action=KeyH", ev1)
	}
	ev2 := <-evCh
	if ev2.TextNav != KeyEnter || ev2.Action != KeyEnter {
		t.Fatalf("ev2 = %+v, want Enter", ev2)
	}
	if act := <-ch; act != KeyH {
		t.Fatalf("act1 = %v, want KeyH", act)
	}
	if act := <-ch; act != KeyEnter {
		t.Fatalf("act2 = %v, want KeyEnter", act)
	}
	close(done)
	_ = pr.Close()
}

func TestMapTextNavAndEvdevReaderLifecycle(t *testing.T) {
	navCases := []struct {
		code uint16
		want KeyAction
	}{
		{codeEsc, KeyBack}, {codeEnter, KeyEnter}, {codeTab, KeyTab},
		{codeBackspace, KeyDel}, {codeDelete, KeyDel},
		{codeLeft, KeyLeft}, {codeRight, KeyRight}, {codeUp, KeyUp}, {codeDown, KeyDown},
		{codeA, KeyNone},
	}
	for _, tc := range navCases {
		if got := MapTextNavKeyCode(tc.code); got != tc.want {
			t.Errorf("MapTextNavKeyCode(%d) = %v, want %v", tc.code, got, tc.want)
		}
	}
	if MapLinuxKeyCodeToRune(code1, true) != '!' || MapLinuxKeyCodeToRune(codeDot, false) != '.' || MapLinuxKeyCodeToRune(999, false) != 0 {
		t.Fatal("MapLinuxKeyCodeToRune mismatch")
	}
	if _, ok := ParseEvdevKeyEvent([]byte{1, 2}, nil); ok {
		t.Fatal("short buffer must fail")
	}
	if _, ok := ParseEvdevKeyEvent(makeEvdevBuf(0, codeA, 1), nil); ok {
		t.Fatal("non-EV_KEY must fail")
	}
	if _, ok := ParseEvdevKeyEvent(makeEvdevBuf(evKey, codeA, 0), nil); ok {
		t.Fatal("release event must fail")
	}
	r := StartEvdevReader()
	if r.Events() == nil || r.KeyEvents() == nil {
		t.Fatal("EvdevReader channels must be non-nil")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("EvdevReader.Close error: %v", err)
	}
}
