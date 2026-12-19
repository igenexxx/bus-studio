package busengine

import (
	"errors"
	"fmt"
	"strings"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
)

const (
	spiProbeSampleBytes = 4096
	spiDumpChunkBytes   = 65536
)

// ScanI2C probes bus, identifies chips via I2CChipDB + WHO_AM_I, and flags NEW external devices.
func (e *Engine) ScanI2C(bus int) (I2CSnapshot, error) {
	if e.deps.tr == nil {
		return I2CSnapshot{}, errors.New("busengine: nil transport")
	}
	if bus < 0 {
		e.mu.Lock()
		bus = e.i2c.snap.BusNum
		e.mu.Unlock()
	}

	e.hwMu.Lock()
	buses, _ := e.deps.tr.ListI2CBuses()
	rawEntries, err := e.deps.tr.ScanI2C(bus)
	var views []I2CDeviceView
	if err == nil {
		views = e.resolveI2CViewsHW(bus, rawEntries)
	}
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	e.i2c.snap.BusNum = bus
	e.i2c.snap.Buses = buses
	if err != nil {
		e.i2c.snap.ScanError = err.Error()
		return cloneI2CSnapshot(e.i2c.snap), err
	}
	e.i2c.snap.ScanError = ""
	e.i2c.lastRaw = rawEntries
	e.applyI2CViewsLocked(bus, views)
	return cloneI2CSnapshot(e.i2c.snap), nil
}

func (e *Engine) resolveI2CViewsHW(bus int, raw []busdrv.I2CScanEntry) []I2CDeviceView {
	views := make([]I2CDeviceView, 0, len(raw))
	for _, entry := range raw {
		if !entry.Present && !entry.KernelBound {
			continue
		}
		onboardName, onboard := busdsp.IsOnboardCardputerZero(bus, entry.Addr)
		readReg := func(reg uint8) (byte, error) {
			b, err := e.deps.tr.ReadI2CReg(bus, entry.Addr, reg, 1)
			if err != nil || len(b) == 0 {
				return 0, fmt.Errorf("read reg 0x%02x: %w", reg, err)
			}
			return b[0], nil
		}
		hint := entry.KernelDriver
		if hint == "" {
			hint = onboardName
		}
		match := busdsp.ResolveI2CChipWithHint(entry.Addr, readReg, hint)
		views = append(views, I2CDeviceView{
			Addr:         entry.Addr,
			Present:      entry.Present,
			KernelBound:  entry.KernelBound,
			KernelDriver: entry.KernelDriver,
			Onboard:      onboard,
			ChipMatch:    match,
			WhoAmIVal:    match.WhoAmIObserved,
			Verified:     match.Verified,
		})
	}
	return views
}

func (e *Engine) applyI2CViewsLocked(bus int, views []I2CDeviceView) {
	knownCnt, newCnt := 0, 0
	for i := range views {
		v := &views[i]
		isKnown := e.deps.known != nil && e.deps.known.IsKnown(bus, v.Addr)
		v.IsNew = !v.Onboard && !isKnown
		if isKnown || v.Onboard {
			knownCnt++
		}
		if v.IsNew {
			newCnt++
			if !e.i2c.emittedNew[v.Addr] {
				e.i2c.emittedNew[v.Addr] = true
				e.deps.events.Emit(BusEvent{
					Kind:     EventNewI2C,
					Severity: SevInfo,
					Detail:   fmt.Sprintf("New I2C %s @ 0x%02X", v.ChipMatch.Primary.Name, v.Addr),
					I2CAddr:  fmt.Sprintf("0x%02X", v.Addr),
				})
			}
		}
	}
	e.i2c.snap.Entries = views
	e.i2c.snap.KnownCount = knownCnt
	e.i2c.snap.NewCount = newCnt
	e.i2c.snap.SelectedAddr = pickSelectedI2CAddr(e.i2c.snap.SelectedAddr, views)
}

func pickSelectedI2CAddr(cur uint8, views []I2CDeviceView) uint8 {
	for _, v := range views {
		if v.Addr == cur && cur != 0 {
			return cur
		}
	}
	for _, v := range views {
		if v.IsNew {
			return v.Addr
		}
	}
	if len(views) > 0 {
		return views[0].Addr
	}
	return 0
}

// SelectI2CAddr focuses register inspection and diff-watch on a specific 7-bit I2C address.
func (e *Engine) SelectI2CAddr(addr uint8) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.i2c.snap.SelectedAddr == addr {
		return
	}
	e.i2c.snap.SelectedAddr = addr
	e.i2c.diff.Reset()
	e.i2c.snap.RegsValid = false
	clear(e.i2c.snap.DiffHeat[:])
	clear(e.i2c.snap.DiffChanges[:])
	e.i2c.snap.PlotHistory = nil
}

// SetI2CPlotReg selects which register byte (0x00..0xFF) is tracked in PlotHistory.
func (e *Engine) SetI2CPlotReg(reg uint8) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.i2c.snap.PlotReg = reg
	e.i2c.snap.PlotHistory = nil
}

// ReadI2CRegs reads a full 256-byte register bank from (bus, addr) into the snapshot.
func (e *Engine) ReadI2CRegs(bus int, addr uint8) error {
	if e.deps.tr == nil {
		return errors.New("busengine: nil transport")
	}
	e.hwMu.Lock()
	data, err := e.deps.tr.ReadI2CReg(bus, addr, 0x00, 256)
	e.hwMu.Unlock()
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	clear(e.i2c.snap.Regs[:])
	copy(e.i2c.snap.Regs[:], data)
	e.i2c.snap.RegsValid = true
	e.i2c.snap.SelectedAddr = addr
	return nil
}

// StepI2CDiffWatch reads the selected I2C register bank, updates ByteDiffTracker heat,
// and appends the chosen PlotReg value to PlotHistory.
func (e *Engine) StepI2CDiffWatch() error {
	e.mu.Lock()
	bus, addr := e.i2c.snap.BusNum, e.i2c.snap.SelectedAddr
	e.mu.Unlock()
	if addr == 0 {
		return errors.New("busengine: no I2C address selected")
	}
	if err := e.ReadI2CRegs(bus, addr); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.i2c.diff.Ingest(e.i2c.snap.Regs[:])
	e.i2c.snap.DiffHeat = e.i2c.diff.Heat
	e.i2c.snap.DiffChanges = e.i2c.diff.ChangeCount
	e.i2c.snap.PlotHistory = appendBoundedF32(e.i2c.snap.PlotHistory, float32(e.i2c.snap.Regs[e.i2c.snap.PlotReg]), MaxHistoryPoints)
	return nil
}

// LearnKnownI2C persists currently detected I2C devices on the active bus as the known baseline.
func (e *Engine) LearnKnownI2C() error {
	if e.deps.known == nil {
		return errors.New("busengine: known I2C store not configured")
	}
	e.mu.Lock()
	bus := e.i2c.snap.BusNum
	raw := append([]busdrv.I2CScanEntry(nil), e.i2c.lastRaw...)
	e.mu.Unlock()

	if err := e.deps.known.Learn(bus, raw); err != nil {
		return err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.recomputeI2CKnownLocked(bus)
	return nil
}

// ClearKnownI2C resets the learned I2C baseline and marks external devices as NEW again.
func (e *Engine) ClearKnownI2C() error {
	if e.deps.known == nil {
		return errors.New("busengine: known I2C store not configured")
	}
	if err := e.deps.known.Clear(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	clear(e.i2c.emittedNew)
	e.recomputeI2CKnownLocked(e.i2c.snap.BusNum)
	return nil
}

func (e *Engine) recomputeI2CKnownLocked(bus int) {
	knownCnt, newCnt := 0, 0
	for i := range e.i2c.snap.Entries {
		v := &e.i2c.snap.Entries[i]
		isKnown := e.deps.known != nil && e.deps.known.IsKnown(bus, v.Addr)
		v.IsNew = !v.Onboard && !isKnown
		if isKnown || v.Onboard {
			knownCnt++
		}
		if v.IsNew {
			newCnt++
		}
	}
	e.i2c.snap.KnownCount = knownCnt
	e.i2c.snap.NewCount = newCnt
}

// ProbeSPI performs a strictly read-only JEDEC 0x9F + Status 0x05 + 4 KiB header & ML scan.
func (e *Engine) ProbeSPI(dev string, speedHz int) (SPISnapshot, error) {
	if e.deps.tr == nil {
		return SPISnapshot{}, errors.New("busengine: nil transport")
	}
	dev, speedHz = e.resolveSPIParams(dev, speedHz)

	e.hwMu.Lock()
	jedec, err := e.deps.tr.ReadSPIJedec(dev, speedHz)
	var sample []byte
	if err == nil {
		sample, _ = e.deps.tr.ReadSPIFlash(dev, speedHz, 0, spiProbeSampleBytes)
	}
	e.hwMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	e.spi.snap.Dev = dev
	e.spi.snap.SpeedHz = speedHz
	if err != nil {
		e.spi.snap.LastErr = err.Error()
		return cloneSPISnapshot(e.spi.snap), err
	}

	decoded := busdsp.DecodeJEDEC(jedec.ManufacturerID, jedec.MemoryType, jedec.CapacityCode)
	status := busdsp.DecodeSPIStatus(jedec.StatusReg)
	ent := busdsp.ShannonEntropy(sample)
	fw := busdsp.InspectFirmwareHeader(sample)
	mlRes := e.inferStreamLocked(sample, 0)

	e.spi.snap.Jedec = jedec
	e.spi.snap.Decoded = decoded
	e.spi.snap.Status = status
	e.spi.snap.SampleBytes = sample
	e.spi.snap.Entropy = ent
	e.spi.snap.Firmware = fw
	e.spi.snap.StreamML = mlRes
	e.spi.snap.LastErr = ""
	if decoded.Valid {
		e.deps.events.Emit(BusEvent{
			Kind:     EventSPIIdentified,
			Severity: SevInfo,
			Detail:   fmt.Sprintf("SPI %s %s (%s)", decoded.Manufacturer, decoded.PartHint, decoded.CapacityLabel),
			Value:    ent,
		})
	}
	return cloneSPISnapshot(e.spi.snap), nil
}

// DumpSPIFlash performs a bounded read-only flash read (<= 16 MiB) and writes it to dumps/.
func (e *Engine) DumpSPIFlash(dev string, speedHz int, length int, filename string) (string, error) {
	if e.deps.tr == nil || e.deps.store == nil {
		return "", errors.New("busengine: transport and store are required")
	}
	if length <= 0 || length > busdrv.MaxSPIFlashReadBytes {
		return "", fmt.Errorf("%w: requested %d bytes", busdrv.ErrSPITransferTooLarge, length)
	}
	dev, speedHz = e.resolveSPIParams(dev, speedHz)
	if !strings.HasSuffix(filename, busstore.DumpExt) {
		filename += busstore.DumpExt
	}

	buf := make([]byte, 0, length)
	e.hwMu.Lock()
	for offset := 0; offset < length; offset += spiDumpChunkBytes {
		chunkLen := min(spiDumpChunkBytes, length-offset)
		part, err := e.deps.tr.ReadSPIFlash(dev, speedHz, uint32(offset), chunkLen)
		if err != nil {
			e.hwMu.Unlock()
			return "", err
		}
		buf = append(buf, part...)
	}
	e.hwMu.Unlock()

	dst, err := e.deps.store.SaveBinary(busstore.CategoryDumps, filename, buf)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	e.spi.snap.LastDumpFile = dst
	e.mu.Unlock()
	return dst, nil
}

func (e *Engine) resolveSPIParams(dev string, speedHz int) (string, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.TrimSpace(dev) == "" {
		dev = e.life.settings.DefaultSPIDev
	}
	if speedHz <= 0 {
		speedHz = e.life.settings.DefaultSPISpeedHz
	}
	return dev, speedHz
}

func (e *Engine) inferStreamLocked(data []byte, framingErrs int) busml.StreamResult {
	busdsp.ExtractStreamFeatures(data, framingErrs, &e.ws.strFeat)
	if e.deps.suite != nil && e.deps.suite.StreamNet != nil {
		return busml.InferStream(e.deps.suite.StreamNet, &e.ws.strWS, &e.ws.strFeat)
	}
	return fallbackStreamInfer(data, framingErrs)
}
