package busdrv

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	// SPI_IOC_MESSAGE(1) = _IOW('k', 0, 32) on Linux.
	spiIOCMessage1      = 0x40206b00
	spiIOCWrMode        = 0x40016b01
	spiIOCWrBitsPerWord = 0x40016b03
	spiIOCWrMaxSpeedHz  = 0x40046b04

	spiDefaultSpeedHz = 1_000_000
	spiMinSpeedHz     = 100_000
	spiMaxSpeedHz     = 10_000_000
	spiChunkBytes     = 4096

	// Strictly read-only SPI NOR flash commands (write/erase opcodes are intentionally absent).
	spiCmdRead      = 0x03
	spiCmdStatusReg = 0x05
	spiCmdJEDECID   = 0x9F
)

// spiIOCTransfer matches Linux struct spi_ioc_transfer (32 bytes).
type spiIOCTransfer struct {
	txBuf       uint64
	rxBuf       uint64
	length      uint32
	speedHz     uint32
	delayUsecs  uint16
	bitsPerWord uint8
	csChange    uint8
	txNBits     uint8
	rxNBits     uint8
	wordDelay   uint8
	pad         uint8
}

// ReadSPIJedec issues read-only JEDEC ID (0x9F) and Status Register (0x05) transfers.
func (t *LinuxTransport) ReadSPIJedec(dev string, speedHz int) (SPIJedecInfo, error) {
	if dev == "" {
		return SPIJedecInfo{}, errors.New("busdrv: empty SPI device path")
	}
	speed := clampSPISpeed(speedHz)

	t.spiMu.Lock()
	defer t.spiMu.Unlock()

	f, err := t.openAndConfigureSPI(dev, speed)
	if err != nil {
		return SPIJedecInfo{}, err
	}
	defer f.Close()

	var jedecTx = [4]byte{spiCmdJEDECID, 0, 0, 0}
	var jedecRx [4]byte
	if err := t.spiFullDuplex(f.Fd(), jedecTx[:], jedecRx[:], speed); err != nil {
		return SPIJedecInfo{}, fmt.Errorf("busdrv: spi JEDEC 0x9F: %w", err)
	}

	var statusTx = [2]byte{spiCmdStatusReg, 0}
	var statusRx [2]byte
	if err := t.spiFullDuplex(f.Fd(), statusTx[:], statusRx[:], speed); err != nil {
		return SPIJedecInfo{}, fmt.Errorf("busdrv: spi status 0x05: %w", err)
	}

	raw := [3]byte{jedecRx[1], jedecRx[2], jedecRx[3]}
	return buildSPIJedecInfo(raw, statusRx[1]), nil
}

// ReadSPIFlash performs strictly read-only 24-bit 0x03 flash reads in <=4096 B chunks,
// capped at MaxSPIFlashReadBytes (16 MiB).
func (t *LinuxTransport) ReadSPIFlash(dev string, speedHz int, offset uint32, n int) ([]byte, error) {
	if dev == "" {
		return nil, errors.New("busdrv: empty SPI device path")
	}
	if n <= 0 {
		return nil, fmt.Errorf("busdrv: invalid SPI flash read length %d", n)
	}
	if n > MaxSPIFlashReadBytes {
		return nil, fmt.Errorf("%w: requested %d bytes", ErrSPITransferTooLarge, n)
	}
	if uint64(offset)+uint64(n) > uint64(MaxSPIFlashReadBytes) {
		return nil, fmt.Errorf("%w: offset 0x%x + %d exceeds 24-bit 16 MiB range", ErrSPITransferTooLarge, offset, n)
	}
	speed := clampSPISpeed(speedHz)

	t.spiMu.Lock()
	defer t.spiMu.Unlock()

	f, err := t.openAndConfigureSPI(dev, speed)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make([]byte, n)
	txBuf := make([]byte, 4+spiChunkBytes)
	rxBuf := make([]byte, 4+spiChunkBytes)
	for done := 0; done < n; {
		chunk := min(n-done, spiChunkBytes)
		addr := offset + uint32(done)
		txBuf[0] = spiCmdRead
		txBuf[1] = byte(addr >> 16)
		txBuf[2] = byte(addr >> 8)
		txBuf[3] = byte(addr)
		clear(txBuf[4 : 4+chunk])

		if err := t.spiFullDuplex(f.Fd(), txBuf[:4+chunk], rxBuf[:4+chunk], speed); err != nil {
			return nil, fmt.Errorf("busdrv: spi read at 0x%06x: %w", addr, err)
		}
		copy(out[done:done+chunk], rxBuf[4:4+chunk])
		done += chunk
	}
	return out, nil
}

func (t *LinuxTransport) openAndConfigureSPI(dev string, speed uint32) (*os.File, error) {
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("busdrv: open %s: %w", dev, err)
	}
	var mode uint8 = 0
	var bits uint8 = 8
	if errno := t.ioctl(f.Fd(), spiIOCWrMode, unsafe.Pointer(&mode), 0); errno != 0 {
		f.Close()
		return nil, fmt.Errorf("busdrv: set SPI mode 0: %w", errno)
	}
	if errno := t.ioctl(f.Fd(), spiIOCWrBitsPerWord, unsafe.Pointer(&bits), 0); errno != 0 {
		f.Close()
		return nil, fmt.Errorf("busdrv: set SPI 8-bit: %w", errno)
	}
	if errno := t.ioctl(f.Fd(), spiIOCWrMaxSpeedHz, unsafe.Pointer(&speed), 0); errno != 0 {
		f.Close()
		return nil, fmt.Errorf("busdrv: set SPI speed %d Hz: %w", speed, errno)
	}
	return f, nil
}

func (t *LinuxTransport) spiFullDuplex(fd uintptr, tx, rx []byte, speed uint32) error {
	if t.spiXfer != nil {
		return t.spiXfer(fd, tx, rx, speed)
	}
	xfer := spiIOCTransfer{
		txBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
		rxBuf:       uint64(uintptr(unsafe.Pointer(&rx[0]))),
		length:      uint32(len(tx)),
		speedHz:     speed,
		bitsPerWord: 8,
	}
	errno := t.ioctl(fd, spiIOCMessage1, unsafe.Pointer(&xfer), 0)
	runtime.KeepAlive(tx)
	runtime.KeepAlive(rx)
	if errno != 0 {
		return syscall.Errno(errno)
	}
	return nil
}

func clampSPISpeed(speedHz int) uint32 {
	if speedHz <= 0 {
		return spiDefaultSpeedHz
	}
	return uint32(min(max(speedHz, spiMinSpeedHz), spiMaxSpeedHz))
}

func buildSPIJedecInfo(raw [3]byte, status uint8) SPIJedecInfo {
	valid := raw[0] != 0x00 && raw[0] != 0xFF && raw[2] != 0x00 && raw[2] != 0xFF
	return SPIJedecInfo{
		ManufacturerID: raw[0],
		MemoryType:     raw[1],
		CapacityCode:   raw[2],
		RawID:          raw,
		StatusReg:      status,
		Valid:          valid,
	}
}
