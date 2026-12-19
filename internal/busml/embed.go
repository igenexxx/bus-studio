package busml

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

//go:embed all:models
var embeddedModels embed.FS

const (
	// Canonical .czml v1 domain IDs for all 6 bus-studio neural models.
	DomainBusSignalNet uint16 = 23
	DomainBusStreamNet uint16 = 24
	DomainBusPowerAE   uint16 = 25
	DomainESPCrashNet  uint16 = 26
	DomainESPPowerNet  uint16 = 27
	DomainESPAuditNet  uint16 = 28
)

var (
	domainNames = map[uint16]string{
		DomainBusSignalNet: "BusSignalNet-1D",
		DomainBusStreamNet: "BusStreamNet-1D",
		DomainBusPowerAE:   "BusPowerAE",
		DomainESPCrashNet:  "ESPBootCrashNet-1D",
		DomainESPPowerNet:  "ESPPowerProfileNet-1D",
		DomainESPAuditNet:  "ESPFirmwareAuditNet-1D",
	}
	domainValidators = map[uint16]func(*CZMLModel) error{
		DomainBusSignalNet: ValidateBusSignalNet,
		DomainBusStreamNet: ValidateBusStreamNet,
		DomainBusPowerAE:   ValidateBusPowerAE,
		DomainESPCrashNet:  ValidateESPCrashNet,
		DomainESPPowerNet:  ValidateESPPowerNet,
		DomainESPAuditNet:  ValidateESPAuditNet,
	}
)

// Suite holds all 6 bus-studio INT8 .czml neural models (Domains 23–28).
type Suite struct {
	SignalNet   *CZMLModel
	StreamNet   *CZMLModel
	PowerAE     *CZMLModel
	ESPCrashNet *CZMLModel
	ESPPowerNet *CZMLModel
	ESPAuditNet *CZMLModel
}

// LoadDefaultSuite loads available bus-studio neural models from overrideDir or embedded storage.
// Missing optional models remain nil without error; present but corrupt models return an error.
func LoadDefaultSuite(overrideDir string) (*Suite, error) {
	return LoadSuiteFromFS(embeddedModels, overrideDir)
}

// LoadSuite is a convenience alias matching sibling studio packages.
func LoadSuite(overrideDir string) (*Suite, error) {
	return LoadSuiteFromFS(embeddedModels, overrideDir)
}

// LoadSuiteFromFS loads models from overrideDir first (SHA-256 verified hot-swap),
// falling back to models/<filename> inside fsys.
func LoadSuiteFromFS(fsys fs.FS, overrideDir string) (*Suite, error) {
	s := &Suite{}
	specs := [6]struct {
		file string
		dom  uint16
		dst  **CZMLModel
	}{
		{"bus_signal_v1.czml", DomainBusSignalNet, &s.SignalNet},
		{"bus_stream_v1.czml", DomainBusStreamNet, &s.StreamNet},
		{"bus_power_ae_v1.czml", DomainBusPowerAE, &s.PowerAE},
		{"esp_crash_v1.czml", DomainESPCrashNet, &s.ESPCrashNet},
		{"esp_power_v1.czml", DomainESPPowerNet, &s.ESPPowerNet},
		{"esp_audit_v1.czml", DomainESPAuditNet, &s.ESPAuditNet},
	}
	for _, spec := range specs {
		m, err := loadModelFile(fsys, overrideDir, spec.dom, spec.file)
		if err != nil {
			return nil, err
		}
		*spec.dst = m
	}
	return s, nil
}

// Infos returns ModelInfo summaries for every loaded model in the suite (up to 6).
func (s *Suite) Infos() []ModelInfo {
	if s == nil {
		return nil
	}
	out := make([]ModelInfo, 0, 6)
	for _, m := range []*CZMLModel{
		s.SignalNet, s.StreamNet, s.PowerAE,
		s.ESPCrashNet, s.ESPPowerNet, s.ESPAuditNet,
	} {
		if m != nil {
			out = append(out, m.Info())
		}
	}
	return out
}

// Info returns metadata summary for UI, --probe, and MCP status endpoints.
func (m *CZMLModel) Info() ModelInfo {
	if m == nil {
		return ModelInfo{}
	}
	name, ok := domainNames[m.Domain]
	if !ok {
		name = fmt.Sprintf("CZML-%d", m.Domain)
	}
	return ModelInfo{
		Name:     name,
		Domain:   m.Domain,
		Version:  m.Version,
		SHA256:   m.SHA256Hex,
		Source:   m.Source,
		Classes:  slices.Clone(m.Labels),
		ByteSize: m.ByteSize,
	}
}

func loadModelFile(fsys fs.FS, overrideDir string, domain uint16, name string) (*CZMLModel, error) {
	if overrideDir != "" {
		p := filepath.Join(overrideDir, name)
		if m, ok, err := tryReadModel("override:"+p, p, domain, os.ReadFile); err != nil || ok {
			return m, err
		}
	}
	if fsys == nil {
		return nil, nil
	}
	m, _, err := tryReadModel("embedded", "models/"+name, domain, func(p string) ([]byte, error) {
		return fs.ReadFile(fsys, p)
	})
	return m, err
}

func tryReadModel(
	src, path string,
	domain uint16,
	read func(string) ([]byte, error),
) (*CZMLModel, bool, error) {
	raw, err := read(path)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", src, err)
	}
	m, err := LoadCZMLBytes(raw, domain)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", src, err)
	}
	m.Source = src
	return m, true, nil
}

type layerSpec struct {
	op         uint8
	ic, oc     uint16
	k, s, d, p uint8
	checkConv  bool
}

func validateLayerSpecs(m *CZMLModel, name string, wantLabels int, want []layerSpec) error {
	if m == nil || len(m.Layers) != len(want) || len(m.Labels) != wantLabels {
		return fmt.Errorf("%w: expected %d %s layers and %d labels", ErrInvalidCZML, len(want), name, wantLabels)
	}
	for i, w := range want {
		ly := m.Layers[i]
		if ly.OpType != w.op || ly.InChannels != w.ic || ly.OutChannels != w.oc {
			return fmt.Errorf("%w: unexpected %s layer %d dims", ErrInvalidCZML, name, i)
		}
		if w.checkConv && (ly.KernelSize != w.k || ly.Stride != w.s || ly.Dilation != w.d || ly.Pad != w.p) {
			return fmt.Errorf("%w: unexpected %s layer %d conv params", ErrInvalidCZML, name, i)
		}
	}
	return nil
}
