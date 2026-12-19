package esp32

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// NVSSecretFinding records a potentially sensitive key in unencrypted NVS with its value strictly redacted.
type NVSSecretFinding struct {
	Namespace     string `json:"namespace"`
	Key           string `json:"key"`
	RedactedValue string `json:"redacted_value"`
}

// NVSAudit summarizes unencrypted NVS namespaces and redacted credential risk findings.
type NVSAudit struct {
	Namespaces []string           `json:"namespaces"`
	Findings   []NVSSecretFinding `json:"findings"`
	HighRisk   bool               `json:"high_risk"`
}

var (
	nvsKnownNamespaces = []string{"wifi", "nvs.net80211", "mqtt", "ble", "tls", "cfg", "auth", "cloud"}
	nvsSecretKeys      = []string{
		"sta.pswd", "wifi_pass", "psk", "password", "passwd",
		"api_key", "api_token", "auth_token", "mqtt_pass", "secret", "private_key",
	}
)

// ScanNVSPlaintextRisk scans a raw flash/NVS slice for plaintext credentials.
// STRICT PRIVACY INVARIANT: RedactedValue ALWAYS contains "[REDACTED len=N]", never raw secrets.
func ScanNVSPlaintextRisk(raw []byte) NVSAudit {
	var audit NVSAudit
	if len(raw) == 0 {
		return audit
	}
	tokens := extractASCIIFields(raw)
	seenNS := make(map[string]bool)
	seenFinding := make(map[string]bool)
	curNS := "nvs"

	for i, tok := range tokens {
		low := strings.ToLower(tok)
		if isKnownNamespace(low) {
			curNS = tok
			if !seenNS[tok] {
				seenNS[tok] = true
				audit.Namespaces = append(audit.Namespaces, tok)
			}
			continue
		}
		if key, valLen, ok := matchSecretToken(tok, tokens, i); ok {
			sig := curNS + "/" + key
			if !seenFinding[sig] {
				seenFinding[sig] = true
				audit.Findings = append(audit.Findings, NVSSecretFinding{
					Namespace:     curNS,
					Key:           key,
					RedactedValue: fmt.Sprintf("[REDACTED len=%d]", valLen),
				})
			}
		}
	}
	audit.HighRisk = len(audit.Findings) > 0
	return audit
}

// Domain 28 SSOT byte tokens (package-level slices for 0-alloc bytes.Index scans).
var (
	auditAppDescMagic = []byte{0x32, 0x54, 0xCD, 0xAB}
	auditIDFTokens    = [][]byte{[]byte("esp_idf"), []byte("ESP-IDF"), []byte("FreeRTOS"), []byte("app_main"), []byte("nvs_flash"), []byte("esp_netif")}
	auditArduTokens   = [][]byte{[]byte("arduino"), []byte("Arduino"), []byte("ESP32-Arduino"), []byte("HardwareSerial"), []byte("WiFi.h"), []byte("setup()")}
	auditMPYTokens    = [][]byte{[]byte("MicroPython"), []byte("CircuitPython"), []byte("boot.py"), []byte("main.py"), []byte("mp_obj"), []byte("py/vm.c")}
	auditIoTTokens    = [][]byte{[]byte("esphome"), []byte("ESPHome"), []byte("tasmota"), []byte("Tasmota"), []byte("sonoff"), []byte("homeassistant")}
	auditSecretTokens = [][]byte{[]byte("wifi_pass"), []byte("ssid"), []byte("psk"), []byte("BEGIN PRIVATE KEY"), []byte("api_key"), []byte("mqtt_pass"), []byte("password"), []byte("secret"), []byte("auth_token")}
	auditFSTokens     = [][]byte{[]byte("littlefs"), []byte("FAT12   "), []byte("FAT16   "), []byte("MSDOS5.0"), []byte("spiffs"), []byte("SPIFFS")}
	auditBoot2Tokens  = [][]byte{[]byte("2nd stage bootloader"), []byte("bootloader"), []byte("mmu_hal"), []byte("flash_qio_mode"), []byte("Loaded app")}
)

// ExtractAuditTensor encodes a raw firmware/flash slice into the exact Domain 28 [2, 64] float32 tensor (0 allocs).
func ExtractAuditTensor(raw []byte, out *[2 * 64]float32) {
	if out == nil {
		return
	}
	clear(out[:])
	n := len(raw)
	if n == 0 {
		return
	}
	entropy, printableR, zeroR, ffR := fillAuditHistogram(raw, out)
	e9Valid := n >= 24 && raw[0] == ESPImageMagic && raw[1] >= 1 && raw[1] <= 16
	appDesc := hasBytes(raw, auditAppDescMagic)
	boot2 := hasAnyToken(raw, auditBoot2Tokens)
	nvsHdr := n >= 32 && raw[0] == 0xFE && raw[1] == 0xFF && raw[2] == 0xFF && raw[3] == 0xFF && (raw[8] == 0xFE || raw[8] == 0xFD)
	fsMagic := hasAnyToken(raw, auditFSTokens) || (n >= 512 && raw[510] == 0x55 && raw[511] == 0xAA)

	sc := out[64:80]
	sc[0], sc[1], sc[2], sc[3] = clampUnit(float32(entropy/8.0)), printableR, zeroR, ffR
	sc[4], sc[5] = boolFloat(e9Valid), boolFloat(appDesc)
	sc[6], sc[7] = boolFloat(hasAnyToken(raw, auditIDFTokens)), boolFloat(hasAnyToken(raw, auditArduTokens))
	sc[8], sc[9] = boolFloat(hasAnyToken(raw, auditMPYTokens)), boolFloat(hasAnyToken(raw, auditIoTTokens))
	sc[10], sc[11] = boolFloat(nvsHdr), boolFloat(hasAnyToken(raw, auditSecretTokens))
	sc[12], sc[13] = boolFloat(fsMagic), boolFloat(boot2)
	sc[14] = boolFloat(entropy > 7.5)
	sc[15] = boolFloat(isLikelyTruncatedImage(raw, zeroR, ffR, appDesc, boot2))

	k := min(n, 48)
	for i := range k {
		out[80+i] = float32(raw[i]) / 255.0
	}
}

func fillAuditHistogram(raw []byte, out *[2 * 64]float32) (entropy float64, printableR, zeroR, ffR float32) {
	var counts [256]uint32
	var printable, zeros, ffs uint32
	for _, b := range raw {
		counts[b]++
		if b >= 0x20 && b <= 0x7E {
			printable++
		}
		if b == 0x00 {
			zeros++
		} else if b == 0xFF {
			ffs++
		}
	}
	total := float64(len(raw))
	invN := float32(1.0 / total)
	for bin := range 64 {
		c := counts[bin*4] + counts[bin*4+1] + counts[bin*4+2] + counts[bin*4+3]
		out[bin] = float32(c) * invN
	}
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / total
			entropy -= p * math.Log2(p)
		}
	}
	return entropy, float32(printable) * invN, float32(zeros) * invN, float32(ffs) * invN
}

func isLikelyTruncatedImage(raw []byte, zeroRatio, ffRatio float32, hasAppDesc, hasBoot2 bool) bool {
	if len(raw) < 24 || raw[0] != ESPImageMagic {
		return false
	}
	if raw[1] == 0 || raw[1] > 16 {
		return true
	}
	return len(raw) >= 128 && !hasAppDesc && !hasBoot2 && (ffRatio > 0.55 || zeroRatio > 0.55)
}

func hasBytes(haystack, needle []byte) bool { return bytes.Index(haystack, needle) >= 0 }

func hasAnyToken(haystack []byte, tokens [][]byte) bool {
	for _, tok := range tokens {
		if bytes.Index(haystack, tok) >= 0 {
			return true
		}
	}
	return false
}

func boolFloat(b bool) float32 {
	if b {
		return 1.0
	}
	return 0.0
}

func clampUnit(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func extractASCIIFields(raw []byte) []string {
	var out []string
	start := -1
	for i, b := range raw {
		if b >= 0x20 && b <= 0x7E {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			if i-start >= 3 {
				out = append(out, string(raw[start:i]))
			}
			start = -1
		}
	}
	if start >= 0 && len(raw)-start >= 3 {
		out = append(out, string(raw[start:]))
	}
	return out
}

func isKnownNamespace(low string) bool {
	for _, ns := range nvsKnownNamespaces {
		if low == ns {
			return true
		}
	}
	return false
}

func matchSecretToken(tok string, tokens []string, idx int) (key string, valLen int, ok bool) {
	if k, v, found := strings.Cut(tok, "="); found {
		if isSecretKeyName(strings.ToLower(strings.TrimSpace(k))) && len(strings.TrimSpace(v)) > 0 {
			return strings.TrimSpace(k), len(strings.TrimSpace(v)), true
		}
	}
	if strings.Contains(tok, "BEGIN PRIVATE KEY") {
		return "private_key", len(tok), true
	}
	if isSecretKeyName(strings.ToLower(tok)) {
		if idx+1 < len(tokens) {
			valLen = len(tokens[idx+1])
		}
		return tok, valLen, true
	}
	return "", 0, false
}

func isSecretKeyName(low string) bool {
	for _, k := range nvsSecretKeys {
		if low == k || strings.Contains(low, k) {
			return true
		}
	}
	return false
}
