package busdrv

import (
	"fmt"
	"strings"
)

const (
	// NumBCMUserBankLines covers BCM2837 GPIO0..GPIO27 exposed on the SoC bank.
	NumBCMUserBankLines = 28
	// NumPWMChannels is the number of hardware PWM channels supported on pwmchip0.
	NumPWMChannels = 4
	// MaxSPIFlashReadBytes enforces the 16 MiB read-only SPI NOR dump safety cap.
	MaxSPIFlashReadBytes = 16 * 1024 * 1024
)

// SafeUserGPIOLines is the SSOT whitelist of writable BCM2837 user GPIO lines on CardputerZero.
// All LCD (8,24,25), Audio (18..21), IR (12,13), I2C/SPI/UART (0..3,7,9..11,14,15),
// and system lines (>=28 or <0) are strictly protected.
var SafeUserGPIOLines = [6]int{5, 16, 22, 23, 26, 27}

// IsSafeUserGPIO reports whether a BCM2837 line is in the safe writable user whitelist.
func IsSafeUserGPIO(line int) bool {
	for _, safe := range SafeUserGPIOLines {
		if line == safe {
			return true
		}
	}
	return false
}

// ValidateWritableGPIO enforces the Protected Pin Safety Invariant before driving any pin.
func ValidateWritableGPIO(line int) error {
	if !IsSafeUserGPIO(line) {
		return fmt.Errorf("%w: GPIO%d", ErrProtectedPin, line)
	}
	return nil
}

var bcmPinNames = [NumBCMUserBankLines]string{
	0:  "ID_SD",
	1:  "ID_SC",
	2:  "I2C1_SDA",
	3:  "I2C1_SCL",
	4:  "GPCLK0",
	5:  "GPIO5",
	6:  "SYS_INT",
	7:  "SPI0_CE1",
	8:  "LCD_CS",
	9:  "SPI0_MISO",
	10: "SPI0_MOSI",
	11: "SPI0_SCLK",
	12: "IR_TX",
	13: "IR_RX",
	14: "UART_TXD",
	15: "UART_RXD",
	16: "GPIO16",
	17: "SYS_RST",
	18: "AUD_BCLK",
	19: "AUD_LRCLK",
	20: "AUD_DIN",
	21: "AUD_DOUT",
	22: "GPIO22",
	23: "GPIO23",
	24: "LCD_DC",
	25: "LCD_RST",
	26: "GPIO26",
	27: "GPIO27",
}

// GPIOPinName returns the canonical CardputerZero signal name for a BCM2837 GPIO line.
func GPIOPinName(line int) string {
	if line >= 0 && line < len(bcmPinNames) {
		return bcmPinNames[line]
	}
	return fmt.Sprintf("GPIO%d", line)
}

// Canonical rail names accepted by SetRail alongside their Linux /sys/class/leds/ directory names.
const (
	RailGrove5V    = "grove_5v"
	RailGroveFunc  = "grove_fun"
	RailExt5V      = "ext_5v"
	RailExtUSBFunc = "ext_usb_fun"
)

type railMapping struct {
	canonical string
	ledDir    string
}

var railMappings = [...]railMapping{
	{canonical: RailGrove5V, ledDir: "grove_5v_out"},
	{canonical: RailGroveFunc, ledDir: "grove_fun"},
	{canonical: RailExt5V, ledDir: "ext_5v_out"},
	{canonical: RailExtUSBFunc, ledDir: "ext_usb_gpio_fun"},
}

// ResolveRailName normalizes a user or sysfs rail name to (canonicalName, sysfsLedDir).
func ResolveRailName(name string) (string, string, error) {
	norm := strings.ToLower(strings.TrimSpace(name))
	for _, m := range railMappings {
		if norm == m.canonical || norm == m.ledDir {
			return m.canonical, m.ledDir, nil
		}
	}
	return "", "", fmt.Errorf("%w: %q", ErrInvalidRail, name)
}

// OnboardI2CDrivers is the SSOT map of CardputerZero's 6 on-board i2c-1 kernel chips.
var OnboardI2CDrivers = map[uint8]string{
	0x10: "es8390",
	0x32: "rx8130",
	0x34: "tca8418c",
	0x4F: "m5ioe1",
	0x55: "bq27220",
	0x68: "bmi270",
}
