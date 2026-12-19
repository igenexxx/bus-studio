package esp32

import (
	"fmt"
	"math/bits"
	"time"
)

// Read-only Espressif ROM magic and ESP32-S3 eFuse / strapping register addresses.
const (
	RegChipMagic  uint32 = 0x40001000
	RegS3GPIOTrap uint32 = 0x60004038

	RegS3EFuseRepeat0 uint32 = 0x60007030
	RegS3EFuseRepeat1 uint32 = 0x60007034
	RegS3EFuseRepeat2 uint32 = 0x60007038
	RegS3EFuseRepeat3 uint32 = 0x6000703C
	RegS3EFuseMac0    uint32 = 0x60007044
	RegS3EFuseMac1    uint32 = 0x60007048
	RegS3EFuseSys2    uint32 = 0x6000704C
	RegS3EFuseSys3    uint32 = 0x60007050
)

// Canonical Espressif ROM CHIP_DETECT_MAGIC_REG_ADDR values.
const (
	MagicESP32S3   uint32 = 0x00000009
	MagicESP32     uint32 = 0x00F01D83
	MagicESP32S2   uint32 = 0x000007C6
	MagicESP32C3   uint32 = 0x6921506F
	MagicESP32C3v7 uint32 = 0x1B31506F
	MagicESP32C6   uint32 = 0x2CE0806F
	MagicESP32H2   uint32 = 0xD7B73E80
)

var s3EFuseRegAddrs = [8]uint32{
	RegS3EFuseRepeat0,
	RegS3EFuseRepeat1,
	RegS3EFuseRepeat2,
	RegS3EFuseRepeat3,
	RegS3EFuseMac0,
	RegS3EFuseMac1,
	RegS3EFuseSys2,
	RegS3EFuseSys3,
}

// ChipInfo describes silicon identity, memory configuration, and boot strapping decoded from ROM/eFuse.
type ChipInfo struct {
	Family        string `json:"family"`
	ChipMagic     uint32 `json:"chip_magic"`
	Revision      string `json:"revision"`
	MAC           string `json:"mac"`
	Package       string `json:"package"`
	FlashSizeMB   int    `json:"flash_size_mb"`
	PSRAMSizeMB   int    `json:"psram_size_mb"`
	PSRAMMode     string `json:"psram_mode"`
	NativeUSB     bool   `json:"native_usb"`
	StrappingBoot uint32 `json:"strapping_boot"`
	Valid         bool   `json:"valid"`
}

// SecurityAudit captures read-only ESP32-S3 hardware eFuse security posture and NVS plaintext risk.
type SecurityAudit struct {
	SecureBootV2      bool   `json:"secure_boot_v2"`
	FlashEncryption   bool   `json:"flash_encryption"`
	FlashCryptCnt     int    `json:"flash_crypt_cnt"`
	USBJTAGDisabled   bool   `json:"usb_jtag_disabled"`
	DownloadModeDis   bool   `json:"download_mode_disabled"`
	PlaintextNVSCount int    `json:"plaintext_nvs_count"`
	Grade             string `json:"grade"`
	Summary           string `json:"summary"`
}

// DecodeChipMagic maps an Espressif ROM magic word (0x40001000) to its canonical SoC family name.
func DecodeChipMagic(magic uint32) string {
	switch magic {
	case MagicESP32S3:
		return "ESP32-S3"
	case MagicESP32:
		return "ESP32"
	case MagicESP32S2:
		return "ESP32-S2"
	case MagicESP32C3, MagicESP32C3v7:
		return "ESP32-C3"
	case MagicESP32C6:
		return "ESP32-C6"
	case MagicESP32H2:
		return "ESP32-H2"
	default:
		return fmt.Sprintf("Unknown (0x%08x)", magic)
	}
}

// DecodeS3EFuses decodes 8 read-only ESP32-S3 eFuse words (RD_REPEAT_DATA0..3 + RD_MAC_SPI_SYS_0..3).
func DecodeS3EFuses(regs [8]uint32) (ChipInfo, SecurityAudit) {
	rep0, rep2 := regs[0], regs[2]
	mac0, mac1, sys2, sys3 := regs[4], regs[5], regs[6], regs[7]

	mac := formatESPMAC(mac0, mac1)
	major := (sys3 >> 24) & 0x03
	minor := ((sys3 >> 18) & 0x07) | (((sys3 >> 23) & 0x01) << 3)
	pkgCode := (sys3 >> 26) & 0x07
	flashMB, psramMB, psramMode := decodeS3MemoryCaps(mac1, sys2)

	cryptBits := uint8((rep0 >> 18) & 0x07)
	cryptCnt := bits.OnesCount8(cryptBits)
	sec := SecurityAudit{
		SecureBootV2:    (rep2 & (1 << 20)) != 0,
		FlashEncryption: (cryptCnt % 2) == 1,
		FlashCryptCnt:   cryptCnt,
		USBJTAGDisabled: (rep0 & ((1 << 2) | (1 << 3))) != 0,
		DownloadModeDis: (rep2 & (1 << 18)) != 0,
	}
	sec = EvaluateESPSecurityGrade(sec, NVSAudit{})

	info := ChipInfo{
		Family:      "ESP32-S3",
		ChipMagic:   MagicESP32S3,
		Revision:    fmt.Sprintf("v%d.%d", major, minor),
		MAC:         mac,
		Package:     decodeS3Package(pkgCode, psramMode),
		FlashSizeMB: flashMB,
		PSRAMSizeMB: psramMB,
		PSRAMMode:   psramMode,
		NativeUSB:   true,
		Valid:       true,
	}
	return info, sec
}

// EvaluateESPSecurityGrade computes the plain-English A..F security posture grade from eFuses and NVS risk.
func EvaluateESPSecurityGrade(sec SecurityAudit, nvsRisk NVSAudit) SecurityAudit {
	if len(nvsRisk.Findings) > sec.PlaintextNVSCount {
		sec.PlaintextNVSCount = len(nvsRisk.Findings)
	}
	hasNVSLeak := nvsRisk.HighRisk || sec.PlaintextNVSCount > 0

	switch {
	case hasNVSLeak && !sec.FlashEncryption:
		sec.Grade = "F"
		sec.Summary = fmt.Sprintf("Critical: %d plaintext NVS secret(s) exposed with Flash Encryption OFF",
			max(sec.PlaintextNVSCount, 1))
	case sec.SecureBootV2 && sec.FlashEncryption && sec.DownloadModeDis && !hasNVSLeak:
		sec.Grade = "A"
		sec.Summary = "Hardened: Secure Boot V2 + Flash Encryption + Download Mode locked"
	case sec.SecureBootV2 && sec.FlashEncryption && !hasNVSLeak:
		sec.Grade = "B"
		sec.Summary = "Strong: Secure Boot V2 + Flash Encryption active (ROM download still open)"
	case sec.SecureBootV2 || sec.FlashEncryption:
		sec.Grade = "C"
		sec.Summary = "Partial protection: enable both Secure Boot V2 and Flash Encryption"
	default:
		sec.Grade = "D"
		sec.Summary = "Development device: Secure Boot V2 and Flash Encryption are OFF"
	}
	return sec
}

// ProbeChipROM syncs with the ROM bootloader via SLIP and reads silicon magic + eFuse registers read-only.
func ProbeChipROM(link SerialLink, isS3Native bool) (ChipInfo, SecurityAudit, error) {
	if link == nil {
		return ChipInfo{}, SecurityAudit{}, ErrNilLink
	}
	if err := Sync(link, 600*time.Millisecond); err != nil {
		return ChipInfo{}, SecurityAudit{}, err
	}
	magic, err := ReadReg(link, RegChipMagic, 300*time.Millisecond)
	if err != nil {
		return ChipInfo{}, SecurityAudit{}, fmt.Errorf("esp32: read chip magic: %w", err)
	}
	family := DecodeChipMagic(magic)
	if magic != MagicESP32S3 {
		sec := EvaluateESPSecurityGrade(SecurityAudit{}, NVSAudit{})
		return ChipInfo{
			Family:    family,
			ChipMagic: magic,
			Revision:  "v0.0",
			PSRAMMode: "None",
			NativeUSB: isS3Native,
			Valid:     true,
		}, sec, nil
	}
	var regs [8]uint32
	for i, addr := range s3EFuseRegAddrs {
		val, err := ReadReg(link, addr, 300*time.Millisecond)
		if err != nil {
			return ChipInfo{}, SecurityAudit{}, fmt.Errorf("esp32: read efuse reg[%d] 0x%08x: %w", i, addr, err)
		}
		regs[i] = val
	}
	strap, _ := ReadReg(link, RegS3GPIOTrap, 200*time.Millisecond)
	info, sec := DecodeS3EFuses(regs)
	info.NativeUSB = isS3Native
	info.StrappingBoot = strap
	return info, sec, nil
}

func formatESPMAC(mac0, mac1 uint32) string {
	b0 := byte((mac1 >> 8) & 0xFF)
	b1 := byte(mac1 & 0xFF)
	b2 := byte((mac0 >> 24) & 0xFF)
	b3 := byte((mac0 >> 16) & 0xFF)
	b4 := byte((mac0 >> 8) & 0xFF)
	b5 := byte(mac0 & 0xFF)
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", b0, b1, b2, b3, b4, b5)
}

func decodeS3MemoryCaps(mac1, sys2 uint32) (flashMB, psramMB int, psramMode string) {
	flashCap := (mac1 >> 21) & 0x07
	switch flashCap {
	case 1:
		flashMB = 8
	case 2:
		flashMB = 4
	case 3:
		flashMB = 16
	default:
		flashMB = 4
	}
	psramCap := (mac1 >> 24) & 0x03
	psramVendor := (sys2 >> 28) & 0x03
	switch psramCap {
	case 1:
		return flashMB, 8, "Octal"
	case 2:
		return flashMB, 2, "Quad"
	case 3:
		if psramVendor == 1 {
			return flashMB, 8, "Octal"
		}
		return flashMB, 4, "Quad"
	default:
		return flashMB, 0, "None"
	}
}

func decodeS3Package(pkgCode uint32, psramMode string) string {
	switch pkgCode {
	case 0:
		if psramMode == "Octal" {
			return "QFN56 (ESP32-S3R8)"
		}
		return "QFN56"
	case 1:
		return "ESP32-S3-PICO-1 (LGA56)"
	default:
		return fmt.Sprintf("Pkg-%d", pkgCode)
	}
}
