package busstore

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// CategoryESPBackups stores sandboxed ESP32 flash backups under ~/bus-studio/esp_backups/.
	CategoryESPBackups Category = "esp_backups"
	// CategoryFirmware stores user-staged firmware .bin images under ~/bus-studio/firmware/.
	CategoryFirmware Category = "firmware"
	// CategorySymbols stores linker .map symbol tables under ~/bus-studio/symbols/.
	CategorySymbols Category = "symbols"
)

// ErrInvalidPowerProfile is returned when enrolling an ESPPowerProfile with empty name or zero embedding.
var ErrInvalidPowerProfile = errors.New("busstore: invalid ESP power profile")

// ESPPowerProfile persists a baseline ESP32/ESP32-S3 current/voltage fingerprint for regression checks.
type ESPPowerProfile struct {
	Name       string                `json:"name"`
	ChipFamily string                `json:"chip_family,omitempty"`
	MeanMA     float32               `json:"mean_ma"`
	PeakMA     float32               `json:"peak_ma"`
	MinMV      float32               `json:"min_mv"`
	Embedding  [EmbeddingDim]float32 `json:"embedding"`
	CreatedAt  string                `json:"created_at,omitempty"`
}

// ESPPowerProfileStore persists ESPPowerProfiles atomically with 0600 permissions.
type ESPPowerProfileStore struct {
	mu       sync.RWMutex
	path     string
	profiles []ESPPowerProfile
}

// NewESPPowerProfileStore constructs an ESPPowerProfileStore backed by path (empty = in-memory).
func NewESPPowerProfileStore(path string) *ESPPowerProfileStore {
	s := &ESPPowerProfileStore{path: path}
	_ = s.Load()
	return s
}

// Load reads saved ESPPowerProfiles from disk.
func (s *ESPPowerProfileStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.profiles = nil
			return nil
		}
		return fmt.Errorf("busstore: read esp power profiles %s: %w", s.path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		s.profiles = nil
		return nil
	}
	var loaded []ESPPowerProfile
	if err := json.Unmarshal(raw, &loaded); err != nil {
		s.profiles = nil
		return fmt.Errorf("busstore: decode esp power profiles %s: %w", s.path, err)
	}
	s.profiles = loaded
	return nil
}

// Enroll L2-normalizes p.Embedding, upserts by case-insensitive Name, and saves atomically (0600).
func (s *ESPPowerProfileStore) Enroll(p ESPPowerProfile) (ESPPowerProfile, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return ESPPowerProfile{}, fmt.Errorf("%w: name is required", ErrInvalidPowerProfile)
	}
	normed, ok := l2Normalize16(p.Embedding)
	if !ok {
		return ESPPowerProfile{}, fmt.Errorf("%w: zero-norm embedding", ErrInvalidPowerProfile)
	}
	p.Embedding = normed
	if p.CreatedAt == "" {
		p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := slices.IndexFunc(s.profiles, func(cur ESPPowerProfile) bool {
		return strings.EqualFold(cur.Name, p.Name)
	}); idx >= 0 {
		s.profiles[idx] = p
	} else {
		s.profiles = append(s.profiles, p)
	}
	slices.SortFunc(s.profiles, func(a, b ESPPowerProfile) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	if err := s.saveLocked(); err != nil {
		return ESPPowerProfile{}, err
	}
	return p, nil
}

// Match returns the highest cosine-similarity profile name, similarity score, and meanMA delta percentage.
func (s *ESPPowerProfileStore) Match(emb [EmbeddingDim]float32, meanMA float32) (bestName string, similarity float32, deltaPct float32) {
	q, ok := l2Normalize16(emb)
	if !ok {
		return "", 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.profiles) == 0 {
		return "", 0, 0
	}
	bestIdx := 0
	bestSim := float32(-2.0)
	for i, p := range s.profiles {
		if sim := dot16(q, p.Embedding); sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}
	best := s.profiles[bestIdx]
	if best.MeanMA > 0 {
		deltaPct = ((meanMA - best.MeanMA) / best.MeanMA) * 100.0
	}
	return best.Name, bestSim, deltaPct
}

// List returns a defensive copy of all enrolled ESPPowerProfiles.
func (s *ESPPowerProfileStore) List() []ESPPowerProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.profiles)
}

// Clear removes all enrolled ESPPowerProfiles and deletes the backing file if present.
func (s *ESPPowerProfileStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profiles = nil
	if s.path == "" {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("busstore: remove esp power profiles %s: %w", s.path, err)
	}
	return nil
}

func (s *ESPPowerProfileStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.profiles, "", "  ")
	if err != nil {
		return fmt.Errorf("busstore: encode esp power profiles: %w", err)
	}
	return atomicWriteFile(s.path, append(raw, '\n'))
}

// ESPBackupsDir returns <baseDir>/esp_backups.
func (s *Store) ESPBackupsDir() string { return filepath.Join(s.baseDir, string(CategoryESPBackups)) }

// FirmwareDir returns <baseDir>/firmware.
func (s *Store) FirmwareDir() string { return filepath.Join(s.baseDir, string(CategoryFirmware)) }

// SymbolsDir returns <baseDir>/symbols.
func (s *Store) SymbolsDir() string { return filepath.Join(s.baseDir, string(CategorySymbols)) }

// EnsureESPDirs creates esp_backups/, firmware/, and symbols/ with 0700 permissions.
func (s *Store) EnsureESPDirs() error {
	for _, dir := range []string{s.ESPBackupsDir(), s.FirmwareDir(), s.SymbolsDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("busstore: mkdir %s: %w", dir, err)
		}
	}
	return nil
}

// ResolveESPPath validates cat (esp_backups, firmware, symbols) and name against traversal.
func (s *Store) ResolveESPPath(cat Category, name string) (string, error) {
	dir, err := s.espCategoryDir(cat)
	if err != nil {
		return "", err
	}
	clean, err := SanitizeFilename(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, clean), nil
}

// SaveESPFile atomically writes payload data into esp_backups/, firmware/, or symbols/ (0600).
func (s *Store) SaveESPFile(cat Category, name string, data []byte) (string, error) {
	dst, err := s.ResolveESPPath(cat, name)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := atomicWriteFile(dst, data); err != nil {
		return "", err
	}
	return dst, nil
}

// LoadESPFile reads one sandboxed file from esp_backups/, firmware/, or symbols/.
func (s *Store) LoadESPFile(cat Category, name string) ([]byte, error) {
	src, err := s.ResolveESPPath(cat, name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("busstore: read %s/%s: %w", cat, filepath.Base(src), err)
	}
	return raw, nil
}

// ListESPFiles lists files inside esp_backups/, firmware/, or symbols/ sorted newest-first.
func (s *Store) ListESPFiles(cat Category) ([]FileEntry, error) {
	dir, err := s.espCategoryDir(cat)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("busstore: list %s: %w", cat, err)
	}
	out := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, FileEntry{
			Name:      e.Name(),
			Category:  cat,
			Path:      filepath.Join(dir, e.Name()),
			SizeBytes: info.Size(),
			ModTime:   info.ModTime().UTC(),
		})
	}
	slices.SortFunc(out, func(a, b FileEntry) int {
		if c := b.ModTime.Compare(a.ModTime); c != 0 {
			return c
		}
		return cmp.Compare(b.Name, a.Name)
	})
	return out, nil
}

// DeleteESPFile removes one sandboxed file from esp_backups/, firmware/, or symbols/.
func (s *Store) DeleteESPFile(cat Category, name string) error {
	target, err := s.ResolveESPPath(cat, name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.Remove(target)
}

func (s *Store) espCategoryDir(cat Category) (string, error) {
	switch cat {
	case CategoryESPBackups:
		return s.ESPBackupsDir(), nil
	case CategoryFirmware:
		return s.FirmwareDir(), nil
	case CategorySymbols:
		return s.SymbolsDir(), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidCategory, cat)
	}
}
