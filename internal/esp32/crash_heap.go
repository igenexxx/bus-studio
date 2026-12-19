package esp32

import (
	"strconv"
	"strings"
)

const (
	crashTimelineLen = 64
	crashSummaryBins = 48
	defaultNominalHP = float32(262144.0)
)

// CrashReport summarizes parsed Xtensa/RISC-V panics, reset causes, backtraces, and fix advice.
type CrashReport struct {
	HasCrash        bool     `json:"has_crash"`
	Core            int      `json:"core"`
	Exception       string   `json:"exception"`
	ExcCause        uint32   `json:"exc_cause"`
	PC              uint32   `json:"pc"`
	ExcVAddr        uint32   `json:"exc_vaddr"`
	Backtrace       []uint32 `json:"backtrace"`
	ResolvedSymbols []string `json:"resolved_symbols"`
	ResetReason     string   `json:"reset_reason"`
	BootMode        string   `json:"boot_mode"`
	TaskName        string   `json:"task_name"`
	PanicCount      int      `json:"panic_count"`
	RootCauseHint   string   `json:"root_cause_hint"`
	FixPrescription string   `json:"fix_prescription"`
}

// HeapMetrics tracks ESP32 internal SRAM / PSRAM telemetry and linear-regression leak rate.
type HeapMetrics struct {
	FreeHeapB      int       `json:"free_heap_b"`
	MinFreeHeapB   int       `json:"min_free_heap_b"`
	PSRAMFreeB     int       `json:"psram_free_b"`
	LeakSlopeKBMin float32   `json:"leak_slope_kb_min"`
	EstOOMMin      float32   `json:"est_oom_min"`
	SampleCount    int       `json:"sample_count"`
	History        []float32 `json:"history"`
}

type heapPoint struct {
	timeMin float64
	heapKB  float64
}

type crashFaultFlags struct {
	resetCount   int
	brownout     bool
	wdt          bool
	stackCanary  bool
	loadStore    bool
	psramErr     bool
	flashModeErr bool
	i2cSpiErr    bool
	wifiRFErr    bool
	downloadBoot bool
	otaCorrupt   bool
}

// CrashDoctor incrementally parses ESP32/ESP32-S3 UART logs for crashes, heap leaks, and ML tensors.
type CrashDoctor struct {
	report      CrashReport
	heap        HeapMetrics
	symbols     *SymbolTable
	flags       crashFaultFlags
	initialHeap float32
	points      []heapPoint
	timeline    [crashTimelineLen]float32
	tlCount     int
	logBins     [crashSummaryBins]uint32
	logBytes    uint32
	partialLine string
}

// NewCrashDoctor constructs an initialized CrashDoctor ready for incremental line ingestion.
func NewCrashDoctor() *CrashDoctor {
	return &CrashDoctor{report: CrashReport{Core: -1}}
}

// SetSymbols attaches an optional linker SymbolTable to resolve PC and backtrace addresses.
func (d *CrashDoctor) SetSymbols(st *SymbolTable) {
	d.symbols = st
	d.refreshResolvedSymbols()
}

// Reset clears all accumulated crash, heap, and feature history.
func (d *CrashDoctor) Reset() {
	syms := d.symbols
	*d = CrashDoctor{report: CrashReport{Core: -1}, symbols: syms}
}

// HasTelemetry reports whether any UART log bytes, crash panic, or heap samples have been ingested.
func (d *CrashDoctor) HasTelemetry() bool {
	return d.logBytes > 0 || d.report.HasCrash || d.heap.SampleCount > 0
}

// Report returns a defensive copy of the current CrashReport.
func (d *CrashDoctor) Report() CrashReport {
	out := d.report
	if len(d.report.Backtrace) > 0 {
		out.Backtrace = append([]uint32(nil), d.report.Backtrace...)
	}
	if len(d.report.ResolvedSymbols) > 0 {
		out.ResolvedSymbols = append([]string(nil), d.report.ResolvedSymbols...)
	}
	return out
}

// Heap returns a defensive copy of the current HeapMetrics.
func (d *CrashDoctor) Heap() HeapMetrics {
	out := d.heap
	if len(d.heap.History) > 0 {
		out.History = append([]float32(nil), d.heap.History...)
	}
	return out
}

// IngestBytes splits a raw UART chunk into lines and feeds each completed line into IngestLine.
func (d *CrashDoctor) IngestBytes(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	text := d.partialLine + string(chunk)
	d.partialLine = ""
	for {
		idx := strings.IndexByte(text, '\n')
		if idx < 0 {
			d.partialLine = text
			return
		}
		d.IngestLine(strings.TrimRight(text[:idx], "\r"))
		text = text[idx+1:]
	}
}

// IngestLine parses one ESP-IDF / ROM log line and updates crash diagnostics, heap metrics, and tensor bins.
func (d *CrashDoctor) IngestLine(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	d.recordLogBytes(line)
	d.parseResetAndBoot(line)
	d.parsePanicAndRegs(line)
	d.parseFaultMarkers(line)
	d.parseHeapTelemetry(line)
	d.updateRootCauseHint()
}

func (d *CrashDoctor) recordLogBytes(line string) {
	for i := range len(line) {
		bin := (int(line[i]) * crashSummaryBins) / 256
		d.logBins[bin]++
	}
	d.logBytes += uint32(len(line))
}

func (d *CrashDoctor) pushTimeline(v float32) {
	v = clampUnit(v)
	if d.tlCount < crashTimelineLen {
		d.timeline[d.tlCount] = v
		d.tlCount++
		return
	}
	copy(d.timeline[:], d.timeline[1:])
	d.timeline[crashTimelineLen-1] = v
}

func (d *CrashDoctor) parseResetAndBoot(line string) {
	if idx := strings.Index(line, "rst:0x"); idx >= 0 {
		d.flags.resetCount++
		d.report.ResetReason = extractParenthesizedOrToken(line[idx:])
		up := strings.ToUpper(line)
		if strings.Contains(up, "BROWNOUT") {
			d.flags.brownout = true
		}
		if strings.Contains(up, "WDT") {
			d.flags.wdt = true
		}
		d.pushTimeline(0.08)
	}
	if idx := strings.Index(line, "boot:0x"); idx >= 0 {
		d.report.BootMode = extractParenthesizedOrToken(line[idx:])
		if strings.Contains(strings.ToUpper(line), "DOWNLOAD") {
			d.flags.downloadBoot = true
		}
	}
}

func (d *CrashDoctor) parsePanicAndRegs(line string) {
	if strings.Contains(line, "Guru Meditation Error:") {
		d.report.HasCrash = true
		d.report.PanicCount++
		d.parseGuruHeader(line)
		d.pushTimeline(0.05)
	}
	if strings.Contains(line, "abort() was called at PC ") {
		d.report.HasCrash = true
		d.report.PanicCount++
		if d.report.Exception == "" {
			d.report.Exception = "abort()"
		}
		if addr, ok := extractHexAfter(line, "PC "); ok {
			d.report.PC = addr
		}
		d.pushTimeline(0.06)
	}
	if addr, ok := extractHexAfter(line, "EXCCAUSE:"); ok {
		d.report.ExcCause = addr
	}
	if addr, ok := extractHexAfter(line, "EXCVADDR:"); ok {
		d.report.ExcVAddr = addr
	}
	if strings.HasPrefix(line, "PC") {
		if addr, ok := extractHexAfter(line, ":"); ok {
			d.report.PC = addr
		}
	}
	if idx := strings.Index(line, "Backtrace:"); idx >= 0 {
		d.parseBacktrace(line[idx+len("Backtrace:"):])
	}
}

func (d *CrashDoctor) parseGuruHeader(line string) {
	if idx := strings.Index(line, "Core"); idx >= 0 {
		fields := strings.Fields(line[idx:])
		if len(fields) >= 2 {
			if c, err := strconv.Atoi(fields[1]); err == nil {
				d.report.Core = c
			}
		}
	}
	if l := strings.IndexByte(line, '('); l >= 0 {
		if r := strings.IndexByte(line[l+1:], ')'); r > 0 {
			exc := line[l+1 : l+1+r]
			d.report.Exception = exc
			low := strings.ToLower(exc)
			if strings.Contains(low, "loadprohibited") || strings.Contains(low, "storeprohibited") {
				d.flags.loadStore = true
			}
			if strings.Contains(low, "wdt") {
				d.flags.wdt = true
			}
		}
	}
}

func (d *CrashDoctor) parseBacktrace(rest string) {
	var bt []uint32
	for tok := range strings.FieldsSeq(rest) {
		pcStr, _, _ := strings.Cut(tok, ":")
		if addr, ok := parseHexAddr(pcStr); ok {
			bt = append(bt, addr)
		}
	}
	if len(bt) > 0 {
		d.report.Backtrace = bt
		d.refreshResolvedSymbols()
	}
}

func (d *CrashDoctor) refreshResolvedSymbols() {
	if len(d.report.Backtrace) == 0 {
		return
	}
	resolved := make([]string, len(d.report.Backtrace))
	for i, pc := range d.report.Backtrace {
		resolved[i] = d.symbols.Resolve(pc)
	}
	d.report.ResolvedSymbols = resolved
}
