package main

import (
	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/ui"
)

func buildV02ShotSpecs(
	eng *busengine.Engine,
	app *ui.App,
	pump func(int),
	setExpert func(bool),
) []shotSpec {
	return []shotSpec{
		{"esp_chip_audit", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneESP32S3NVSAudit)
			pump(6)
			_, _ = eng.InspectESPPartitions("", true)
			app.SetTab(ui.TabESP)
			app.SetESPSubView(0)
		}},
		{"esp_crash_heap", func() {
			setExpert(false)
			eng.SetScene(busdrv.SceneESP32S3CrashLeak)
			_ = eng.OpenUART("/dev/ttyACM0", 115200)
			for range 3 {
				_, _ = eng.DiagnoseESPCrash("", "")
			}
			app.SetTab(ui.TabESP)
			app.SetESPSubView(1)
		}},
		{"esp_power_profile", func() {
			setExpert(false)
			_ = eng.ClearESPGoldenPower()
			eng.SetScene(busdrv.SceneESP32S3Healthy)
			pump(66)
			_, _ = eng.EnrollESPGoldenPower("S3_Healthy_v1")
			eng.SetScene(busdrv.SceneESP32S3PSRAMBootloop)
			pump(66)
			app.SetTab(ui.TabESP)
			app.SetESPSubView(2)
		}},
		{"esp_s3_pinout", func() {
			setExpert(true)
			eng.SetScene(busdrv.SceneESP32S3Healthy)
			pump(4)
			app.SetTab(ui.TabWiring)
			app.SetWiringPage(7)
		}},
	}
}
