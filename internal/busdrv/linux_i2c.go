package busdrv

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	i2cSlave       = 0x0703
	i2cSMBus       = 0x0720
	i2cSMBusWrite  = 0
	i2cSMBusRead   = 1
	i2cSMBusQuick  = 0
	i2cSMBusByte   = 1
	i2cMinAddr     = 0x03
	i2cMaxAddr     = 0x77
	maxI2CReadSize = 256
)

type i2cSMBusData [34]byte

type i2cSMBusIoctlData struct {
	readWrite uint8
	command   uint8
	size      uint32
	data      uintptr
}

// ListI2CBuses enumerates Linux I2C adapters from /sys/bus/i2c/devices/i2c-*.
func (t *LinuxTransport) ListI2CBuses() ([]I2CBusInfo, error) {
	pattern := filepath.Join(t.paths.SysRoot, "bus", "i2c", "devices", "i2c-*")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("busdrv: glob i2c buses: %w", err)
	}
	buses := make([]I2CBusInfo, 0, len(matches))
	for _, dir := range matches {
		base := filepath.Base(dir)
		numStr, ok := strings.CutPrefix(base, "i2c-")
		if !ok {
			continue
		}
		busNum, err := strconv.Atoi(numStr)
		if err != nil || busNum < 0 {
			continue
		}
		name := readTrimmedString(filepath.Join(dir, "name"))
		if name == "" {
			name = base
		}
		buses = append(buses, I2CBusInfo{
			BusNum: busNum,
			Name:   name,
			Path:   filepath.Join(t.paths.DevRoot, base),
		})
	}
	slices.SortFunc(buses, func(a, b I2CBusInfo) int {
		return cmp.Compare(a.BusNum, b.BusNum)
	})
	return buses, nil
}

// ScanI2C probes addresses 0x03..0x77 on /dev/i2c-<bus> using safe SMBus ioctls
// and annotates kernel-bound chips from /sys/bus/i2c/devices/<bus>-*.
func (t *LinuxTransport) ScanI2C(bus int) ([]I2CScanEntry, error) {
	if bus < 0 {
		return nil, fmt.Errorf("busdrv: invalid i2c bus %d", bus)
	}
	t.i2cMu.Lock()
	defer t.i2cMu.Unlock()

	bindings := t.readI2CKernelBindings(bus)
	devPath := filepath.Join(t.paths.DevRoot, fmt.Sprintf("i2c-%d", bus))
	f, err := os.OpenFile(devPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("busdrv: open %s: %w", devPath, err)
	}
	defer f.Close()

	entries := make([]I2CScanEntry, 0, 16)
	for addr := uint8(i2cMinAddr); addr <= i2cMaxAddr; addr++ {
		entry, ok := t.probeI2CAddr(f.Fd(), addr, bindings[addr])
		if ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func (t *LinuxTransport) probeI2CAddr(fd uintptr, addr uint8, driver string) (I2CScanEntry, bool) {
	errno := t.ioctl(fd, i2cSlave, nil, uintptr(addr))
	if errno == syscall.EBUSY {
		return I2CScanEntry{
			Addr:         addr,
			Present:      true,
			KernelBound:  true,
			KernelDriver: driver,
		}, true
	}
	if errno != 0 {
		return I2CScanEntry{}, false
	}
	if !t.smbusProbeAddr(fd, addr) {
		return I2CScanEntry{}, false
	}
	return I2CScanEntry{
		Addr:         addr,
		Present:      true,
		KernelBound:  driver != "",
		KernelDriver: driver,
	}, true
}

func (t *LinuxTransport) smbusProbeAddr(fd uintptr, addr uint8) bool {
	var data i2cSMBusData
	req := i2cSMBusIoctlData{
		readWrite: i2cSMBusWrite,
		size:      i2cSMBusQuick,
	}
	// Use SMBUS_READ_BYTE on EEPROM/write-sensitive ranges 0x30..0x37 and 0x50..0x5F.
	if (addr >= 0x30 && addr <= 0x37) || (addr >= 0x50 && addr <= 0x5F) {
		req.readWrite = i2cSMBusRead
		req.size = i2cSMBusByte
		req.data = uintptr(unsafe.Pointer(&data))
	}
	return t.ioctl(fd, i2cSMBus, unsafe.Pointer(&req), 0) == 0
}

func (t *LinuxTransport) readI2CKernelBindings(bus int) map[uint8]string {
	prefix := fmt.Sprintf("%d-", bus)
	pattern := filepath.Join(t.paths.SysRoot, "bus", "i2c", "devices", prefix+"*")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	out := make(map[uint8]string, len(matches))
	for _, dir := range matches {
		addrHex, ok := strings.CutPrefix(filepath.Base(dir), prefix)
		if !ok {
			continue
		}
		parsed, err := strconv.ParseUint(addrHex, 16, 8)
		if err != nil || parsed < i2cMinAddr || parsed > i2cMaxAddr {
			continue
		}
		drv := readTrimmedString(filepath.Join(dir, "name"))
		if drv == "" {
			if target, err := os.Readlink(filepath.Join(dir, "driver")); err == nil {
				drv = filepath.Base(target)
			}
		}
		out[uint8(parsed)] = drv
	}
	return out
}

// ReadI2CReg writes a 1-byte register pointer to addr and reads n bytes back.
func (t *LinuxTransport) ReadI2CReg(bus int, addr uint8, reg uint8, n int) ([]byte, error) {
	if bus < 0 {
		return nil, fmt.Errorf("busdrv: invalid i2c bus %d", bus)
	}
	if addr < i2cMinAddr || addr > i2cMaxAddr {
		return nil, fmt.Errorf("%w: 0x%02x", ErrInvalidI2CAddr, addr)
	}
	if n <= 0 || n > maxI2CReadSize {
		return nil, fmt.Errorf("busdrv: invalid i2c read length %d (1..%d)", n, maxI2CReadSize)
	}
	t.i2cMu.Lock()
	defer t.i2cMu.Unlock()

	devPath := filepath.Join(t.paths.DevRoot, fmt.Sprintf("i2c-%d", bus))
	f, err := os.OpenFile(devPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("busdrv: open %s: %w", devPath, err)
	}
	defer f.Close()

	if errno := t.ioctl(f.Fd(), i2cSlave, nil, uintptr(addr)); errno != 0 {
		return nil, fmt.Errorf("busdrv: select i2c 0x%02x: %w", addr, errno)
	}
	if _, err := f.Write([]byte{reg}); err != nil {
		return nil, fmt.Errorf("busdrv: write i2c reg 0x%02x: %w", reg, err)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(f, buf); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("busdrv: read i2c 0x%02x reg 0x%02x: %w", addr, reg, err)
	}
	return buf, nil
}
