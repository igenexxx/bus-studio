package esp32

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	// MaxFlashTransferBytes caps ESP32 flash backups and writes to 16 MiB for RAM safety.
	MaxFlashTransferBytes = 16 * 1024 * 1024
	// FlashBlockSize is the standard Espressif ROM FLASH_DATA payload chunk size.
	FlashBlockSize = 1024
	// ReadFlashBlockSize is the 64-byte chunk size expected by Espressif ROM OpReadFlashSlow (0x0E).
	ReadFlashBlockSize = 64
	// ESPImageMagic is the mandatory first byte of an ESP32/ESP32-S3 executable firmware image.
	ESPImageMagic byte = 0xE9
)

// BackupResult holds a bounded flash readback payload and its SHA-256 digest.
type BackupResult struct {
	Offset    uint32 `json:"offset"`
	Length    uint32 `json:"length"`
	SHA256Hex string `json:"sha256_hex"`
	Data      []byte `json:"-"`
}

// FlashOptions configures a safety-gated ESP32 ROM flash write operation.
type FlashOptions struct {
	Offset       uint32
	Data         []byte
	VerifyMD5    bool
	AllowRaw     bool
	ConfirmHW    bool
	ConfirmFlash bool
	RebootAfter  bool
}

// FlashResult summarizes one completed flash programming operation.
type FlashResult struct {
	Offset       uint32 `json:"offset"`
	BytesWritten int    `json:"bytes_written"`
	Blocks       int    `json:"blocks"`
	MD5Hex       string `json:"md5_hex"`
	Verified     bool   `json:"verified"`
}

// BackupFlash reads length bytes (capped <= 16 MiB) starting at offset via OpReadFlashSlow.
func BackupFlash(link SerialLink, offset, length uint32, progressFn func(done, total uint32)) (BackupResult, error) {
	if link == nil {
		return BackupResult{}, ErrNilLink
	}
	if length == 0 || length > MaxFlashTransferBytes || uint64(offset)+uint64(length) > MaxFlashTransferBytes {
		return BackupResult{}, fmt.Errorf("%w: offset=0x%x len=%d", ErrTransferTooLarge, offset, length)
	}
	if err := spiAttach(link); err != nil {
		return BackupResult{}, err
	}
	out := make([]byte, 0, length)
	var done uint32
	for done < length {
		chunkLen := min(uint32(ReadFlashBlockSize), length-done)
		var args [8]byte
		binary.LittleEndian.PutUint32(args[0:4], offset+done)
		binary.LittleEndian.PutUint32(args[4:8], chunkLen)

		resp, err := exchangeCommand(link, OpReadFlashSlow, args[:], 0, 500*time.Millisecond)
		if err != nil {
			return BackupResult{}, fmt.Errorf("esp32: read flash @0x%x: %w", offset+done, err)
		}
		if len(resp.Data) == 0 {
			return BackupResult{}, fmt.Errorf("%w: empty flash chunk @0x%x", ErrInvalidResponse, offset+done)
		}
		take := min(len(resp.Data), int(chunkLen))
		out = append(out, resp.Data[:take]...)
		done += uint32(take)
		if progressFn != nil {
			progressFn(done, length)
		}
	}
	sum := sha256.Sum256(out)
	return BackupResult{
		Offset:    offset,
		Length:    uint32(len(out)),
		SHA256Hex: hex.EncodeToString(sum[:]),
		Data:      out,
	}, nil
}

// FlashBinary writes opts.Data to ESP32 flash via FLASH_BEGIN/FLASH_DATA/SPI_FLASH_MD5/FLASH_END.
// Enforces ConfirmHW && ConfirmFlash, non-empty <= 16 MiB bounds, and 0xE9 magic unless AllowRaw.
func FlashBinary(link SerialLink, opts FlashOptions, progressFn func(done, total int)) (FlashResult, error) {
	if err := validateFlashOptions(link, opts); err != nil {
		return FlashResult{}, err
	}
	if err := spiAttach(link); err != nil {
		return FlashResult{}, err
	}
	total := len(opts.Data)
	numBlocks := (total + FlashBlockSize - 1) / FlashBlockSize

	if err := flashBegin(link, uint32(total), uint32(numBlocks), FlashBlockSize, opts.Offset); err != nil {
		return FlashResult{}, err
	}
	if err := streamFlashBlocks(link, opts.Data, numBlocks, progressFn); err != nil {
		return FlashResult{}, err
	}
	wantMD5 := md5.Sum(opts.Data)
	wantHex := hex.EncodeToString(wantMD5[:])
	verified := false
	if opts.VerifyMD5 {
		if err := verifyFlashMD5(link, opts.Offset, uint32(total), wantHex); err != nil {
			return FlashResult{}, err
		}
		verified = true
	}
	if err := flashEnd(link, opts.RebootAfter); err != nil {
		return FlashResult{}, err
	}
	return FlashResult{
		Offset:       opts.Offset,
		BytesWritten: total,
		Blocks:       numBlocks,
		MD5Hex:       wantHex,
		Verified:     verified,
	}, nil
}

func validateFlashOptions(link SerialLink, opts FlashOptions) error {
	if link == nil {
		return ErrNilLink
	}
	if !opts.ConfirmHW || !opts.ConfirmFlash {
		return ErrSafetyGate
	}
	if len(opts.Data) == 0 || len(opts.Data) > MaxFlashTransferBytes ||
		uint64(opts.Offset)+uint64(len(opts.Data)) > MaxFlashTransferBytes {
		return fmt.Errorf("%w: offset=0x%x len=%d", ErrTransferTooLarge, opts.Offset, len(opts.Data))
	}
	if !opts.AllowRaw && opts.Data[0] != ESPImageMagic {
		return fmt.Errorf("%w: got 0x%02x", ErrInvalidFirmware, opts.Data[0])
	}
	return nil
}

func spiAttach(link SerialLink) error {
	var zero8 [8]byte
	_, err := exchangeCommand(link, OpSPIAttach, zero8[:], 0, 400*time.Millisecond)
	if err != nil {
		return fmt.Errorf("esp32: SPI_ATTACH: %w", err)
	}
	return nil
}

func flashBegin(link SerialLink, size, numBlocks, blockSize, offset uint32) error {
	var args [16]byte
	binary.LittleEndian.PutUint32(args[0:4], size)
	binary.LittleEndian.PutUint32(args[4:8], numBlocks)
	binary.LittleEndian.PutUint32(args[8:12], blockSize)
	binary.LittleEndian.PutUint32(args[12:16], offset)
	if _, err := exchangeCommand(link, OpFlashBegin, args[:], 0, 800*time.Millisecond); err != nil {
		return fmt.Errorf("esp32: FLASH_BEGIN: %w", err)
	}
	return nil
}

func streamFlashBlocks(link SerialLink, data []byte, numBlocks int, progressFn func(done, total int)) error {
	pkt := make([]byte, 16+FlashBlockSize)
	for seq := range numBlocks {
		start := seq * FlashBlockSize
		end := min(start+FlashBlockSize, len(data))
		block := pkt[16:]
		for i := range block {
			block[i] = 0xFF
		}
		copy(block, data[start:end])

		binary.LittleEndian.PutUint32(pkt[0:4], uint32(FlashBlockSize))
		binary.LittleEndian.PutUint32(pkt[4:8], uint32(seq))
		binary.LittleEndian.PutUint32(pkt[8:12], 0)
		binary.LittleEndian.PutUint32(pkt[12:16], 0)

		cs := XORChecksum(block)
		if _, err := exchangeCommand(link, OpFlashData, pkt, cs, 800*time.Millisecond); err != nil {
			return fmt.Errorf("esp32: FLASH_DATA block %d: %w", seq, err)
		}
		if progressFn != nil {
			progressFn(end, len(data))
		}
	}
	return nil
}

func verifyFlashMD5(link SerialLink, offset, length uint32, wantHex string) error {
	var args [16]byte
	binary.LittleEndian.PutUint32(args[0:4], offset)
	binary.LittleEndian.PutUint32(args[4:8], length)
	resp, err := exchangeCommand(link, OpSPIFlashMD5, args[:], 0, 800*time.Millisecond)
	if err != nil {
		return fmt.Errorf("esp32: SPI_FLASH_MD5: %w", err)
	}
	gotHex := decodeROMMD5(resp.Data)
	if !strings.EqualFold(gotHex, wantHex) {
		return fmt.Errorf("esp32: MD5 mismatch: device=%s want=%s", gotHex, wantHex)
	}
	return nil
}

func decodeROMMD5(data []byte) string {
	if len(data) == 32 {
		return strings.ToLower(string(data))
	}
	if len(data) >= 16 {
		return hex.EncodeToString(data[:16])
	}
	return ""
}

func flashEnd(link SerialLink, reboot bool) error {
	var args [4]byte
	if !reboot {
		binary.LittleEndian.PutUint32(args[:], 1) // 1 = stay in ROM, 0 = reboot to app
	}
	if _, err := exchangeCommand(link, OpFlashEnd, args[:], 0, 400*time.Millisecond); err != nil {
		return fmt.Errorf("esp32: FLASH_END: %w", err)
	}
	return nil
}
