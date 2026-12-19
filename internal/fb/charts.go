package fb

// DrawLogicTrack renders a crisp square-wave digital timing trace (0=low, 1=high)
// with vertical transitions inside [x, y, w, h].
func (c *Canvas) DrawLogicTrack(x, y, w, h int, bits []uint8, col uint16) {
	if w < 4 || h < 4 || len(bits) < 2 {
		return
	}
	yHi := y + 1
	yLo := y + h - 2
	n := len(bits)
	prevX := x
	prevY := yLo
	if bits[0] != 0 {
		prevY = yHi
	}
	for i := 1; i < n; i++ {
		px := x + (i*(w-1))/(n-1)
		py := yLo
		if bits[i] != 0 {
			py = yHi
		}
		c.DrawLine(prevX, prevY, px, prevY, col)
		if py != prevY {
			c.DrawLine(px, prevY, px, py, col)
		}
		prevX, prevY = px, py
	}
}

// DrawBarGauge draws a horizontal progress/level meter with background track,
// filled value bar, and 1px border.
func (c *Canvas) DrawBarGauge(x, y, w, h int, frac float32, fg, bg, border uint16) {
	if w < 4 || h < 3 {
		return
	}
	c.FillRect(x, y, w, h, bg)
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	fillW := int(float32(w-2)*frac + 0.5)
	if fillW > 0 {
		c.FillRect(x+1, y+1, fillW, h-2, fg)
	}
	c.DrawRect(x, y, w, h, border)
}

// DrawPinDot renders a circular LED/pin indicator dot with solid fill when high
// and dark outlined ring when low.
func (c *Canvas) DrawPinDot(cx, cy, r int, high bool, activeCol, idleCol uint16) {
	if r < 1 {
		r = 2
	}
	if high {
		c.FillCircle(cx, cy, r, activeCol)
	} else {
		c.FillCircle(cx, cy, r, ColBg)
		c.DrawCircle(cx, cy, r, idleCol)
	}
}

// DrawDualSparkline overlays two auto-ranged or explicitly ranged sparkline traces
// inside [x, y, w, h] with subtle horizontal gridlines.
func (c *Canvas) DrawDualSparkline(
	x, y, w, h int,
	a []float32, aMin, aMax float32, colA uint16,
	b []float32, bMin, bMax float32, colB uint16,
) {
	if w < 6 || h < 6 {
		return
	}
	c.HLine(x, y+h/2, w, ColBorder)
	if len(a) >= 2 {
		c.DrawSparkline(x, y, w, h, a, aMin, aMax, colA)
	}
	if len(b) >= 2 {
		c.DrawSparkline(x, y, w, h, b, bMin, bMax, colB)
	}
}
