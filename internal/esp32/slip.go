package esp32

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// SerialLink is the minimal consumer-owned serial transport required by ESP32 ROM and reset operations.
type SerialLink interface {
	ReadUART(max int) ([]byte, error)
	WriteUART([]byte) (int, error)
	SetUARTModemLines(dtr, rts bool) error
}

// RFC 1055 SLIP framing bytes and Espressif ROM packet directions.
const (
	slipEnd    byte = 0xC0
	slipEsc    byte = 0xDB
	slipEscEnd byte = 0xDC
	slipEscEsc byte = 0xDD

	dirRequest  byte = 0x00
	dirResponse byte = 0x01

	romHeaderSize = 8
	checksumSeed  = 0xEF
)

// Read-only and flash-programming Espressif ROM bootloader opcodes.
// SECURITY INVARIANT: OpWriteReg and eFuse write opcodes are intentionally omitted.
const (
	OpFlashBegin    uint8 = 0x02
	OpFlashData     uint8 = 0x03
	OpFlashEnd      uint8 = 0x04
	OpSync          uint8 = 0x08
	OpReadReg       uint8 = 0x0A
	OpSPISetParams  uint8 = 0x0B
	OpSPIAttach     uint8 = 0x0D
	OpReadFlashSlow uint8 = 0x0E
	OpChangeBaud    uint8 = 0x0F
	OpSPIFlashMD5   uint8 = 0x13
)

// Sentinel errors returned by the pure-Go ESP32 protocol stack.
var (
	ErrNilLink          = errors.New("esp32: nil serial link")
	ErrSLIPTruncated    = errors.New("esp32: truncated or empty SLIP frame")
	ErrSLIPEscape       = errors.New("esp32: invalid SLIP escape sequence")
	ErrInvalidResponse  = errors.New("esp32: malformed ROM response packet")
	ErrROMCommandFailed = errors.New("esp32: ROM command returned non-zero status")
	ErrSyncFailed       = errors.New("esp32: ROM bootloader sync failed")
	ErrTimeout          = errors.New("esp32: ROM response timed out")
	ErrSafetyGate       = errors.New("esp32: flash write requires confirm_hw and confirm_flash")
	ErrInvalidFirmware  = errors.New("esp32: firmware image missing 0xE9 ESP magic header")
	ErrTransferTooLarge = errors.New("esp32: flash transfer exceeds 16 MiB safety cap")
)

// ROMResponse represents one parsed Espressif ROM bootloader response packet.
type ROMResponse struct {
	Op      uint8
	Value   uint32
	Data    []byte
	Status  uint8
	ErrCode uint8
}

// EncodeSLIP wraps payload in RFC 1055 SLIP delimiters (0xC0) with 0xDB escaping.
func EncodeSLIP(payload []byte) []byte {
	out := make([]byte, 0, len(payload)+8)
	out = append(out, slipEnd)
	for _, b := range payload {
		switch b {
		case slipEnd:
			out = append(out, slipEsc, slipEscEnd)
		case slipEsc:
			out = append(out, slipEsc, slipEscEsc)
		default:
			out = append(out, b)
		}
	}
	out = append(out, slipEnd)
	return out
}

// DecodeSLIP extracts and unescapes the first complete RFC 1055 SLIP frame from frame.
func DecodeSLIP(frame []byte) ([]byte, error) {
	start := findSLIPStart(frame)
	if start < 0 {
		return nil, ErrSLIPTruncated
	}
	out := make([]byte, 0, len(frame)-start)
	for i := start; i < len(frame); i++ {
		switch b := frame[i]; b {
		case slipEnd:
			if len(out) == 0 {
				return nil, ErrSLIPTruncated
			}
			return out, nil
		case slipEsc:
			i++
			if i >= len(frame) {
				return nil, ErrSLIPEscape
			}
			if frame[i] == slipEscEnd {
				out = append(out, slipEnd)
			} else if frame[i] == slipEscEsc {
				out = append(out, slipEsc)
			} else {
				return nil, fmt.Errorf("%w: 0x%02x", ErrSLIPEscape, frame[i])
			}
		default:
			out = append(out, b)
		}
	}
	return nil, ErrSLIPTruncated
}

func findSLIPStart(frame []byte) int {
	for i, b := range frame {
		if b == slipEnd {
			for i < len(frame) && frame[i] == slipEnd {
				i++
			}
			if i < len(frame) {
				return i
			}
			return -1
		}
	}
	return -1
}

// XORChecksum computes the Espressif ROM bootloader XOR checksum seeded with 0xEF.
func XORChecksum(data []byte) uint32 {
	cs := byte(checksumSeed)
	for _, b := range data {
		cs ^= b
	}
	return uint32(cs)
}

// BuildCommand encodes an Espressif ROM command packet into a complete SLIP frame.
func BuildCommand(op uint8, data []byte, checksum uint32) []byte {
	pkt := make([]byte, romHeaderSize+len(data))
	pkt[0] = dirRequest
	pkt[1] = op
	binary.LittleEndian.PutUint16(pkt[2:4], uint16(len(data)))
	binary.LittleEndian.PutUint32(pkt[4:8], checksum)
	copy(pkt[romHeaderSize:], data)
	return EncodeSLIP(pkt)
}

// ParseResponse decodes a SLIP-framed Espressif ROM response packet.
func ParseResponse(slipFrame []byte) (ROMResponse, error) {
	raw, err := DecodeSLIP(slipFrame)
	if err != nil {
		return ROMResponse{}, err
	}
	if len(raw) < romHeaderSize {
		return ROMResponse{}, fmt.Errorf("%w: len=%d", ErrInvalidResponse, len(raw))
	}
	if raw[0] != dirResponse {
		return ROMResponse{}, fmt.Errorf("%w: dir=0x%02x", ErrInvalidResponse, raw[0])
	}
	size := int(binary.LittleEndian.Uint16(raw[2:4]))
	val := binary.LittleEndian.Uint32(raw[4:8])
	body := raw[romHeaderSize:]
	if len(body) < size {
		return ROMResponse{}, fmt.Errorf("%w: payload=%d want=%d", ErrInvalidResponse, len(body), size)
	}
	body = body[:size]
	resp := ROMResponse{Op: raw[1], Value: val}
	// ESP32-S3 ROM appends a 4-byte status trailer [status, err, pad, pad] where pad
	// bytes may be 0xFF (observed on real ESP32-S3 SPI_ATTACH 0x0D), while ESP32 classic
	// and stub flashers append a 2-byte [status, err] trailer.
	switch {
	case len(body) == 4 && body[0] == 0 && body[1] == 0:
		resp.Status = body[0]
		resp.ErrCode = body[1]
	case len(body) > 4 && len(body)%4 == 0 &&
		body[len(body)-4] == 0 && body[len(body)-3] == 0 &&
		(body[len(body)-2] != 0 || body[len(body)-1] != 0):
		statusOff := len(body) - 4
		resp.Status = body[statusOff]
		resp.ErrCode = body[statusOff+1]
		resp.Data = append([]byte(nil), body[:statusOff]...)
	case len(body) >= 2:
		statusOff := len(body) - 2
		resp.Status = body[statusOff]
		resp.ErrCode = body[statusOff+1]
		if statusOff > 0 {
			resp.Data = append([]byte(nil), body[:statusOff]...)
		}
	}
	if resp.Status != 0 {
		return resp, fmt.Errorf("%w: op=0x%02x status=0x%02x err=0x%02x",
			ErrROMCommandFailed, resp.Op, resp.Status, resp.ErrCode)
	}
	return resp, nil
}

// Sync performs the canonical Espressif ROM SLIP bootloader handshake (OpSync 0x08).
func Sync(link SerialLink, timeout time.Duration) error {
	if link == nil {
		return ErrNilLink
	}
	if timeout <= 0 {
		timeout = 500 * time.Millisecond
	}
	var payload [36]byte
	payload[0], payload[1], payload[2], payload[3] = 0x07, 0x07, 0x12, 0x20
	for i := 4; i < len(payload); i++ {
		payload[i] = 0x55
	}
	deadline := time.Now().Add(timeout)
	for attempt := range 4 {
		rem := time.Until(deadline)
		if rem <= 0 && attempt > 0 {
			break
		}
		stepTimeout := max(rem/2, 50*time.Millisecond)
		resp, err := exchangeCommand(link, OpSync, payload[:], 0, stepTimeout)
		if err == nil && resp.Op == OpSync {
			return nil
		}
	}
	return ErrSyncFailed
}

// ReadReg reads one 32-bit hardware register via read-only OpReadReg (0x0A).
func ReadReg(link SerialLink, addr uint32, timeout time.Duration) (uint32, error) {
	if link == nil {
		return 0, ErrNilLink
	}
	var arg [4]byte
	binary.LittleEndian.PutUint32(arg[:], addr)
	resp, err := exchangeCommand(link, OpReadReg, arg[:], 0, timeout)
	if err != nil {
		return 0, err
	}
	return resp.Value, nil
}

func exchangeCommand(link SerialLink, op uint8, data []byte, checksum uint32, timeout time.Duration) (ROMResponse, error) {
	if timeout <= 0 {
		timeout = 300 * time.Millisecond
	}
	if _, err := link.WriteUART(BuildCommand(op, data, checksum)); err != nil {
		return ROMResponse{}, fmt.Errorf("esp32: write op 0x%02x: %w", op, err)
	}
	deadline := time.Now().Add(timeout)
	var rx []byte
	for {
		chunk, err := link.ReadUART(1024)
		if err != nil {
			return ROMResponse{}, fmt.Errorf("esp32: read op 0x%02x: %w", op, err)
		}
		if len(chunk) > 0 {
			rx = append(rx, chunk...)
		}
		for {
			resp, rest, ok, parseErr := extractNextResponse(rx)
			if !ok {
				rx = rest
				break
			}
			rx = rest
			if parseErr != nil {
				return resp, parseErr
			}
			if resp.Op == op {
				return resp, nil
			}
		}
		if time.Now().After(deadline) {
			return ROMResponse{}, fmt.Errorf("%w: op 0x%02x", ErrTimeout, op)
		}
		time.Sleep(time.Millisecond)
	}
}

func extractNextResponse(buf []byte) (ROMResponse, []byte, bool, error) {
	start := -1
	for i, b := range buf {
		if b == slipEnd {
			start = i
			break
		}
	}
	if start < 0 {
		return ROMResponse{}, nil, false, nil
	}
	pos := start + 1
	for pos < len(buf) && buf[pos] == slipEnd {
		start = pos
		pos++
	}
	for i := pos; i < len(buf); i++ {
		if buf[i] == slipEnd {
			resp, err := ParseResponse(buf[start : i+1])
			return resp, buf[i+1:], true, err
		}
	}
	return ROMResponse{}, buf[start:], false, nil
}
