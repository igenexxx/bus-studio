package busdsp

const (
	// PowerRingPre is the pre-trigger history window (60 ticks).
	PowerRingPre = 60
	// PowerRingPost is the post-trigger capture window (60 ticks).
	PowerRingPost = 60
	// PowerRingCap is the fixed bounded RAM capacity (120 ticks) of PreTriggerPowerRing.
	PowerRingCap = PowerRingPre + PowerRingPost
)

// PowerSample captures one power-rail / battery telemetry sample.
type PowerSample struct {
	TimestampNs int64   `json:"timestamp_ns"`
	VoltageMV   float32 `json:"voltage_mv"`
	CurrentMA   float32 `json:"current_ma"`
	PowerMW     float32 `json:"power_mw"`
	TempC       float32 `json:"temp_c"`
	FaultFlag   bool    `json:"fault_flag"`
}

// PowerHealthInput aggregates measured rail and battery telemetry for EvaluatePowerHealth.
type PowerHealthInput struct {
	VoltageMV     float32 `json:"voltage_mv"`
	NominalMV     float32 `json:"nominal_mv"`
	IdleVoltageMV float32 `json:"idle_voltage_mv"`
	CurrentMA     float32 `json:"current_ma"`
	IdleCurrentMA float32 `json:"idle_current_ma"`
	BatteryCapMAh float32 `json:"battery_cap_mah"`
	SocPct        float32 `json:"soc_pct"`
	RippleMV      float32 `json:"ripple_mv"`
	TempC         float32 `json:"temp_c"`
	RailFault     bool    `json:"rail_fault"`
}

// PowerMetrics summarizes plain-English power-rail health, sag, ESR, and estimated runtime.
type PowerMetrics struct {
	VoltageMV              float32 `json:"voltage_mv"`
	CurrentMA              float32 `json:"current_ma"`
	PowerMW                float32 `json:"power_mw"`
	Grade                  string  `json:"grade"`
	EstRuntimeMin          float32 `json:"est_runtime_min"`
	InternalResistanceMOhm float32 `json:"internal_resistance_mohm"`
	SagMV                  float32 `json:"sag_mv"`
	Summary                string  `json:"summary"`
}

// EvaluatePowerHealth grades power-rail / battery health (A–F) with zero heap allocations.
func EvaluatePowerHealth(in PowerHealthInput) PowerMetrics {
	nominal := in.NominalMV
	if nominal <= 0 {
		nominal = 3700
	}
	idleV := in.IdleVoltageMV
	if idleV <= 0 {
		idleV = nominal
	}
	sagMV := max(idleV-in.VoltageMV, 0)
	powerMW := (in.VoltageMV * in.CurrentMA) / 1000.0

	var esrMOhm float32
	deltaI := in.CurrentMA - in.IdleCurrentMA
	if deltaI >= 20 && sagMV > 0 {
		esrMOhm = (sagMV / deltaI) * 1000.0
	}

	var estMin float32
	if in.BatteryCapMAh > 0 && in.CurrentMA > 1.0 && in.SocPct > 0 {
		remMAh := in.BatteryCapMAh * (clampRange(in.SocPct, 0, 100) / 100.0)
		estMin = (remMAh / in.CurrentMA) * 60.0
	}

	grade, summary := gradePowerRail(in, nominal, sagMV, esrMOhm)
	return PowerMetrics{
		VoltageMV:              in.VoltageMV,
		CurrentMA:              in.CurrentMA,
		PowerMW:                powerMW,
		Grade:                  grade,
		EstRuntimeMin:          estMin,
		InternalResistanceMOhm: esrMOhm,
		SagMV:                  sagMV,
		Summary:                summary,
	}
}

func gradePowerRail(in PowerHealthInput, nominal, sagMV, esrMOhm float32) (string, string) {
	// 1S Li-Ion healthy operating ceiling is ~4.30 V (nominal*1.16) even when nominal=3.70 V;
	// only penalize undervoltage below nominal or overvoltage above the safe upper ceiling.
	var devPct float32
	if in.VoltageMV < nominal {
		devPct = (nominal - in.VoltageMV) / nominal * 100.0
	} else if ceil := nominal * 1.16; in.VoltageMV > ceil {
		devPct = (in.VoltageMV - ceil) / nominal * 100.0
	}
	switch {
	case in.RailFault || in.VoltageMV < nominal*0.75 || in.TempC >= 70.0:
		return "F", "Critical rail fault, severe brownout, or over-temperature"
	case devPct >= 15.0 || sagMV >= 450.0 || in.RippleMV >= 200.0 || in.TempC >= 58.0:
		return "D", "Severe voltage sag, ripple, or thermal stress"
	case devPct >= 9.0 || sagMV >= 250.0 || esrMOhm >= 350.0 || in.RippleMV >= 120.0:
		return "C", "Noticeable load sag or elevated internal resistance"
	case devPct >= 4.0 || sagMV >= 120.0 || esrMOhm >= 180.0 || in.RippleMV >= 60.0:
		return "B", "Good rail regulation with minor load drop"
	default:
		return "A", "Clean, stable power rail within tight tolerance"
	}
}

// PreTriggerPowerRing stores 60 pre-trigger + 60 post-trigger PowerSamples in fixed RAM (0 allocs).
type PreTriggerPowerRing struct {
	buf       [PowerRingCap]PowerSample
	head      int
	count     int
	triggered bool
	postLeft  int
	ready     bool
}

// Reset clears the ring buffer and arms it for a fresh pre-trigger capture window.
func (r *PreTriggerPowerRing) Reset() {
	*r = PreTriggerPowerRing{}
}

// Push appends one PowerSample into the bounded circular buffer without allocating.
// Once Trigger() has been called, Push counts down PowerRingPost samples until Ready() is true.
func (r *PreTriggerPowerRing) Push(s PowerSample) {
	if r.ready {
		return
	}
	r.buf[r.head] = s
	r.head = (r.head + 1) % PowerRingCap
	if r.count < PowerRingCap {
		r.count++
	}
	if r.triggered {
		r.postLeft--
		if r.postLeft <= 0 {
			r.ready = true
		}
	}
}

// Trigger latches the ring at the current pre-trigger history (up to 60 samples)
// and records the next 60 post-trigger ticks before freezing Ready() == true.
func (r *PreTriggerPowerRing) Trigger() {
	if r.triggered {
		return
	}
	if r.count > PowerRingPre {
		r.count = PowerRingPre
	}
	r.triggered = true
	r.postLeft = PowerRingPost
}

// Triggered reports whether a trigger event has been latched.
func (r *PreTriggerPowerRing) Triggered() bool { return r.triggered }

// Ready reports whether all 60 post-trigger ticks have been collected and the capture is frozen.
func (r *PreTriggerPowerRing) Ready() bool { return r.ready }

// Len returns the number of valid samples currently stored in the ring (0..120).
func (r *PreTriggerPowerRing) Len() int { return r.count }

// Snapshot copies stored samples chronologically into dst and returns the count written (0 allocs).
func (r *PreTriggerPowerRing) Snapshot(dst *[PowerRingCap]PowerSample) int {
	if dst == nil || r.count == 0 {
		return 0
	}
	start := (r.head - r.count + PowerRingCap) % PowerRingCap
	for i := range r.count {
		dst[i] = r.buf[(start+i)%PowerRingCap]
	}
	return r.count
}
