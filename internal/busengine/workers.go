package busengine

import (
	"context"
	"fmt"
	"math"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busdsp"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
)

const (
	workerTickInterval   = 200 * time.Millisecond
	powerAnomalyCooldown = 10 * time.Second
)

// Start launches the non-blocking 200 ms background polling loop (idempotent).
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	if e.life.running {
		e.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	e.life.cancel = cancel
	e.life.done = done
	e.life.running = true
	e.mu.Unlock()

	go e.runWorkerLoop(runCtx, done)
}

func (e *Engine) runWorkerLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	e.TickOnce(time.Now().UTC())
	ticker := time.NewTicker(workerTickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			e.TickOnce(now.UTC())
		}
	}
}

// Stop halts the background loop, closes UART, disables all PWM channels, and calls SafeShutdown
// when AutoRailOffOnExit is enabled.
func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.life.cancel
	done := e.life.done
	autoOff := e.life.settings.AutoRailOffOnExit
	e.life.running = false
	e.life.cancel = nil
	e.life.done = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}

	e.hwMu.Lock()
	if e.deps.tr != nil {
		_ = e.deps.tr.CloseUART()
		for ch := range busdrv.NumPWMChannels {
			cur := e.deps.tr.GetPWM(ch)
			_ = e.deps.tr.SetPWM(ch, false, cur.FreqHz, 0)
		}
		if autoOff {
			_ = e.deps.tr.SafeShutdown()
		}
		rails := e.deps.tr.ReadRails()
		e.mu.Lock()
		e.uart.snap.Open = false
		e.io.rails = rails
		for ch := range busdrv.NumPWMChannels {
			e.io.pwm.Channels[ch] = e.deps.tr.GetPWM(ch)
		}
		e.mu.Unlock()
	}
	e.hwMu.Unlock()
}

// TickOnce executes one deterministic synchronous telemetry step (power, rails, GPIO, UART).
func (e *Engine) TickOnce(now time.Time) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if e.deps.tr == nil {
		return
	}
	e.pollPowerAndRails(now)
	e.pollGPIOSilent()
	e.pollUARTSilent(now)
}

func (e *Engine) pollPowerAndRails(now time.Time) {
	e.hwMu.Lock()
	sample, err := e.deps.tr.ReadPower()
	rails := e.deps.tr.ReadRails()
	e.hwMu.Unlock()

	if err != nil {
		return
	}
	if sample.Timestamp.IsZero() {
		sample.Timestamp = now
	}

	var saveReason string
	var saveSamples []busdrv.PowerSample

	e.mu.Lock()
	e.io.rails = rails
	saveReason, saveSamples = e.ingestPowerSampleLocked(sample, rails, now)
	e.mu.Unlock()

	if saveReason != "" {
		e.flushBlackBoxCapture(saveReason, saveSamples, now)
	}
}

func (e *Engine) ingestPowerSampleLocked(
	sample busdrv.PowerSample,
	rails busdrv.RailState,
	now time.Time,
) (string, []busdrv.PowerSample) {
	p := &e.power
	if p.idleMV == 0 && sample.BatteryMV > 3600 {
		p.idleMV = sample.BatteryMV
		p.idleMA = sample.CurrentMA
	}
	health := busdsp.EvaluatePowerHealth(busdsp.PowerHealthInput{
		VoltageMV:     sample.BatteryMV,
		NominalMV:     3700,
		IdleVoltageMV: p.idleMV,
		CurrentMA:     sample.CurrentMA,
		IdleCurrentMA: p.idleMA,
		BatteryCapMAh: max(sample.ChargeFullMAh, 1500),
		SocPct:        float32(sample.CapacityPct),
		RippleMV:      estimateRippleMV(p.snap.VoltHist, sample.BatteryMV),
		TempC:         max(sample.BatTempC, sample.CPUTempC),
		RailFault:     sample.Health == "Overcurrent" || sample.Health == "Overvoltage",
	})
	ae := e.inferPowerAELocked(sample, health, rails)

	p.snap.Sample = sample
	p.snap.Health = health
	p.snap.PowerAE = ae
	p.snap.SampleCount++
	p.snap.VoltHist = appendBoundedF32(p.snap.VoltHist, sample.BatteryMV, MaxHistoryPoints)
	p.snap.CurrHist = appendBoundedF32(p.snap.CurrHist, sample.CurrentMA, MaxHistoryPoints)
	p.snap.PowerHist = appendBoundedF32(p.snap.PowerHist, sample.PowerMW, MaxHistoryPoints)
	for i := range 4 {
		p.snap.ADCHist[i] = appendBoundedF32(p.snap.ADCHist[i], sample.ADCMV[i], MaxHistoryPoints)
	}
	p.bbRawRing = appendBoundedPowerSample(p.bbRawRing, sample, busdsp.PowerRingCap)

	isAlert := IsPowerAlert(sample, health, ae)
	p.ring.Push(busdsp.PowerSample{
		TimestampNs: sample.Timestamp.UnixNano(), VoltageMV: sample.BatteryMV,
		CurrentMA: sample.CurrentMA, PowerMW: sample.PowerMW,
		TempC: max(sample.BatTempC, sample.CPUTempC), FaultFlag: isAlert,
	})
	e.observeESPPowerLocked(now)
	return e.handlePowerAlertAndBlackBoxLocked(sample, ae, isAlert, now)
}

func (e *Engine) handlePowerAlertAndBlackBoxLocked(
	sample busdrv.PowerSample,
	ae busml.PowerAnomalyResult,
	isAlert bool,
	now time.Time,
) (string, []busdrv.PowerSample) {
	p := &e.power
	if isAlert {
		if !p.alertActive || now.Sub(p.lastAnomalyAt) >= powerAnomalyCooldown {
			p.alertActive = true
			p.lastAnomalyAt = now
			e.deps.events.Emit(BusEvent{
				Kind:       EventPowerAnomaly,
				Severity:   SevCritical,
				Detail:     fmt.Sprintf("Power alert %.2fV %.0fmA (%s)", sample.BatteryMV/1000, sample.CurrentMA, ae.FaultReason),
				Value:      ae.AnomalyZ,
				PowerFault: ae.FaultReason,
			})
		}
		if p.bbSnap.AutoEnabled && !p.ring.Triggered() {
			p.ring.Trigger()
			p.bbSnap.Phase = BlackBoxCapturing
			p.bbSnap.Reason = ae.FaultReason
			if p.bbSnap.Reason == "" {
				p.bbSnap.Reason = "Power_Brownout"
			}
			p.bbSnap.ProgressPct = 50
		}
	} else {
		p.alertActive = false
	}

	if !p.ring.Triggered() {
		return "", nil
	}
	if p.ring.Ready() {
		reason := p.bbSnap.Reason
		samples := append([]busdrv.PowerSample(nil), p.bbRawRing...)
		p.ring.Reset()
		p.bbSnap.Phase = BlackBoxIdle
		p.bbSnap.ProgressPct = 100
		return reason, samples
	}
	p.bbSnap.ProgressPct = min(50+(p.ring.Len()*50)/busdsp.PowerRingCap, 99)
	return "", nil
}

func (e *Engine) inferPowerAELocked(
	sample busdrv.PowerSample,
	health busdsp.PowerMetrics,
	rails busdrv.RailState,
) busml.PowerAnomalyResult {
	in := busml.PowerFeatureInput{
		PowerVoltageInput: busml.PowerVoltageInput{
			VoltageMV: sample.BatteryMV, NominalMV: 3700,
			SagMV: health.SagMV, MinVoltageMV: minFloatSlice(e.power.snap.VoltHist, sample.BatteryMV),
		},
		PowerCurrentInput: busml.PowerCurrentInput{
			CurrentMA: sample.CurrentMA, PeakCurrentMA: maxFloatSlice(e.power.snap.CurrHist, sample.CurrentMA),
			PowerMW: sample.PowerMW,
		},
		PowerThermalBatteryInput: busml.PowerThermalBatteryInput{
			TempC: max(sample.BatTempC, sample.CPUTempC), SocPct: float32(sample.CapacityPct),
			InternalResMOhm: health.InternalResistanceMOhm, BatteryHealthPct: 95,
		},
		PowerRailInput: busml.PowerRailInput{
			RippleMV:      estimateRippleMV(e.power.snap.VoltHist, sample.BatteryMV),
			Ext5VEnabled:  rails.Ext5V || rails.Grove5V,
			RailFaultFlag: sample.Health == "Overcurrent" || sample.Health == "Overvoltage",
		},
	}
	busml.ExtractPowerFeatures(&in, &e.ws.pwrFeat)
	var res busml.PowerAnomalyResult
	if e.deps.suite != nil && e.deps.suite.PowerAE != nil {
		res = busml.InferPowerAnomaly(e.deps.suite.PowerAE, &e.ws.pwrWS, &e.ws.pwrFeat)
	} else {
		res = fallbackPowerAE(&in)
	}
	// Physics guard: on USB-powered idle benches (Grade A, 3.55–4.35 V, <50 mV sag,
	// |I_bat| < 15 mA, no hardware fault flag), BusPowerAE trained on active discharge
	// curves can report elevated Z; suppress false alarm while preserving real faults.
	idleHealthy := health.Grade == "A" &&
		sample.BatteryMV >= 3550 && sample.BatteryMV <= 4350 &&
		health.SagMV < 50 && math.Abs(float64(sample.CurrentMA)) < 15 &&
		!in.RailFaultFlag && sample.CPUTempC < 75 && sample.BatTempC < 45
	if idleHealthy && res.IsAnomaly {
		res.IsAnomaly = false
		res.FaultReason = ""
	}
	return res
}

func (e *Engine) flushBlackBoxCapture(reason string, samples []busdrv.PowerSample, now time.Time) {
	if e.deps.store == nil {
		return
	}
	name := fmt.Sprintf("%s%s.busjson", busstore.BlackBoxPrefix, now.UTC().Format("20060102_150405"))
	rec := busstore.CaptureRecord{
		Name:         name,
		Kind:         "blackbox",
		Scene:        e.deps.tr.SceneName(),
		CreatedAt:    now.UTC().Format(time.RFC3339),
		Summary:      fmt.Sprintf("Auto Black-Box capture: %s", reason),
		PowerSamples: samples,
	}
	saved, err := e.deps.store.SaveCapture(rec)
	if err != nil {
		return
	}
	e.mu.Lock()
	e.power.bbSnap.AutoSaveCount++
	e.power.bbSnap.LastSavedFile = saved.Name
	e.mu.Unlock()
	e.deps.events.Emit(BusEvent{
		Kind:       EventBlackBoxSaved,
		Severity:   SevWarn,
		Detail:     fmt.Sprintf("Saved Black-Box %s (%s)", saved.Name, reason),
		PowerFault: reason,
	})
}

func (e *Engine) pollGPIOSilent() {
	e.hwMu.Lock()
	pins, err := e.deps.tr.ReadGPIOPins()
	e.hwMu.Unlock()
	if err != nil {
		return
	}
	e.mu.Lock()
	e.io.gpio.Pins = pins
	e.mu.Unlock()
}

func (e *Engine) pollUARTSilent(now time.Time) {
	e.mu.Lock()
	open := e.uart.snap.Open && !e.uart.snap.AutoBaudBusy
	e.mu.Unlock()
	if !open {
		return
	}

	e.hwMu.Lock()
	data, err := e.deps.tr.ReadUART(512)
	e.hwMu.Unlock()

	if err != nil || len(data) == 0 {
		return
	}
	e.mu.Lock()
	e.ingestUARTBytesLocked(data, now)
	e.mu.Unlock()
}

func appendBoundedPowerSample(buf []busdrv.PowerSample, s busdrv.PowerSample, capLen int) []busdrv.PowerSample {
	buf = append(buf, s)
	if len(buf) > capLen {
		buf = buf[len(buf)-capLen:]
	}
	return buf
}

func estimateRippleMV(hist []float32, cur float32) float32 {
	if len(hist) == 0 {
		return 0
	}
	return float32(math.Abs(float64(cur - hist[len(hist)-1])))
}

func minFloatSlice(hist []float32, cur float32) float32 {
	lo := cur
	for _, v := range hist {
		lo = min(lo, v)
	}
	return lo
}

func maxFloatSlice(hist []float32, cur float32) float32 {
	hi := cur
	for _, v := range hist {
		hi = max(hi, v)
	}
	return hi
}
