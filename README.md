# Bus Studio (`bus-studio` v0.2.1) — Hardware Bus, 4-CH Logic Analyzer, ESP32-S3 Companion Lab, Power Scope & 6-Model Embedded ML for CardputerZero

A pure-Go (`CGO_ENABLED=0`) **non-root hardware bus debugger, 4-channel logic analyzer, ESP32-S3 USB-Serial/JTAG & SLIP ROM Companion Lab, SPI NOR flash inspector, Smart Auto-Baud UART console, battery/ADC power oscillograph, and AI electronics assistant** built for **M5Stack CardputerZero** (`320×170` RGB565 LCD, Linux `/dev/i2c-*`, read-only `/dev/spidev*`, `/dev/tty*`, `/dev/gpiochip*` `GPIO_V2` edge capture, hardware sysfs PWM, `bq27220` fuel gauge, and 5-CH `m5ioe1` ADC, with deterministic `--sim` fallback).

> [!CAUTION]
> **3.3 V CMOS Logic, Power Rail & Zero-eFuse-Write Safety Notice:**
> - CardputerZero's Raspberry Pi CM0 GPIO, I2C, SPI, and UART pins are strictly **3.3 V logic — NOT 5 V tolerant**. Always use a **3.3 V logic-level shifter** (or resistor divider for unidirectional signals / ADC inputs) when interfacing with 5 V targets.
> - External power rails (`Ext 5V` / Grove VCC) default **OFF** and automatically switch **OFF** on exit (`AutoRailOffOnExit: true`). **`ProtectedPinGuard`** unconditionally blocks writing to critical CM0 system pins (LCD SPI, keyboard matrix, CC1101/NFC SPI, internal I2C0 PMIC/audio/IMU, and SDIO).
> - **Zero-eFuse-Write Invariant**: `bus-studio` NEVER burns or writes ESP32-S3 eFuse blocks (`esp_efuse_audit` is strictly read-only).
> - **Redacted NVS Audit Invariant**: NVS security inspections redact sensitive credential values (Wi-Fi PSKs, API keys, tokens) across UI, logs, and MCP JSON.

See the interactive step-by-step hardware guide, ESP32-S3 protocol & strapping deep dive, 6-model Neural Suite theory, and live browser **Bus & Logic Lab** + **ESP32-S3 Hardware Lab** in **[../learning-portal/](../learning-portal/)**.

---

## CardputerZero `USB-SW` Host vs. Device/ADB Guide (ESP32-S3 Connection)

CardputerZero includes a physical **`USB-SW`** slide switch next to the USB-C port that routes the CM0 USB bus between **Host** and **Device/ADB** roles:

| `USB-SW` Position | USB Role | Target Visibility | Recommended Workflow |
| --- | --- | --- | --- |
| **`HOST`** | CM0 acts as USB Host (OTG) | Plugged-in **ESP32-S3 Native USB-Serial/JTAG (`303a:1001` → `/dev/ttyACM0`)** or **CP2102 / CH340 / FTDI** bridge (`/dev/ttyUSB0`) enumerates automatically without root. | Use **Wi-Fi SSH** (`ssh zhenya@cardputerzero`) for `--mcp` automation while CardputerZero hosts the ESP32-S3 over USB-C OTG. If the ESP32-S3 is bus-powered from CardputerZero, keep total current draw `<= 500 mA` (watch `bq27220` sag during Wi-Fi TX bursts). |
| **`DEV / ADB`** | CM0 acts as USB Device / ADB Gadget | Connects CardputerZero to your laptop/PC over USB-C for ADB/SSH. Downstream `/dev/ttyACM*` and `/dev/ttyUSB*` targets are **electrically disconnected**. | Flip `USB-SW` back to **`HOST`** before launching Missions `#7–#9` or calling `esp_*` MCP tools (unless wiring directly to 3.3 V UART TX/RX pins). |

---

## On-Device 6-Model INT8 `.czml` Neural Suite (Domains `23–28`, `0 allocs/op`)

All six neural models are trained offline with PyTorch Quantization-Aware Training (QAT, `DynActQ`), compiled in via `//go:embed`, SHA-256 verified on load, parity-checked against the Python INT8 reference (`<= 1e-4`), and execute at **`0 B/op, 0 allocs/op`** using pre-allocated Go workspaces on CardputerZero's ARM Cortex-A53 (`< 48 KB` combined embedded footprint):

| Model | `.czml` Domain | Architecture & Input | Purpose |
| --- | --- | --- | --- |
| **`BusSignalNet-1D`** | Domain `23` | Depthwise-Separable 1D-CNN + Dual Heads over `[4×64]` normalized `GPIO_V2` pulse-timing tensors | Classifies unknown digital wires into 8 signal families (`I2C_Traffic`, `SPI_Clock_Burst`, `UART_Serial`, `PWM_Servo`, `OneWire_Bus`, `Switch_Bounce`, `Mains_Hum_Noise`, `Idle_Line`) + **16D SupCon fingerprint**. |
| **`BusStreamNet-1D`** | Domain `24` | Dilated 1D-TCN (`d = 1, 2, 4`) over `[6×32]` UART/I2C/SPI byte-stream entropy & framing windows | Classifies serial/flash streams into 6 archetypes (`ASCII_BootLog`, `JSON_NMEA_Telemetry`, `Binary_Sensor_Frame`, `Compressed_Encrypted_Blob`, `Baud_Mismatch_Garble`, `Empty_Erased_FF`). |
| **`BusPowerAE`** | Domain `25` | Unsupervised Symmetric INT8 Autoencoder (`20→32→16→8→16→32→20`) over `bq27220` + 5-CH `m5ioe1` ADC telemetry | Reconstructs healthy rail/battery manifolds (`V_bat`, `I_load`, `R_int = ΔV/ΔI`, droop, temp, ADC ripple) and raises **`POWER_ANOMALY`** (`AnomalyZ >= 3.2σ`) with plain-English `FaultReason`. |
| **`ESPBootCrashNet-1D`** | Domain `26` | Depthwise-Separable 1D-CNN over Xtensa LX7 ROM boot & Guru Meditation panic token/feature windows | Classifies ESP32-S3 resets and panics (`Normal_Boot`, `Null_Deref_LoadProhibited`, `Stack_Overflow_Canary`, `Watchdog_Starvation`, `Brownout_Power_Dip`, `Flash_PSRAM_Pin_Fault`, `Corrupt_App_Header`, `Bootloop_Panic`) for `CrashDoctor`. |
| **`ESPPowerProfileNet-1D`** | Domain `27` | Dilated 1D-TCN (`d = 1, 2, 4`) over non-invasive `bq27220` + `m5ioe1` current/voltage trace windows | Classifies ESP32-S3 runtime power states (`DeepSleep_uA`, `LightSleep_Modem`, `Idle_Active`, `WiFi_TX_Burst`, `BLE_Adv_Pulse`, `Bootloop_Sawtooth`, `Brownout_Reset_Loop`, `Overcurrent_Fault`) and emits `ESP_POWER_STATE`. |
| **`ESPFirmwareAuditNet-1D`** | Domain `28` | Compact 1D-CNN + Tabular Fusion over `0x8000` partition layout, `0xE9` app header, eFuse flags & redacted NVS/entropy descriptors | Scores ESP32-S3 firmware security posture (`Hardened_Production`, `Dev_Unencrypted_Open`, `Debug_JTAG_Exposed`, `Plaintext_NVS_Risk`, `OTA_No_Rollback`, `Corrupt_Or_Erased`) alongside **`ESPSecurityGrade (A–F)`**. |

- **Hot-Swap Model Overrides**: Drop SHA-256-verified `.czml v1` binaries into `~/.config/bus-studio/models/` (`bus_signal_v1.czml`, `bus_stream_v1.czml`, `bus_power_ae_v1.czml`, `esp_boot_crash_v1.czml`, `esp_power_profile_v1.czml`, `esp_firmware_audit_v1.czml`) to override embedded weights without recompiling (automatic fallback on digest or domain mismatch). Inspect loaded models and digests via **`bus_neural_suite`**.

---

## Features

### Simple Mode (Everyday Bench Screens + 9 Guided Wiring Missions)
1. **9 Guided Wiring Missions (with Color-Coded Pinout Diagrams)**:
   - **#1 Identify Unknown I2C Sensor (`I2CChipDB`)**: Grove Port A wiring (`GND/3V3/SDA/SCL`), `0x03–0x77` scan, `120+` `WHO_AM_I` identification, and `KnownEnv` diff.
   - **#2 Auto-Baud UART Console (`TX ↔ RX`)**: 3-wire crossover wiring, `Auto-Baud` lock (`9600–921600`), and `BusStreamNet-1D` garble alerts.
   - **#3 Probe Unknown Digital Wire (4-CH Logic + `BusSignalNet-1D`)**: Safe `CH0–CH3` `GPIO_V2` capture, protocol decode, and PulseView `.vcd` export.
   - **#4 Check Battery Health & `R_int` Load Sag**: `bq27220` internal resistance $R_{\text{int}} = \Delta V / \Delta I$ (`mΩ`) and `BusPowerAE` stability scoring.
   - **#5 Read-Only SPI NOR Flash Fingerprint (`JEDEC 0x9F`)**: 3.3 V SOIC-8 clip pinout, `0x9F` Manufacturer/Capacity ID, safe `0x03` dump, and Shannon entropy (`0–8 bits/byte`).
   - **#6 Test RC Servo / PWM Fan (`50 Hz` / `25 kHz`)**: `ProtectedPinGuard`-checked PWM sweep with live `bq27220` current monitoring.
   - **#7 ESP32-S3 Chip, Partition & eFuse Security Audit**: Verifies `USB-SW` → `HOST`, syncs over **`SLIP ROM Bootloader`** (`303a:1001` Native USB-Serial/JTAG or USB-UART), identifies Flash & Quad/Octal PSRAM, audits `0x8000` partitions + redacted NVS + read-only eFuses (`ESPSecurityGrade A–F`), and runs `ESPFirmwareAuditNet-1D`.
   - **#8 ESP32-S3 CrashDoctor & Heap Leak Watch**: Attaches to live serial console, decodes Xtensa LX7 **`Guru Meditation`** panics (`EXCCAUSE`, `PC`, `EXCVADDR`, backtrace) with **`CrashDoctor`** + **`ESPBootCrashNet-1D`**, and tracks live DRAM/PSRAM leak slope (`B/s`) + Time-to-OOM via **`HeapTracker`**.
   - **#9 ESP32-S3 Non-Invasive Power & Bootloop Profiler**: Profiles ESP32-S3 power states (`DeepSleep` through `WiFi_TX_Burst` and `Bootloop_Sawtooth`) using CardputerZero's `bq27220` + `m5ioe1` sensors and **`ESPPowerProfileNet-1D`** without cutting USB power traces.
2. **16×8 I2C Bus Radar & Live Register Plotter**: Full `0x00–0x7F` grid, `I2CChipDB` (`120+` chips), `KnownEnv` diff, live register byte-diff, and 16-bit sparkline plotter.
3. **Auto-Baud Smart UART Console**: `/dev/ttyS0`, `/dev/ttyUSB*`, `/dev/ttyACM*` (`9600–921600`), ASCII + Hex dual view, framing-error detector, keyword triggers (`UART_KEYWORD`), and gated TX send.
4. **4-CH Kernel-Timestamped Logic Analyzer & `.vcd` Export**: Non-root `GPIO_V2` edge capture, PWM/Servo/UART/I2C/1-Wire decoders, `BusSignalNet-1D`, and sandboxed IEEE 1364 **`VCDExport`** (`~/bus-studio/captures/*.vcd`).
5. **Battery Scope (`bq27220`) & 5-CH ADC Voltmeter (`m5ioe1`)**: Real-time `V/I/W/SoC/Temp/R_int` oscillograph, `BusPowerAE` monitor, and 5-channel `0–3.3 V` voltmeter.
6. **ESP32-S3 Companion Lab Views**: Dedicated screens for **ESP Chip & eFuse Audit**, **ESP CrashDoctor & HeapTracker**, **ESP Power Profile**, and **ESP32-S3 Strapping & Octal PSRAM (`GPIO35–37`) Pinout Reference**.
7. **Smart `HardwareAdvisor`**: Correlates bus state, pull-ups, baud garble, floating MISO, battery sag, and ESP32-S3 strapping/Octal PSRAM conflicts into plain-English fixes.

### Expert Mode (+Engineering Labs)
8. **Read-Only SPI NOR Flash Lab**: `JEDEC 0x9F`, status `0x05`, safe `0x03` dumps, and per-block Shannon entropy.
9. **Protected GPIO Matrix & 4-CH Hardware PWM / Safe Rails**: User-bank GPIO state with `ProtectedPinGuard` lock badges, hardware PWM presets, and `AutoRailOffOnExit: true` rail switches.
10. **Color-Coded Pinout Reference & Saved Black-Box Replay**: Offline wiring cards plus sandboxed replay/management inside `~/bus-studio/{captures,dumps,logs}/` (`0600`).

---

## Controls (`320×170` CardputerZero)

| Key | Action |
| --- | --- |
| `F` / `X` | Move up / down (Home, Missions, I2C Radar rows, UART/ESP log scroll, GPIO matrix, Saved captures, Settings) |
| `Z` / `C` | Move left / right (I2C grid columns, Logic zoom/cursor, PWM freq/duty step, Mission wizard step, ESP sub-views) |
| `Tab` | Switch sub-views (`ASCII / Hex` UART, `Waves / Decode` Logic, `Scope / R_int` Power, `Chip / eFuse / Partitions` ESP, `Crash / Heap` ESP) |
| `Enter` | Open screen / launch Mission / identify highlighted I2C chip / run ESP SLIP sync / confirm gated hardware action |
| `Esc` | Back (stops active probes/rails cleanly; on Home exits app with `AutoRailOffOnExit`) |
| `4`..`8` | Bottom softkeys aligned above physical keys `4`–`8` (`SCAN`, `CAP`, `VCD`, `AUTO`, `DIFF`, `ESP`, `ADV`, `EXPERT`, etc.) |
| `H` / `Q` / `R` | **Context-Aware Help (`H`)** — shows exact summary & color-coded softkey/hotkey badges for the active screen and sub-state (`Z`/`C` to page, `H`/`Enter`/`Esc` to close) / Quit immediately (safe rail teardown) / Cycle `--sim` bench scenario |

---

## Opt-In MCP Server (`--mcp` over SSH) & `radio-bridge`

Disabled by default (`mcp_enabled: false` in `~/.config/bus-studio/config.json`). Enable **MCP Server (`--mcp`)** inside **Settings**, then connect an AI agent over SSH:

```bash
# Connect via stdio JSON-RPC 2.0 over SSH (use Wi-Fi SSH when USB-SW is set to HOST for ESP32-S3)
ssh zhenya@cardputerzero /usr/share/APPLaunch/bin/bus-studio --mcp

# Deterministic bench & ESP32-S3 simulation without external hardware attached
ssh zhenya@cardputerzero /usr/share/APPLaunch/bin/bus-studio --mcp --sim
```

### Exposed MCP Tools (38)

| Group | Tool Name | Exact Parameters & Safety Gates | Description |
| --- | --- | --- | --- |
| **Status & Advisor (4)** | `bus_status` | *(none)* | Hardware/SIM backend status, active buses, rail states, `AutoRailOffOnExit`, `ProtectedPinGuard` summary, loaded 6-model `.czml` digests |
| | `bus_advisor_diagnose` | `focus` *(optional: `all\|i2c\|spi\|uart\|logic\|power\|esp`)* | Runs `HardwareAdvisor` for plain-English wiring, pull-up, baud, MISO, power-sag, and ESP32-S3 strapping/PSRAM fixes |
| | `bus_neural_suite` | *(none)* | Reports all 6 models (Domains `23–28`), versions, byte sizes, `total_byte_size`, SHA-256 digests, and `override_dir` |
| | `bus_events_poll` | `since_id`, `limit` | Cursor-based `BusEventBus` feed (`I2C_DEVICE_FOUND`, `SIGNAL_DETECTED`, `UART_KEYWORD`, `POWER_ANOMALY`, `BLACKBOX_SAVED`, `SPI_IDENTIFIED`, `RAIL_CHANGED`, `ESP_CRASH`, `ESP_POWER_STATE`) |
| **I2C Lab (6)** | `bus_i2c_list` | *(none)* | Enumerates accessible Linux `/dev/i2c-*` adapters and default bus selection |
| | `bus_i2c_scan` | `bus`, `new_only` | Scans 7-bit addresses `0x03–0x77`, resolves `WHO_AM_I` via `I2CChipDB`, and diffs against `KnownEnv` |
| | `bus_i2c_identify` | `addr` *(required)*, `bus` | Probes `WHO_AM_I` / chip-ID registers against `I2CChipDB` (`120+` chips) |
| | `bus_i2c_read_regs` | `addr` *(required)*, `bus`, `start_reg`, `length` (`1..256`) | Read-only register block dump (`bytes` + `hex`) |
| | `bus_i2c_diff_watch` | `bus`, `addr`, `steps` (`1..20`) | Tracks changing offsets across consecutive 256-byte reads with heat map and plot history |
| | `bus_i2c_known_env` | `action` (`status\|learn\|clear`), **`confirm: true`** (for `clear`) | Inspects, learns, or clears `~/.config/bus-studio/known_env.json` (`0600`) |
| **SPI Flash Lab (3)** | `bus_spi_jedec` | `dev`, `speed_hz` | Read-only `0x9F` JEDEC ID, status `0x05`, 4 KiB header inspection, and `BusStreamNet-1D` verdict |
| | `bus_spi_read_dump` | `dev`, `speed_hz`, `length` (`<= 16 MiB`), `filename` | Strictly read-only `0x03` sequential NOR flash read saved into sandboxed `~/bus-studio/dumps/` |
| | `bus_spi_entropy_scan` | `dev`, `speed_hz`, `length` (`<= 16 MiB`) | Computes per-block Shannon entropy (`0–8 bits/byte`), header magic, and `BusStreamNet-1D` classification |
| **UART Console (4)** | `bus_uart_ports` | *(none)* | Lists detected `/dev/ttyS*`, `/dev/ttyUSB*`, and `/dev/ttyACM*` serial ports |
| | `bus_uart_autobaud` | `port` | Sweeps standard baud rates (`9600–921600`), scores framing with `BusStreamNet-1D`, and locks cleanest rate |
| | `bus_uart_read_log` | `port`, `baud`, `limit` (`1..120`) | Reads buffered/live UART lines with framing-error count, keywords, and `BusStreamNet-1D` verdict |
| | `bus_uart_send` | `data` *(required)*, `port`, `baud`, `hex`, **`confirm_hw: true`** *(required)* | Explicitly gated UART transmit (`<= 256` bytes, ASCII or hex) |
| **Logic Analyzer (4)** | `bus_logic_capture` | `lines`, `duration_ms` (`<= 5000`) | Captures kernel-timestamped `GPIO_V2` 4-CH edges, decodes protocols, and runs `BusSignalNet-1D` |
| | `bus_logic_decode` | `channel` (`0..3`) | Returns protocol decoder tokens (`PWM/Servo/UART/I2C/1-Wire`), timing metrics, and `BusSignalNet-1D` verdict |
| | `bus_logic_fingerprint` | `action` (`list\|enroll\|clear`), `name`, `channel`, **`confirm: true`** (for `clear`) | Manages custom 16D SupCon digital wire fingerprints from `BusSignalNet-1D` (Domain `23`) |
| | `bus_logic_export_vcd` | `format` (`vcd\|csv`), `filename` | Exports latest 4-CH capture as IEEE 1364 `.vcd` or PulseView `.csv` inside `~/bus-studio/captures/` (`0600`) |
| **GPIO, PWM & Rails (5)** | `bus_gpio_read_all` | *(none)* | Reads all 28 BCM2837 user-bank GPIO pins including `ProtectedPinGuard` lock flags |
| | `bus_gpio_set` | `line` *(required)*, `high`, **`confirm_hw: true`** *(required)* | Explicitly gated GPIO output write (unconditionally rejected on `ProtectedPinGuard`-protected pins) |
| | `bus_pwm_control` | `channel`, `enabled`, `freq_hz`, `duty_pct`, `preset`, **`confirm_hw: true`** (when enabling) | Explicitly gated hardware PWM / RC Servo output control (`servo_min/mid/max`, `led_50`, `fan_25k`, `tone_440`, `off`) |
| | `bus_rails_status` | *(none)* | Reports `grove_5v`, `grove_fun`, `ext_5v`, `ext_usb_fun` states and `AutoRailOffOnExit` |
| | `bus_rails_set` | `rail` *(required)*, `on`, **`confirm_hw: true`** *(required)* | Explicitly gated external power rail toggle with automatic shutdown on exit |
| **Power & Captures (4)** | `bus_power_status` | *(none)* | Reads `bq27220` voltage, current, power, SoC %, temperature, `R_int`, power grade, and `BusPowerAE` `AnomalyZ` |
| | `bus_adc_read` | *(none)* | Samples `m5ioe1` multi-channel ADC voltages (`mV / V`) with 3.3 V over-voltage warnings and die temp |
| | `bus_blackbox_control` | `action` (`status\|dump_now\|set_auto`), `enabled`, `reason` | Controls bounded RAM `PreTriggerPowerRing` and flushes atomic `0600` incident dumps (`BLACKBOX_SAVED`) |
| | `bus_captures_manage` | `action` (`list\|delete`), `subdir` (`captures\|dumps\|logs`), `filename`, **`confirm: true`** (for `delete`) | Lists or deletes sandboxed files strictly inside `~/bus-studio/{captures,dumps,logs}/` |
| **ESP32-S3 Companion Lab (8)** | `esp_chip_info` | `port`, `baud` | Read-only SLIP ROM sync & ESP32-S3 identification (silicon revision, MAC, crystal, Flash JEDEC, Quad/Octal PSRAM, Native USB-JTAG `303a:1001` vs UART bridge) |
| | `esp_efuse_audit` | `port`, `baud` | Strictly read-only (`Zero-eFuse-Write Invariant`) eFuse posture audit (Secure Boot v2, Flash Encryption, JTAG/Download locks) + **`ESPSecurityGrade (A–F)`** |
| | `esp_partitions_inspect` | `port`, `baud`, `include_nvs_audit` | Inspects `0x8000` partition table, `0xE9` app header, **`ESPFirmwareAuditNet-1D`** (Domain `28`), and redacted NVS risk scan (`Redacted NVS Audit Invariant`) |
| | `esp_crash_diagnose` | `port`, `baud`, `duration_ms` | Captures & dissects Xtensa LX7 Guru Meditation panics (`EXCCAUSE`, `PC`, `EXCVADDR`, backtrace), watchdog/brownout resets via **`CrashDoctor`** + **`ESPBootCrashNet-1D`** (Domain `26`) |
| | `esp_heap_watch` | `port`, `baud`, `duration_ms` | Tracks live DRAM/PSRAM free heap, min-free watermark, largest contiguous block fragmentation, leak slope (`B/s`), and OOM forecast (**`HeapTracker`**) |
| | `esp_power_profile` | `duration_ms`, `sample_hz` | Non-invasive `bq27220` + `m5ioe1` ESP32-S3 power profiling classifying DeepSleep / Wi-Fi TX / Bootloop Sawtooth regimes via **`ESPPowerProfileNet-1D`** (Domain `27`) |
| | `esp_flash_backup` | `port`, `baud`, `offset`, `length`, `filename`, **`confirm_hw: true`** *(required)* | Gated read-only SLIP ROM flash backup into sandboxed `~/bus-studio/dumps/` (`0600`) with SHA-256 checksum (**blocked in `radio-bridge`**) |
| | `esp_flash_write` | `port`, `baud`, `offset`, `filename`, `verify`, **`confirm_hw: true`** *(required)*, **`confirm_flash_write: true`** *(required)* | Explicitly dual-gated SLIP ROM flash write from sandboxed `~/bus-studio/dumps/` with mandatory read-back digest verification (**permanently blocked in `radio-bridge`**) |

### `radio-bridge` (`StudioBus`) Cross-Studio Automation

`radio-bridge` supports `bus-studio` as both an event source (`bus_event`, `bus_signal`, `bus_i2c_addr`, `bus_uart_keyword`, `bus_power_anomaly`, **`esp_crash`**, **`esp_power_state`**) and a strictly non-destructive action target (`bus_status`, `bus_i2c_scan`, `bus_logic_capture`, `bus_power_status`, `bus_blackbox_control`, `bus_events_poll`, **`esp_chip_info`**, **`esp_efuse_audit`**, **`esp_partitions_inspect`**, **`esp_crash_diagnose`**, **`esp_heap_watch`**, **`esp_power_profile`**). Mutating GPIO/PWM/Rail/UART TX tools AND **`esp_flash_backup`** / **`esp_flash_write`** are permanently blocked from automated bridge rules:

```json
{
  "id": "esp-crash-and-bootloop-triage",
  "enabled": true,
  "source": "bus-studio",
  "match": { "bus_event": "ESP_CRASH", "esp_crash": "LoadProhibited" },
  "actions": [
    { "target": "bus-studio", "tool": "esp_crash_diagnose", "confirm_tx": false },
    { "target": "bus-studio", "tool": "esp_heap_watch", "confirm_tx": false },
    { "target": "bus-studio", "tool": "bus_blackbox_control", "confirm_tx": false, "params": { "action": "dump_now" } }
  ]
}
```

---

## Build & Verify

```bash
go vet ./...
go test -race -cover ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/bus-studio-arm64 ./cmd/bus-studio
```
