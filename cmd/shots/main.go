package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
	"bus-studio/internal/ui"
)

type shotSpec struct {
	name  string
	setup func()
}

func main() {
	outDir := flag.String("out", "assets/screenshots", "Output directory for 20 320x170 screenshots")
	iconPath := flag.String("icon", "assets/images/bus-studio-icon.png", "Output path for 256x256 icon PNG")
	flag.Parse()
	if err := run(*outDir, *iconPath); err != nil {
		fmt.Fprintf(os.Stderr, "shots: %v\n", err)
		os.Exit(1)
	}
}

func run(outDir, iconPath string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if iconPath != "" {
		if err := os.MkdirAll(filepath.Dir(iconPath), 0o755); err != nil {
			return err
		}
		if err := writeIcon(iconPath); err != nil {
			return err
		}
		fmt.Printf("wrote %s\n", iconPath)
	}

	suite, err := busml.LoadSuite("")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "bus-studio-shots-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	store := busstore.NewStore(filepath.Join(tmp, "data"))
	if err := store.EnsureDirs(); err != nil {
		return err
	}
	known := busstore.NewKnownI2CEnvStore(filepath.Join(tmp, "known_i2c.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(tmp, "fingerprints.json"))
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := config.DefaultSettings()

	tr := busdrv.NewSimTransport(busdrv.SceneGroveBME280)
	eng := busengine.NewEngine(tr, suite, store, known, fps, cfgPath, cfg)
	canvas, err := fb.NewCanvas("")
	if err != nil {
		return err
	}
	app := ui.NewApp(eng, canvas, nil, cfgPath)

	baseTime := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)
	tickIdx := 0
	pump := func(n int) {
		for range n {
			tickIdx++
			eng.TickOnce(baseTime.Add(time.Duration(tickIdx) * 200 * time.Millisecond))
		}
	}

	shots := buildShotSpecs(eng, app, pump)
	for _, sh := range shots {
		sh.setup()
		app.RefreshSnapshot()
		app.ClearToast()
		app.Render()
		p := filepath.Join(outDir, sh.name+".png")
		if err := canvas.SavePNG(p, 1); err != nil {
			return err
		}
		fmt.Printf("wrote %s\n", p)
	}
	return nil
}

func buildShotSpecs(eng *busengine.Engine, app *ui.App, pump func(int)) []shotSpec {
	setExpert := func(exp bool) {
		s := eng.Snapshot().Settings
		s.ExpertMode = exp
		_ = eng.UpdateSettings(s)
	}
	shots := []shotSpec{
		{"home", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(35)
			_, _ = eng.ScanI2C(1)
			_ = eng.StepI2CDiffWatch()
			app.SetTab(ui.TabHome)
		}},
		{"missions", func() {
			setExpert(false)
			app.SetTab(ui.TabMissions)
			app.SetMission(ui.MissionProbeI2C, ui.StageMenu)
		}},
		{"mission_wiring", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(4)
			app.SetTab(ui.TabMissions)
			app.SetMission(ui.MissionProbeI2C, ui.StageWire)
		}},
		{"i2c_radar", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(4)
			_, _ = eng.ScanI2C(1)
			eng.SelectI2CAddr(0x76)
			eng.SetI2CPlotReg(0xFA)
			for range 12 {
				_ = eng.StepI2CDiffWatch()
			}
			app.SetI2CPlotMode(false)
			app.SetTab(ui.TabI2C)
		}},
		{"i2c_plot", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			_, _ = eng.ScanI2C(1)
			eng.SelectI2CAddr(0x76)
			eng.SetI2CPlotReg(0xF8)
			for range 45 {
				_ = eng.StepI2CDiffWatch()
			}
			app.SetTab(ui.TabI2C)
			app.SetI2CPlotMode(true)
		}},
		{"uart_console", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneUARTESPBoot)
			_, _, _ = eng.AutoBaudHunt()
			pump(10)
			_, _ = eng.SendUART([]byte("AT\r\n"))
			pump(4)
			app.SetUARTHexMode(false)
			app.SetTab(ui.TabUART)
		}},
		{"logic_waves", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneLogicServoPWM)
			_, _ = eng.CaptureLogic(nil, 100*time.Millisecond)
			_, _ = eng.EnrollSignalFingerprint("Servo50Hz", 0)
			_, _ = eng.CaptureLogic(nil, 100*time.Millisecond)
			app.SetTab(ui.TabLogic)
		}},
		{"power_scope", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(15)
			eng.SetScene(busdrv.ScenePowerBrownout)
			pump(28)
			app.SetPowerADCMode(false)
			app.SetTab(ui.TabPower)
		}},
		{"adc_voltmeter", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(35)
			app.SetTab(ui.TabPower)
			app.SetPowerADCMode(true)
		}},
		{"spi_flash", func() {
			setExpert(true)
			eng.SetScene(busdrv.SceneSPIWinbond)
			pump(4)
			_, _ = eng.ProbeSPI("", 1_000_000)
			app.SetTab(ui.TabSPI)
		}},
		{"gpio_matrix", func() {
			setExpert(true)
			eng.SetScene(busdrv.SceneGroveBME280)
			_, _ = eng.RefreshGPIO()
			_ = eng.SetGPIOPin(5, true)
			_ = eng.SetGPIOPin(22, true)
			app.SetTab(ui.TabGPIO)
		}},
		{"pwm_gen", func() {
			setExpert(true)
			_ = eng.ApplyPWMPreset(0, "servo_mid")
			app.SetTab(ui.TabPWM)
			app.HandleKey(input.KeyEvent{Action: input.KeyRight}) // highlight Srv1.5 matching servo_mid
		}},
		{"wiring_ref", func() {
			setExpert(true)
			app.SetTab(ui.TabWiring)
			app.SetWiringPage(0) // Visual CardputerZero board silhouette: ESP32/S3 UART EXT 14-Pin
		}},
		{"saved_replay", func() {
			setExpert(true)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(12)
			eng.SetScene(busdrv.ScenePowerBrownout)
			pump(20)
			_, _ = eng.TriggerBlackBoxDump("brownout_sag_3.4V")
			app.SetTab(ui.TabSaved)
			app.OpenSavedReplay(0)
		}},
		{"ai_advisor", func() {
			setExpert(true)
			eng.SetScene(busdrv.ScenePowerBrownout)
			pump(18)
			_, _ = eng.ScanI2C(1)
			_, _ = eng.CaptureLogic(nil, 100*time.Millisecond)
			_, _, _ = eng.AutoBaudHunt()
			app.SetTab(ui.TabAI)
		}},
		{"settings", func() {
			setExpert(true)
			eng.SetScene(busdrv.SceneGroveBME280)
			pump(4)
			app.SetTab(ui.TabSettings)
		}},
	}
	return append(shots, buildV02ShotSpecs(eng, app, pump, setExpert)...)
}
