package busdrv

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

// ioctlFn abstracts syscall.Syscall(SYS_IOCTL, ...) cleanly for GC-safe DI testing.
// When ptr != nil, ptr is passed as the ioctl pointer argument; otherwise val is passed.
type ioctlFn func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno

// spiXferFn optionally overrides full-duplex SPI transfers in unit tests without unsafe casts.
type spiXferFn func(fd uintptr, tx, rx []byte, speed uint32) error

// LinuxPaths allows redirecting /sys and /dev roots in unit tests without root privileges.
type LinuxPaths struct {
	SysRoot string
	DevRoot string
}

// DefaultLinuxPaths returns the canonical Linux sysfs and devfs roots.
func DefaultLinuxPaths() LinuxPaths {
	return LinuxPaths{SysRoot: "/sys", DevRoot: "/dev"}
}

type uartState struct {
	mu   sync.Mutex
	fd   int
	open bool
	port string
	baud int
}

type gpioState struct {
	mu       sync.Mutex
	outFDs   map[int]int
	outValue map[int]uint8
}

type pwmState struct {
	mu       sync.Mutex
	channels [NumPWMChannels]PWMState
}

// LinuxTransport implements Transport using pure-Go Linux ioctls and sysfs without root.
type LinuxTransport struct {
	paths   LinuxPaths
	ioctl   ioctlFn
	spiXfer spiXferFn
	i2cMu   sync.Mutex
	spiMu   sync.Mutex
	uart    uartState
	gpio    gpioState
	pwm     pwmState
	railMu  sync.Mutex
}

// NewLinuxTransport constructs a production Linux hardware transport using /sys and /dev.
func NewLinuxTransport() *LinuxTransport {
	return NewLinuxTransportWithPaths(DefaultLinuxPaths(), realIoctl)
}

// NewLinuxTransportWithPaths constructs a LinuxTransport with injectable paths and ioctl handler.
func NewLinuxTransportWithPaths(paths LinuxPaths, ioctl ioctlFn) *LinuxTransport {
	if paths.SysRoot == "" {
		paths.SysRoot = "/sys"
	}
	if paths.DevRoot == "" {
		paths.DevRoot = "/dev"
	}
	if ioctl == nil {
		ioctl = realIoctl
	}
	t := &LinuxTransport{
		paths: paths,
		ioctl: ioctl,
		gpio: gpioState{
			outFDs:   make(map[int]int),
			outValue: make(map[int]uint8),
		},
	}
	for ch := range NumPWMChannels {
		t.pwm.channels[ch] = PWMState{Channel: ch}
	}
	return t
}

func realIoctl(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
	if ptr != nil {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(ptr))
		return errno
	}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, val)
	return errno
}

// IsHardwareAvailable reports whether CardputerZero bus hardware nodes exist on this host.
func IsHardwareAvailable() bool {
	return IsHardwareAvailableAt(DefaultLinuxPaths())
}

// IsHardwareAvailableAt reports whether CardputerZero hardware nodes exist under paths.
func IsHardwareAvailableAt(paths LinuxPaths) bool {
	probes := []string{
		filepath.Join(paths.SysRoot, "class", "power_supply", "bq27220-0"),
		filepath.Join(paths.DevRoot, "i2c-1"),
		filepath.Join(paths.DevRoot, "gpiochip0"),
	}
	for _, p := range probes {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// IsSim returns false for real Linux hardware transport.
func (t *LinuxTransport) IsSim() bool { return false }

// SceneName returns "hardware" for real Linux transport.
func (t *LinuxTransport) SceneName() string { return "hardware" }

// SetScene is a no-op for real Linux hardware transport.
func (t *LinuxTransport) SetScene(SimScene) {}

// SafeShutdown unconditionally disables all PWM outputs, releases held GPIO lines,
// closes any open UART port, and powers off user-controllable 5V output rails.
func (t *LinuxTransport) SafeShutdown() error {
	var errs []error
	for ch := range NumPWMChannels {
		if err := t.disablePWMSafe(ch); err != nil {
			errs = append(errs, err)
		}
	}
	t.releaseAllGPIOLines()
	if err := t.CloseUART(); err != nil {
		errs = append(errs, err)
	}
	for _, rail := range []string{RailGrove5V, RailExt5V} {
		if err := t.disableRailSafe(rail); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (t *LinuxTransport) disablePWMSafe(ch int) error {
	pwmDir := filepath.Join(t.paths.SysRoot, "class", "pwm", "pwmchip0", pwmChannelDir(ch))
	if _, err := os.Stat(pwmDir); err != nil {
		t.pwm.mu.Lock()
		t.pwm.channels[ch].Enabled = false
		t.pwm.mu.Unlock()
		return nil
	}
	return t.SetPWM(ch, false, max(t.GetPWM(ch).FreqHz, 1000), 0)
}

func (t *LinuxTransport) disableRailSafe(name string) error {
	_, ledDir, err := ResolveRailName(name)
	if err != nil {
		return err
	}
	brightPath := filepath.Join(t.paths.SysRoot, "class", "leds", ledDir, "brightness")
	if _, err := os.Stat(brightPath); err != nil {
		return nil
	}
	return t.SetRail(name, false)
}
