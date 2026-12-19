package busml

import "math"

// quantizeDynAct performs per-sample symmetric dynamic INT8 activation quantization
// matching PyTorch DynActQ and ml-lab czml_io.py bit-for-bit (0 allocs).
func quantizeDynAct(src []float32, qBuf []int8, n int) float32 {
	var maxAbs float32
	for i := range n {
		v := src[i]
		if v < 0 {
			v = -v
		}
		if v > maxAbs {
			maxAbs = v
		}
	}
	if maxAbs <= 1e-8 {
		clear(qBuf[:n])
		return 0
	}
	xScale := maxAbs / 127.0
	inv := float32(1.0) / xScale
	for i := range n {
		q := int32(math.Round(float64(src[i] * inv)))
		if q < -127 {
			q = -127
		} else if q > 127 {
			q = 127
		}
		qBuf[i] = int8(q)
	}
	return xScale
}

func applyActivation(y float32, act uint8) float32 {
	switch act {
	case actReLU6:
		if y < 0 {
			return 0
		}
		if y > 6 {
			return 6
		}
		return y
	case actTanh:
		return float32(math.Tanh(float64(y)))
	default:
		return y
	}
}

// conv1DOutLen computes output temporal length matching czml_io.py exactly.
func conv1DOutLen(seqLen, k, stride, dilation, pad int) int {
	num := seqLen + 2*pad - dilation*(k-1) - 1
	if num < 0 {
		return 0
	}
	return num/stride + 1
}

// runLinear computes a quantized INT8 dense layer [oc, ic] with zero allocations.
func runLinear(dst, src []float32, qBuf []int8, ly *Layer) {
	inN := int(ly.InChannels)
	outN := int(ly.OutChannels)
	xScale := quantizeDynAct(src, qBuf, inN)
	for o := range outN {
		row := ly.Weights[o*inN : (o+1)*inN]
		var acc int32
		for i := range inN {
			acc += int32(row[i]) * int32(qBuf[i])
		}
		y := float32(acc)*xScale*ly.WeightScales[o] + ly.Biases[o]
		dst[o] = applyActivation(y, ly.Activation)
	}
}

// runConv1D computes standard 1D convolution [ic, seqLen] -> [oc, outLen] with zero allocations.
func runConv1D(dst, src []float32, qBuf []int8, seqLen int, ly *Layer) {
	ic := int(ly.InChannels)
	oc := int(ly.OutChannels)
	k := int(ly.KernelSize)
	stride := max(int(ly.Stride), 1)
	dilation := max(int(ly.Dilation), 1)
	pad := int(ly.Pad)
	outLen := conv1DOutLen(seqLen, k, stride, dilation, pad)
	if outLen <= 0 {
		return
	}

	xScale := quantizeDynAct(src, qBuf, ic*seqLen)
	for o := range oc {
		wBaseO := o * ic * k
		dstBase := o * outLen
		ws := ly.WeightScales[o]
		bias := ly.Biases[o]
		for t := range outLen {
			var acc int32
			tStride := t * stride
			for c := range ic {
				wBase := wBaseO + c*k
				sBase := c * seqLen
				for ki := range k {
					inT := tStride + ki*dilation - pad
					if inT >= 0 && inT < seqLen {
						acc += int32(ly.Weights[wBase+ki]) * int32(qBuf[sBase+inT])
					}
				}
			}
			y := float32(acc)*xScale*ws + bias
			dst[dstBase+t] = applyActivation(y, ly.Activation)
		}
	}
}

// runDepthwiseConv1D computes depthwise 1D convolution [oc, seqLen] -> [oc, outLen] (0 allocs).
func runDepthwiseConv1D(dst, src []float32, qBuf []int8, seqLen int, ly *Layer) {
	oc := int(ly.OutChannels)
	k := int(ly.KernelSize)
	stride := max(int(ly.Stride), 1)
	dilation := max(int(ly.Dilation), 1)
	pad := int(ly.Pad)
	outLen := conv1DOutLen(seqLen, k, stride, dilation, pad)
	if outLen <= 0 {
		return
	}

	xScale := quantizeDynAct(src, qBuf, oc*seqLen)
	for o := range oc {
		wBase := o * k
		sBase := o * seqLen
		dstBase := o * outLen
		ws := ly.WeightScales[o]
		bias := ly.Biases[o]
		for t := range outLen {
			var acc int32
			tStride := t * stride
			for ki := range k {
				inT := tStride + ki*dilation - pad
				if inT >= 0 && inT < seqLen {
					acc += int32(ly.Weights[wBase+ki]) * int32(qBuf[sBase+inT])
				}
			}
			y := float32(acc)*xScale*ws + bias
			dst[dstBase+t] = applyActivation(y, ly.Activation)
		}
	}
}

// runPointwiseConv1D computes 1x1 pointwise 1D convolution [ic, seqLen] -> [oc, seqLen] (0 allocs).
func runPointwiseConv1D(dst, src []float32, qBuf []int8, seqLen int, ly *Layer) {
	ic := int(ly.InChannels)
	oc := int(ly.OutChannels)
	xScale := quantizeDynAct(src, qBuf, ic*seqLen)
	for o := range oc {
		wRow := ly.Weights[o*ic : (o+1)*ic]
		dstBase := o * seqLen
		ws := ly.WeightScales[o]
		bias := ly.Biases[o]
		for t := range seqLen {
			var acc int32
			for c := range ic {
				acc += int32(wRow[c]) * int32(qBuf[c*seqLen+t])
			}
			y := float32(acc)*xScale*ws + bias
			dst[dstBase+t] = applyActivation(y, ly.Activation)
		}
	}
}

// poolAvgMax1D pools [channels, seqLen] into dst[:2*channels] where dst[c]=mean_t and dst[channels+c]=max_t.
func poolAvgMax1D(dst, src []float32, channels, seqLen int) {
	if seqLen <= 0 {
		clear(dst[:2*channels])
		return
	}
	inv := 1.0 / float64(seqLen)
	for c := range channels {
		row := src[c*seqLen : (c+1)*seqLen]
		sum := float64(row[0])
		mx := row[0]
		for t := 1; t < seqLen; t++ {
			v := row[t]
			sum += float64(v)
			if v > mx {
				mx = v
			}
		}
		dst[c] = float32(sum * inv)
		dst[channels+c] = mx
	}
}

// softmaxArgmaxTemp returns argmax index and temperature-calibrated softmax probability (0 allocs).
func softmaxArgmaxTemp(logits []float32, temp float32) (int, float32) {
	if len(logits) == 0 {
		return 0, 0
	}
	t := normalizeSoftmaxTemp(temp)
	bestIdx, maxL := argmaxFloat32(logits)
	var sumExp float64
	for _, l := range logits {
		sumExp += math.Exp(float64(l-maxL) / t)
	}
	if sumExp <= 0 {
		return bestIdx, 0
	}
	return bestIdx, float32(1.0 / sumExp)
}

// softmaxProbsTemp writes full temperature-calibrated softmax probabilities into probsOut (0 allocs).
func softmaxProbsTemp(logits, probsOut []float32, temp float32) (int, float32) {
	n := len(logits)
	if n == 0 {
		return 0, 0
	}
	t := normalizeSoftmaxTemp(temp)
	bestIdx, maxL := argmaxFloat32(logits)
	var exps [32]float64
	var sumExp float64
	for i := range n {
		e := math.Exp(float64(logits[i]-maxL) / t)
		if i < len(exps) {
			exps[i] = e
		}
		sumExp += e
	}
	if sumExp <= 0 {
		clear(probsOut[:n])
		return bestIdx, 0
	}
	for i := range n {
		if i < len(exps) {
			probsOut[i] = float32(exps[i] / sumExp)
		} else {
			probsOut[i] = float32(math.Exp(float64(logits[i]-maxL)/t) / sumExp)
		}
	}
	return bestIdx, probsOut[bestIdx]
}

// CosineSimilarity16 computes cosine similarity in [-1, 1] between two 16D embeddings (0 allocs).
func CosineSimilarity16(a, b [SignalEmbedDim]float32) float32 {
	var dot, normA, normB float64
	for i := range SignalEmbedDim {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	denom := math.Sqrt(normA * normB)
	if denom <= 1e-12 {
		return 0
	}
	return clampRange(float32(dot/denom), -1.0, 1.0)
}

func normalizeEmbed16(v *[SignalEmbedDim]float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if n := math.Sqrt(sum); n > 1e-8 {
		inv := float32(1.0 / n)
		for i := range SignalEmbedDim {
			v[i] *= inv
		}
	}
}

func normalizeSoftmaxTemp(temp float32) float64 {
	if temp <= 0 || math.IsNaN(float64(temp)) || math.IsInf(float64(temp), 0) {
		return 1.0
	}
	return max(float64(temp), 1e-4)
}

func argmaxFloat32(xs []float32) (int, float32) {
	bestIdx := 0
	maxV := xs[0]
	for i := 1; i < len(xs); i++ {
		if xs[i] > maxV {
			maxV = xs[i]
			bestIdx = i
		}
	}
	return bestIdx, maxV
}

func clamp01(v float32) float32 {
	return clampRange(v, 0, 1)
}

func clampSym01(v, scale float32) float32 {
	return clampRange(v/scale, -1.0, 1.0)*0.5 + 0.5
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func boolF32(b bool) float32 {
	if b {
		return 1.0
	}
	return 0.0
}

// sigmoid32 computes a numerically stable logistic sigmoid in [0, 1] without allocating.
func sigmoid32(x float32) float32 {
	if x >= 0 {
		return float32(1.0 / (1.0 + math.Exp(-float64(x))))
	}
	e := math.Exp(float64(x))
	return float32(e / (1.0 + e))
}
