package busdrv

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

const (
	ioctlTCGETS   = 0x5401
	ioctlTCSETS   = 0x5402
	ioctlTIOCMGET = 0x5415
	ioctlTIOCMSET = 0x5418
	ioctlTCGETS2  = 0x802c542a
	ioctlTCSETS2  = 0x402c542b

	tiocmDTR = 0x002
	tiocmRTS = 0x004

	esp32USBVID   = "303a"
	esp32S3USBPID = "1001"

	termiosCBAUD  = 0x100f
	termiosBOTHER = 0x1000
	termiosCS8    = 0x0030
	termiosCREAD  = 0x0080
	termiosCLOCAL = 0x0800
	termiosVTIME  = 5
	termiosVMIN   = 6
)

var standardBaudFlags = map[int]uint32{
	9600:   0x000d,
	19200:  0x000e,
	38400:  0x000f,
	57600:  0x1001,
	115200: 0x1002,
	230400: 0x1003,
	460800: 0x1004,
	921600: 0x1007,
}

// linuxTermios2 matches kernel struct termios2 (44 bytes on arm64/amd64).
type linuxTermios2 struct {
	iflag  uint32
	oflag  uint32
	cflag  uint32
	lflag  uint32
	line   uint8
	cc     [19]uint8
	ispeed uint32
	ospeed uint32
}

// ListUARTPorts discovers /dev/ttyS0, /dev/ttyUSB*, and /dev/ttyACM*.
func (t *LinuxTransport) ListUARTPorts() ([]UARTPortInfo, error) {
	var ports []UARTPortInfo
	ttyS0 := filepath.Join(t.paths.DevRoot, "ttyS0")
	if _, err := os.Stat(ttyS0); err == nil {
		ports = append(ports, UARTPortInfo{
			Path:  ttyS0,
			Name:  "Mini UART (ttyS0)",
			IsUSB: false,
		})
	}
	for _, pat := range []string{"ttyUSB*", "ttyACM*"} {
		matches, err := filepath.Glob(filepath.Join(t.paths.DevRoot, pat))
		if err != nil {
			continue
		}
		for _, p := range matches {
			base := filepath.Base(p)
			vid, pid, product, isS3 := probeUARTUSBInfo(t.paths.SysRoot, base)
			label := "USB-UART (" + base + ")"
			if strings.HasPrefix(base, "ttyACM") {
				label = "USB-ACM (" + base + ")"
			}
			if isS3 {
				label = "ESP32-S3 USB-JTAG (" + base + ")"
			}
			ports = append(ports, UARTPortInfo{
				Path:            p,
				Name:            label,
				IsUSB:           true,
				USBVID:          vid,
				USBPID:          pid,
				Product:         product,
				IsESP32S3Native: isS3,
			})
		}
	}
	slices.SortFunc(ports, func(a, b UARTPortInfo) int {
		if a.IsUSB != b.IsUSB {
			if !a.IsUSB {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Path, b.Path)
	})
	return ports, nil
}

// OpenUART opens port in non-blocking raw 8N1 mode at baud (supporting 9600..921600 and 74880).
func (t *LinuxTransport) OpenUART(port string, baud int) error {
	if strings.TrimSpace(port) == "" {
		return errors.New("busdrv: empty UART port path")
	}
	if baud < 300 || baud > 4_000_000 {
		return fmt.Errorf("busdrv: unsupported UART baud %d", baud)
	}
	t.uart.mu.Lock()
	defer t.uart.mu.Unlock()

	t.closeUARTLocked()

	fd, err := syscall.Open(port, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("busdrv: open UART %s: %w", port, err)
	}
	if err := t.configureTermios(uintptr(fd), baud); err != nil {
		_ = syscall.Close(fd)
		return fmt.Errorf("busdrv: configure UART %s @ %d: %w", port, baud, err)
	}
	t.uart.fd = fd
	t.uart.open = true
	t.uart.port = port
	t.uart.baud = baud
	return nil
}

func (t *LinuxTransport) configureTermios(fd uintptr, baud int) error {
	if flag, ok := standardBaudFlags[baud]; ok {
		var tio linuxTermios2
		if errno := t.ioctl(fd, ioctlTCGETS, unsafe.Pointer(&tio), 0); errno != 0 {
			return errno
		}
		applyRaw8N1(&tio, flag, uint32(baud))
		if errno := t.ioctl(fd, ioctlTCSETS, unsafe.Pointer(&tio), 0); errno != 0 {
			return errno
		}
		return nil
	}
	// Non-standard baud (e.g., ESP8266/ESP32 74880 bps): use TCGETS2/TCSETS2 + BOTHER.
	var tio linuxTermios2
	if errno := t.ioctl(fd, ioctlTCGETS2, unsafe.Pointer(&tio), 0); errno != 0 {
		return errno
	}
	applyRaw8N1(&tio, termiosBOTHER, uint32(baud))
	if errno := t.ioctl(fd, ioctlTCSETS2, unsafe.Pointer(&tio), 0); errno != 0 {
		return errno
	}
	return nil
}

func applyRaw8N1(tio *linuxTermios2, baudFlag uint32, speed uint32) {
	tio.iflag = 0
	tio.oflag = 0
	tio.lflag = 0
	tio.cflag = (tio.cflag &^ termiosCBAUD) | termiosCS8 | termiosCREAD | termiosCLOCAL | baudFlag
	tio.cc[termiosVMIN] = 0
	tio.cc[termiosVTIME] = 0
	tio.ispeed = speed
	tio.ospeed = speed
}

// CloseUART closes any currently open UART file descriptor.
func (t *LinuxTransport) CloseUART() error {
	t.uart.mu.Lock()
	defer t.uart.mu.Unlock()
	return t.closeUARTLocked()
}

func (t *LinuxTransport) closeUARTLocked() error {
	if !t.uart.open {
		return nil
	}
	err := syscall.Close(t.uart.fd)
	t.uart.fd = -1
	t.uart.open = false
	t.uart.port = ""
	t.uart.baud = 0
	return err
}

// ReadUART performs a non-blocking read of up to maxBytes from the open UART port.
func (t *LinuxTransport) ReadUART(maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, nil
	}
	t.uart.mu.Lock()
	defer t.uart.mu.Unlock()
	if !t.uart.open {
		return nil, ErrUARTClosed
	}
	buf := make([]byte, maxBytes)
	n, err := syscall.Read(t.uart.fd, buf)
	if err != nil {
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, fmt.Errorf("busdrv: read UART: %w", err)
	}
	return buf[:n], nil
}

// WriteUART writes data to the open UART port.
func (t *LinuxTransport) WriteUART(data []byte) (int, error) {
	t.uart.mu.Lock()
	defer t.uart.mu.Unlock()
	if !t.uart.open {
		return 0, ErrUARTClosed
	}
	if len(data) == 0 {
		return 0, nil
	}
	n, err := syscall.Write(t.uart.fd, data)
	if err != nil {
		return n, fmt.Errorf("busdrv: write UART: %w", err)
	}
	return n, nil
}

// SetUARTModemLines updates the DTR and RTS modem control lines via pure-Go TIOCMGET/TIOCMSET ioctls.
func (t *LinuxTransport) SetUARTModemLines(dtr, rts bool) error {
	t.uart.mu.Lock()
	defer t.uart.mu.Unlock()
	if !t.uart.open {
		return ErrUARTClosed
	}
	var bits uint32
	if errno := t.ioctl(uintptr(t.uart.fd), ioctlTIOCMGET, unsafe.Pointer(&bits), 0); errno != 0 {
		return fmt.Errorf("busdrv: TIOCMGET: %w", errno)
	}
	if dtr {
		bits |= tiocmDTR
	} else {
		bits &^= tiocmDTR
	}
	if rts {
		bits |= tiocmRTS
	} else {
		bits &^= tiocmRTS
	}
	if errno := t.ioctl(uintptr(t.uart.fd), ioctlTIOCMSET, unsafe.Pointer(&bits), 0); errno != 0 {
		return fmt.Errorf("busdrv: TIOCMSET: %w", errno)
	}
	return nil
}

func probeUARTUSBInfo(sysRoot, base string) (vid, pid, product string, isS3 bool) {
	devParent := filepath.Join(sysRoot, "class", "tty", base, "device", "..")
	vid = strings.ToLower(readOptionalSysfs(filepath.Join(devParent, "idVendor")))
	pid = strings.ToLower(readOptionalSysfs(filepath.Join(devParent, "idProduct")))
	product = readOptionalSysfs(filepath.Join(devParent, "product"))
	if vid == "" && pid == "" {
		grandParent := filepath.Join(devParent, "..")
		vid = strings.ToLower(readOptionalSysfs(filepath.Join(grandParent, "idVendor")))
		pid = strings.ToLower(readOptionalSysfs(filepath.Join(grandParent, "idProduct")))
		product = readOptionalSysfs(filepath.Join(grandParent, "product"))
	}
	isS3 = vid == esp32USBVID && pid == esp32S3USBPID
	return vid, pid, product, isS3
}

func readOptionalSysfs(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
