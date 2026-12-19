package ui

func helpForHome(expert bool) ScreenHelp {
	title := "HOME DASHBOARD"
	summary := [2]string{
		"Live hardware bench overview (Simple: 8 tabs).",
		"Press Tab/Z/C to switch tabs; 4..8 quick-jump.",
	}
	if expert {
		title = "HOME DASHBOARD (EXPERT)"
		summary = [2]string{
			"Live hardware bench overview (Expert: 14 tabs).",
			"Unlocks SPI, GPIO, PWM, Wiring, Saved & AI.",
		}
	}
	return ScreenHelp{
		ScreenTitle: title,
		Summary:     summary,
		Keys: []HelpKeyHint{
			{"4 MISS", "Open 9 Guided 3-Step Wiring Missions", true},
			{"5 I2C", "Open 16x8 I2C Bus Radar & Reg Plot", true},
			{"6 UART", "Open Auto-Baud Smart UART Console", true},
			{"7 LOGC", "Open 4-CH Logic Analyzer & VCD", true},
			{"8 PWR", "Open Battery Scope & 4-CH ADC", true},
			{"Enter", "Open Smart Actions sheet", false},
			{"Z/C", "Cycle previous / next visible tab", false},
			{"W / Tab", "Open Wire Map / next visible tab", false},
			{"Esc", "Exit prompt (Enter/Esc confirms)", false},
			{"H / Q", "Toggle Help / quit immediately", false},
		},
	}
}

func helpForMissions(stage MissionStage) ScreenHelp {
	switch stage {
	case StageWire:
		return ScreenHelp{
			ScreenTitle: "MISSIONS (1/3 WIRE)",
			Summary: [2]string{
				"Color-coded wiring diagram before probing.",
				"Verify 3.3V CMOS safety & common GND first.",
			},
			Keys: []HelpKeyHint{
				{"4 G5V", "Toggle Grove 5V output rail ON/OFF", true},
				{"5/Ent", "Confirm wiring & run hardware scan", true},
				{"Space", "Run hardware scan (same as 5/Ent)", false},
				{"8/Esc", "Back to Guided Missions list", true},
				{"W", "Open full CardputerZero Wire Maps", false},
			},
		}
	case StageRun:
		return ScreenHelp{
			ScreenTitle: "MISSIONS (2/3 RUN)",
			Summary: [2]string{
				"Acquiring live bus telemetry & INT8 ML.",
				"Trigger scan immediately or cancel to list.",
			},
			Keys: []HelpKeyHint{
				{"5/Ent", "Run / complete active hardware scan", true},
				{"8/Esc", "Cancel & return to mission list", true},
			},
		}
	case StageDone:
		return ScreenHelp{
			ScreenTitle: "MISSIONS (3/3 RESULT)",
			Summary: [2]string{
				"Mission verdict, ML findings & next step.",
				"Jump directly to tool or save Black-Box dump.",
			},
			Keys: []HelpKeyHint{
				{"5/Ent", "Open destination tool for result", true},
				{"6 SAVE", "Save Black-Box incident dump", true},
				{"7 AGAIN", "Return to Step 1 wiring diagram", true},
				{"8/Esc", "Return to Guided Missions list", true},
			},
		}
	default:
		return ScreenHelp{
			ScreenTitle: "GUIDED MISSIONS",
			Summary: [2]string{
				"9 guided 3-step hardware & ESP32-S3 wizards.",
				"Shows wiring pinout, runs scan & shows verdict.",
			},
			Keys: []HelpKeyHint{
				{"F/X", "Select guided mission (1..9)", false},
				{"4/5/Ent", "Open wiring diagram & start mission", true},
				{"6 REFS", "Open CardputerZero Wire Maps", true},
				{"8/Esc", "Return to Home dashboard", true},
				{"W / Tab", "Open Wire Map / next visible tab", false},
			},
		}
	}
}

func helpForI2C(plotMode bool) ScreenHelp {
	if plotMode {
		return ScreenHelp{
			ScreenTitle: "I2C REGISTER PLOT",
			Summary: [2]string{
				"Live sparkline & diff counter for 1 register.",
				"Step register address or return to 16x8 radar.",
			},
			Keys: []HelpKeyHint{
				{"4 SCAN", "Re-scan I2C bus addresses (0x03-77)", true},
				{"5 STEP", "Sample plotted register (+1 point)", true},
				{"6/P", "Return to 16x8 I2C Radar grid", true},
				{"7 LRN", "Save current chips as Known env", true},
				{"8 NEXT", "Switch to next detected I2C chip", true},
				{"Z/C", "Step plotted register addr -1 / +1", false},
				{"F/X", "Step plotted register addr -16 / +16", false},
				{"Esc", "Exit Plot back to 16x8 I2C Radar", false},
			},
		}
	}
	return ScreenHelp{
		ScreenTitle: "I2C RADAR",
		Summary: [2]string{
			"16x8 I2C heatmap (GRN=NEW, AMB=UU, GRY=SYS).",
			"Auto-IDs 140+ chips via WHO_AM_I & reg diffs.",
		},
		Keys: []HelpKeyHint{
			{"4 SCAN", "Scan I2C 0x03..0x77 & WHO_AM_I ID", true},
			{"5 STEP", "Sample regs & highlight diff heat", true},
			{"6/P", "Open live register sparkline plot", true},
			{"7 LRN", "Save current chips as Known env", true},
			{"8 NEXT", "Jump cursor to next detected chip", true},
			{"F/X/Z/C", "Move cursor across 16x8 addr grid", false},
			{"Enter", "Open I2C Smart Actions sheet", false},
			{"W / Esc", "Open I2C Wire Map / return Home", false},
		},
	}
}

func helpForUART(hexMode bool) ScreenHelp {
	title := "UART CONSOLE"
	summary := [2]string{
		"Auto-Baud serial console + BusStreamNet-1D ML.",
		"Detects wrong-baud garble & sends quick macros.",
	}
	if hexMode {
		title = "UART CONSOLE (HEX)"
		summary = [2]string{
			"Raw HEX + ASCII tail view of serial stream.",
			"Inspect binary frames or switch back to ASCII.",
		}
	}
	return ScreenHelp{
		ScreenTitle: title,
		Summary:     summary,
		Keys: []HelpKeyHint{
			{"4 OPEN", "Open or close active serial port", true},
			{"5/A", "Auto-Baud hunt (9 rates + D24 ML)", true},
			{"6/Sh+X", "Toggle ASCII lines / HEX+ASCII dump", true},
			{"7/M", "Send highlighted TX quick macro", true},
			{"8 BAUD", "Cycle standard UART baud rate", true},
			{"Z/C", "Select TX macro (CR+LF/AT/help/ver)", false},
			{"F/X", "Scroll UART console log up / down", false},
			{"Enter", "Open UART Smart Actions sheet", false},
			{"W / Esc", "Open UART Wire Map / return Home", false},
		},
	}
}

func helpForLogic() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "LOGIC 4-CH",
		Summary: [2]string{
			"4-CH GPIO_V2 edge capture + BusSignalNet-1D.",
			"Decodes PWM/Servo/UART/I2C/1-Wire & exports VCD.",
		},
		Keys: []HelpKeyHint{
			{"4/Spc", "Capture 4-CH GPIO_V2 logic edges", true},
			{"5 CH", "Cycle active channel CH0..CH3", true},
			{"6 WIN", "Cycle capture window (50..500 ms)", true},
			{"7 ENRL", "Enroll 16D SupCon wire fingerprint", true},
			{"8/E", "Export IEEE 1364 .VCD to captures", true},
			{"F/X", "Select active channel CH0..CH3", false},
			{"Z/C", "Step capture window (50..500 ms)", false},
			{"Enter", "Open Logic Smart Actions sheet", false},
			{"W / Esc", "Open Logic Wire Map / return Home", false},
		},
	}
}

func helpForPower(adcMode bool) ScreenHelp {
	if adcMode {
		return ScreenHelp{
			ScreenTitle: "4-CH ADC VOLTMETER",
			Summary: [2]string{
				"Live m5ioe1 4-CH analog voltmeter (0-5.5V).",
				"Shows rolling mini-sparklines & die temp.",
			},
			Keys: []HelpKeyHint{
				{"4 GR5VO", "Toggle Grove 5V output rail ON/OFF", true},
				{"5 P6-5V", "Toggle EXT Pin 6 5V rail ON/OFF", true},
				{"6/V", "Return to Dual-Trace Power Scope", true},
				{"7 DUMP", "Save Black-Box power incident dump", true},
				{"8 NEXT", "Switch to next visible tab", true},
				{"Enter", "Open Power Smart Actions sheet", false},
				{"Esc", "Return to Dual-Trace Power Scope", false},
			},
		}
	}
	return ScreenHelp{
		ScreenTitle: "POWER SCOPE",
		Summary: [2]string{
			"Dual-trace V(cyan)+I(amber) bq27220 scope.",
			"Tracks R_int sag, grade A-F & BusPowerAE Z.",
		},
		Keys: []HelpKeyHint{
			{"4 GR5VO", "Toggle Grove 5V output rail ON/OFF", true},
			{"5 P6-5V", "Toggle EXT Pin 6 5V rail ON/OFF", true},
			{"6/V", "Switch to 4-CH m5ioe1 ADC Voltmeter", true},
			{"7 DUMP", "Save Black-Box power incident dump", true},
			{"8 NEXT", "Switch to next visible tab", true},
			{"Enter", "Open Power Smart Actions sheet", false},
			{"Esc", "Return to Home dashboard", false},
		},
	}
}

func helpForESP(subView int) ScreenHelp {
	switch subView {
	case 1:
		return ScreenHelp{
			ScreenTitle: "ESP32-S3 (CRASH & HEAP)",
			Summary: [2]string{
				"Xtensa LX7 Guru Meditation & HeapTracker.",
				"Runs D26 ESPBootCrashNet-1D + OOM slope.",
			},
			Keys: []HelpKeyHint{
				{"4 DIAG", "Parse Xtensa panic & D26 CrashNet", true},
				{"5/V", "Next ESP view: Power / Chip / Crash", true},
				{"6 RSET", "Reset crash & heap watch history", true},
				{"7 CLR", "Clear crash & heap watch history", true},
				{"8 NEXT", "Switch to next visible tab", true},
				{"Z/C", "Cycle ESP32-S3 sub-views left/right", false},
				{"Enter", "Open ESP32-S3 Smart Actions sheet", false},
				{"Esc", "Back to ESP32-S3 Chip & Audit view", false},
			},
		}
	case 2:
		return ScreenHelp{
			ScreenTitle: "ESP32-S3 (POWER & SLEEP)",
			Summary: [2]string{
				"Non-invasive 64-sample ESP current profiler.",
				"D27 ESPPowerProfileNet-1D + Golden regression.",
			},
			Keys: []HelpKeyHint{
				{"4 PROF", "Sample current & D27 PowerProfile", true},
				{"5/V", "Next ESP view: Chip / Crash / Power", true},
				{"6 ENRL", "Enroll current trace as Golden ref", true},
				{"7 CLR", "Clear all enrolled Golden profiles", true},
				{"8 NEXT", "Switch to next visible tab", true},
				{"Z/C", "Cycle ESP32-S3 sub-views left/right", false},
				{"Enter", "Open ESP32-S3 Smart Actions sheet", false},
				{"Esc", "Back to ESP32-S3 Chip & Audit view", false},
			},
		}
	default:
		return ScreenHelp{
			ScreenTitle: "ESP32-S3 (CHIP & AUDIT)",
			Summary: [2]string{
				"Read-only SLIP ROM ID, eFuse & 0x8000 parts.",
				"D28 AuditNet + redacted NVS secret check.",
			},
			Keys: []HelpKeyHint{
				{"4 PROBE", "SLIP ROM ID, 0x8000 parts & NVS", true},
				{"5/V", "Next ESP view: Crash / Power / Chip", true},
				{"6 BKUP", "Backup 4KB partition table to dumps", true},
				{"7 AUDIT", "Read-only eFuse security grade A-F", true},
				{"8 NEXT", "Switch to next visible tab", true},
				{"Z/C", "Cycle ESP32-S3 sub-views left/right", false},
				{"Enter", "Open ESP32-S3 Smart Actions sheet", false},
				{"W / Esc", "Open ESP32 Wire Map / return Home", false},
			},
		}
	}
}

func helpForSettings(expert bool) ScreenHelp {
	title := "SETTINGS (SIMPLE)"
	summary := [2]string{
		"Configure Expert Mode, default I2C/UART,",
		"Auto Rail Off, Black-Box & opt-in SSH MCP.",
	}
	if expert {
		title = "SETTINGS (EXPERT)"
		summary = [2]string{
			"Full bench settings (14 Expert tabs active).",
			"Persists to ~/.config/bus-studio/config.json.",
		}
	}
	return ScreenHelp{
		ScreenTitle: title,
		Summary:     summary,
		Keys: []HelpKeyHint{
			{"F/X", "Select setting row", false},
			{"4/Ent", "Toggle or advance selected setting", true},
			{"5/Z", "Previous value for selected setting", true},
			{"6/C", "Next value for selected setting", true},
			{"7 RSET", "Restore safe defaults (MCP OFF)", true},
			{"8/Esc", "Return to Home dashboard", true},
		},
	}
}
