package busdrv

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

func TestSimESP32S3ScenesPortsUARTAndPower(t *testing.T) {
	cases := []struct {
		scene       SimScene
		slug        string
		wantLogSub  string
		checkPower  func(t *testing.T, sim *SimTransport)
	}{
		{
			scene:      SceneESP32S3Healthy,
			slug:       "esp32s3_ok",
			wantLogSub: "free_heap=248320",
			checkPower: func(t *testing.T, sim *SimTransport) {
				var sawSleep, sawBurst bool
				for range 12 {
					p, err := sim.ReadPower()
					if err != nil {
						t.Fatal(err)
					}
					if p.CurrentMA < 60 {
						sawSleep = true
					}
					if p.CurrentMA > 180 {
						sawBurst = true
					}
				}
				if !sawSleep || !sawBurst {
					t.Errorf("healthy power should cycle deep sleep and Wi-Fi burst: sleep=%v burst=%v", sawSleep, sawBurst)
				}
			},
		},
		{
			scene:      SceneESP32S3CrashLeak,
			slug:       "esp32s3_crash",
			wantLogSub: "LoadProhibited",
			checkPower: func(t *testing.T, sim *SimTransport) {
				var peak float32
				for range 6 {
					p, _ := sim.ReadPower()
					if p.CurrentMA > peak {
						peak = p.CurrentMA
					}
				}
				if peak < 280 {
					t.Errorf("crash scene peak current = %.1f mA, want >= 280", peak)
				}
			},
		},
		{
			scene:      SceneESP32S3PSRAMBootloop,
			slug:       "esp32s3_psram",
			wantLogSub: "octal_psram: PSRAM ID read error: 0xffffffff",
			checkPower: func(t *testing.T, sim *SimTransport) {
				// 9-step sawtooth (450 ms @ 50 ms): rising ramp then sharp drop.
				var currents [10]float32
				for i := range currents {
					p, _ := sim.ReadPower()
					currents[i] = p.CurrentMA
				}
				if !(currents[7] > currents[1] && currents[8] < currents[7]) {
					t.Errorf("expected periodic sawtooth bootloop power, got %v", currents)
				}
			},
		},
		{
			scene:      SceneESP32S3NVSAudit,
			slug:       "esp32s3_nvs",
			wantLogSub: "wifi/sta.pswd",
			checkPower: func(t *testing.T, sim *SimTransport) {
				p, err := sim.ReadPower()
				if err != nil || p.CurrentMA < 150 || p.Health != "Good" {
					t.Errorf("unexpected NVS scene power: %+v err=%v", p, err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.slug, func(t *testing.T) {
			sim := NewSimTransport(tc.scene)
			if sim.SceneName() != tc.slug {
				t.Fatalf("SceneName = %q, want %q", sim.SceneName(), tc.slug)
			}
			ports, err := sim.ListUARTPorts()
			if err != nil || len(ports) < 2 {
				t.Fatalf("ListUARTPorts = (%+v, %v)", ports, err)
			}
			acm := ports[1]
			if acm.Path != "/dev/ttyACM0" || acm.USBVID != "303a" || acm.USBPID != "1001" || !acm.IsESP32S3Native {
				t.Fatalf("expected ESP32-S3 native USB port, got %+v", acm)
			}
			if !strings.Contains(acm.Name, "ESP32-S3 USB-JTAG") {
				t.Errorf("unexpected friendly label %q", acm.Name)
			}
			if err := sim.OpenUART(acm.Path, 115200); err != nil {
				t.Fatalf("OpenUART: %v", err)
			}
			var combined strings.Builder
			for range 6 {
				b, err := sim.ReadUART(1024)
				if err != nil {
					t.Fatal(err)
				}
				combined.Write(b)
			}
			if !strings.Contains(combined.String(), tc.wantLogSub) {
				t.Errorf("UART stream missing %q:\n%s", tc.wantLogSub, combined.String())
			}

			// Wrong baud produces garbled high-bit framing noise.
			if err := sim.OpenUART(acm.Path, 9600); err != nil {
				t.Fatal(err)
			}
			garbled, err := sim.ReadUART(48)
			if err != nil || len(garbled) != 48 {
				t.Fatalf("wrong baud read = (%d, %v)", len(garbled), err)
			}
			tc.checkPower(t, sim)
		})
	}
}

func TestSimModemLinesAndSLIPHandler(t *testing.T) {
	sim := NewSimTransport(SceneESP32S3Healthy)
	if err := sim.SetUARTModemLines(true, false); !errors.Is(err, ErrUARTClosed) {
		t.Fatalf("closed SetUARTModemLines err = %v, want ErrUARTClosed", err)
	}
	if err := sim.OpenUART("/dev/ttyACM0", 115200); err != nil {
		t.Fatal(err)
	}

	seq := []ModemLineState{
		{DTR: false, RTS: false},
		{DTR: true, RTS: false},
		{DTR: false, RTS: true},
		{DTR: false, RTS: false},
	}
	for _, st := range seq {
		if err := sim.SetUARTModemLines(st.DTR, st.RTS); err != nil {
			t.Fatalf("SetUARTModemLines(%+v): %v", st, err)
		}
	}
	dtr, rts, cnt := sim.UARTModemState()
	if dtr || rts || cnt != 4 {
		t.Fatalf("UARTModemState = (%v, %v, %d), want (false, false, 4)", dtr, rts, cnt)
	}
	hist := sim.UARTModemHistory()
	if len(hist) != 4 || hist[1] != (ModemLineState{DTR: true, RTS: false}) || hist[2] != (ModemLineState{DTR: false, RTS: true}) {
		t.Fatalf("unexpected modem history: %+v", hist)
	}

	// Register SLIP handler and verify 0xC0 frame triggers deterministic reply.
	var sawScene SimScene
	sim.SetESPSLIPHandler(func(sc SimScene, tx []byte) []byte {
		sawScene = sc
		return []byte{0xC0, 0x01, 0x08, 0x02, 0x00, 0, 0, 0, 0, 0, 0, 0xC0}
	})
	if n, err := sim.WriteUART([]byte{0xC0, 0x00, 0x08, 0xC0}); err != nil || n != 4 {
		t.Fatalf("WriteUART SLIP = (%d, %v)", n, err)
	}
	if sawScene != SceneESP32S3Healthy {
		t.Errorf("SLIP handler scene = %v, want SceneESP32S3Healthy", sawScene)
	}
	reply, err := sim.ReadUART(64)
	if err != nil || len(reply) != 12 || reply[0] != 0xC0 || reply[len(reply)-1] != 0xC0 {
		t.Fatalf("SLIP reply = (%x, %v)", reply, err)
	}
}

func TestLinuxUARTUSBProbeAndModemLines(t *testing.T) {
	root := t.TempDir()
	sysDir := filepath.Join(root, "sys")
	devDir := filepath.Join(root, "dev")

	acmDev := filepath.Join(devDir, "ttyACM0")
	usbDev := filepath.Join(devDir, "ttyUSB0")
	mustWriteFile(t, acmDev, "")
	mustWriteFile(t, usbDev, "")

	// Sysfs for ESP32-S3 native USB-JTAG at /sys/class/tty/ttyACM0/device/..
	acmParent := filepath.Join(sysDir, "class", "tty", "ttyACM0", "device", "..")
	mustWriteFile(t, filepath.Join(acmParent, "idVendor"), "303A\n")
	mustWriteFile(t, filepath.Join(acmParent, "idProduct"), "1001\n")
	mustWriteFile(t, filepath.Join(acmParent, "product"), "USB JTAG/serial debug unit\n")

	// Sysfs for CP2102 at grandparent fallback (/sys/class/tty/ttyUSB0/device/../..)
	usbGrand := filepath.Join(sysDir, "class", "tty", "ttyUSB0", "device", "..", "..")
	mustWriteFile(t, filepath.Join(usbGrand, "idVendor"), "10c4\n")
	mustWriteFile(t, filepath.Join(usbGrand, "idProduct"), "ea60\n")
	mustWriteFile(t, filepath.Join(usbGrand, "product"), "CP2102 USB to UART\n")

	var modemBits uint32 = 0x100
	var failReq uintptr
	mockIoctl := func(fd, req uintptr, ptr unsafe.Pointer, val uintptr) syscall.Errno {
		if failReq != 0 && req == failReq {
			return syscall.EIO
		}
		switch req {
		case ioctlTIOCMGET:
			*(*uint32)(ptr) = modemBits
		case ioctlTIOCMSET:
			modemBits = *(*uint32)(ptr)
		}
		return 0
	}

	lt := NewLinuxTransportWithPaths(LinuxPaths{SysRoot: sysDir, DevRoot: devDir}, mockIoctl)
	ports, err := lt.ListUARTPorts()
	if err != nil || len(ports) != 2 {
		t.Fatalf("ListUARTPorts = (%+v, %v)", ports, err)
	}
	if !ports[0].IsESP32S3Native || ports[0].USBVID != "303a" || ports[0].USBPID != "1001" ||
		ports[0].Name != "ESP32-S3 USB-JTAG (ttyACM0)" {
		t.Fatalf("ports[0] = %+v, want ESP32-S3 USB-JTAG", ports[0])
	}
	if ports[1].IsESP32S3Native || ports[1].USBVID != "10c4" || ports[1].USBPID != "ea60" {
		t.Fatalf("ports[1] = %+v, want CP2102 non-S3", ports[1])
	}

	// Closed UART returns ErrUARTClosed.
	if err := lt.SetUARTModemLines(true, false); !errors.Is(err, ErrUARTClosed) {
		t.Fatalf("closed SetUARTModemLines = %v, want ErrUARTClosed", err)
	}
	if err := lt.OpenUART(acmDev, 115200); err != nil {
		t.Fatal(err)
	}
	if err := lt.SetUARTModemLines(true, false); err != nil {
		t.Fatalf("SetUARTModemLines(true,false): %v", err)
	}
	if (modemBits&tiocmDTR) == 0 || (modemBits&tiocmRTS) != 0 || (modemBits&0x100) == 0 {
		t.Errorf("modemBits = 0x%x, want DTR=1 RTS=0 and preserved upper bit", modemBits)
	}
	if err := lt.SetUARTModemLines(false, true); err != nil {
		t.Fatalf("SetUARTModemLines(false,true): %v", err)
	}
	if (modemBits&tiocmDTR) != 0 || (modemBits&tiocmRTS) == 0 {
		t.Errorf("modemBits = 0x%x, want DTR=0 RTS=1", modemBits)
	}

	// Error branches for TIOCMGET and TIOCMSET.
	failReq = ioctlTIOCMGET
	if err := lt.SetUARTModemLines(false, false); err == nil {
		t.Error("expected TIOCMGET error")
	}
	failReq = ioctlTIOCMSET
	if err := lt.SetUARTModemLines(false, false); err == nil {
		t.Error("expected TIOCMSET error")
	}
	_ = lt.CloseUART()
}

func TestSimESP32ConcurrentRace(t *testing.T) {
	sim := NewSimTransport(SceneESP32S3Healthy)
	sim.SetESPSLIPHandler(func(sc SimScene, tx []byte) []byte { return tx })
	_ = sim.OpenUART("/dev/ttyACM0", 115200)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 20 {
				sim.SetScene(SimScene(9 + (id+i)%4))
				_, _ = sim.ListUARTPorts()
				_ = sim.SetUARTModemLines(i%2 == 0, i%2 == 1)
				_, _, _ = sim.UARTModemState()
				_ = sim.UARTModemHistory()
				_, _ = sim.WriteUART([]byte{0xC0, 0x00, 0x08, 0xC0})
				_, _ = sim.ReadUART(128)
				_, _ = sim.ReadPower()
			}
		}(g)
	}
	wg.Wait()
}
