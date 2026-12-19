package ui

func helpForSPI() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "SPI FLASH (READ-ONLY)",
		Summary: [2]string{
			"Read-only JEDEC 0x9F, SR1 0x05 & entropy.",
			"Zero write/erase opcodes; safe 16 MiB cap.",
		},
		Keys: []HelpKeyHint{
			{"4/R", "Probe JEDEC 0x9F + SR1 + 4KiB hdr", true},
			{"5 DUMP", "Read-only 4KiB dump to dumps/*.bin", true},
			{"6 SPD", "Cycle SPI clock (0.5/1/4/8 MHz)", true},
			{"7 PG+", "Page forward 48 bytes in hex dump", true},
			{"8 NEXT", "Switch to next visible tab", true},
			{"Z/C", "Scroll hex dump backward / forward", false},
			{"Enter", "Open Smart Actions sheet", false},
			{"W / Esc", "Open SPI Wire Map / return Home", false},
		},
	}
}

func helpForGPIO() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "GPIO MATRIX",
		Summary: [2]string{
			"Live 28-pin BCM2837 state across 2 pages.",
			"ProtectedPinGuard locks 22 system pins.",
		},
		Keys: []HelpKeyHint{
			{"4/Ent", "Toggle safe user GPIO HIGH / LOW", true},
			{"5 READ", "Refresh all 28 BCM2837 pin states", true},
			{"6 SAFE", "Jump cursor to next safe user pin", true},
			{"7 PAGE", "Toggle page 1/2 (G00-13 / G14-27)", true},
			{"8 NEXT", "Switch to next visible tab", true},
			{"F/X/Z/C", "Move cursor across pin grid", false},
			{"W / Esc", "Open Logic Wire Map / return Home", false},
		},
	}
}

func helpForPWM() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "PWM GENERATOR",
		Summary: [2]string{
			"4-CH hardware PWM with live wave preview.",
			"Servo, LED, 25kHz Fan & 440Hz Tone presets.",
		},
		Keys: []HelpKeyHint{
			{"4/Spc", "ARM or disarm active PWM channel", true},
			{"5 CH", "Cycle hardware PWM channel CH0..CH3", true},
			{"6/Ent", "Apply highlighted PWM preset", true},
			{"7 DUTY", "Increase PWM duty cycle by +10%", true},
			{"8 FREQ", "Cycle frequency (50Hz..25kHz)", true},
			{"F/X", "Adjust duty cycle +/-5% (1-99%)", false},
			{"Z/C", "Select preset (Servo/LED/Fan/Tone)", false},
			{"W / Esc", "Open Wire Map / return Home", false},
		},
	}
}

func helpForWiring() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "WIRING REFERENCE",
		Summary: [2]string{
			"8 CardputerZero & ESP32-S3 wire map cards.",
			"Toggle Grove MUX (UART/I2C) & 5V live here.",
		},
		Keys: []HelpKeyHint{
			{"4/Z", "Previous wiring diagram (8 pages)", true},
			{"5/C", "Next wiring diagram (8 pages)", true},
			{"6 MUX", "Toggle Grove MUX: UART <-> I2C1", true},
			{"7 5V", "Toggle EXT Pin 6 or Grove 5V rail", true},
			{"8/Esc", "Return to Home dashboard", true},
			{"Enter", "Open Smart Actions sheet", false},
		},
	}
}

func helpForSaved(replayOpen bool) ScreenHelp {
	if replayOpen {
		return ScreenHelp{
			ScreenTitle: "SAVED REPLAY VIEWER",
			Summary: [2]string{
				"Offline replay of Black-Box power & logic.",
				"Inspect dual V/I charts or 4-CH waveforms.",
			},
			Keys: []HelpKeyHint{
				{"4/Ent", "Close Replay & return to file list", true},
				{"Space", "Close Replay (same as 4/Enter)", false},
				{"7 DEL", "Delete replayed file (confirm)", true},
				{"8 HOME", "Return to Home dashboard", true},
				{"Esc", "Close Replay & return to file list", false},
			},
		}
	}
	return ScreenHelp{
		ScreenTitle: "SAVED CAPTURES",
		Summary: [2]string{
			"Browse ~/bus-studio/{captures,dumps,logs}.",
			"Replay Black-Box dumps or delete old files.",
		},
		Keys: []HelpKeyHint{
			{"F/X", "Move cursor through saved files", false},
			{"4/Ent", "Open capture in Replay viewer", true},
			{"5/Z/C", "Cycle Captures / Dumps / Logs", true},
			{"6 BB", "Save new Black-Box incident dump", true},
			{"7/Del", "Delete selected file (confirm)", true},
			{"8 REFR", "Reload saved files from disk", true},
			{"Esc", "Return to Home dashboard", false},
		},
	}
}

func helpForAI() ScreenHelp {
	return ScreenHelp{
		ScreenTitle: "AI HARDWARE ADVISOR",
		Summary: [2]string{
			"Correlates bus faults into one-press fixes.",
			"Shows all 6 INT8 .czml models (D23-D28).",
		},
		Keys: []HelpKeyHint{
			{"F/X", "Select hardware advisor hint", false},
			{"4/Ent", "Run recommended fix for active hint", true},
			{"5 SCAN", "Run fresh I2C bus scan", true},
			{"6 MODL", "Toggle ML live verdicts / SHA-256", true},
			{"7 BB", "Save Black-Box incident dump", true},
			{"8 NEXT", "Switch to next visible tab", true},
			{"Esc", "Return to Home dashboard", false},
		},
	}
}
