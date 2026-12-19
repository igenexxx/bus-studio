package ui

import (
	"fmt"
	"math"
	"strings"

	"bus-studio/internal/busengine"
	"bus-studio/internal/esp32"
	"bus-studio/internal/fb"
)

func (a *App) drawESP(c *fb.Canvas) {
	switch a.esp.SubView {
	case 1:
		a.drawESPCrashView(c)
	case 2:
		a.drawESPPowerView(c)
	default:
		a.drawESPChipView(c)
	}
}

func (a *App) drawESPChipView(c *fb.Canvas) {
	esp := a.snap.ESP
	a.drawESPChipHeaderCard(c, esp)
	a.drawESPPartitionPanel(c, esp)
	a.drawESPAppAndNVSPanel(c, esp)
	a.drawNavBarStyled(c,
		[5]string{"PROBE", "VIEW", "BKUP", "AUDIT", "NEXT"},
		[5]uint16{fb.ColCyan, fb.ColEmerald, fb.ColAmber, fb.ColMagenta, 0},
	)
}

func (a *App) drawESPChipHeaderCard(c *fb.Canvas, esp busengine.ESPSnapshot) {
	sec := esp.Security
	grade := sec.Grade
	if grade == "" {
		grade = "-"
	}
	border := fb.ColCyan
	if esp.Chip.Valid && sec.Grade != "" {
		border = gradeColor(sec.Grade)
	}
	drawPanel(c, 4, 18, 312, 38, border)

	// Row 1: Chip identity + USB Native / USB-SW hint + SEC grade badge
	chipTitle := formatESPChipTitle(esp.Chip)
	c.DrawText(8, 21, truncate(chipTitle, 29), fb.ColFg, 1)

	usbTxt, usbCol := formatESPUSBBadge(esp)
	if usbTxt != "" {
		w := len(usbTxt)*6 + 3
		c.DrawBadge(274-w, 20, usbTxt, fb.ColBg, usbCol)
	}
	secCol := fb.ColMuted
	if sec.Grade != "" {
		secCol = gradeColor(sec.Grade)
	}
	c.DrawBadge(278, 20, "SEC:"+grade, fb.ColBg, secCol)

	// Row 2: MAC + Port + Sub-view indicator
	c.DrawText(8, 33, truncate(formatESPMacPort(esp), 39), fb.ColMuted, 1)
	c.DrawText(252, 33, "[1/3 CHIP]", fb.ColCyan, 1)

	// Row 3: Read-only eFuse security flags
	drawESPEFuseFlags(c, esp)
}

func formatESPChipTitle(ch esp32.ChipInfo) string {
	if !ch.Valid {
		return "ESP32-S3 (Press [4] PROBE)"
	}
	fam := ch.Family
	if fam == "" {
		fam = "ESP32-S3"
	}
	rev := strings.TrimPrefix(strings.ToLower(ch.Revision), "v")
	if rev != "" {
		rev = " Rev" + rev
	}
	mem := ""
	if ch.FlashSizeMB > 0 {
		mem = fmt.Sprintf(" %dM", ch.FlashSizeMB)
		if ch.PSRAMSizeMB > 0 {
			mode := ch.PSRAMMode
			if mode == "" {
				mode = "OPI"
			}
			mem += fmt.Sprintf("/%dM %s", ch.PSRAMSizeMB, mode)
		}
	}
	return fam + rev + mem
}

func formatESPUSBBadge(esp busengine.ESPSnapshot) (string, uint16) {
	if esp.USBHostHint {
		return "USB-SW:HOST?", fb.ColAmber
	}
	if esp.IsS3Native {
		if esp.USBVID != "" && esp.USBPID != "" {
			return esp.USBVID + ":" + esp.USBPID, fb.ColCyan
		}
		return "303a:1001", fb.ColCyan
	}
	if esp.Connected && esp.USBVID != "" && esp.USBPID != "" {
		return esp.USBVID + ":" + esp.USBPID, fb.ColEmerald
	}
	if esp.Connected {
		return "UART", fb.ColEmerald
	}
	return "", 0
}

func formatESPMacPort(esp busengine.ESPSnapshot) string {
	mac := esp.Chip.MAC
	if mac == "" {
		mac = "--:--:--:--:--:--"
	}
	port := esp.Port
	if port == "" {
		port = "no port"
	}
	return fmt.Sprintf("MAC:%s  %s", mac, port)
}

func drawESPEFuseFlags(c *fb.Canvas, esp busengine.ESPSnapshot) {
	sec := esp.Security
	sbTxt, sbCol := "SBv2:OFF", fb.ColRed
	if sec.SecureBootV2 {
		sbTxt, sbCol = "SBv2:ON ", fb.ColEmerald
	}
	feTxt, feCol := "FE:OFF", fb.ColRed
	if sec.FlashEncryption {
		feTxt, feCol = "FE:ON ", fb.ColEmerald
	}
	jtTxt, jtCol := "JTAG:ON ", fb.ColAmber
	if sec.USBJTAGDisabled {
		jtTxt, jtCol = "JTAG:OFF", fb.ColEmerald
	}
	dlTxt, dlCol := "DL:ON ", fb.ColAmber
	if sec.DownloadModeDis {
		dlTxt, dlCol = "DL:OFF", fb.ColEmerald
	}
	if !esp.Chip.Valid {
		sbCol, feCol, jtCol, dlCol = fb.ColMuted, fb.ColMuted, fb.ColMuted, fb.ColMuted
	}
	c.DrawText(8, 45, sbTxt, sbCol, 1)
	c.DrawText(62, 45, feTxt, feCol, 1)
	c.DrawText(104, 45, jtTxt, jtCol, 1)
	c.DrawText(158, 45, dlTxt, dlCol, 1)
	pkg := esp.Chip.Package
	if pkg == "" {
		pkg = fmt.Sprintf("Strap:0x%02X", esp.Chip.StrappingBoot&0xFF)
	}
	c.DrawText(202, 45, truncate(pkg, 18), fb.ColMuted, 1)
}

type flashBarSeg struct {
	name string
	size uint32
	col  uint16
}

func (a *App) drawESPPartitionPanel(c *fb.Canvas, esp busengine.ESPSnapshot) {
	drawPanel(c, 4, 58, 312, 40, fb.ColBorder)
	c.DrawText(8, 61, "FLASH PARTITIONS (0x8000)", fb.ColCyan, 1)

	segs := buildFlashBarSegments(esp.Partitions, esp.NVSRisk.HighRisk)
	cntTxt := fmt.Sprintf("%d parts", len(esp.Partitions))
	if len(esp.Partitions) == 0 {
		cntTxt = "default map"
	}
	c.DrawText(312-len(cntTxt)*6, 61, cntTxt, fb.ColMuted, 1)

	drawProportionalFlashBar(c, 8, 72, 304, 13, segs)
	drawPartitionLegend(c, 8, 88)
}

func buildFlashBarSegments(parts []esp32.PartitionEntry, nvsHighRisk bool) []flashBarSeg {
	nvsCol := fb.ColAmber
	if nvsHighRisk {
		nvsCol = fb.ColRed
	}
	segs := []flashBarSeg{
		{name: "boot", size: 0x8000, col: fb.ColMuted},
		{name: "part", size: 0x1000, col: fb.ColFg},
	}
	if len(parts) == 0 {
		return append(segs,
			flashBarSeg{name: "nvs", size: 0x6000, col: nvsCol},
			flashBarSeg{name: "ota_0", size: 0x180000, col: fb.ColCyan},
			flashBarSeg{name: "ota_1", size: 0x180000, col: fb.ColEmerald},
			flashBarSeg{name: "spiffs", size: 0x80000, col: fb.ColMagenta},
		)
	}
	for _, p := range parts {
		if len(segs) >= 7 {
			break
		}
		segs = append(segs, flashBarSeg{
			name: p.Name,
			size: max(p.Size, uint32(0x4000)),
			col:  partitionColor(p, nvsHighRisk),
		})
	}
	return segs
}

func partitionColor(p esp32.PartitionEntry, nvsHighRisk bool) uint16 {
	low := strings.ToLower(p.Name)
	switch {
	case strings.Contains(low, "nvs") || (p.Type == 0x01 && p.SubType == 0x02):
		if nvsHighRisk {
			return fb.ColRed
		}
		return fb.ColAmber
	case strings.Contains(low, "ota_1") || strings.Contains(low, "app1") || (p.Type == 0x00 && p.SubType == 0x11):
		return fb.ColEmerald
	case p.Type == 0x00 || strings.Contains(low, "ota_0") || strings.Contains(low, "app"):
		return fb.ColCyan
	case strings.Contains(low, "spiffs") || strings.Contains(low, "littlefs") || strings.Contains(low, "fat") || p.SubType == 0x82:
		return fb.ColMagenta
	default:
		return fb.RGB565(0x60, 0xa5, 0xfa)
	}
}

func drawProportionalFlashBar(c *fb.Canvas, x, y, w, h int, segs []flashBarSeg) {
	c.FillRect(x, y, w, h, fb.ColBg)
	if len(segs) == 0 {
		c.DrawRect(x, y, w, h, fb.ColBorder)
		return
	}
	const minSegW = 24
	weights := make([]float64, len(segs))
	var sumW float64
	for i, s := range segs {
		weights[i] = math.Sqrt(float64(max(s.size, 0x1000)))
		sumW += weights[i]
	}
	remW := max(0, (w-2)-minSegW*len(segs))
	curX := x + 1
	for i, s := range segs {
		sw := minSegW
		if sumW > 0 {
			sw += int(math.Round(float64(remW) * weights[i] / sumW))
		}
		if i == len(segs)-1 {
			sw = (x + w - 1) - curX
		}
		if sw < 2 {
			continue
		}
		c.FillRect(curX, y+1, sw-1, h-2, s.col)
		lbl := s.name
		if sw < len(lbl)*6+4 && len(lbl) > 3 {
			lbl = lbl[:3]
		}
		if sw >= len(lbl)*6+4 {
			c.DrawTextCentered(curX+sw/2, y+3, lbl, fb.ColBg, 1)
		}
		curX += sw
	}
	c.DrawRect(x, y, w, h, fb.ColBorder)
}

func drawPartitionLegend(c *fb.Canvas, x, y int) {
	items := [6]struct {
		lbl string
		col uint16
	}{
		{"boot", fb.ColMuted},
		{"part", fb.ColFg},
		{"nvs", fb.ColAmber},
		{"ota_0", fb.ColCyan},
		{"ota_1", fb.ColEmerald},
		{"spiffs", fb.ColMagenta},
	}
	cx := x
	for _, it := range items {
		c.FillRect(cx, y+1, 5, 5, it.col)
		c.DrawText(cx+7, y, it.lbl, fb.ColMuted, 1)
		cx += len(it.lbl)*6 + 15
	}
}

func (a *App) drawESPAppAndNVSPanel(c *fb.Canvas, esp busengine.ESPSnapshot) {
	drawPanel(c, 4, 100, 312, 43, fb.ColBorder)

	appLine := "APP: Run [4] PROBE to parse 0xE9 app_desc"
	if esp.AppDesc.Valid {
		name := esp.AppDesc.ProjectName
		if name == "" {
			name = "esp32_app"
		}
		idf := esp.AppDesc.IDFVersion
		if idf == "" {
			idf = "IDF"
		}
		appLine = fmt.Sprintf("APP: %s %s | IDF %s", name, esp.AppDesc.Version, idf)
	}
	c.DrawText(8, 103, truncate(asciiClean(appLine), 50), fb.ColFg, 1)

	c.DrawText(8, 116, "D28:", fb.ColMagenta, 1)
	if esp.AuditML.Valid {
		aCol := fb.ColEmerald
		if esp.AuditML.SecretRisk >= 0.70 || esp.AuditML.Label == "NVS_Plaintext_Secrets_Risk" {
			aCol = fb.ColRed
		} else if esp.AuditML.SecretRisk >= 0.40 {
			aCol = fb.ColAmber
		}
		c.DrawBadge(34, 114, truncate(esp.AuditML.Label, 26), fb.ColBg, aCol)
		scoreTxt := fmt.Sprintf("%.0f%% R:%.0f%%", esp.AuditML.Confidence*100, esp.AuditML.SecretRisk*100)
		c.DrawText(312-len(scoreTxt)*6, 116, scoreTxt, aCol, 1)
	} else {
		c.DrawText(36, 116, "ESPFirmwareAuditNet-1D READY", fb.ColMuted, 1)
	}

	stripTxt, stripCol := formatNVSRiskStrip(esp)
	c.FillRect(6, 128, 308, 13, fb.ColSurfaceAlt)
	c.DrawRect(6, 128, 308, 13, stripCol)
	c.DrawText(10, 131, truncate(asciiClean(stripTxt), 49), stripCol, 1)
}
