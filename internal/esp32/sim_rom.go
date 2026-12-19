package esp32

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"sync"
)

const simFlashSize = 128 * 1024 // 128 KiB synthetic ESP32-S3 flash image

// SimROMResponder implements a deterministic pure-Go simulated ESP32-S3 ROM bootloader
// so SLIP sync, register reads, partition inspection, backups, and flashing run end-to-end in --sim.
type SimROMResponder struct {
	mu           sync.Mutex
	scene        string
	regs         map[uint32]uint32
	flash        []byte
	writeOffset  uint32
	writeBlockSz uint32
	writeTotal   uint32
}

// NewSimROMResponder constructs a SimROMResponder configured for sceneSlug
// ("esp32s3_ok", "esp32s3_crash", "esp32s3_psram", "esp32s3_nvs").
func NewSimROMResponder(sceneSlug string) *SimROMResponder {
	r := &SimROMResponder{
		scene: sceneSlug,
		regs:  make(map[uint32]uint32),
		flash: make([]byte, simFlashSize),
	}
	for i := range r.flash {
		r.flash[i] = 0xFF
	}
	r.initSceneState(sceneSlug)
	return r
}

// HandleSLIP processes one SLIP-framed ROM command and returns a SLIP-framed ROM response.
func (r *SimROMResponder) HandleSLIP(tx []byte) []byte {
	raw, err := DecodeSLIP(tx)
	if err != nil || len(raw) < romHeaderSize || raw[0] != dirRequest {
		return nil
	}
	op := raw[1]
	size := int(binary.LittleEndian.Uint16(raw[2:4]))
	cs := binary.LittleEndian.Uint32(raw[4:8])
	body := raw[romHeaderSize:]
	if len(body) < size {
		return nil
	}
	body = body[:size]

	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dispatchLocked(op, body, cs)
}

func (r *SimROMResponder) dispatchLocked(op uint8, body []byte, cs uint32) []byte {
	switch op {
	case OpSync, OpSPIAttach, OpSPISetParams, OpChangeBaud, OpFlashEnd:
		return buildSimResponse(op, 0, nil, 0, 0)
	case OpReadReg:
		if len(body) < 4 {
			return buildSimResponse(op, 0, nil, 1, 0x05)
		}
		addr := binary.LittleEndian.Uint32(body[0:4])
		return buildSimResponse(op, r.regs[addr], nil, 0, 0)
	case OpReadFlashSlow:
		return r.handleReadFlashLocked(op, body)
	case OpFlashBegin:
		return r.handleFlashBeginLocked(op, body)
	case OpFlashData:
		return r.handleFlashDataLocked(op, body, cs)
	case OpSPIFlashMD5:
		return r.handleFlashMD5Locked(op, body)
	default:
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
}

func (r *SimROMResponder) handleReadFlashLocked(op uint8, body []byte) []byte {
	if len(body) < 8 {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	off := int(binary.LittleEndian.Uint32(body[0:4]))
	ln := int(binary.LittleEndian.Uint32(body[4:8]))
	if ln <= 0 || ln > 4096 {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	out := make([]byte, ln)
	for i := range out {
		if off+i >= 0 && off+i < len(r.flash) {
			out[i] = r.flash[off+i]
		} else {
			out[i] = 0xFF
		}
	}
	return buildSimResponse(op, 0, out, 0, 0)
}

func (r *SimROMResponder) handleFlashBeginLocked(op uint8, body []byte) []byte {
	if len(body) < 16 {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	r.writeTotal = binary.LittleEndian.Uint32(body[0:4])
	r.writeBlockSz = binary.LittleEndian.Uint32(body[8:12])
	r.writeOffset = binary.LittleEndian.Uint32(body[12:16])
	return buildSimResponse(op, 0, nil, 0, 0)
}

func (r *SimROMResponder) handleFlashDataLocked(op uint8, body []byte, wantCS uint32) []byte {
	if len(body) < 16 {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	dataLen := binary.LittleEndian.Uint32(body[0:4])
	seq := binary.LittleEndian.Uint32(body[4:8])
	payload := body[16:]
	if uint32(len(payload)) < dataLen || XORChecksum(payload[:dataLen]) != wantCS {
		return buildSimResponse(op, 0, nil, 1, 0x07)
	}
	dst := int(r.writeOffset + seq*r.writeBlockSz)
	for i := 0; i < int(dataLen) && dst+i < len(r.flash); i++ {
		r.flash[dst+i] = payload[i]
	}
	return buildSimResponse(op, 0, nil, 0, 0)
}

func (r *SimROMResponder) handleFlashMD5Locked(op uint8, body []byte) []byte {
	if len(body) < 8 {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	off := int(binary.LittleEndian.Uint32(body[0:4]))
	ln := int(binary.LittleEndian.Uint32(body[4:8]))
	if off < 0 || ln < 0 || off+ln > len(r.flash) {
		return buildSimResponse(op, 0, nil, 1, 0x05)
	}
	sum := md5.Sum(r.flash[off : off+ln])
	return buildSimResponse(op, 0, []byte(hex.EncodeToString(sum[:])), 0, 0)
}

func (r *SimROMResponder) initSceneState(sceneSlug string) {
	r.regs[RegChipMagic] = MagicESP32S3
	r.regs[RegS3GPIOTrap] = 0x00000008 // SPI_FAST_FLASH_BOOT
	// MAC: 34:85:18:AB:CD:EF, 16MB Flash (code 3), 8MB Octal PSRAM (code 1), rev v0.2
	r.regs[RegS3EFuseMac0] = 0x18ABCDEF
	r.regs[RegS3EFuseMac1] = 0x00003485 | (3 << 21) | (1 << 24)
	r.regs[RegS3EFuseSys2] = 1 << 28
	r.regs[RegS3EFuseSys3] = (2 << 18) // minor=2, major=0, pkg=0 (QFN56 S3R8)

	if sceneSlug == "esp32s3_ok" {
		// Hardened production posture: Secure Boot V2 + Flash Encryption (cnt=1) + Download locked.
		r.regs[RegS3EFuseRepeat0] = 1 << 18
		r.regs[RegS3EFuseRepeat2] = (1 << 20) | (1 << 18)
	} else {
		// Development posture: Secure Boot OFF, Flash Encryption OFF.
		r.regs[RegS3EFuseRepeat0] = 0
		r.regs[RegS3EFuseRepeat2] = 0
	}

	writeSimPartitionTable(r.flash[0x8000:])
	writeSimNVSPage(r.flash[0x9000:], sceneSlug == "esp32s3_nvs")
	writeSimAppImage(r.flash[0x10000:], sceneSlug)
}

func buildSimResponse(op uint8, val uint32, payload []byte, status, errCode uint8) []byte {
	bodyLen := len(payload) + 2
	pkt := make([]byte, romHeaderSize+bodyLen)
	pkt[0] = dirResponse
	pkt[1] = op
	binary.LittleEndian.PutUint16(pkt[2:4], uint16(bodyLen))
	binary.LittleEndian.PutUint32(pkt[4:8], val)
	copy(pkt[romHeaderSize:], payload)
	pkt[romHeaderSize+len(payload)] = status
	pkt[romHeaderSize+len(payload)+1] = errCode
	return EncodeSLIP(pkt)
}

func writeSimPartitionTable(dst []byte) {
	type pdef struct {
		name      string
		typ, sub  uint8
		off, size uint32
	}
	defs := []pdef{
		{"nvs", 0x01, 0x02, 0x9000, 0x6000},
		{"otadata", 0x01, 0x00, 0xF000, 0x2000},
		{"app0", 0x00, 0x10, 0x10000, 0x180000},
		{"spiffs", 0x01, 0x82, 0x190000, 0x60000},
	}
	pos := 0
	for _, d := range defs {
		e := dst[pos : pos+32]
		clear(e)
		e[0], e[1] = 0xAA, 0x50
		e[2], e[3] = d.typ, d.sub
		binary.LittleEndian.PutUint32(e[4:8], d.off)
		binary.LittleEndian.PutUint32(e[8:12], d.size)
		copy(e[12:28], d.name)
		pos += 32
	}
	// MD5 sentinel block (0xEB 0xEB + 14x 0xFF + 16-byte MD5 of entries).
	md5Blk := dst[pos : pos+32]
	md5Blk[0], md5Blk[1] = 0xEB, 0xEB
	for i := 2; i < 16; i++ {
		md5Blk[i] = 0xFF
	}
	sum := md5.Sum(dst[:pos])
	copy(md5Blk[16:32], sum[:])
}

func writeSimNVSPage(dst []byte, includePlaintextSecret bool) {
	if !includePlaintextSecret {
		return
	}
	// Authentic ESP-IDF NVS active page header (state=0xFFFFFFFE, seq=0, ver=0xFE)
	// followed by plaintext wifi/sta.pswd + mqtt/api_key credentials for audit testing.
	dst[0], dst[1], dst[2], dst[3] = 0xFE, 0xFF, 0xFF, 0xFF
	dst[4], dst[5], dst[6], dst[7] = 0x00, 0x00, 0x00, 0x00
	dst[8] = 0xFE
	blob := "wifi\x00sta.ssid\x00LabAP_5G\x00sta.pswd\x00SuperSecretLabWiFi2026!\x00wifi_pass=SuperSecretLabWiFi2026!\x00mqtt\x00api_key\x00tok_live_99182736\x00"
	copy(dst[64:64+len(blob)], blob)
}

func writeSimAppImage(dst []byte, sceneSlug string) {
	// 24-byte esp_image_header_t + 8-byte segment header + 256-byte esp_app_desc_t.
	dst[0] = ESPImageMagic
	dst[1] = 4    // segment count
	dst[2] = 0x02 // DIO
	dst[3] = 0x3F // 8MB/80MHz encoded nibble
	binary.LittleEndian.PutUint32(dst[4:8], 0x40374000)

	desc := dst[32 : 32+256]
	clear(desc)
	binary.LittleEndian.PutUint32(desc[0:4], 0xABCD5432)
	ver := "v1.4.2-s3"
	if sceneSlug == "esp32s3_crash" {
		ver = "v1.4.3-rc1-leak"
	}
	copy(desc[16:48], ver)
	copy(desc[48:80], "cardputer_sensor_node")
	copy(desc[80:96], "12:34:56")
	copy(desc[96:112], "Nov 25 2026")
	copy(desc[112:144], "v5.3.1")
}
