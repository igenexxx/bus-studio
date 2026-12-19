package busdsp

import (
	"fmt"
	"math"
)

// JEDECInfo holds decoded SPI NOR Flash JEDEC 0x9F identity bytes.
type JEDECInfo struct {
	ManufacturerID uint8  `json:"manufacturer_id"`
	Manufacturer   string `json:"manufacturer"`
	MemoryType     uint8  `json:"memory_type"`
	CapacityCode   uint8  `json:"capacity_code"`
	CapacityBytes  uint64 `json:"capacity_bytes"`
	CapacityLabel  string `json:"capacity_label"`
	PartHint       string `json:"part_hint"`
	Valid          bool   `json:"valid"`
}

// SPIStatusFlags holds decoded JEDEC Status Register 1 (CMD 0x05) bit fields.
type SPIStatusFlags struct {
	Raw            uint8  `json:"raw"`
	Busy           bool   `json:"busy"`
	WriteEnabled   bool   `json:"write_enabled"`
	BP0            bool   `json:"bp0"`
	BP1            bool   `json:"bp1"`
	BP2            bool   `json:"bp2"`
	TopBottom      bool   `json:"top_bottom"`
	SectorProtect  bool   `json:"sector_protect"`
	SRP0           bool   `json:"srp0"`
	WriteProtected bool   `json:"write_protected"`
	Summary        string `json:"summary"`
}

// FirmwareSummary describes a sampled flash/ROM header or memory block.
type FirmwareSummary struct {
	Kind           string  `json:"kind"`
	Entropy        float32 `json:"entropy"`
	PrintableRatio float32 `json:"printable_ratio"`
	FFRatio        float32 `json:"ff_ratio"`
	ZeroRatio      float32 `json:"zero_ratio"`
	Description    string  `json:"description"`
}

var jedecManufacturers = map[uint8]string{
	0xEF: "Winbond",
	0xC8: "GigaDevice",
	0xC2: "Macronix",
	0x20: "Micron/ST",
	0x01: "Spansion/Infineon",
	0xBF: "Microchip/SST",
	0x9D: "ISSI",
	0x1F: "Adesto/Atmel",
	0x85: "Puya",
	0x5E: "Zbit",
	0x0B: "XTX",
	0x68: "Boya",
	0xA1: "Fudan",
	0x1C: "EON",
	0x25: "XMC",
}

// DecodeJEDEC decodes standard 3-byte SPI NOR Flash JEDEC RDID (0x9F) responses.
func DecodeJEDEC(mfr, memType, capCode uint8) JEDECInfo {
	info := JEDECInfo{
		ManufacturerID: mfr,
		MemoryType:     memType,
		CapacityCode:   capCode,
		CapacityLabel:  "Unknown",
	}
	if (mfr == 0x00 && memType == 0x00 && capCode == 0x00) ||
		(mfr == 0xFF && memType == 0xFF && capCode == 0xFF) {
		info.Manufacturer = "No Chip / Bus Floating"
		return info
	}
	if name, ok := jedecManufacturers[mfr]; ok {
		info.Manufacturer = name
	} else {
		info.Manufacturer = fmt.Sprintf("Unknown (0x%02X)", mfr)
	}
	info.Valid = true
	if capCode >= 0x10 && capCode <= 0x22 {
		info.CapacityBytes = uint64(1) << capCode
		info.CapacityLabel = formatFlashCapacity(info.CapacityBytes)
	}
	info.PartHint = inferFlashPartHint(mfr, memType, info.CapacityBytes)
	return info
}

func formatFlashCapacity(bytes uint64) string {
	mbit := (bytes * 8) / (1024 * 1024)
	if bytes >= 1024*1024 {
		return fmt.Sprintf("%d MiB (%d Mbit)", bytes/(1024*1024), mbit)
	}
	kbit := (bytes * 8) / 1024
	return fmt.Sprintf("%d KiB (%d Kbit)", bytes/1024, kbit)
}

func inferFlashPartHint(mfr, memType uint8, capBytes uint64) string {
	mbit := (capBytes * 8) / (1024 * 1024)
	if mbit == 0 {
		return ""
	}
	switch mfr {
	case 0xEF:
		if memType == 0x40 || memType == 0x70 {
			return fmt.Sprintf("W25Q%d", mbit)
		}
	case 0xC8:
		if memType == 0x40 || memType == 0x60 {
			return fmt.Sprintf("GD25Q%d", mbit)
		}
	case 0xC2:
		if memType == 0x20 || memType == 0x25 {
			return fmt.Sprintf("MX25L%d", mbit)
		}
	case 0x20:
		return fmt.Sprintf("N25Q%03d", mbit)
	case 0x01:
		return fmt.Sprintf("S25FL%03d", mbit)
	case 0x85:
		return fmt.Sprintf("P25Q%d", mbit)
	}
	return fmt.Sprintf("NOR-%dMbit", mbit)
}

// DecodeSPIStatus decodes Status Register 1 (0x05) into human-readable flags.
func DecodeSPIStatus(sr uint8) SPIStatusFlags {
	f := SPIStatusFlags{
		Raw:           sr,
		Busy:          sr&(1<<0) != 0,
		WriteEnabled:  sr&(1<<1) != 0,
		BP0:           sr&(1<<2) != 0,
		BP1:           sr&(1<<3) != 0,
		BP2:           sr&(1<<4) != 0,
		TopBottom:     sr&(1<<5) != 0,
		SectorProtect: sr&(1<<6) != 0,
		SRP0:          sr&(1<<7) != 0,
	}
	f.WriteProtected = f.BP0 || f.BP1 || f.BP2
	switch {
	case f.Busy:
		f.Summary = "BUSY (erase/program in progress)"
	case f.WriteProtected && f.WriteEnabled:
		f.Summary = "WEL+WP (write enabled, block protection active)"
	case f.WriteProtected:
		f.Summary = "WP (block write-protect bits active)"
	case f.WriteEnabled:
		f.Summary = "WEL (write enable latch armed)"
	default:
		f.Summary = "READY (unlocked, idle)"
	}
	return f
}

// ShannonEntropy computes byte-level Shannon entropy in [0.0, 8.0] bits/byte with 0 heap allocations.
func ShannonEntropy(data []byte) float32 {
	n := len(data)
	if n == 0 {
		return 0
	}
	var counts [256]uint32
	for _, b := range data {
		counts[b]++
	}
	invN := 1.0 / float64(n)
	var h float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) * invN
		h -= p * math.Log2(p)
	}
	return clampRange(float32(h), 0, 8)
}

// InspectFirmwareHeader classifies a sampled SPI flash/EEPROM block with zero heap allocations.
func InspectFirmwareHeader(data []byte) FirmwareSummary {
	if len(data) == 0 {
		return FirmwareSummary{Kind: "Empty", Description: "No bytes available to inspect"}
	}
	ent := ShannonEntropy(data)
	var ffCnt, zeroCnt, printCnt int
	for _, b := range data {
		if b == 0xFF {
			ffCnt++
		} else if b == 0x00 {
			zeroCnt++
		}
		if isPrintableASCII(b) {
			printCnt++
		}
	}
	inv := float32(1.0) / float32(len(data))
	sum := FirmwareSummary{
		Entropy:        ent,
		PrintableRatio: float32(printCnt) * inv,
		FFRatio:        float32(ffCnt) * inv,
		ZeroRatio:      float32(zeroCnt) * inv,
	}
	sum.Kind, sum.Description = classifyFirmwareMagic(data, sum)
	return sum
}

func classifyFirmwareMagic(data []byte, s FirmwareSummary) (string, string) {
	if s.FFRatio >= 0.99 {
		return "Erased_FF", "Blank/erased NOR flash region (all 0xFF)"
	}
	if s.ZeroRatio >= 0.99 {
		return "Zero_Filled", "Zero-filled memory region (all 0x00)"
	}
	if len(data) >= 4 {
		b0, b1, b2, b3 := data[0], data[1], data[2], data[3]
		if (b0 == 0x27 && b1 == 0x05 && b2 == 0x19 && b3 == 0x56) ||
			(b0 == 0xD0 && b1 == 0x0D && b2 == 0xFE && b3 == 0xED) {
			return "UBoot_Magic", "U-Boot uImage or Flattened Device Tree (FIT) header"
		}
		if (b0 == 'h' && b1 == 's' && b2 == 'q' && b3 == 's') ||
			(b0 == 's' && b1 == 'q' && b2 == 's' && b3 == 'h') {
			return "SquashFS", "Compressed Linux SquashFS root filesystem image"
		}
		if b0 == 0x7F && b1 == 'E' && b2 == 'L' && b3 == 'F' {
			return "ELF", "ELF executable or bootloader binary"
		}
	}
	if len(data) >= 8 && data[0] == 0xE9 && data[1] >= 1 && data[1] <= 16 && data[2] <= 5 {
		return "ESP_Image", "Espressif ESP8266/ESP32 flash firmware image header"
	}
	if s.Entropy >= 7.5 {
		return "High_Entropy_Encrypted", "High-entropy payload (likely compressed or encrypted)"
	}
	if s.PrintableRatio >= 0.85 {
		return "ASCII_Text", "Plaintext ASCII configuration, log, or script data"
	}
	return "Raw_Binary", "Unidentified binary firmware or structured data"
}
