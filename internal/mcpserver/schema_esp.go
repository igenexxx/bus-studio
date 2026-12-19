package mcpserver

// espToolSchemas returns the 8 canonical ESP32-S3 Companion Lab MCP tool definitions (SSOT).
func espToolSchemas() []ToolSchema {
	return []ToolSchema{
		// Group 8: ESP32-S3 Companion Lab (8)
		{
			Name:        "esp_chip_info",
			Description: "Enter ESP32/ESP32-S3 ROM bootloader via DTR/RTS and read silicon family, MAC, crystal, Flash/PSRAM size, Native USB-JTAG status, and eFuse security posture (strictly read-only).",
			InputSchema: objSchema(map[string]any{
				"port":       strProp("Optional serial port path (e.g. /dev/ttyACM0 or /dev/ttyUSB0; defaults to auto-detected ESP32 port)"),
				"reset_mode": strProp("Optional DTR/RTS reset sequence: auto | s3_usb_jtag | classic_uart | normal (default auto)"),
			}),
		},
		{
			Name:        "esp_efuse_audit",
			Description: "Strictly read-only ESP32/ESP32-S3 eFuse security posture audit (Secure Boot v2, Flash Encryption, JTAG/USB locks) and ESPSecurityGrade (A-F). Enforces Zero-eFuse-Write Invariant.",
			InputSchema: objSchema(map[string]any{
				"port": strProp("Optional serial port path (defaults to auto-detected ESP32 port)"),
			}),
		},
		{
			Name:        "esp_partitions_inspect",
			Description: "Read 0x8000 partition table, 0xE9 app descriptor, ESPFirmwareAuditNet-1D (Domain 28) verdict, and optional redacted NVS secret risk audit (never exposes raw plaintext secrets).",
			InputSchema: objSchema(map[string]any{
				"port":     strProp("Optional serial port path (defaults to auto-detected ESP32 port)"),
				"scan_nvs": boolProp("If true (default), inspect unencrypted NVS partition with strict secret redaction"),
			}),
		},
		{
			Name:        "esp_crash_diagnose",
			Description: "Drain live ESP32/ESP32-S3 console output into CrashDoctor, optionally resolve PC/backtrace addresses using a sandboxed linker .map file under symbols/, and run ESPBootCrashNet-1D (Domain 26).",
			InputSchema: objSchema(map[string]any{
				"port":       strProp("Optional serial port path (defaults to active/auto-detected ESP32 port)"),
				"symbol_map": strProp("Optional sandboxed linker .map filename inside ~/bus-studio/symbols/ (path traversal rejected)"),
			}),
		},
		{
			Name:        "esp_heap_watch",
			Description: "Inspect live ESP32/ESP32-S3 DRAM/PSRAM free heap, min watermark, leak slope (KB/min), and OOM forecast, or reset CrashDoctor heap telemetry.",
			InputSchema: objSchema(map[string]any{
				"action": strProp("Action: status | reset (default status)"),
			}),
		},
		{
			Name:        "esp_power_profile",
			Description: "Inspect non-invasive ESP32-S3 power telemetry classified by ESPPowerProfileNet-1D (Domain 27), enroll a 16D Golden Power baseline, or clear enrolled baselines (confirm=true required).",
			InputSchema: objSchema(map[string]any{
				"action":  strProp("Action: status | enroll_golden | clear_golden (default status)"),
				"name":    strProp("Golden power profile name (required when action=enroll_golden)"),
				"confirm": boolProp("REQUIRED (must be true) when action is clear_golden"),
			}),
		},
		{
			Name:        "esp_flash_backup",
			Description: "Strictly read-only bounded ESP32/ESP32-S3 SLIP ROM flash readback (<= 16 MiB) saved into sandboxed ~/bus-studio/esp_backups/ with SHA-256 digest.",
			InputSchema: objSchema(map[string]any{
				"port":     strProp("Optional serial port path (defaults to auto-detected ESP32 port)"),
				"offset":   intProp("Starting flash byte offset (default 0; offset+length <= 16 MiB)"),
				"length":   intProp("Number of bytes to read (default 4096; 1..16777216)"),
				"filename": strProp("Optional sandboxed .bin filename inside esp_backups/ (path traversal rejected)"),
			}),
		},
		{
			Name:        "esp_flash_write",
			Description: "Explicitly dual-gated ESP32/ESP32-S3 SLIP ROM flash write from sandboxed firmware/ or esp_backups/ with 0xE9 magic validation and optional ROM MD5 verification (zero eFuse writes). Requires confirm_hw=true AND confirm_flash=true.",
			InputSchema: objSchema(map[string]any{
				"port":          strProp("Optional serial port path (defaults to auto-detected ESP32 port)"),
				"filename":      strProp("Exact sandboxed .bin filename inside firmware/ or esp_backups/ (path traversal rejected)"),
				"offset":        intProp("Target flash byte offset (default 0x10000 / 65536)"),
				"verify_md5":    boolProp("Verify written flash region via ROM SPI_FLASH_MD5 (default true)"),
				"allow_raw":     boolProp("Allow flashing non-0xE9 raw binary images such as partition tables (default false)"),
				"confirm_hw":    boolProp("REQUIRED (must be true) to authorize hardware ROM flash programming"),
				"confirm_flash": boolProp("REQUIRED (must be true) secondary safety gate to overwrite target flash"),
			}, "filename", "confirm_hw", "confirm_flash"),
		},
	}
}
