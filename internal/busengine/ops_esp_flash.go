package busengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/esp32"
)

// EnrollESPGoldenPower saves the current ESP32 power embedding and mean/peak metrics as a golden baseline.
func (e *Engine) EnrollESPGoldenPower(name string) (busstore.ESPPowerProfile, error) {
	if e.esp.golden == nil {
		return busstore.ESPPowerProfile{}, errors.New("busengine: ESP power profile store not configured")
	}
	e.mu.Lock()
	if !e.esp.snap.PowerML.Valid && len(e.power.snap.CurrHist) > 0 {
		e.observeESPPowerLocked(time.Now().UTC())
	}
	pwrML := e.esp.snap.PowerML
	curr := slices.Clone(trailingFloat32(e.power.snap.CurrHist, busml.ESPPowerSeqLen))
	volt := slices.Clone(trailingFloat32(e.power.snap.VoltHist, busml.ESPPowerSeqLen))
	family := e.esp.snap.Chip.Family
	e.mu.Unlock()

	if !pwrML.Valid {
		return busstore.ESPPowerProfile{}, errors.New("busengine: collect power telemetry before enrolling golden profile")
	}
	meanMA, peakMA, minMV := summarizePowerWindow(curr, volt)
	enrolled, err := e.esp.golden.Enroll(busstore.ESPPowerProfile{
		Name:       name,
		ChipFamily: family,
		MeanMA:     meanMA,
		PeakMA:     peakMA,
		MinMV:      minMV,
		Embedding:  pwrML.Embedding,
	})
	if err != nil {
		return busstore.ESPPowerProfile{}, err
	}

	e.mu.Lock()
	e.esp.snap.GoldenProfiles = e.esp.golden.List()
	mName, mSim, mDelta := e.esp.golden.Match(pwrML.Embedding, meanMA)
	e.esp.snap.GoldenMatchName = mName
	e.esp.snap.GoldenMatchSim = mSim
	e.esp.snap.GoldenDeltaPct = mDelta
	e.mu.Unlock()
	return enrolled, nil
}

// ClearESPGoldenPower removes all enrolled Golden Power Profiles from disk and memory.
func (e *Engine) ClearESPGoldenPower() error {
	if e.esp.golden == nil {
		return errors.New("busengine: ESP power profile store not configured")
	}
	if err := e.esp.golden.Clear(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.esp.snap.GoldenProfiles = nil
	e.esp.snap.GoldenMatchName = ""
	e.esp.snap.GoldenMatchSim = 0
	e.esp.snap.GoldenDeltaPct = 0
	return nil
}

// BackupESPFlash performs a bounded read-only flash readback saved into sandboxed esp_backups/.
func (e *Engine) BackupESPFlash(port string, offset, length uint32, filename string) (string, string, error) {
	if e.deps.tr == nil || e.deps.store == nil {
		return "", "", errors.New("busengine: transport and store are required")
	}
	if length == 0 || length > esp32.MaxFlashTransferBytes || uint64(offset)+uint64(length) > esp32.MaxFlashTransferBytes {
		return "", "", fmt.Errorf("%w: offset=0x%x len=%d", esp32.ErrTransferTooLarge, offset, length)
	}
	if strings.TrimSpace(filename) == "" {
		filename = fmt.Sprintf("esp_backup_0x%x_%s.bin", offset, time.Now().UTC().Format("20060102_150405"))
	} else if !strings.HasSuffix(filename, busstore.DumpExt) {
		filename += busstore.DumpExt
	}
	if _, err := e.deps.store.ResolveESPPath(busstore.CategoryESPBackups, filename); err != nil {
		return "", "", err
	}

	choice := e.resolveESPPort(port)
	var backup esp32.BackupResult
	err := e.withESPBootloaderHW(choice, esp32.ResetAuto, func() error {
		if sErr := esp32.Sync(e.deps.tr, 600*time.Millisecond); sErr != nil {
			return sErr
		}
		var bErr error
		backup, bErr = esp32.BackupFlash(e.deps.tr, offset, length, nil)
		return bErr
	})
	if err != nil {
		e.setESPLastErr(err)
		return "", "", err
	}
	dst, err := e.deps.store.SaveESPFile(busstore.CategoryESPBackups, filename, backup.Data)
	if err != nil {
		e.setESPLastErr(err)
		return "", "", err
	}
	e.mu.Lock()
	e.esp.snap.LastBackupFile = dst
	e.esp.snap.LastBackupSHA = backup.SHA256Hex
	e.esp.snap.LastErr = ""
	e.mu.Unlock()
	return dst, backup.SHA256Hex, nil
}

// WriteESPFlash loads a sandboxed .bin from firmware/ (or esp_backups/), enforces confirmHW && confirmFlash,
// and flashes it via ROM bootloader (zero eFuse writes). Returns verified MD5 hex.
func (e *Engine) WriteESPFlash(
	port string,
	filename string,
	offset uint32,
	verifyMD5, allowRaw, confirmHW, confirmFlash bool,
) (string, error) {
	if !confirmHW || !confirmFlash {
		return "", esp32.ErrSafetyGate
	}
	if e.deps.tr == nil || e.deps.store == nil {
		return "", errors.New("busengine: transport and store are required")
	}
	raw, err := e.deps.store.LoadESPFile(busstore.CategoryFirmware, filename)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		raw, err = e.deps.store.LoadESPFile(busstore.CategoryESPBackups, filename)
	}
	if err != nil {
		return "", err
	}

	choice := e.resolveESPPort(port)
	var flashRes esp32.FlashResult
	err = e.withESPBootloaderHW(choice, esp32.ResetAuto, func() error {
		if sErr := esp32.Sync(e.deps.tr, 600*time.Millisecond); sErr != nil {
			return sErr
		}
		var fErr error
		flashRes, fErr = esp32.FlashBinary(e.deps.tr, esp32.FlashOptions{
			Offset:       offset,
			Data:         raw,
			VerifyMD5:    verifyMD5,
			AllowRaw:     allowRaw,
			ConfirmHW:    confirmHW,
			ConfirmFlash: confirmFlash,
			RebootAfter:  true,
		}, nil)
		return fErr
	})
	if err != nil {
		e.setESPLastErr(err)
		return "", err
	}
	e.mu.Lock()
	e.esp.snap.LastFlashFile = filepath.Base(filename)
	e.esp.snap.LastErr = ""
	e.mu.Unlock()
	return flashRes.MD5Hex, nil
}
