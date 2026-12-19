package busstore

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// EmbeddingDim is the fixed 16D SupCon vector dimensionality for custom wire signatures.
const EmbeddingDim = 16

// ErrInvalidFingerprint is returned when enrolling a fingerprint with empty name or zero embedding.
var ErrInvalidFingerprint = errors.New("busstore: invalid signal fingerprint")

// SignalFingerprint stores a user-enrolled 16D SupCon digital wire signature.
type SignalFingerprint struct {
	Name      string                `json:"name"`
	Label     string                `json:"label,omitempty"`
	Embedding [EmbeddingDim]float32 `json:"embedding"`
	FreqHz    float32               `json:"freq_hz,omitempty"`
	DutyPct   float32               `json:"duty_pct,omitempty"`
	Notes     string                `json:"notes,omitempty"`
	CreatedAt string                `json:"created_at,omitempty"`
}

// FingerprintMatch is the best cosine match returned by FingerprintStore.Match.
type FingerprintMatch struct {
	Fingerprint SignalFingerprint `json:"fingerprint"`
	Similarity  float32           `json:"similarity"`
	Matched     bool              `json:"matched"`
}

// FingerprintStore persists custom 16D SupCon digital wire signatures atomically at 0600.
type FingerprintStore struct {
	mu       sync.RWMutex
	path     string
	profiles []SignalFingerprint
}

// NewFingerprintStore initializes a FingerprintStore backed by path (empty = in-memory).
func NewFingerprintStore(path string) *FingerprintStore {
	s := &FingerprintStore{path: path}
	_ = s.Load()
	return s
}

// Load reads enrolled SignalFingerprints from disk.
func (s *FingerprintStore) Load() error {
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
		return fmt.Errorf("busstore: read fingerprints %s: %w", s.path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		s.profiles = nil
		return nil
	}
	var loaded []SignalFingerprint
	if err := json.Unmarshal(raw, &loaded); err != nil {
		s.profiles = nil
		return fmt.Errorf("busstore: decode fingerprints %s: %w", s.path, err)
	}
	s.profiles = loaded
	return nil
}

// Enroll L2-normalizes fp.Embedding, upserts fp by case-insensitive Name, and persists atomically (0600).
func (s *FingerprintStore) Enroll(fp SignalFingerprint) (SignalFingerprint, error) {
	fp.Name = strings.TrimSpace(fp.Name)
	if fp.Name == "" {
		return SignalFingerprint{}, fmt.Errorf("%w: name is required", ErrInvalidFingerprint)
	}
	normed, ok := l2Normalize16(fp.Embedding)
	if !ok {
		return SignalFingerprint{}, fmt.Errorf("%w: zero-norm embedding", ErrInvalidFingerprint)
	}
	fp.Embedding = normed
	if fp.CreatedAt == "" {
		fp.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := slices.IndexFunc(s.profiles, func(p SignalFingerprint) bool {
		return strings.EqualFold(p.Name, fp.Name)
	}); idx >= 0 {
		s.profiles[idx] = fp
	} else {
		s.profiles = append(s.profiles, fp)
	}
	slices.SortFunc(s.profiles, func(a, b SignalFingerprint) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	if err := s.saveLocked(); err != nil {
		return SignalFingerprint{}, err
	}
	return fp, nil
}

// Delete removes one fingerprint by case-insensitive name and saves atomically.
func (s *FingerprintStore) Delete(name string) error {
	target := strings.TrimSpace(name)
	if target == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidFingerprint)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.IndexFunc(s.profiles, func(p SignalFingerprint) bool {
		return strings.EqualFold(p.Name, target)
	})
	if idx < 0 {
		return os.ErrNotExist
	}
	s.profiles = slices.Delete(s.profiles, idx, idx+1)
	return s.saveLocked()
}

// List returns a defensive copy of all enrolled SignalFingerprints.
func (s *FingerprintStore) List() []SignalFingerprint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.profiles)
}

// Match finds the highest cosine-similarity enrolled signature against query emb.
func (s *FingerprintStore) Match(emb [EmbeddingDim]float32, minSim float32) (FingerprintMatch, bool) {
	q, ok := l2Normalize16(emb)
	if !ok {
		return FingerprintMatch{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.profiles) == 0 {
		return FingerprintMatch{}, false
	}
	bestIdx := 0
	bestSim := float32(-2.0)
	for i, p := range s.profiles {
		if sim := dot16(q, p.Embedding); sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}
	res := FingerprintMatch{
		Fingerprint: s.profiles[bestIdx],
		Similarity:  bestSim,
		Matched:     bestSim >= minSim,
	}
	return res, res.Matched
}

// Clear removes all enrolled fingerprints and deletes the backing file if present.
func (s *FingerprintStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profiles = nil
	if s.path == "" {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("busstore: remove fingerprints %s: %w", s.path, err)
	}
	return nil
}

func (s *FingerprintStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.profiles, "", "  ")
	if err != nil {
		return fmt.Errorf("busstore: encode fingerprints: %w", err)
	}
	return atomicWriteFile(s.path, append(raw, '\n'))
}

func l2Normalize16(v [EmbeddingDim]float32) ([EmbeddingDim]float32, bool) {
	var sum float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return [EmbeddingDim]float32{}, false
		}
		sum += float64(x) * float64(x)
	}
	if sum <= 1e-12 {
		return [EmbeddingDim]float32{}, false
	}
	inv := float32(1.0 / math.Sqrt(sum))
	var out [EmbeddingDim]float32
	for i, x := range v {
		out[i] = x * inv
	}
	return out, true
}

func dot16(a, b [EmbeddingDim]float32) float32 {
	var sum float32
	for i := range EmbeddingDim {
		sum += a[i] * b[i]
	}
	return sum
}
