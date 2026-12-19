package busstore

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"bus-studio/internal/busdrv"
)

// KnownI2CDevice records one baseline-trusted I2C address on a specific bus.
type KnownI2CDevice struct {
	Bus          int    `json:"bus"`
	Addr         uint8  `json:"addr"`
	KernelDriver string `json:"kernel_driver,omitempty"`
	LearnedAt    string `json:"learned_at,omitempty"`
}

// KnownI2CEnv is the persisted I2C baseline used for NEW ONLY hardware diffing.
type KnownI2CEnv struct {
	Devices   []KnownI2CDevice `json:"devices"`
	UpdatedAt string           `json:"updated_at,omitempty"`
}

// KnownI2CEnvStore atomically persists KnownI2CEnv with 0600 permissions.
type KnownI2CEnvStore struct {
	mu   sync.RWMutex
	path string
	env  KnownI2CEnv
}

// NewKnownI2CEnvStore initializes a KnownI2CEnvStore backed by path (empty = in-memory).
func NewKnownI2CEnvStore(path string) *KnownI2CEnvStore {
	s := &KnownI2CEnvStore{path: path}
	_ = s.Load()
	return s
}

// Load reads KnownI2CEnv from disk. Missing or empty files yield a clean empty baseline.
func (s *KnownI2CEnvStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.env = KnownI2CEnv{}
			return nil
		}
		return fmt.Errorf("busstore: read known_i2c %s: %w", s.path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		s.env = KnownI2CEnv{}
		return nil
	}
	var loaded KnownI2CEnv
	if err := json.Unmarshal(raw, &loaded); err != nil {
		s.env = KnownI2CEnv{}
		return fmt.Errorf("busstore: decode known_i2c %s: %w", s.path, err)
	}
	s.env = loaded
	return nil
}

// Learn merges present I2C scan entries on bus into the baseline and saves atomically (0600).
func (s *KnownI2CEnvStore) Learn(bus int, entries []busdrv.I2CScanEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)

	for _, e := range entries {
		if !e.Present && !e.KernelBound {
			continue
		}
		dev := KnownI2CDevice{
			Bus:          bus,
			Addr:         e.Addr,
			KernelDriver: e.KernelDriver,
			LearnedAt:    now,
		}
		idx := slices.IndexFunc(s.env.Devices, func(d KnownI2CDevice) bool {
			return d.Bus == bus && d.Addr == e.Addr
		})
		if idx >= 0 {
			s.env.Devices[idx] = dev
		} else {
			s.env.Devices = append(s.env.Devices, dev)
		}
	}
	slices.SortFunc(s.env.Devices, func(a, b KnownI2CDevice) int {
		if c := cmp.Compare(a.Bus, b.Bus); c != 0 {
			return c
		}
		return cmp.Compare(a.Addr, b.Addr)
	})
	s.env.UpdatedAt = now
	return s.saveLocked()
}

// IsKnown reports whether (bus, addr) exists in the learned I2C baseline.
func (s *KnownI2CEnvStore) IsKnown(bus int, addr uint8) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.ContainsFunc(s.env.Devices, func(d KnownI2CDevice) bool {
		return d.Bus == bus && d.Addr == addr
	})
}

// DiffNew returns only scan entries on bus that are NOT in the learned baseline (NEW ONLY).
func (s *KnownI2CEnvStore) DiffNew(bus int, entries []busdrv.I2CScanEntry) []busdrv.I2CScanEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var novel []busdrv.I2CScanEntry
	for _, e := range entries {
		if !e.Present && !e.KernelBound {
			continue
		}
		known := slices.ContainsFunc(s.env.Devices, func(d KnownI2CDevice) bool {
			return d.Bus == bus && d.Addr == e.Addr
		})
		if !known {
			novel = append(novel, e)
		}
	}
	return novel
}

// Clear resets the learned I2C baseline in memory and removes the backing file if present.
func (s *KnownI2CEnvStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.env = KnownI2CEnv{}
	if s.path == "" {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("busstore: remove known_i2c %s: %w", s.path, err)
	}
	return nil
}

// Snapshot returns a defensive deep copy of the current KnownI2CEnv baseline.
func (s *KnownI2CEnvStore) Snapshot() KnownI2CEnv {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return KnownI2CEnv{
		Devices:   slices.Clone(s.env.Devices),
		UpdatedAt: s.env.UpdatedAt,
	}
}

func (s *KnownI2CEnvStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.env, "", "  ")
	if err != nil {
		return fmt.Errorf("busstore: encode known_i2c: %w", err)
	}
	return atomicWriteFile(s.path, append(raw, '\n'))
}
