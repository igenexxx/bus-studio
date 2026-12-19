package fb

import "math"

// DrawCircle renders a 1 px midpoint Bresenham circle centered at (cx, cy) with radius r.
func (c *Canvas) DrawCircle(cx, cy, r int, col uint16) {
	if r < 0 {
		return
	}
	if r == 0 {
		c.SetPixel(cx, cy, col)
		return
	}
	x, y := r, 0
	err := 1 - r
	for x >= y {
		c.plotCircleOctants(cx, cy, x, y, col)
		y++
		if err < 0 {
			err += 2*y + 1
		} else {
			x--
			err += 2*(y-x) + 1
		}
	}
}

func (c *Canvas) plotCircleOctants(cx, cy, x, y int, col uint16) {
	c.SetPixel(cx+x, cy+y, col)
	c.SetPixel(cx-x, cy+y, col)
	c.SetPixel(cx+x, cy-y, col)
	c.SetPixel(cx-x, cy-y, col)
	c.SetPixel(cx+y, cy+x, col)
	c.SetPixel(cx-y, cy+x, col)
	c.SetPixel(cx+y, cy-x, col)
	c.SetPixel(cx-y, cy-x, col)
}

// FillCircle renders a solid filled circle centered at (cx, cy) with radius r.
func (c *Canvas) FillCircle(cx, cy, r int, col uint16) {
	if r < 0 {
		return
	}
	if r == 0 {
		c.SetPixel(cx, cy, col)
		return
	}
	x, y := r, 0
	err := 1 - r
	for x >= y {
		c.HLine(cx-x, cy+y, 2*x+1, col)
		c.HLine(cx-x, cy-y, 2*x+1, col)
		c.HLine(cx-y, cy+x, 2*y+1, col)
		c.HLine(cx-y, cy-x, 2*y+1, col)
		y++
		if err < 0 {
			err += 2*y + 1
		} else {
			x--
			err += 2*(y-x) + 1
		}
	}
}

// DrawSparkline plots vals scaled from [minV, maxV] into [x, x+w) x [y, y+h).
func (c *Canvas) DrawSparkline(x, y, w, h int, vals []float32, minV, maxV float32, col uint16) {
	n := len(vals)
	if n == 0 || w <= 0 || h <= 0 {
		return
	}
	span := maxV - minV
	mapY := func(v float32) int {
		if span <= 0 {
			return y + h/2
		}
		norm := max(float32(0), min(float32(1), (v-minV)/span))
		return y + h - 1 - int(math.Round(float64(norm)*float64(h-1)))
	}
	if n == 1 {
		c.SetPixel(x, mapY(vals[0]), col)
		return
	}
	prevX, prevY := x, mapY(vals[0])
	for i := 1; i < n; i++ {
		px := x + (i*(w-1))/(n-1)
		py := mapY(vals[i])
		c.DrawLine(prevX, prevY, px, py, col)
		prevX, prevY = px, py
	}
}

// DrawBadge draws a compact pill badge (e.g. ISO A, CAL OK, ARMED) at (x, y).
func (c *Canvas) DrawBadge(x, y int, text string, fg, bg uint16) {
	if text == "" {
		return
	}
	w := len(text)*6 + 3
	c.FillRect(x, y, w, 11, bg)
	c.DrawText(x+2, y+2, text, fg, 1)
}
