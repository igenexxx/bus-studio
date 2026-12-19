package busdsp

const (
	// MaxRegisterBytes is the fixed 256-byte I2C register bank tracked by ByteDiffTracker.
	MaxRegisterBytes = 256

	byteHeatDecay uint8 = 32
)

// ByteDiffTracker tracks live 256-byte I2C/SPI register bank mutations with zero heap allocations.
type ByteDiffTracker struct {
	Prev         [MaxRegisterBytes]byte
	Curr         [MaxRegisterBytes]byte
	XorMask      [MaxRegisterBytes]byte
	XorUnion     [MaxRegisterBytes]byte
	ChangeCount  [MaxRegisterBytes]uint32
	Heat         [MaxRegisterBytes]uint8
	Len          int
	PrevLen      int
	Updates      uint32
	ChangedTotal int
}

// Reset clears all tracked register snapshots, XOR masks, change counts, and heat values.
func (t *ByteDiffTracker) Reset() {
	*t = ByteDiffTracker{}
}

// Ingest compares data against the previous register snapshot and updates XOR masks,
// cumulative change counts, and decaying visual heat with 0 heap allocations.
func (t *ByteDiffTracker) Ingest(data []byte) int {
	n := min(len(data), MaxRegisterBytes)
	t.Prev = t.Curr
	t.PrevLen = t.Len
	clear(t.XorMask[:])
	t.ChangedTotal = 0

	for i := range MaxRegisterBytes {
		if t.Heat[i] > byteHeatDecay {
			t.Heat[i] -= byteHeatDecay
		} else {
			t.Heat[i] = 0
		}
	}

	for i := range n {
		b := data[i]
		t.Curr[i] = b
		if t.Updates > 0 && (i >= t.PrevLen || b != t.Prev[i]) {
			var xor byte = 0xFF
			if i < t.PrevLen {
				xor = b ^ t.Prev[i]
			}
			t.XorMask[i] = xor
			t.XorUnion[i] |= xor
			t.ChangeCount[i]++
			t.Heat[i] = 255
			t.ChangedTotal++
		}
	}
	t.Len = n
	t.Updates++
	return t.ChangedTotal
}

// HotCount returns the number of registers with active visual diff heat (> 0).
func (t *ByteDiffTracker) HotCount() int {
	hot := 0
	for i := range t.Len {
		if t.Heat[i] > 0 {
			hot++
		}
	}
	return hot
}
