package busdrv

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

func defaultRailsForScene(sc SimScene) RailState {
	switch sc {
	case SceneGroveBME280, SceneLogicServoPWM:
		return RailState{Grove5V: true, GroveFunc: true}
	case SceneSPIWinbond, ScenePowerBrownout:
		return RailState{Grove5V: true, Ext5V: true}
	default:
		return RailState{}
	}
}

func simI2CEntriesForScene(sc SimScene) []I2CScanEntry {
	entries := make([]I2CScanEntry, 0, len(OnboardI2CDrivers)+2)
	for addr, drv := range OnboardI2CDrivers {
		entries = append(entries, I2CScanEntry{
			Addr:         addr,
			Present:      true,
			KernelBound:  true,
			KernelDriver: drv,
		})
	}
	if sc == SceneGroveBME280 {
		entries = append(entries,
			I2CScanEntry{Addr: 0x3C, Present: true, KernelBound: false},
			I2CScanEntry{Addr: 0x76, Present: true, KernelBound: false},
		)
	}
	slices.SortFunc(entries, func(a, b I2CScanEntry) int {
		return cmp.Compare(a.Addr, b.Addr)
	})
	return entries
}

func simReadI2CReg(sc SimScene, addr, reg uint8, n int, tick uint64) ([]byte, error) {
	if sc == SceneGroveBME280 && addr == 0x76 {
		return simBME280Regs(reg, n, tick), nil
	}
	if sc == SceneGroveBME280 && addr == 0x3C {
		out := make([]byte, n)
		out[0] = 0x43 // SSD1306 display-on status byte
		return out, nil
	}
	if _, ok := OnboardI2CDrivers[addr]; !ok {
		return nil, fmt.Errorf("busdrv: no I2C ACK at 0x%02x", addr)
	}
	out := make([]byte, n)
	switch addr {
	case 0x68: // BMI270
		if reg == 0x00 {
			out[0] = 0x24
		}
	case 0x55: // BQ27220
		out[0] = 0x40
		if n > 1 {
			out[1] = 0x10 // 4160 mV LE
		}
	default:
		for i := range n {
			out[i] = byte((uint16(addr) + uint16(reg) + uint16(i)) & 0xFF)
		}
	}
	return out, nil
}

func simBME280Regs(reg uint8, n int, tick uint64) []byte {
	delta := int32((tick % 16)) - 8
	pressRaw := uint32(342000 + delta*18)
	tempRaw := uint32(519888 + delta*42)
	humRaw := uint16(29184 + delta*12)

	regs := make([]byte, 256)
	regs[0xD0] = 0x60 // BME280 WHO_AM_I
	copy(regs[0x88:], []byte{
		0x70, 0x6B, 0x43, 0x67, 0x18, 0xFC, 0x7D, 0x8E,
		0x43, 0xD6, 0xD0, 0x0B, 0x27, 0x0B, 0x8C, 0x00,
		0xF9, 0xFF, 0x8C, 0x3C, 0xF8, 0xC6, 0x70, 0x17,
	})
	regs[0xA1] = 0x4B
	regs[0xF2] = 0x01
	regs[0xF4] = 0x27
	regs[0xF7] = byte(pressRaw >> 12)
	regs[0xF8] = byte(pressRaw >> 4)
	regs[0xF9] = byte((pressRaw & 0x0F) << 4)
	regs[0xFA] = byte(tempRaw >> 12)
	regs[0xFB] = byte(tempRaw >> 4)
	regs[0xFC] = byte((tempRaw & 0x0F) << 4)
	regs[0xFD] = byte(humRaw >> 8)
	regs[0xFE] = byte(humRaw)

	out := make([]byte, n)
	for i := range n {
		out[i] = regs[(int(reg)+i)&0xFF]
	}
	return out
}

var simUBootStrings = []byte(
	"U-Boot 2024.04-cardputer (ARM64)\x00" +
		"bootcmd=sf probe; sf read 0x80000000 0x10000 0x40000; bootm\x00" +
		"console=ttyS0,115200n8 earlycon=uart8250\x00" +
		"mtdparts=spi0.1:256k(uboot),64k(env),7872k(rootfs)\x00" +
		"W25Q64JV 8MiB SPI NOR Flash Image\x00",
)

func simReadSPIFlash(sc SimScene, offset uint32, n int) []byte {
	out := make([]byte, n)
	if sc != SceneSPIWinbond {
		for i := range out {
			out[i] = 0xFF
		}
		return out
	}
	const squashOff = uint32(0x1000)
	for i := range n {
		addr := offset + uint32(i)
		switch {
		case addr < uint32(len(simUBootStrings)):
			out[i] = simUBootStrings[addr]
		case addr < squashOff:
			out[i] = 0x00
		case addr == squashOff:
			out[i] = 'h'
		case addr == squashOff+1:
			out[i] = 's'
		case addr == squashOff+2:
			out[i] = 'q'
		case addr == squashOff+3:
			out[i] = 's'
		default:
			x := addr*2654435761 ^ (addr >> 7) ^ 0xA55A1337
			x ^= x << 13
			x ^= x >> 17
			out[i] = byte(x ^ (x >> 8))
		}
	}
	return out
}

func simUARTChunk(sc SimScene, baud int, seq int) []byte {
	switch sc {
	case SceneUARTESPBoot:
		if baud != 115200 {
			return simGarbledFramingBytes(seq, 48)
		}
		if seq%3 == 1 {
			return []byte("ets Jun  8 2016 00:22:57\r\nrst:0x1 (POWERON_RESET),boot:0x13 (SPI_FAST_FLASH_BOOT)\r\nI (29) boot: ESP-IDF v5.2.1 2nd stage bootloader\r\n")
		}
		temp := 24.2 + float32(seq%7)*0.1
		return []byte(fmt.Sprintf("{\"ts\":%d,\"temp_c\":%.1f,\"vcc_mv\":3302,\"rssi\":-52,\"heap\":198432}\r\n", seq*1000, temp))

	case SceneUARTWrongBaud:
		if baud != 74880 {
			return simGarbledFramingBytes(seq, 64)
		}
		return []byte("ets Jan  8 2013,rst cause:2, boot mode:(3,6)\r\nload 0x40100000, len 2592, room 16\r\ntail 0\r\nchksum 0xef\r\nready\r\n")

	case SceneUARTGPS:
		if baud != 9600 {
			return simGarbledFramingBytes(seq, 48)
		}
		sec := seq % 60
		gga := formatNMEA(fmt.Sprintf("GPGGA,1235%02d.00,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,", sec))
		rmc := formatNMEA(fmt.Sprintf("GPRMC,1235%02d.00,A,4807.038,N,01131.000,E,022.4,084.4,251126,003.1,W", sec))
		return []byte(gga + rmc)

	default:
		return simUARTChunkV02(sc, baud, seq)
	}
}

func formatNMEA(body string) string {
	var csum byte
	for i := range len(body) {
		csum ^= body[i]
	}
	return fmt.Sprintf("$%s*%02X\r\n", body, csum)
}

func simGarbledFramingBytes(seq int, n int) []byte {
	out := make([]byte, n)
	state := uint32(seq*0x9E3779B9 + 0xDEADBEEF)
	for i := range n {
		state = state*1664525 + 1013904223
		b := byte(state >> 24)
		if i%3 != 0 {
			b |= 0x80
		}
		out[i] = b
	}
	return out
}

func simPowerForScene(sc SimScene, tick uint64, rails RailState) PowerSample {
	if sample, ok := simPowerForSceneV02(sc, tick, rails); ok {
		return sample
	}
	now := time.Now().UTC()
	if sc == ScenePowerBrownout {
		v := float32(3420.0) + simSineRipple(tick, 28.0)
		i := float32(1350.0) + simSineRipple(tick, 65.0)
		return PowerSample{
			Timestamp: now, BatteryMV: v, CurrentMA: i, PowerMW: v * i / 1000.0,
			CapacityPct: 14, ChargeNowMAh: 210, ChargeFullMAh: 1480, DesignMAh: 1500,
			CycleCount: 42, BatTempC: 46.5, CPUTempC: 68.2, IOETempC: 52.1,
			Status: "Discharging", Health: "Overcurrent",
			ADCMV: [6]float32{3120, v, 4180, 1740, 0, 1180},
		}
	}
	v := float32(4160.0) + simSineRipple(tick, 6.0)
	i := float32(185.0) + simSineRipple(tick, 8.0)
	if rails.Grove5V {
		i += 45.0
	}
	if rails.Ext5V {
		i += 60.0
	}
	return PowerSample{
		Timestamp: now, BatteryMV: v, CurrentMA: i, PowerMW: v * i / 1000.0,
		CapacityPct: 88, ChargeNowMAh: 1320, ChargeFullMAh: 1500, DesignMAh: 1500,
		CycleCount: 14, BatTempC: 28.4, CPUTempC: 42.5, IOETempC: 31.2,
		Status: "Discharging", Health: "Good",
		ADCMV: [6]float32{3305, v, 5020, 1802, 0, 1250},
	}
}
