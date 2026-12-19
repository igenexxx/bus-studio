package esp32

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

type symbolEntry struct {
	addr uint32
	name string
}

// SymbolTable resolves ESP32/ESP32-S3 PC and backtrace addresses to function names from a linker .map file.
type SymbolTable struct {
	entries []symbolEntry
}

// LoadMapFile parses a GNU ld .map file or simple "0xADDR symbol_name" file into a sorted SymbolTable.
func LoadMapFile(path string) (*SymbolTable, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("esp32: read map file %s: %w", path, err)
	}
	return ParseMapBytes(raw), nil
}

// ParseMapBytes parses linker .map or "addr symbol" lines into a searchable SymbolTable.
func ParseMapBytes(raw []byte) *SymbolTable {
	st := &SymbolTable{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		addr, ok := parseHexAddr(fields[0])
		if !ok || addr < 0x40000000 {
			continue
		}
		name := fields[1]
		if len(fields) >= 3 && (name == "T" || name == "t" || name == "W" || name == "w") {
			name = fields[2] // nm output support: "42008400 T app_main"
		}
		if name == "" || strings.HasPrefix(name, "0x") || strings.HasPrefix(name, ".") {
			continue
		}
		st.entries = append(st.entries, symbolEntry{addr: addr, name: name})
	}
	slices.SortFunc(st.entries, func(a, b symbolEntry) int {
		return cmp.Compare(a.addr, b.addr)
	})
	return st
}

// Len returns the number of loaded code symbols.
func (st *SymbolTable) Len() int {
	if st == nil {
		return 0
	}
	return len(st.entries)
}

// Resolve returns "symbol+0xOFFSET" for the nearest preceding symbol within 64 KiB, or "0xADDR".
func (st *SymbolTable) Resolve(addr uint32) string {
	if st == nil || len(st.entries) == 0 {
		return fmt.Sprintf("0x%08x", addr)
	}
	idx, exact := slices.BinarySearchFunc(st.entries, addr, func(e symbolEntry, target uint32) int {
		return cmp.Compare(e.addr, target)
	})
	if exact {
		return st.entries[idx].name + "+0x0"
	}
	if idx == 0 {
		return fmt.Sprintf("0x%08x", addr)
	}
	prev := st.entries[idx-1]
	delta := addr - prev.addr
	if delta > 0x10000 {
		return fmt.Sprintf("0x%08x", addr)
	}
	return fmt.Sprintf("%s+0x%x", prev.name, delta)
}

func parseHexAddr(s string) (uint32, bool) {
	trim := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "0x"), "0X")
	if len(trim) < 6 || len(trim) > 8 {
		return 0, false
	}
	v, err := strconv.ParseUint(trim, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// PrescriptionForClass returns an actionable engineering fix for all 12 Domain 26 ESPBootCrashNet-1D classes.
func PrescriptionForClass(className string) string {
	switch className {
	case "Healthy_Running_App":
		return "Firmware healthy: continue monitoring heap floor and Wi-Fi power budget."
	case "Bootloop_Brownout_PowerSag":
		return "Upgrade 5V/3.3V supply (>=500 mA peak), shorten USB cable, and add 100-470 uF bulk cap near 3V3."
	case "Bootloop_Flash_Mode_Mismatch":
		return "Reflash with DIO flash mode (--flash_mode dio) and verify flash frequency/size in sdkconfig."
	case "Bootloop_PSRAM_Octal_Mismatch":
		return "Set CONFIG_SPIRAM_MODE_OCT=y for ESP32-S3R8 (Octal) or QUAD for N4R2; verify PSRAM pins are unused."
	case "Memory_Leak_Heap_Exhaustion":
		return "Enable CONFIG_HEAP_TRACING, audit malloc/free & Wi-Fi/TLS session cleanup, and cap queue depths."
	case "Stack_Overflow_Canary_Trip":
		return "Increase xTaskCreate usStackDepth (+2048 B), move large buffers off stack, and check uxTaskGetStackHighWaterMark."
	case "Task_Or_Interrupt_WDT":
		return "Yield in tight loops with vTaskDelay(1), offload heavy work from ISRs, and avoid blocking spinlocks."
	case "Null_Or_Dangling_Ptr_Panic":
		return "Check NULL/use-after-free pointers around PC/EXCVADDR using the resolved .map backtrace symbol."
	case "I2C_SPI_Peripheral_Hang":
		return "Verify pull-ups (4.7k on SDA/SCL), add I2C 9-clock bus recovery, and verify SPI CS/clock polarity."
	case "WiFi_BLE_RF_Cal_Fail":
		return "Erase/re-init phy_init/NVS RF cal partition, verify 40 MHz crystal & 3.3V RF rail decoupling."
	case "Strapping_Download_Trap":
		return "Release GPIO0/GPIO46 strapping pins from external pull-downs and perform a normal EN hard reset."
	case "Corrupt_OTA_Partition":
		return "Reflash valid 0xE9 app image, verify partition table offsets/MD5, and reset otadata slot."
	default:
		return "Inspect serial panic dump, verify power rail stability, and resolve PC with firmware .map symbols."
	}
}
