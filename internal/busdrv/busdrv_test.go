package busdrv

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// Compile-time interface satisfaction checks.
var (
	_ Transport = (*SimTransport)(nil)
	_ Transport = (*LinuxTransport)(nil)
)

func TestParseSimSceneAndAllScenes(t *testing.T) {
	all := AllSimScenes()
	if len(all) != 13 {
		t.Fatalf("AllSimScenes len = %d, want 13", len(all))
	}
	wantSlugs := []string{
		"idle", "bme280", "esp", "wrongbaud", "spi", "servo", "floating", "brownout", "gps",
		"esp32s3_ok", "esp32s3_crash", "esp32s3_psram", "esp32s3_nvs",
	}
	for i, sc := range all {
		if sc.String() != wantSlugs[i] {
			t.Errorf("scene[%d].String() = %q, want %q", i, sc.String(), wantSlugs[i])
		}
		got, ok := ParseSimScene("  " + strings.ToUpper(wantSlugs[i]) + " ")
		if !ok || got != sc {
			t.Errorf("ParseSimScene(%q) = (%v, %v), want (%v, true)", wantSlugs[i], got, ok, sc)
		}
	}
	if _, ok := ParseSimScene("nonexistent"); ok {
		t.Error("ParseSimScene(nonexistent) = true, want false")
	}
	if SimScene(99).String() != "idle" {
		t.Errorf("out-of-range SimScene.String() = %q, want idle", SimScene(99).String())
	}
}

func TestProtectedPinSafetyInvariant(t *testing.T) {
	safeSet := map[int]bool{5: true, 16: true, 22: true, 23: true, 26: true, 27: true}
	sim := NewSimTransport(SceneBenchIdle)
	linux := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: t.TempDir(), DevRoot: t.TempDir()}, nil)

	for line := -5; line <= 40; line++ {
		t.Run(fmt.Sprintf("GPIO%d", line), func(t *testing.T) {
			wantSafe := safeSet[line]
			if IsSafeUserGPIO(line) != wantSafe {
				t.Fatalf("IsSafeUserGPIO(%d) = %v, want %v", line, !wantSafe, wantSafe)
			}
			errSim := sim.SetGPIOPin(line, true)
			errLinux := linux.SetGPIOPin(line, true)
			if wantSafe {
				if errSim != nil {
					t.Fatalf("sim.SetGPIOPin(%d) unexpected err: %v", line, errSim)
				}
				if errors.Is(errLinux, ErrProtectedPin) {
					t.Fatalf("linux.SetGPIOPin(%d) wrongly returned ErrProtectedPin", line)
				}
			} else {
				if !errors.Is(errSim, ErrProtectedPin) {
					t.Fatalf("sim.SetGPIOPin(%d) err = %v, want ErrProtectedPin", line, errSim)
				}
				if !errors.Is(errLinux, ErrProtectedPin) {
					t.Fatalf("linux.SetGPIOPin(%d) err = %v, want ErrProtectedPin", line, errLinux)
				}
			}
		})
	}
	if got := GPIOPinName(99); got != "GPIO99" {
		t.Errorf("GPIOPinName(99) = %q, want GPIO99", got)
	}
}

func TestSimSceneIdleAndBME280(t *testing.T) {
	sim := NewSimTransport(SceneBenchIdle)
	if !sim.IsSim() || sim.SceneName() != "idle" {
		t.Fatalf("unexpected sim meta: isSim=%v scene=%q", sim.IsSim(), sim.SceneName())
	}
	buses, err := sim.ListI2CBuses()
	if err != nil || len(buses) != 2 {
		t.Fatalf("ListI2CBuses = (%v, %v), want 2 buses", buses, err)
	}
	entries, err := sim.ScanI2C(1)
	if err != nil || len(entries) != 6 {
		t.Fatalf("idle ScanI2C(1) = %d entries (err=%v), want 6", len(entries), err)
	}
	for _, e := range entries {
		if !e.Present || !e.KernelBound || e.KernelDriver == "" {
			t.Errorf("idle onboard entry %+v should be present & kernel-bound", e)
		}
	}
	if other, err := sim.ScanI2C(0); err != nil || len(other) != 0 {
		t.Errorf("ScanI2C(0) = (%v, %v), want empty", other, err)
	}
	if _, err := sim.ScanI2C(-1); err == nil {
		t.Error("ScanI2C(-1) expected error")
	}

	// Verify onboard BMI270 CHIP_ID (0x24) and BQ27220 read.
	chipID, err := sim.ReadI2CReg(1, 0x68, 0x00, 1)
	if err != nil || len(chipID) != 1 || chipID[0] != 0x24 {
		t.Fatalf("BMI270 CHIP_ID = (%x, %v), want 0x24", chipID, err)
	}
	if _, err := sim.ReadI2CReg(1, 0x55, 0x08, 2); err != nil {
		t.Fatalf("BQ27220 read failed: %v", err)
	}
	if _, err := sim.ReadI2CReg(1, 0x76, 0xD0, 1); err == nil {
		t.Error("expected NACK for 0x76 in idle scene")
	}

	// Switch to BME280 scene: 6 onboard + 0x3C (SSD1306) + 0x76 (BME280).
	sim.SetScene(SceneGroveBME280)
	entries, err = sim.ScanI2C(1)
	if err != nil || len(entries) != 8 {
		t.Fatalf("bme280 ScanI2C(1) = %d entries (err=%v), want 8", len(entries), err)
	}
	who, err := sim.ReadI2CReg(1, 0x76, 0xD0, 1)
	if err != nil || who[0] != 0x60 {
		t.Fatalf("BME280 WHO_AM_I = (%x, %v), want 0x60", who, err)
	}
	r1, err := sim.ReadI2CReg(1, 0x76, 0xF7, 8)
	if err != nil || len(r1) != 8 {
		t.Fatalf("BME280 burst1 err=%v", err)
	}
	r2, err := sim.ReadI2CReg(1, 0x76, 0xF7, 8)
	if err != nil || bytes.Equal(r1, r2) {
		t.Fatalf("BME280 live registers did not fluctuate: r1=%x r2=%x err=%v", r1, r2, err)
	}
	oled, err := sim.ReadI2CReg(1, 0x3C, 0x00, 1)
	if err != nil || oled[0] != 0x43 {
		t.Fatalf("SSD1306 status = (%x, %v), want 0x43", oled, err)
	}

	// Validation error paths.
	if _, err := sim.ReadI2CReg(1, 0x01, 0, 1); !errors.Is(err, ErrInvalidI2CAddr) {
		t.Errorf("ReadI2CReg(0x01) err = %v, want ErrInvalidI2CAddr", err)
	}
	if _, err := sim.ReadI2CReg(1, 0x76, 0, 0); err == nil {
		t.Error("ReadI2CReg(n=0) expected error")
	}
}

func TestSimScenesUART(t *testing.T) {
	t.Run("ESPBoot_115200", func(t *testing.T) {
		sim := NewSimTransport(SceneUARTESPBoot)
		if _, err := sim.ReadUART(64); !errors.Is(err, ErrUARTClosed) {
			t.Fatalf("ReadUART closed err = %v, want ErrUARTClosed", err)
		}
		if err := sim.OpenUART("/dev/ttyS0", 115200); err != nil {
			t.Fatalf("OpenUART: %v", err)
		}
		boot, err := sim.ReadUART(256)
		if err != nil || !strings.Contains(string(boot), "ESP-IDF") {
			t.Fatalf("boot chunk = %q (err=%v), want ESP-IDF", string(boot), err)
		}
		telem, err := sim.ReadUART(256)
		if err != nil || !strings.Contains(string(telem), `"temp_c"`) {
			t.Fatalf("telemetry chunk = %q (err=%v), want JSON", string(telem), err)
		}
	})

	t.Run("WrongBaud_74880_AutoBaudHunt", func(t *testing.T) {
		sim := NewSimTransport(SceneUARTWrongBaud)
		if err := sim.OpenUART("/dev/ttyS0", 115200); err != nil {
			t.Fatalf("OpenUART 115200: %v", err)
		}
		garbled, err := sim.ReadUART(64)
		if err != nil || len(garbled) == 0 {
			t.Fatalf("garbled read = (%d, %v)", len(garbled), err)
		}
		highBit := 0
		for _, b := range garbled {
			if b >= 0x80 {
				highBit++
			}
		}
		if highBit < len(garbled)/2 {
			t.Fatalf("expected garbled framing noise at 115200, got highBit=%d/%d", highBit, len(garbled))
		}
		if err := sim.OpenUART("/dev/ttyS0", 74880); err != nil {
			t.Fatalf("OpenUART 74880: %v", err)
		}
		clean, err := sim.ReadUART(256)
		if err != nil || !strings.Contains(string(clean), "ets Jan  8 2013") {
			t.Fatalf("74880 read = %q (err=%v), want clean ROM bootlog", string(clean), err)
		}
	})

	t.Run("GPS_NMEA_9600", func(t *testing.T) {
		sim := NewSimTransport(SceneUARTGPS)
		ports, err := sim.ListUARTPorts()
		if err != nil || len(ports) < 2 || !ports[1].IsUSB {
			t.Fatalf("GPS ListUARTPorts = (%+v, %v)", ports, err)
		}
		if err := sim.OpenUART("/dev/ttyUSB0", 9600); err != nil {
			t.Fatalf("OpenUART GPS: %v", err)
		}
		raw, err := sim.ReadUART(512)
		if err != nil {
			t.Fatalf("ReadUART GPS: %v", err)
		}
		txt := string(raw)
		if !strings.Contains(txt, "$GPGGA,") || !strings.Contains(txt, "$GPRMC,") {
			t.Fatalf("GPS stream missing GPGGA/GPRMC: %q", txt)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(txt), "\r\n") {
			if !verifyNMEAChecksum(line) {
				t.Errorf("invalid NMEA checksum on %q", line)
			}
		}
	})

	t.Run("IdleEchoAndClose", func(t *testing.T) {
		sim := NewSimTransport(SceneBenchIdle)
		if _, err := sim.WriteUART([]byte("hi")); !errors.Is(err, ErrUARTClosed) {
			t.Fatalf("WriteUART closed = %v, want ErrUARTClosed", err)
		}
		if err := sim.OpenUART("/dev/ttyS0", 115200); err != nil {
			t.Fatal(err)
		}
		if n, err := sim.WriteUART([]byte("PING")); err != nil || n != 4 {
			t.Fatalf("WriteUART = (%d, %v)", n, err)
		}
		got, err := sim.ReadUART(16)
		if err != nil || string(got) != "PING" {
			t.Fatalf("echo ReadUART = (%q, %v), want PING", string(got), err)
		}
		if err := sim.CloseUART(); err != nil {
			t.Fatal(err)
		}
	})
}

func verifyNMEAChecksum(line string) bool {
	if !strings.HasPrefix(line, "$") {
		return false
	}
	star := strings.LastIndexByte(line, '*')
	if star < 1 || star+3 != len(line) {
		return false
	}
	var csum byte
	for i := 1; i < star; i++ {
		csum ^= line[i]
	}
	return fmt.Sprintf("%02X", csum) == line[star+1:]
}

func TestSimSceneSPIWinbond(t *testing.T) {
	sim := NewSimTransport(SceneSPIWinbond)
	jedec, err := sim.ReadSPIJedec("/dev/spidev0.1", 2_000_000)
	if err != nil {
		t.Fatalf("ReadSPIJedec: %v", err)
	}
	if !jedec.Valid || jedec.ManufacturerID != 0xEF || jedec.MemoryType != 0x40 || jedec.CapacityCode != 0x17 {
		t.Fatalf("unexpected JEDEC: %+v", jedec)
	}
	blob, err := sim.ReadSPIFlash("/dev/spidev0.1", 2_000_000, 0, 0x1200)
	if err != nil || len(blob) != 0x1200 {
		t.Fatalf("ReadSPIFlash = (%d, %v)", len(blob), err)
	}
	if !bytes.Contains(blob[:0x200], []byte("U-Boot 2024.04")) {
		t.Error("expected U-Boot string in flash header")
	}
	if string(blob[0x1000:0x1004]) != "hsqs" {
		t.Errorf("expected squashfs magic hsqs at 0x1000, got %q", blob[0x1000:0x1004])
	}
	if _, err := sim.ReadSPIFlash("/dev/spidev0.1", 1_000_000, 0, MaxSPIFlashReadBytes+1); !errors.Is(err, ErrSPITransferTooLarge) {
		t.Errorf("expected ErrSPITransferTooLarge, got %v", err)
	}

	// Non-SPI scene returns invalid FF FF FF JEDEC and erased 0xFF flash.
	sim.SetScene(SceneBenchIdle)
	idleJ, err := sim.ReadSPIJedec("/dev/spidev0.1", 0)
	if err != nil || idleJ.Valid {
		t.Fatalf("idle JEDEC = (%+v, %v), want invalid", idleJ, err)
	}
	erased, err := sim.ReadSPIFlash("/dev/spidev0.1", 0, 0, 16)
	if err != nil || erased[0] != 0xFF {
		t.Fatalf("idle flash = (%x, %v), want 0xFF", erased, err)
	}
}

func TestSimScenesLogicAndPower(t *testing.T) {
	t.Run("LogicServoPWM", func(t *testing.T) {
		sim := NewSimTransport(SceneLogicServoPWM)
		edges, err := sim.CaptureLogicEdges([]int{5, 16, 22, 23}, 60*time.Millisecond, 2000)
		if err != nil || len(edges) < 100 {
			t.Fatalf("CaptureLogicEdges = (%d edges, %v)", len(edges), err)
		}
		var servoRise, servoFall []int64
		for i, e := range edges {
			if i > 0 && e.TimestampNs < edges[i-1].TimestampNs {
				t.Fatalf("edges not sorted at idx %d: %d < %d", i, e.TimestampNs, edges[i-1].TimestampNs)
			}
			if e.Channel == 1 { // GPIO16
				if e.Level == 1 {
					servoRise = append(servoRise, e.TimestampNs)
				} else {
					servoFall = append(servoFall, e.TimestampNs)
				}
			}
		}
		if len(servoRise) < 2 || len(servoFall) < 2 {
			t.Fatalf("expected >=2 servo pulses, got rises=%d falls=%d", len(servoRise), len(servoFall))
		}
		if pulse := servoFall[0] - servoRise[0]; pulse != 1_500_000 {
			t.Errorf("servo pulse width = %d ns, want 1500000 ns (1.50 ms)", pulse)
		}
		if period := servoRise[1] - servoRise[0]; period != 20_000_000 {
			t.Errorf("servo period = %d ns, want 20000000 ns (50 Hz)", period)
		}
	})

	t.Run("LogicFloating", func(t *testing.T) {
		sim := NewSimTransport(SceneLogicFloating)
		edges, err := sim.CaptureLogicEdges([]int{16, 22}, 60*time.Millisecond, 500)
		if err != nil || len(edges) < 10 {
			t.Fatalf("floating edges = (%d, %v)", len(edges), err)
		}
	})

	t.Run("PowerIdleVsBrownout", func(t *testing.T) {
		sim := NewSimTransport(SceneBenchIdle)
		idlePwr, err := sim.ReadPower()
		if err != nil {
			t.Fatal(err)
		}
		if idlePwr.BatteryMV < 4050 || idlePwr.CurrentMA > 300 || idlePwr.Health != "Good" {
			t.Errorf("unexpected idle power: %+v", idlePwr)
		}

		sim.SetScene(ScenePowerBrownout)
		sagPwr, err := sim.ReadPower()
		if err != nil {
			t.Fatal(err)
		}
		if sagPwr.BatteryMV > 3500 || sagPwr.CurrentMA < 1200 || sagPwr.Health != "Overcurrent" {
			t.Errorf("unexpected brownout power: %+v", sagPwr)
		}
		if sagPwr.ADCMV[2] >= 4500 {
			t.Errorf("expected 5V rail sag in ADCMV[2], got %.1f mV", sagPwr.ADCMV[2])
		}
	})
}

func TestSimPWMRailsAndSafeShutdown(t *testing.T) {
	sim := NewSimTransport(SceneBenchIdle)
	if err := sim.SetPWM(0, true, 50, 7.5); err != nil {
		t.Fatalf("SetPWM(0): %v", err)
	}
	if st := sim.GetPWM(0); !st.Enabled || st.FreqHz != 50 || st.DutyPct != 7.5 {
		t.Fatalf("GetPWM(0) = %+v", st)
	}
	if err := sim.SetPWM(4, true, 50, 50); !errors.Is(err, ErrInvalidPWMChannel) {
		t.Errorf("SetPWM(4) err = %v, want ErrInvalidPWMChannel", err)
	}
	if err := sim.SetRail("grove_5v", true); err != nil {
		t.Fatalf("SetRail grove_5v: %v", err)
	}
	if err := sim.SetRail("ext_5v_out", true); err != nil {
		t.Fatalf("SetRail ext_5v_out: %v", err)
	}
	if err := sim.SetRail("grove_fun", true); err != nil {
		t.Fatalf("SetRail grove_fun: %v", err)
	}
	if err := sim.SetRail("ext_usb_gpio_fun", true); err != nil {
		t.Fatalf("SetRail ext_usb_gpio_fun: %v", err)
	}
	if err := sim.SetRail("bogus_rail", true); !errors.Is(err, ErrInvalidRail) {
		t.Errorf("SetRail bogus err = %v, want ErrInvalidRail", err)
	}
	if r := sim.ReadRails(); !r.Grove5V || !r.Ext5V || !r.GroveFunc || !r.ExtUSBFunc {
		t.Fatalf("ReadRails = %+v, want all true", r)
	}
	if err := sim.SetGPIOPin(16, true); err != nil {
		t.Fatal(err)
	}
	if err := sim.OpenUART("/dev/ttyS0", 115200); err != nil {
		t.Fatal(err)
	}

	if err := sim.SafeShutdown(); err != nil {
		t.Fatalf("SafeShutdown: %v", err)
	}
	if sim.GetPWM(0).Enabled {
		t.Error("SafeShutdown must disable PWM0")
	}
	if r := sim.ReadRails(); r.Grove5V || r.Ext5V {
		t.Errorf("SafeShutdown must power off 5V rails, got %+v", r)
	}
	if _, err := sim.ReadUART(16); !errors.Is(err, ErrUARTClosed) {
		t.Errorf("SafeShutdown must close UART, got %v", err)
	}
	pins, err := sim.ReadGPIOPins()
	if err != nil || len(pins) != 28 || pins[16].Value != 0 || !pins[8].Protected {
		t.Fatalf("ReadGPIOPins post-shutdown mismatch: len=%d pin16=%+v pin8=%+v", len(pins), pins[16], pins[8])
	}
}

func TestSimTransportConcurrentRace(t *testing.T) {
	sim := NewSimTransport(SceneBenchIdle)
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				sim.SetScene(SimScene((id + i) % 9))
				_, _ = sim.ScanI2C(1)
				_, _ = sim.ReadSPIJedec("/dev/spidev0.1", 1_000_000)
				_ = sim.OpenUART("/dev/ttyS0", 115200)
				_, _ = sim.ReadUART(64)
				_, _ = sim.ReadPower()
				_ = sim.SetPWM(id%4, i%2 == 0, 1000, 50)
				_ = sim.SetGPIOPin(SafeUserGPIOLines[id%len(SafeUserGPIOLines)], i%2 == 0)
				_, _ = sim.CaptureLogicEdges([]int{5, 16}, 10*time.Millisecond, 64)
				_ = sim.SetRail(RailGrove5V, i%2 == 0)
			}
		}(g)
	}
	wg.Wait()
	_ = sim.SafeShutdown()
}

func TestSimValidationAndEdgeBranches(t *testing.T) {
	sim := NewSimTransport(SimScene(-1))
	if sim.SceneName() != "idle" {
		t.Errorf("invalid initial scene = %q, want idle", sim.SceneName())
	}
	if _, err := sim.ReadI2CReg(-1, 0x55, 0, 1); err == nil {
		t.Error("expected invalid bus error")
	}
	if _, err := sim.ReadI2CReg(0, 0x55, 0, 1); err == nil {
		t.Error("expected missing bus 0 device error")
	}
	if got, err := sim.ReadI2CReg(1, 0x10, 0x02, 3); err != nil || len(got) != 3 {
		t.Fatalf("onboard 0x10 ReadI2CReg = (%x, %v)", got, err)
	}
	if _, err := sim.ReadSPIJedec("", 0); err == nil {
		t.Error("expected empty SPI dev error")
	}
	if _, err := sim.ReadSPIFlash("", 0, 0, 16); err == nil {
		t.Error("expected empty SPI dev error")
	}
	if _, err := sim.ReadSPIFlash("/dev/spidev0.1", 0, 0, 0); err == nil {
		t.Error("expected zero len SPI error")
	}
	if err := sim.OpenUART("", 115200); err == nil {
		t.Error("expected empty UART port error")
	}
	if err := sim.OpenUART("/dev/ttyS0", 10); err == nil {
		t.Error("expected invalid baud error")
	}
	if err := sim.OpenUART("/dev/ttyS0", 115200); err != nil {
		t.Fatal(err)
	}
	if got, err := sim.ReadUART(0); err != nil || got != nil {
		t.Errorf("ReadUART(0) = (%v, %v)", got, err)
	}
	if n, err := sim.WriteUART(nil); err != nil || n != 0 {
		t.Errorf("WriteUART(nil) = (%d, %v)", n, err)
	}
	// Wrong baud on ESP and GPS scenes produces framing noise.
	sim.SetScene(SceneUARTESPBoot)
	_ = sim.OpenUART("/dev/ttyS0", 9600)
	if b, err := sim.ReadUART(16); err != nil || len(b) != 16 {
		t.Errorf("ESP wrong baud read = (%d, %v)", len(b), err)
	}
	sim.SetScene(SceneUARTGPS)
	_ = sim.OpenUART("/dev/ttyUSB0", 115200)
	if b, err := sim.ReadUART(16); err != nil || len(b) != 16 {
		t.Errorf("GPS wrong baud read = (%d, %v)", len(b), err)
	}
	if _, err := sim.CaptureLogicEdges(nil, 0, 0); err == nil {
		t.Error("expected error on empty logic lines")
	}
	if _, err := sim.CaptureLogicEdges([]int{-1}, 0, 0); !errors.Is(err, ErrProtectedPin) {
		t.Errorf("expected ErrProtectedPin on line -1, got %v", err)
	}
	if edges, err := sim.CaptureLogicEdges([]int{5}, 0, 0); err != nil || len(edges) == 0 {
		t.Errorf("default duration/maxEdges capture = (%d, %v)", len(edges), err)
	}
	if st := sim.GetPWM(-1); st.Channel != -1 {
		t.Errorf("GetPWM(-1) = %+v", st)
	}
	if err := sim.SetPWM(0, true, 0, 150); err != nil {
		t.Fatal(err)
	}
	if st := sim.GetPWM(0); st.FreqHz != 1000 || st.DutyPct != 100 {
		t.Errorf("clamped PWM = %+v", st)
	}
}
