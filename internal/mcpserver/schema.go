package mcpserver

// ToolSchema describes one MCP tool definition (SSOT).
type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func objSchema(props map[string]any, req ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func numProp(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func intArrProp(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "integer"},
		"description": desc,
	}
}

func anyProp(desc string) map[string]any {
	return map[string]any{"description": desc}
}

// ToolSchemas returns all 38 canonical bus-studio MCP tool definitions (SSOT).
func ToolSchemas() []ToolSchema {
	base := []ToolSchema{
		// Group 1: Status, Advisor, Neural Suite & Events (4)
		{
			Name:        "bus_status",
			Description: "Inspect hardware/SIM backend state, active buses, ESP32-S3 companion status, rail states, AutoRailOffOnExit, ProtectedPinGuard summary, loaded 6-model .czml suite digests, verdict, advisor, and settings.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_advisor_diagnose",
			Description: "Run Smart HardwareAdvisor across monitored buses, power rails, and ESP32-S3 companion diagnostics to produce plain-English wiring, pull-up, baud, MISO, power-sag, and ESP32 fixes.",
			InputSchema: objSchema(map[string]any{
				"focus": strProp("Optional diagnostic focus filter: all | i2c | spi | uart | logic | power | esp (default all)"),
			}),
		},
		{
			Name:        "bus_neural_suite",
			Description: "Inspect all 6 embedded .czml INT8 neural models (Domains 23-28: BusSignalNet-1D, BusStreamNet-1D, BusPowerAE, ESPBootCrashNet-1D, ESPPowerProfileNet-1D, ESPFirmwareAuditNet-1D), SHA-256 digests, byte sizes, total_byte_size, class lists, and hot-swap override_dir.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_events_poll",
			Description: "Cursor-based BusEventBus feed (I2C_DEVICE_FOUND, SIGNAL_DETECTED, UART_KEYWORD, POWER_ANOMALY, BLACKBOX_SAVED, SPI_IDENTIFIED, RAIL_CHANGED, ESP_CRASH, ESP_POWER_FAULT, ESP_SECURITY_RISK) for MCP agents and radio-bridge automation.",
			InputSchema: objSchema(map[string]any{
				"since_id": intProp("Optional monotonic event cursor; returns events with id > since_id"),
				"limit":    intProp("Optional maximum number of events to return (default 64, max 256)"),
			}),
		},

		// Group 2: I2C Lab (6)
		{
			Name:        "bus_i2c_list",
			Description: "Enumerate accessible Linux /dev/i2c-* adapters and report active/default bus selection.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_i2c_scan",
			Description: "Scan 7-bit I2C addresses (0x03-0x77), resolve WHO_AM_I silicon against I2CChipDB, and diff external devices against KnownEnv.",
			InputSchema: objSchema(map[string]any{
				"bus":      intProp("Optional I2C bus number (defaults to active/configured bus)"),
				"new_only": boolProp("If true, return only external devices not in KnownEnv or onboard CardputerZero chips"),
			}),
		},
		{
			Name:        "bus_i2c_identify",
			Description: "Probe WHO_AM_I / chip-ID registers on a specific 7-bit I2C address against I2CChipDB (120+ chips).",
			InputSchema: objSchema(map[string]any{
				"bus":  intProp("Optional I2C bus number (defaults to active bus)"),
				"addr": anyProp("7-bit I2C address in 0x03..0x77 (integer or hex string such as '0x76')"),
			}, "addr"),
		},
		{
			Name:        "bus_i2c_read_regs",
			Description: "Read-only I2C register block dump (1..256 bytes) returning raw bytes and hex encoding.",
			InputSchema: objSchema(map[string]any{
				"bus":       intProp("Optional I2C bus number (defaults to active bus)"),
				"addr":      anyProp("7-bit I2C address in 0x03..0x77 (integer or hex string)"),
				"start_reg": intProp("Starting register offset 0..255 (default 0)"),
				"length":    intProp("Number of register bytes to read (1..256, default 16)"),
			}, "addr"),
		},
		{
			Name:        "bus_i2c_diff_watch",
			Description: "Perform consecutive 256-byte register bank reads and report changing offsets, heat map, and plot history.",
			InputSchema: objSchema(map[string]any{
				"bus":   intProp("Optional I2C bus number (defaults to active bus)"),
				"addr":  anyProp("Optional 7-bit I2C address (defaults to currently selected device)"),
				"steps": intProp("Number of consecutive diff-watch reads (1..20, default 3)"),
			}),
		},
		{
			Name:        "bus_i2c_known_env",
			Description: "Inspect, learn, or clear the baseline KnownEnv I2C bus inventory. Clearing requires confirm=true.",
			InputSchema: objSchema(map[string]any{
				"action":  strProp("Action: status | learn | clear (default status)"),
				"confirm": boolProp("REQUIRED (must be true) when action is clear"),
			}),
		},

		// Group 3: SPI Flash Lab (3)
		{
			Name:        "bus_spi_jedec",
			Description: "Read-only SPI NOR Flash JEDEC 0x9F ID, Status Register 0x05, 4 KiB header inspection, and BusStreamNet-1D classification.",
			InputSchema: objSchema(map[string]any{
				"dev":      strProp("Optional spidev path (defaults to Settings.DefaultSPIDev)"),
				"speed_hz": intProp("Optional SPI clock speed in Hz (clamped 100 kHz..10 MHz)"),
			}),
		},
		{
			Name:        "bus_spi_read_dump",
			Description: "Strictly read-only SPI NOR Flash 0x03 sequential read (capped <= 16 MiB) saved to sandboxed dumps/ storage.",
			InputSchema: objSchema(map[string]any{
				"dev":      strProp("Optional spidev path (defaults to Settings.DefaultSPIDev)"),
				"speed_hz": intProp("Optional SPI clock speed in Hz"),
				"length":   intProp("Bytes to read (1..16777216, default 4096; > 16 MiB rejected)"),
				"filename": strProp("Optional sandboxed .bin filename (path traversal rejected)"),
			}),
		},
		{
			Name:        "bus_spi_entropy_scan",
			Description: "Read-only SPI NOR Flash Shannon entropy scan (0-8 bits/byte), per-block entropy profile, firmware header magic, and BusStreamNet-1D verdict.",
			InputSchema: objSchema(map[string]any{
				"dev":      strProp("Optional spidev path (defaults to Settings.DefaultSPIDev)"),
				"speed_hz": intProp("Optional SPI clock speed in Hz"),
				"length":   intProp("Bytes to analyze (1..16777216, default 4096)"),
			}),
		},

		// Group 4: UART Console (4)
		{
			Name:        "bus_uart_ports",
			Description: "Discover available /dev/ttyS*, /dev/ttyUSB*, and /dev/ttyACM* serial ports and report active UART state.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_uart_autobaud",
			Description: "Sweep standard baud rates (9600-921600), score framing quality with BusStreamNet-1D, and lock onto the cleanest rate.",
			InputSchema: objSchema(map[string]any{
				"port": strProp("Optional serial port path (defaults to active/configured port)"),
			}),
		},
		{
			Name:        "bus_uart_read_log",
			Description: "Read buffered and live UART lines with framing error count, detected keywords, and BusStreamNet-1D classification.",
			InputSchema: objSchema(map[string]any{
				"port":  strProp("Optional serial port path"),
				"baud":  intProp("Optional baud rate"),
				"limit": intProp("Maximum number of recent lines to return (1..120, default 50)"),
			}),
		},
		{
			Name:        "bus_uart_send",
			Description: "Explicitly gated UART transmit (<= 256 bytes). Requires confirm_hw=true.",
			InputSchema: objSchema(map[string]any{
				"port":       strProp("Optional serial port path"),
				"baud":       intProp("Optional baud rate"),
				"data":       strProp("Payload text (or hex bytes when hex=true); max 256 decoded bytes"),
				"hex":        boolProp("If true, decode data as hexadecimal bytes"),
				"confirm_hw": boolProp("REQUIRED (must be true) to authorize hardware UART transmission"),
			}, "data", "confirm_hw"),
		},

		// Group 5: 4-CH Logic Analyzer (4)
		{
			Name:        "bus_logic_capture",
			Description: "Capture kernel-timestamped 4-CH GPIO_V2 edges (duration_ms capped <= 5000), decode protocols, and run BusSignalNet-1D.",
			InputSchema: objSchema(map[string]any{
				"lines":       intArrProp("Optional list of 1..4 BCM2837 GPIO lines (default [5,16,26,23])"),
				"duration_ms": intProp("Capture duration in milliseconds (default 100, capped <= 5000)"),
			}),
		},
		{
			Name:        "bus_logic_decode",
			Description: "Return protocol decoder tokens (PWM/Servo/UART/I2C/1-Wire), timing metrics, and BusSignalNet-1D verdict for the latest capture.",
			InputSchema: objSchema(map[string]any{
				"channel": intProp("Optional logic channel index 0..3 (defaults to active channel)"),
			}),
		},
		{
			Name:        "bus_logic_fingerprint",
			Description: "List, enroll, or clear custom 16D SupCon digital signal fingerprints. Clearing requires confirm=true.",
			InputSchema: objSchema(map[string]any{
				"action":  strProp("Action: list | enroll | clear (default list)"),
				"name":    strProp("Fingerprint name (required when action=enroll)"),
				"channel": intProp("Logic channel 0..3 to enroll (defaults to active channel)"),
				"confirm": boolProp("REQUIRED (must be true) when action is clear"),
			}),
		},
		{
			Name:        "bus_logic_export_vcd",
			Description: "Export the most recent 4-CH logic capture as IEEE 1364 .vcd or PulseView .csv strictly inside sandboxed captures/ storage.",
			InputSchema: objSchema(map[string]any{
				"format":   strProp("Export format: vcd | csv (default vcd)"),
				"filename": strProp("Optional sandboxed output filename (path traversal rejected)"),
			}),
		},

		// Group 6: GPIO, PWM & Power Rails (5)
		{
			Name:        "bus_gpio_read_all",
			Description: "Read live state of all 28 BCM2837 user-bank GPIO pins including ProtectedPinGuard lock flags.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_gpio_set",
			Description: "Drive a whitelisted user GPIO pin high or low. Requires confirm_hw=true and unconditionally enforces ProtectedPinGuard.",
			InputSchema: objSchema(map[string]any{
				"line":       intProp("BCM2837 GPIO line number (only safe user pins [5,16,22,23,26,27] are writable)"),
				"high":       boolProp("True for logic HIGH (3.3V), false for LOW (0V)"),
				"confirm_hw": boolProp("REQUIRED (must be true) to authorize driving a GPIO output pin"),
			}, "line", "confirm_hw"),
		},
		{
			Name:        "bus_pwm_control",
			Description: "Configure hardware PWM channel (0..3) by explicit frequency/duty or named preset (servo_min, servo_mid, servo_max, led_50, fan_25k, tone_440, off). Enabling requires confirm_hw=true.",
			InputSchema: objSchema(map[string]any{
				"channel":    intProp("PWM channel index 0..3 (default 0)"),
				"enabled":    boolProp("True to enable PWM output, false to disable"),
				"freq_hz":    intProp("PWM frequency in Hz (default 1000)"),
				"duty_pct":   numProp("PWM duty cycle percentage (0..100)"),
				"preset":     strProp("Optional named preset: servo_min | servo_mid | servo_max | led_50 | fan_25k | tone_440 | off"),
				"confirm_hw": boolProp("REQUIRED (must be true) when enabling PWM output"),
			}),
		},
		{
			Name:        "bus_rails_status",
			Description: "Report CardputerZero Grove 5V, Grove Func, Ext 5V, and Ext USB Func power rail states and AutoRailOffOnExit.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_rails_set",
			Description: "Toggle an external Grove/EXT power rail (grove_5v, grove_fun, ext_5v, ext_usb_fun). Requires confirm_hw=true.",
			InputSchema: objSchema(map[string]any{
				"rail":       strProp("Rail name: grove_5v | grove_fun | ext_5v | ext_usb_fun"),
				"on":         boolProp("True to power rail ON, false to switch OFF"),
				"confirm_hw": boolProp("REQUIRED (must be true) to authorize toggling external power rails"),
			}, "rail", "confirm_hw"),
		},

		// Group 7: Power, ADC, Black-Box & Captures (4)
		{
			Name:        "bus_power_status",
			Description: "Read BQ27220 voltage, current, power, SoC %, temperature, estimated R_int, power grade, and BusPowerAE anomaly score.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_adc_read",
			Description: "Read M5IOE1 multi-channel ADC voltages (mV / V) with 3.3V over-voltage warning flags and die temperature.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bus_blackbox_control",
			Description: "Inspect PreTriggerPowerRing Black-Box recorder, trigger an immediate dump_now, or toggle automatic brownout recording (set_auto).",
			InputSchema: objSchema(map[string]any{
				"action":  strProp("Action: status | dump_now | set_auto (default status)"),
				"enabled": boolProp("Enable/disable auto Black-Box recording when action=set_auto"),
				"reason":  strProp("Optional trigger reason tag when action=dump_now"),
			}),
		},
		{
			Name:        "bus_captures_manage",
			Description: "List or delete sandboxed files under ~/bus-studio/{captures,dumps,logs}/. Deletion requires confirm=true and rejects path traversal.",
			InputSchema: objSchema(map[string]any{
				"action":   strProp("Action: list | delete (default list)"),
				"subdir":   strProp("Subdirectory category: captures | dumps | logs (optional for list; defaults to captures for delete)"),
				"filename": strProp("Exact sandboxed filename to delete (required when action=delete)"),
				"confirm":  boolProp("REQUIRED (must be true) when action is delete"),
			}),
		},
	}
	return append(base, espToolSchemas()...)
}
