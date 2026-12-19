package esp32

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	partEntrySize = 32
	partMagic0    = 0xAA
	partMagic1    = 0x50
	partMD5Magic0 = 0xEB
	partMD5Magic1 = 0xEB

	appDescSize = 256
)

// PartitionEntry describes one 32-byte entry from an ESP-IDF binary partition table.
type PartitionEntry struct {
	Name      string `json:"name"`
	Type      uint8  `json:"type"`
	SubType   uint8  `json:"subtype"`
	TypeName  string `json:"type_name"`
	Offset    uint32 `json:"offset"`
	Size      uint32 `json:"size"`
	Encrypted bool   `json:"encrypted"`
}

// AppDesc holds parsed metadata from an ESP32/ESP32-S3 0xE9 image header and esp_app_desc_t block.
type AppDesc struct {
	ProjectName  string `json:"project_name"`
	Version      string `json:"version"`
	IDFVersion   string `json:"idf_version"`
	CompileDate  string `json:"compile_date"`
	CompileTime  string `json:"compile_time"`
	FlashMode    string `json:"flash_mode"`
	FlashFreqMHz int    `json:"flash_freq_mhz"`
	Segments     int    `json:"segments"`
	EntryPoint   uint32 `json:"entry_point"`
	SHA256Hex    string `json:"sha256_hex"`
	Valid        bool   `json:"valid"`
}

// ParsePartitionTable decodes an ESP-IDF binary partition table (0xAA 0x50 entries + 0xEB 0xEB MD5 block).
func ParsePartitionTable(raw []byte) ([]PartitionEntry, bool) {
	var entries []PartitionEntry
	md5OK := false
	for off := 0; off+partEntrySize <= len(raw); off += partEntrySize {
		blk := raw[off : off+partEntrySize]
		if blk[0] == partMD5Magic0 && blk[1] == partMD5Magic1 {
			sum := md5.Sum(raw[:off])
			md5OK = bytes.Equal(sum[:], blk[16:32])
			break
		}
		if blk[0] != partMagic0 || blk[1] != partMagic1 {
			break
		}
		typ, sub := blk[2], blk[3]
		flags := binary.LittleEndian.Uint32(blk[28:32])
		entries = append(entries, PartitionEntry{
			Name:      trimCString(blk[12:28]),
			Type:      typ,
			SubType:   sub,
			TypeName:  partitionTypeName(typ, sub),
			Offset:    binary.LittleEndian.Uint32(blk[4:8]),
			Size:      binary.LittleEndian.Uint32(blk[8:12]),
			Encrypted: (flags & 0x01) != 0,
		})
	}
	return entries, md5OK
}

// ParseESPImageHeader parses an ESP32/ESP32-S3 0xE9 firmware header and optional esp_app_desc_t block.
func ParseESPImageHeader(raw []byte) AppDesc {
	if len(raw) < 24 || raw[0] != ESPImageMagic {
		return AppDesc{}
	}
	desc := AppDesc{
		Segments:     int(raw[1]),
		FlashMode:    decodeFlashMode(raw[2]),
		FlashFreqMHz: decodeFlashFreqMHz(raw[3] & 0x0F),
		EntryPoint:   binary.LittleEndian.Uint32(raw[4:8]),
		Valid:        true,
	}
	idx := bytes.Index(raw, auditAppDescMagic)
	if idx >= 0 && idx+appDescSize <= len(raw) {
		blk := raw[idx : idx+appDescSize]
		desc.Version = trimCString(blk[16:48])
		desc.ProjectName = trimCString(blk[48:80])
		desc.CompileTime = trimCString(blk[80:96])
		desc.CompileDate = trimCString(blk[96:112])
		desc.IDFVersion = trimCString(blk[112:144])
		desc.SHA256Hex = hex.EncodeToString(blk[144:176])
	}
	return desc
}

func trimCString(b []byte) string {
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return strings.TrimSpace(string(b))
}

func partitionTypeName(typ, sub uint8) string {
	if typ == 0x00 {
		switch sub {
		case 0x00:
			return "app/factory"
		case 0x10, 0x11, 0x12, 0x13:
			return fmt.Sprintf("app/ota_%d", sub-0x10)
		default:
			return fmt.Sprintf("app/0x%02x", sub)
		}
	}
	if typ == 0x01 {
		switch sub {
		case 0x00:
			return "data/ota"
		case 0x01:
			return "data/phy"
		case 0x02:
			return "data/nvs"
		case 0x04:
			return "data/nvs_keys"
		case 0x81:
			return "data/fat"
		case 0x82:
			return "data/spiffs"
		case 0x83:
			return "data/littlefs"
		default:
			return fmt.Sprintf("data/0x%02x", sub)
		}
	}
	return fmt.Sprintf("0x%02x/0x%02x", typ, sub)
}

func decodeFlashMode(b uint8) string {
	switch b {
	case 0:
		return "QIO"
	case 1:
		return "QOUT"
	case 2:
		return "DIO"
	case 3:
		return "DOUT"
	default:
		return fmt.Sprintf("Mode(0x%02x)", b)
	}
}

func decodeFlashFreqMHz(nibble uint8) int {
	switch nibble {
	case 0x00:
		return 40
	case 0x01:
		return 26
	case 0x02:
		return 20
	case 0x0F:
		return 80
	default:
		return 40
	}
}
