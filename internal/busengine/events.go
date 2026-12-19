package busengine

import (
	"sync"
	"time"
)

const (
	// Canonical BusEvent kinds exposed via bus_events_poll for MCP agents and radio-bridge.
	EventNewI2C        = "I2C_DEVICE_FOUND"
	EventSignalMatch   = "SIGNAL_DETECTED"
	EventUARTKeyword   = "UART_KEYWORD"
	EventPowerAnomaly  = "POWER_ANOMALY"
	EventBlackBoxSaved = "BLACKBOX_SAVED"
	EventSPIIdentified   = "SPI_IDENTIFIED"
	EventRailChanged     = "RAIL_CHANGED"
	EventESPCrash        = "ESP_CRASH"
	EventESPPowerFault   = "ESP_POWER_FAULT"
	EventESPSecurityRisk = "ESP_SECURITY_RISK"

	busEventRingCap  = 256
	defaultPollLimit = 64
)

// BusEvent represents one monotonic cursor-indexed hardware bus event.
type BusEvent struct {
	ID            uint64  `json:"id"`
	Timestamp     string  `json:"timestamp"`
	Kind          string  `json:"kind"`
	Severity      string  `json:"severity"`
	Detail        string  `json:"detail"`
	Value         float32 `json:"value,omitempty"`
	Signal        string  `json:"signal,omitempty"`
	I2CAddr       string  `json:"i2c_addr,omitempty"`
	UARTKeyword   string  `json:"uart_keyword,omitempty"`
	PowerFault    string  `json:"power_fault,omitempty"`
	ESPCrash      string  `json:"esp_crash,omitempty"`
	ESPPowerState string  `json:"esp_power_state,omitempty"`
}

// BusEventBus is a thread-safe bounded ring of monotonic cursor-indexed BusEvents.
type BusEventBus struct {
	mu     sync.RWMutex
	ring   [busEventRingCap]BusEvent
	head   int
	count  int
	nextID uint64
}

// NewBusEventBus constructs an empty BusEventBus starting at ID 1.
func NewBusEventBus() *BusEventBus {
	return &BusEventBus{nextID: 1}
}

// Emit assigns a monotonic ID and UTC timestamp (if empty), appends ev to the ring, and returns it.
func (b *BusEventBus) Emit(ev BusEvent) BusEvent {
	b.mu.Lock()
	defer b.mu.Unlock()

	ev.ID = b.nextID
	b.nextID++
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if ev.Severity == "" {
		ev.Severity = SevInfo
	}
	b.ring[b.head] = ev
	b.head = (b.head + 1) % busEventRingCap
	if b.count < busEventRingCap {
		b.count++
	}
	return ev
}

// PollEvents returns up to limit events with ID > sinceID in chronological order.
func (b *BusEventBus) PollEvents(sinceID uint64, limit int) []BusEvent {
	if limit <= 0 {
		limit = defaultPollLimit
	}
	if limit > busEventRingCap {
		limit = busEventRingCap
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	if b.count == 0 {
		return nil
	}
	start := (b.head - b.count + busEventRingCap) % busEventRingCap
	out := make([]BusEvent, 0, min(limit, b.count))
	for i := range b.count {
		ev := b.ring[(start+i)%busEventRingCap]
		if ev.ID <= sinceID {
			continue
		}
		out = append(out, ev)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// LatestID returns the most recently emitted event ID (0 if none emitted yet).
func (b *BusEventBus) LatestID() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.nextID <= 1 {
		return 0
	}
	return b.nextID - 1
}
