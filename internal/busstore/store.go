package busstore

import (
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

	"bus-studio/internal/busdrv"
)

const (
	// MaxBlackBoxFiles caps automatic bb_*.busjson brownout/glitch captures on flash storage.
	MaxBlackBoxFiles = 20
	BlackBoxPrefix   = "bb_"
	CaptureExt       = ".busjson"
	DumpExt          = ".bin"
	LogExt           = ".log"
	VCDExt           = ".vcd"
	CSVExt           = ".csv"
)

var (
	// ErrInvalidName is returned when a filename fails strict path-sandbox validation.
	ErrInvalidName = errors.New("busstore: invalid filename")
	// ErrInvalidCategory is returned when an unknown store subdirectory category is requested.
	ErrInvalidCategory = errors.New("busstore: invalid store category")
)

// Category identifies one of the 3 sandboxed subdirectories under ~/bus-studio/.
type Category string

const (
	CategoryCaptures Category = "captures"
	CategoryDumps    Category = "dumps"
	CategoryLogs     Category = "logs"
)

// FileEntry describes one file stored inside a sandboxed category directory.
type FileEntry struct {
	Name      string    `json:"name"`
	Category  Category  `json:"category"`
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	ModTime   time.Time `json:"mod_time"`
}

// CaptureRecord persists one bus-studio capture snapshot as .busjson.
type CaptureRecord struct {
	Name         string                 `json:"name"`
	Kind         string                 `json:"kind,omitempty"`
	Scene        string                 `json:"scene,omitempty"`
	CreatedAt    string                 `json:"created_at"`
	Summary      string                 `json:"summary,omitempty"`
	Notes        string                 `json:"notes,omitempty"`
	I2CEntries   []busdrv.I2CScanEntry  `json:"i2c_entries,omitempty"`
	Edges        []busdrv.LogicEdge     `json:"edges,omitempty"`
	PowerSamples []busdrv.PowerSample   `json:"power_samples,omitempty"`
	UARTText     string                 `json:"uart_text,omitempty"`
	Metadata     map[string]string      `json:"metadata,omitempty"`
}

// Store manages path-sandboxed atomic persistence under ~/bus-studio/{captures,dumps,logs}/.
type Store struct {
	mu      sync.Mutex
	baseDir string
}

// NewStore creates a sandboxed Store rooted at baseDir.
func NewStore(baseDir string) *Store {
	return &Store{baseDir: baseDir}
}

// BaseDir returns the root directory of the store.
func (s *Store) BaseDir() string { return s.baseDir }

// CapturesDir returns <baseDir>/captures.
func (s *Store) CapturesDir() string { return filepath.Join(s.baseDir, string(CategoryCaptures)) }

// DumpsDir returns <baseDir>/dumps.
func (s *Store) DumpsDir() string { return filepath.Join(s.baseDir, string(CategoryDumps)) }

// LogsDir returns <baseDir>/logs.
func (s *Store) LogsDir() string { return filepath.Join(s.baseDir, string(CategoryLogs)) }

// EnsureDirs creates captures/, dumps/, and logs/ with strict 0700 permissions.
func (s *Store) EnsureDirs() error {
	for _, dir := range []string{s.CapturesDir(), s.DumpsDir(), s.LogsDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("busstore: mkdir %s: %w", dir, err)
		}
	}
	return nil
}

// SaveCapture atomically persists rec as <sanitized>.busjson inside captures/ (0600)
// and auto-prunes bb_*.busjson files to at most MaxBlackBoxFiles (20).
func (s *Store) SaveCapture(rec CaptureRecord) (CaptureRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	clean, err := SanitizeFilename(rec.Name)
	if err != nil {
		return CaptureRecord{}, err
	}
	if !strings.HasSuffix(clean, CaptureExt) {
		clean += CaptureExt
	}
	rec.Name = clean
	if rec.CreatedAt == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return CaptureRecord{}, fmt.Errorf("busstore: encode capture: %w", err)
	}
	dst := filepath.Join(s.CapturesDir(), clean)
	if err := atomicWriteFile(dst, append(raw, '\n')); err != nil {
		return CaptureRecord{}, err
	}
	if strings.HasPrefix(clean, BlackBoxPrefix) {
		_, _ = s.pruneBlackBoxLocked(MaxBlackBoxFiles)
	}
	return rec, nil
}

// LoadCapture reads one sandboxed .busjson capture from captures/.
func (s *Store) LoadCapture(name string) (CaptureRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	clean, err := SanitizeFilename(name)
	if err != nil {
		return CaptureRecord{}, err
	}
	if !strings.HasSuffix(clean, CaptureExt) {
		clean += CaptureExt
	}
	raw, err := os.ReadFile(filepath.Join(s.CapturesDir(), clean))
	if err != nil {
		return CaptureRecord{}, fmt.Errorf("busstore: read capture %s: %w", clean, err)
	}
	var rec CaptureRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return CaptureRecord{}, fmt.Errorf("busstore: decode capture %s: %w", clean, err)
	}
	rec.Name = clean
	return rec, nil
}

// SaveBinary atomically writes binary/text payload data into the sandboxed category directory (0600).
func (s *Store) SaveBinary(cat Category, name string, data []byte) (string, error) {
	dir, err := s.categoryDir(cat)
	if err != nil {
		return "", err
	}
	clean, err := SanitizeFilename(name)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dst := filepath.Join(dir, clean)
	if err := atomicWriteFile(dst, data); err != nil {
		return "", err
	}
	return dst, nil
}

// LoadBinary reads one sandboxed file from the specified category directory.
func (s *Store) LoadBinary(cat Category, name string) ([]byte, error) {
	dir, err := s.categoryDir(cat)
	if err != nil {
		return nil, err
	}
	clean, err := SanitizeFilename(name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(dir, clean))
	if err != nil {
		return nil, fmt.Errorf("busstore: read %s/%s: %w", cat, clean, err)
	}
	return raw, nil
}

// List returns files inside cat sorted newest-first (tie-broken by name).
func (s *Store) List(cat Category) ([]FileEntry, error) {
	dir, err := s.categoryDir(cat)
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

// Delete removes one sandboxed file from cat, rejecting any path traversal attempts.
func (s *Store) Delete(cat Category, name string) error {
	dir, err := s.categoryDir(cat)
	if err != nil {
		return err
	}
	clean, err := SanitizeFilename(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.Remove(filepath.Join(dir, clean))
}

// PruneBlackBox removes oldest bb_*.busjson files exceeding maxKeep and returns the deleted count.
func (s *Store) PruneBlackBox(maxKeep int) (int, error) {
	if maxKeep <= 0 {
		maxKeep = MaxBlackBoxFiles
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pruneBlackBoxLocked(maxKeep)
}

func (s *Store) pruneBlackBoxLocked(maxKeep int) (int, error) {
	dir := s.CapturesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	type bbFile struct {
		name    string
		modTime time.Time
	}
	var bb []bbFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), BlackBoxPrefix) || !strings.HasSuffix(e.Name(), CaptureExt) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		bb = append(bb, bbFile{name: e.Name(), modTime: info.ModTime()})
	}
	if len(bb) <= maxKeep {
		return 0, nil
	}
	slices.SortFunc(bb, func(a, b bbFile) int {
		if c := b.modTime.Compare(a.modTime); c != 0 {
			return c
		}
		return cmp.Compare(b.name, a.name)
	})
	deleted := 0
	for _, old := range bb[maxKeep:] {
		if err := os.Remove(filepath.Join(dir, old.name)); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

func (s *Store) categoryDir(cat Category) (string, error) {
	switch cat {
	case CategoryCaptures:
		return s.CapturesDir(), nil
	case CategoryDumps:
		return s.DumpsDir(), nil
	case CategoryLogs:
		return s.LogsDir(), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidCategory, cat)
	}
}
