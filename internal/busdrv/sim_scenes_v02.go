package busdrv

import (
	"fmt"
	"time"
)

func isESP32S3Scene(sc SimScene) bool {
	switch sc {
	case SceneESP32S3Healthy, SceneESP32S3CrashLeak, SceneESP32S3PSRAMBootloop, SceneESP32S3NVSAudit:
		return true
	default:
		return false
	}
}

func simUARTPortsForScene(sc SimScene) []UARTPortInfo {
	if isESP32S3Scene(sc) {
		return []UARTPortInfo{
			{Path: "/dev/ttyS0", Name: "Mini UART (ttyS0)", IsUSB: false},
			{
				Path:            "/dev/ttyACM0",
				Name:            "ESP32-S3 USB-JTAG (ttyACM0)",
				IsUSB:           true,
				USBVID:          esp32USBVID,
				USBPID:          esp32S3USBPID,
				Product:         "USB JTAG/serial debug unit",
				IsESP32S3Native: true,
			},
		}
	}
	usbName := "CP2102 USB-UART (ttyUSB0)"
	product := "CP2102 USB to UART Bridge"
	vid, pid := "10c4", "ea60"
	if sc == SceneUARTGPS {
		usbName = "u-blox GPS Receiver (ttyUSB0)"
		product = "u-blox 7 - GPS/GNSS Receiver"
		vid, pid = "1546", "01a7"
	}
	return []UARTPortInfo{
		{Path: "/dev/ttyS0", Name: "Mini UART (ttyS0)", IsUSB: false},
		{
			Path:    "/dev/ttyUSB0",
			Name:    usbName,
			IsUSB:   true,
			USBVID:  vid,
			USBPID:  pid,
			Product: product,
		},
	}
}

func simUARTChunkV02(sc SimScene, baud int, seq int) []byte {
	if !isESP32S3Scene(sc) {
		return nil
	}
	if baud != 115200 {
		return simGarbledFramingBytes(seq, 48)
	}
	switch sc {
	case SceneESP32S3Healthy:
		return simESP32S3HealthyUART(seq)
	case SceneESP32S3CrashLeak:
		return simESP32S3CrashLeakUART(seq)
	case SceneESP32S3PSRAMBootloop:
		return simESP32S3PSRAMBootloopUART(seq)
	case SceneESP32S3NVSAudit:
		return simESP32S3NVSAuditUART(seq)
	default:
		return nil
	}
}

func simESP32S3HealthyUART(seq int) []byte {
	if seq == 1 || seq%8 == 1 {
		return []byte(
			"ESP-ROM:esp32s3-20210327\r\n" +
				"Build:Mar 27 2021\r\n" +
				"rst:0x1 (POWERON),boot:0x8 (SPI_FAST_FLASH_BOOT)\r\n" +
				"I (42) boot: ESP-IDF v5.3.1 2nd stage bootloader\r\n" +
				"I (295) octal_psram: Found 8MB PSRAM device\r\n" +
				"I (340) wifi: connected ch=6 rssi=-48\r\n",
		)
	}
	heap := 248320 - (seq%4)*64
	psram := 7912448 - (seq%3)*128
	return []byte(fmt.Sprintf(
		"I (%d) health: free_heap=%d psram_free=%d\r\n"+
			"{\"ts\":%d,\"free_heap\":%d,\"psram_free\":%d,\"temp_c\":36.4,\"mode\":\"wifi_ok\"}\r\n",
		seq*1000, heap, psram, seq*1000, heap, psram,
	))
}

func simESP32S3CrashLeakUART(seq int) []byte {
	// Leak rate: -6.4 KB/min = -6553.6 B/min (~1092 B every 10 s sample).
	step := seq - 1
	leaked := (step * 6554) / 6
	freeHeap := max(248320-leaked, 16384)
	tsMs := seq * 10000
	if seq%5 == 0 {
		return []byte(fmt.Sprintf(
			"W (%d) memmon: free_heap=%d psram_free=7864320\r\n"+
				"Guru Meditation Error: Core  1 panic'ed (LoadProhibited). Exception was unhandled.\r\n"+
				"Core  1 register dump:\r\n"+
				"PC      : 0x4200841a  PS      : 0x00060a30  A0      : 0x82009120  A1      : 0x3fcb1200\r\n"+
				"EXCCAUSE: 0x0000001c  EXCVADDR: 0x00000014\r\n"+
				"Backtrace: 0x42008417:0x3fcb1200 0x42009120:0x3fcb1230\r\n",
			tsMs, freeHeap,
		))
	}
	return []byte(fmt.Sprintf(
		"I (%d) app_worker: free_heap=%d psram_free=7864320\r\n",
		tsMs, freeHeap,
	))
}

func simESP32S3PSRAMBootloopUART(seq int) []byte {
	return []byte(fmt.Sprintf(
		"ESP-ROM:esp32s3-20210327\r\n"+
			"Build:Mar 27 2021\r\n"+
			"rst:0x3 (RTC_SW_SYS_RST),boot:0x8 (SPI_FAST_FLASH_BOOT)\r\n"+
			"I (38) boot: ESP-IDF v5.3.1 2nd stage bootloader (cycle=%d)\r\n"+
			"E (128) octal_psram: PSRAM ID read error: 0xffffffff, PSRAM chip not found or not supported\r\n"+
			"E (134) cpu_start: Failed to init external RAM!\r\n"+
			"abort() was called at PC 0x40378c12 on core 0\r\n",
		seq,
	))
}

func simESP32S3NVSAuditUART(seq int) []byte {
	if seq == 1 || seq%6 == 1 {
		return []byte(
			"ESP-ROM:esp32s3-20210327\r\n" +
				"rst:0x1 (POWERON),boot:0x8 (SPI_FAST_FLASH_BOOT)\r\n" +
				"I (45) boot: ESP-IDF v5.3.1 2nd stage bootloader\r\n" +
				"W (52) boot: Flash encryption is disabled; Secure Boot V2 is disabled\r\n" +
				"I (96) nvs: Mounted unencrypted NVS partition at 0x9000 (wifi/sta.pswd present)\r\n",
		)
	}
	return []byte(fmt.Sprintf(
		"I (%d) net_cfg: free_heap=242112 psram_free=7864320 nvs_enc=0\r\n",
		seq*1000,
	))
}

func simPowerForSceneV02(sc SimScene, tick uint64, rails RailState) (PowerSample, bool) {
	if !isESP32S3Scene(sc) {
		return PowerSample{}, false
	}
	railLoad := float32(0)
	if rails.Grove5V {
		railLoad += 45.0
	}
	if rails.Ext5V {
		railLoad += 60.0
	}
	switch sc {
	case SceneESP32S3Healthy:
		return simPowerS3Healthy(tick, railLoad), true
	case SceneESP32S3CrashLeak:
		return simPowerS3CrashLeak(tick, railLoad), true
	case SceneESP32S3PSRAMBootloop:
		return simPowerS3PSRAMBootloop(tick, railLoad), true
	default:
		return simPowerS3NVSAudit(tick, railLoad), true
	}
}

func simPowerS3Healthy(tick uint64, railLoad float32) PowerSample {
	curr, v := float32(42.0), float32(4155.0)
	if tick%10 >= 7 {
		curr = 212.0 + simSineRipple(tick, 10.0)
		v = 4125.0 + simSineRipple(tick, 4.0)
	}
	curr += railLoad
	return PowerSample{
		Timestamp: time.Now().UTC(), BatteryMV: v, CurrentMA: curr, PowerMW: v * curr / 1000.0,
		CapacityPct: 91, ChargeNowMAh: 1365, ChargeFullMAh: 1500, DesignMAh: 1500,
		CycleCount: 12, BatTempC: 27.8, CPUTempC: 41.2, IOETempC: 30.5,
		Status: "Discharging", Health: "Good",
		ADCMV: [6]float32{3302, v, 5015, 1800, 0, 1250},
	}
}

func simPowerS3CrashLeak(tick uint64, railLoad float32) PowerSample {
	curr := float32(238.0) + railLoad + simSineRipple(tick, 14.0)
	if tick%5 == 0 {
		curr += 75.0
	}
	v := float32(4065.0) - (curr-200.0)*0.18
	return PowerSample{
		Timestamp: time.Now().UTC(), BatteryMV: v, CurrentMA: curr, PowerMW: v * curr / 1000.0,
		CapacityPct: 82, ChargeNowMAh: 1230, ChargeFullMAh: 1500, DesignMAh: 1500,
		CycleCount: 16, BatTempC: 31.4, CPUTempC: 47.6, IOETempC: 33.8,
		Status: "Discharging", Health: "Good",
		ADCMV: [6]float32{3290, v, 4980, 1796, 0, 1245},
	}
}

func simPowerS3PSRAMBootloop(tick uint64, railLoad float32) PowerSample {
	// Periodic 450 ms sawtooth bootloop (9 ticks @ 50 ms): 65 mA -> 415 mA -> sharp reset drop.
	sawStep := float32(tick % 9)
	curr := 65.0 + sawStep*43.75 + railLoad
	v := 4110.0 - sawStep*38.0
	return PowerSample{
		Timestamp: time.Now().UTC(), BatteryMV: v, CurrentMA: curr, PowerMW: v * curr / 1000.0,
		CapacityPct: 76, ChargeNowMAh: 1140, ChargeFullMAh: 1500, DesignMAh: 1500,
		CycleCount: 19, BatTempC: 33.2, CPUTempC: 51.0, IOETempC: 35.4,
		Status: "Discharging", Health: "Warning",
		ADCMV: [6]float32{3265 - sawStep*8.0, v, 4910 - sawStep*22.0, 1788, 0, 1240},
	}
}

func simPowerS3NVSAudit(tick uint64, railLoad float32) PowerSample {
	curr := float32(195.0) + railLoad + simSineRipple(tick, 8.0)
	v := float32(4120.0) + simSineRipple(tick, 5.0)
	return PowerSample{
		Timestamp: time.Now().UTC(), BatteryMV: v, CurrentMA: curr, PowerMW: v * curr / 1000.0,
		CapacityPct: 86, ChargeNowMAh: 1290, ChargeFullMAh: 1500, DesignMAh: 1500,
		CycleCount: 15, BatTempC: 29.1, CPUTempC: 43.8, IOETempC: 31.6,
		Status: "Discharging", Health: "Good",
		ADCMV: [6]float32{3300, v, 5005, 1800, 0, 1248},
	}
}
