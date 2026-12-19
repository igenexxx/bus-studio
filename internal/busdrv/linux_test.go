package busdrv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestLinuxKernelStructABISizes(t *testing.T) {
	if got := unsafe.Sizeof(spiIOCTransfer{}); got != 32 {
		t.Errorf("sizeof(spiIOCTransfer) = %d, want 32", got)
	}
	if got := unsafe.Sizeof(linuxTermios2{}); got != 44 {
		t.Errorf("sizeof(linuxTermios2) = %d, want 44", got)
	}
	if got := unsafe.Sizeof(gpioV2LineInfo{}); got != 256 {
		t.Errorf("sizeof(gpioV2LineInfo) = %d, want 256", got)
	}
	if got := unsafe.Sizeof(gpioV2LineRequest{}); got != 592 {
		t.Errorf("sizeof(gpioV2LineRequest) = %d, want 592", got)
	}
	if got := unsafe.Sizeof(gpioV2LineValues{}); got != 16 {
		t.Errorf("sizeof(gpioV2LineValues) = %d, want 16", got)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLinuxI2CListScanAndReadReg(t *testing.T) {
	root := t.TempDir()
	paths := LinuxPaths{SysRoot: filepath.Join(root, "sys"), DevRoot: filepath.Join(root, "dev")}
	mustWriteFile(t, filepath.Join(paths.SysRoot, "bus/i2c/devices/i2c-1/name"), "bcm2835 (i2c@7e804000)\n")
	mustWriteFile(t, filepath.Join(paths.SysRoot, "bus/i2c/devices/i2c-0/name"), "i2c-gpio\n")
	mustWriteFile(t, filepath.Join(paths.SysRoot, "bus/i2c/devices/1-0055/name"), "bq27220\n")
	mustWriteFile(t, filepath.Join(paths.SysRoot, "bus/i2c/devices/1-0068/name"), "bmi270\n")
	mustWriteFile(t, filepath.Join(paths.DevRoot, "i2c-1"), "\x60\xAB")

	var curAddr uint8
	var sawReadByteOn50, sawQuickOn76 bool
	mockIoctl := func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
		switch req {
		case i2cSlave:
			curAddr = uint8(val)
			if curAddr == 0x55 || curAddr == 0x68 {
				return syscall.EBUSY
			}
			return 0
		case i2cSMBus:
			data := (*i2cSMBusIoctlData)(ptr)
			if curAddr == 0x50 {
				if data.readWrite == i2cSMBusRead && data.size == i2cSMBusByte {
					sawReadByteOn50 = true
					return 0
				}
			}
			if curAddr == 0x76 {
				if data.readWrite == i2cSMBusWrite && data.size == i2cSMBusQuick {
					sawQuickOn76 = true
					return 0
				}
			}
			return syscall.EREMOTEIO
		}
		return 0
	}

	lt := NewLinuxTransportWithPaths(paths, mockIoctl)
	if lt.IsSim() || lt.SceneName() != "hardware" {
		t.Fatalf("unexpected meta: sim=%v scene=%q", lt.IsSim(), lt.SceneName())
	}
	lt.SetScene(SceneGroveBME280) // no-op
	if !IsHardwareAvailableAt(paths) {
		t.Error("expected IsHardwareAvailableAt == true")
	}

	buses, err := lt.ListI2CBuses()
	if err != nil || len(buses) != 2 || buses[0].BusNum != 0 || buses[1].BusNum != 1 {
		t.Fatalf("ListI2CBuses = (%+v, %v)", buses, err)
	}
	entries, err := lt.ScanI2C(1)
	if err != nil {
		t.Fatalf("ScanI2C: %v", err)
	}
	if !sawReadByteOn50 || !sawQuickOn76 {
		t.Errorf("SMBus probe mode mismatch: readByte50=%v quick76=%v", sawReadByteOn50, sawQuickOn76)
	}
	if len(entries) != 4 {
		t.Fatalf("ScanI2C len = %d (%+v), want 4 (0x50,0x55,0x68,0x76)", len(entries), entries)
	}
	if !entries[1].KernelBound || entries[1].KernelDriver != "bq27220" {
		t.Errorf("0x55 entry = %+v, want KernelBound bq27220", entries[1])
	}

	// ReadI2CReg on a backing temp file verifies write-1-byte + read-N-bytes.
	got, err := lt.ReadI2CReg(1, 0x76, 0xD0, 1)
	if err != nil || len(got) != 1 || got[0] != 0xAB {
		t.Fatalf("ReadI2CReg = (%x, %v), want [ab]", got, err)
	}
	if _, err := lt.ReadI2CReg(1, 0x02, 0x00, 1); !errors.Is(err, ErrInvalidI2CAddr) {
		t.Errorf("expected ErrInvalidI2CAddr, got %v", err)
	}
}

func TestLinuxSPIJedecAndMultiChunkFlashRead(t *testing.T) {
	root := t.TempDir()
	spiDev := filepath.Join(root, "dev", "spidev0.1")
	mustWriteFile(t, spiDev, "")

	var msgCount int
	var sawRawSPIMsg bool
	mockIoctl := func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
		if req == spiIOCMessage1 {
			xfer := (*spiIOCTransfer)(ptr)
			if xfer.length == 4 && xfer.bitsPerWord == 8 {
				sawRawSPIMsg = true
			}
		}
		return 0
	}

	lt := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: root, DevRoot: filepath.Join(root, "dev")}, mockIoctl)
	// First verify the real SPI_IOC_MESSAGE(1) framing path directly.
	var txRaw = [4]byte{spiCmdJEDECID}
	var rxRaw [4]byte
	if err := lt.spiFullDuplex(0, txRaw[:], rxRaw[:], 1_000_000); err != nil || !sawRawSPIMsg {
		t.Fatalf("spiFullDuplex raw ioctl failed: err=%v saw=%v", err, sawRawSPIMsg)
	}

	// Now inject a GC-safe full-duplex SPI responder for JEDEC & multi-chunk read tests.
	lt.spiXfer = func(fd uintptr, tx, rx []byte, speed uint32) error {
		msgCount++
		switch tx[0] {
		case spiCmdJEDECID:
			rx[1], rx[2], rx[3] = 0xEF, 0x40, 0x17
		case spiCmdStatusReg:
			rx[1] = 0x02
		case spiCmdRead:
			base := uint32(tx[1])<<16 | uint32(tx[2])<<8 | uint32(tx[3])
			for i := 0; i < len(tx)-4; i++ {
				rx[4+i] = byte((base + uint32(i)) & 0xFF)
			}
		default:
			return syscall.EPERM
		}
		return nil
	}
	jedec, err := lt.ReadSPIJedec(spiDev, 2_000_000)
	if err != nil || !jedec.Valid || jedec.ManufacturerID != 0xEF || jedec.StatusReg != 0x02 {
		t.Fatalf("ReadSPIJedec = (%+v, %v)", jedec, err)
	}

	// Read 5000 bytes (> 4096 chunk size) to verify multi-chunk 0x03 framing.
	data, err := lt.ReadSPIFlash(spiDev, 50_000, 0x0100, 5000)
	if err != nil || len(data) != 5000 {
		t.Fatalf("ReadSPIFlash = (%d, %v)", len(data), err)
	}
	if data[0] != 0x00 || data[4096] != 0x00 || data[4097] != 0x01 {
		t.Fatalf("multi-chunk content mismatch: [0]=%x [4096]=%x [4097]=%x", data[0], data[4096], data[4097])
	}
	if msgCount != 4 { // 0x9F + 0x05 + 2 read chunks
		t.Errorf("SPI ioctl message count = %d, want 4", msgCount)
	}
	if _, err := lt.ReadSPIFlash(spiDev, 1_000_000, 0, MaxSPIFlashReadBytes+1); !errors.Is(err, ErrSPITransferTooLarge) {
		t.Errorf("expected ErrSPITransferTooLarge, got %v", err)
	}
}

func TestLinuxUARTStandardAnd74880BOTHER(t *testing.T) {
	root := t.TempDir()
	devDir := filepath.Join(root, "dev")
	ttyS0 := filepath.Join(devDir, "ttyS0")
	ttyUSB0 := filepath.Join(devDir, "ttyUSB0")
	ttyACM0 := filepath.Join(devDir, "ttyACM0")
	mustWriteFile(t, ttyS0, "")
	mustWriteFile(t, ttyUSB0, "")
	mustWriteFile(t, ttyACM0, "")

	var sawTCSETS, sawTCSETS2, sawBOTHER bool
	var gotSpeed uint32
	mockIoctl := func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
		tio := (*linuxTermios2)(ptr)
		switch req {
		case ioctlTCSETS:
			sawTCSETS = true
		case ioctlTCSETS2:
			sawTCSETS2 = true
			sawBOTHER = (tio.cflag & termiosBOTHER) != 0
			gotSpeed = tio.ispeed
		}
		return 0
	}

	lt := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: root, DevRoot: devDir}, mockIoctl)
	ports, err := lt.ListUARTPorts()
	if err != nil || len(ports) != 3 || ports[0].IsUSB || !ports[1].IsUSB {
		t.Fatalf("ListUARTPorts = (%+v, %v)", ports, err)
	}

	if err := lt.OpenUART(ttyS0, 115200); err != nil {
		t.Fatalf("OpenUART 115200: %v", err)
	}
	if !sawTCSETS {
		t.Error("expected TCSETS ioctl for standard 115200 baud")
	}
	if n, err := lt.WriteUART([]byte("AT\r\n")); err != nil || n != 4 {
		t.Fatalf("WriteUART = (%d, %v)", n, err)
	}
	if err := lt.OpenUART(ttyS0, 74880); err != nil {
		t.Fatalf("OpenUART 74880: %v", err)
	}
	if !sawTCSETS2 || !sawBOTHER || gotSpeed != 74880 {
		t.Errorf("74880 config mismatch: tcsets2=%v bother=%v speed=%d", sawTCSETS2, sawBOTHER, gotSpeed)
	}
	if err := lt.CloseUART(); err != nil {
		t.Fatalf("CloseUART: %v", err)
	}
	if _, err := lt.ReadUART(16); !errors.Is(err, ErrUARTClosed) {
		t.Errorf("expected ErrUARTClosed, got %v", err)
	}
}

func TestLinuxGPIOPinsAndLogicCapture(t *testing.T) {
	root := t.TempDir()
	devDir := filepath.Join(root, "dev")
	mustWriteFile(t, filepath.Join(devDir, "gpiochip0"), "")

	// Build an encoded 48-byte gpio_v2_line_event pair delivered via a real pipe!
	evR, evW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var evBuf bytes.Buffer
	writeEv := func(ts uint64, id, offset uint32) {
		var rec [gpioV2EventBytes]byte
		binary.LittleEndian.PutUint64(rec[0:8], ts)
		binary.LittleEndian.PutUint32(rec[8:12], id)
		binary.LittleEndian.PutUint32(rec[12:16], offset)
		evBuf.Write(rec[:])
	}
	writeEv(10_000_000, gpioV2EventRisingEdge, 16)
	writeEv(11_500_000, gpioV2EventFallingEdge, 16)
	_, _ = evW.Write(evBuf.Bytes())
	_ = evW.Close()

	var lastSetVal uint64
	mockIoctl := func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
		switch req {
		case gpioV2GetLineInfoIoctl:
			info := (*gpioV2LineInfo)(ptr)
			if info.offset == 8 {
				copy(info.consumer[:], "fb_st7789")
				info.flags = gpioV2LineFlagUsed | gpioV2LineFlagOutput
			}
			return 0
		case gpioV2GetLineIoctl:
			lreq := (*gpioV2LineRequest)(ptr)
			if (lreq.config.flags & gpioV2LineFlagEdgeBoth) != 0 {
				lreq.fd = int32(evR.Fd())
				return 0
			}
			// Return a harmless dup'd fd for input/output line handles.
			dupFD, err := syscall.Dup(int(fd))
			if err != nil {
				return syscall.EMFILE
			}
			lreq.fd = int32(dupFD)
			return 0
		case gpioV2LineGetValuesIoctl:
			v := (*gpioV2LineValues)(ptr)
			v.bits = 1
			return 0
		case gpioV2LineSetValuesIoctl:
			v := (*gpioV2LineValues)(ptr)
			lastSetVal = v.bits
			return 0
		}
		return 0
	}

	lt := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: root, DevRoot: devDir}, mockIoctl)
	if err := lt.SetGPIOPin(16, true); err != nil {
		t.Fatalf("SetGPIOPin(16): %v", err)
	}
	if lastSetVal != 1 {
		t.Errorf("lastSetVal = %d, want 1", lastSetVal)
	}
	pins, err := lt.ReadGPIOPins()
	if err != nil || len(pins) != 28 {
		t.Fatalf("ReadGPIOPins = (%d, %v)", len(pins), err)
	}
	if pins[16].Value != 1 || !pins[8].Protected || pins[8].Consumer != "fb_st7789" {
		t.Errorf("pin states mismatch: pin16=%+v pin8=%+v", pins[16], pins[8])
	}

	edges, err := lt.CaptureLogicEdges([]int{5, 16}, 50*time.Millisecond, 100)
	if err != nil {
		t.Fatalf("CaptureLogicEdges: %v", err)
	}
	if len(edges) != 2 || edges[0].Channel != 1 || edges[0].Level != 1 || edges[1].Level != 0 {
		t.Fatalf("decoded edges = %+v", edges)
	}
	if err := lt.SafeShutdown(); err != nil {
		t.Fatalf("SafeShutdown: %v", err)
	}
}

func TestLinuxPowerPWMAndRails(t *testing.T) {
	root := t.TempDir()
	sysDir := filepath.Join(root, "sys")
	paths := LinuxPaths{SysRoot: sysDir, DevRoot: filepath.Join(root, "dev")}

	// Populate fake BQ27220, thermal_zone0, IIO ADC, PWM, and LED sysfs.
	psy := filepath.Join(sysDir, "class/power_supply/bq27220-0")
	mustWriteFile(t, filepath.Join(psy, "voltage_now"), "4160000\n")
	mustWriteFile(t, filepath.Join(psy, "current_now"), "185000\n")
	mustWriteFile(t, filepath.Join(psy, "power_avg"), "769600\n")
	mustWriteFile(t, filepath.Join(psy, "capacity"), "88\n")
	mustWriteFile(t, filepath.Join(psy, "charge_now"), "1320000\n")
	mustWriteFile(t, filepath.Join(psy, "charge_full"), "1500000\n")
	mustWriteFile(t, filepath.Join(psy, "charge_full_design"), "1500000\n")
	mustWriteFile(t, filepath.Join(psy, "cycle_count"), "14\n")
	mustWriteFile(t, filepath.Join(psy, "temp"), "284\n")
	mustWriteFile(t, filepath.Join(psy, "status"), "Discharging\n")
	mustWriteFile(t, filepath.Join(psy, "health"), "Good\n")
	mustWriteFile(t, filepath.Join(sysDir, "class/thermal/thermal_zone0/temp"), "42500\n")

	iio := filepath.Join(sysDir, "bus/iio/devices/iio:device0")
	mustWriteFile(t, filepath.Join(iio, "in_voltage0_raw"), "2000\n")
	mustWriteFile(t, filepath.Join(iio, "in_voltage0_scale"), "1.65\n")
	mustWriteFile(t, filepath.Join(iio, "in_voltage2_raw"), "2500\n")
	mustWriteFile(t, filepath.Join(iio, "in_voltage2_scale"), "2.0\n")
	mustWriteFile(t, filepath.Join(iio, "in_temp4_raw"), "312\n")

	pwm0 := filepath.Join(sysDir, "class/pwm/pwmchip0/pwm0")
	mustWriteFile(t, filepath.Join(pwm0, "period"), "0\n")
	mustWriteFile(t, filepath.Join(pwm0, "duty_cycle"), "0\n")
	mustWriteFile(t, filepath.Join(pwm0, "enable"), "0\n")

	for _, led := range []string{"grove_5v_out", "grove_fun", "ext_5v_out", "ext_usb_gpio_fun"} {
		mustWriteFile(t, filepath.Join(sysDir, "class/leds", led, "brightness"), "0\n")
	}

	lt := NewLinuxTransportWithPaths(paths, nil)
	pwr, err := lt.ReadPower()
	if err != nil {
		t.Fatalf("ReadPower: %v", err)
	}
	if pwr.BatteryMV != 4160 || pwr.CurrentMA != 185 || pwr.PowerMW != 769.6 || pwr.CapacityPct != 88 {
		t.Errorf("ReadPower units mismatch: %+v", pwr)
	}
	if pwr.BatTempC != 28.4 || pwr.CPUTempC != 42.5 || pwr.IOETempC != 31.2 || pwr.ADCMV[2] != 5000 {
		t.Errorf("ReadPower thermal/ADC mismatch: %+v", pwr)
	}

	if err := lt.SetPWM(0, true, 50, 7.5); err != nil {
		t.Fatalf("SetPWM: %v", err)
	}
	if got := readTrimmedString(filepath.Join(pwm0, "period")); got != "20000000" {
		t.Errorf("pwm0 period = %q, want 20000000", got)
	}
	if got := readTrimmedString(filepath.Join(pwm0, "duty_cycle")); got != "1500000" {
		t.Errorf("pwm0 duty_cycle = %q, want 1500000", got)
	}
	if got := readTrimmedString(filepath.Join(pwm0, "enable")); got != "1" {
		t.Errorf("pwm0 enable = %q, want 1", got)
	}
	if err := lt.SetRail("grove_5v", true); err != nil {
		t.Fatalf("SetRail: %v", err)
	}
	if !lt.ReadRails().Grove5V {
		t.Error("expected Grove5V == true after SetRail")
	}

	if err := lt.SafeShutdown(); err != nil {
		t.Fatalf("SafeShutdown: %v", err)
	}
	if got := readTrimmedString(filepath.Join(pwm0, "enable")); got != "0" {
		t.Errorf("SafeShutdown did not disable pwm0: enable=%q", got)
	}
	if lt.ReadRails().Grove5V {
		t.Error("SafeShutdown did not turn off Grove5V rail")
	}
}

func TestLinuxEdgeCasesAndErrorPaths(t *testing.T) {
	// Constructor defaults, availability check, and realIoctl on bad FD.
	_ = NewLinuxTransport()
	_ = IsHardwareAvailable()
	emptyRoot := t.TempDir()
	if IsHardwareAvailableAt(LinuxPaths{SysRoot: emptyRoot, DevRoot: emptyRoot}) {
		t.Error("emptyRoot should not report hardware available")
	}
	if errno := realIoctl(^uintptr(0), ioctlTCGETS, nil, 0); errno == 0 {
		t.Error("realIoctl on invalid fd should fail")
	}
	var dummy uint32
	if errno := realIoctl(^uintptr(0), ioctlTCGETS, unsafe.Pointer(&dummy), 0); errno == 0 {
		t.Error("realIoctl pointer on invalid fd should fail")
	}

	// Missing bq27220 returns error; missing power_avg falls back to V*I/1000; in_temp4_scale branch.
	sysDir := filepath.Join(t.TempDir(), "sys")
	devDir := filepath.Join(t.TempDir(), "dev")
	lt := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: sysDir, DevRoot: devDir}, nil)
	if _, err := lt.ReadPower(); err == nil {
		t.Error("ReadPower missing sysfs should error")
	}
	psy := filepath.Join(sysDir, "class/power_supply/bq27220-0")
	mustWriteFile(t, filepath.Join(psy, "voltage_now"), "4000000\n")
	mustWriteFile(t, filepath.Join(psy, "current_now"), "500000\n")
	iio := filepath.Join(sysDir, "bus/iio/devices/iio:device0")
	mustWriteFile(t, filepath.Join(iio, "in_voltage0_raw"), "1000\n")
	mustWriteFile(t, filepath.Join(iio, "in_temp4_raw"), "30000\n")
	mustWriteFile(t, filepath.Join(iio, "in_temp4_scale"), "1.0\n")
	pwr, err := lt.ReadPower()
	if err != nil || pwr.PowerMW != 2000 || pwr.IOETempC != 30 || pwr.ADCMV[0] != 1000 {
		t.Fatalf("fallback ReadPower = (%+v, %v)", pwr, err)
	}

	// PWM invalid channel, GetPWM out-of-range, and PWM export path.
	if err := lt.SetPWM(9, true, 100, 50); !errors.Is(err, ErrInvalidPWMChannel) {
		t.Errorf("SetPWM(9) = %v, want ErrInvalidPWMChannel", err)
	}
	if st := lt.GetPWM(9); st.Channel != 9 {
		t.Errorf("GetPWM(9) = %+v", st)
	}
	mustWriteFile(t, filepath.Join(sysDir, "class/pwm/pwmchip0/export"), "")
	if err := lt.SetPWM(1, true, 0, 50); err == nil {
		t.Error("SetPWM(1) without created pwm1 dir should error on period write")
	}
	if err := lt.SetRail("unknown_rail", true); !errors.Is(err, ErrInvalidRail) {
		t.Errorf("SetRail unknown = %v", err)
	}
	if err := lt.SetRail("grove_5v", true); err == nil {
		t.Error("SetRail missing brightness file should error")
	}

	// UART ReadUART on real file + invalid params + ioctl error paths.
	uartFile := filepath.Join(devDir, "ttyS0")
	mustWriteFile(t, uartFile, "HELLO_UART")
	okLT := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: sysDir, DevRoot: devDir}, func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno { return 0 })
	if err := okLT.OpenUART("", 115200); err == nil {
		t.Error("expected empty port error")
	}
	if err := okLT.OpenUART(uartFile, 10); err == nil {
		t.Error("expected bad baud error")
	}
	if err := okLT.OpenUART(uartFile, 115200); err != nil {
		t.Fatalf("OpenUART: %v", err)
	}
	if got, err := okLT.ReadUART(0); err != nil || got != nil {
		t.Errorf("ReadUART(0) = (%v, %v)", got, err)
	}
	if got, err := okLT.ReadUART(16); err != nil || string(got) != "HELLO_UART" {
		t.Errorf("ReadUART = (%q, %v)", string(got), err)
	}
	if n, err := okLT.WriteUART(nil); err != nil || n != 0 {
		t.Errorf("WriteUART(nil) = (%d, %v)", n, err)
	}
	_ = okLT.CloseUART()
	if _, err := okLT.WriteUART([]byte("x")); !errors.Is(err, ErrUARTClosed) {
		t.Errorf("WriteUART closed = %v", err)
	}

	// Failing ioctl covers error returns in I2C, SPI, UART, and GPIO.
	failLT := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: sysDir, DevRoot: devDir}, func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno { return syscall.EIO })
	if err := failLT.OpenUART(uartFile, 115200); err == nil {
		t.Error("expected TCGETS error")
	}
	if err := failLT.OpenUART(uartFile, 74880); err == nil {
		t.Error("expected TCGETS2 error")
	}
	spiDev := filepath.Join(devDir, "spidev0.1")
	mustWriteFile(t, spiDev, "")
	if _, err := failLT.ReadSPIJedec("", 0); err == nil {
		t.Error("expected empty SPI path error")
	}
	if _, err := failLT.ReadSPIJedec(spiDev, 0); err == nil {
		t.Error("expected SPI mode ioctl error")
	}
	if _, err := failLT.ReadSPIFlash("", 0, 0, 4); err == nil {
		t.Error("expected empty SPI path error")
	}
	if _, err := failLT.ReadSPIFlash(spiDev, 0, 0, 0); err == nil {
		t.Error("expected zero len error")
	}
	if _, err := failLT.ScanI2C(-1); err == nil {
		t.Error("expected invalid bus error")
	}
	if _, err := failLT.ReadI2CReg(-1, 0x50, 0, 1); err == nil {
		t.Error("expected invalid bus error")
	}
	if _, err := failLT.ReadI2CReg(1, 0x50, 0, 0); err == nil {
		t.Error("expected invalid len error")
	}
	if _, err := failLT.CaptureLogicEdges(nil, 0, 0); err == nil {
		t.Error("expected empty lines error")
	}
	if _, err := failLT.CaptureLogicEdges([]int{99}, 0, 0); !errors.Is(err, ErrProtectedPin) {
		t.Errorf("expected ErrProtectedPin on line 99, got %v", err)
	}
}
