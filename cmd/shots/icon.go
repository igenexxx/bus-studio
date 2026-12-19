package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
)

func writeIcon(path string) error {
	const sz = 256
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))
	bg := color.RGBA{11, 17, 23, 255}
	surface := color.RGBA{18, 26, 35, 255}
	surfAlt := color.RGBA{24, 34, 48, 255}
	bdr := color.RGBA{30, 41, 59, 255}
	cyan := color.RGBA{0, 217, 255, 255}
	emerald := color.RGBA{16, 225, 145, 255}
	amber := color.RGBA{245, 158, 11, 255}
	magenta := color.RGBA{232, 121, 249, 255}

	fillBox(img, 0, 0, sz, sz, bg)
	fillBox(img, 14, 14, sz-28, sz-28, surface)
	strokeBox(img, 12, 12, sz-24, sz-24, 4, bdr)

	// Subtle PCB trace grid lines
	for g := 40; g < sz-32; g += 28 {
		fillBox(img, 18, g, sz-36, 1, surfAlt)
		fillBox(img, g, 18, 1, sz-36, surfAlt)
	}

	// Central QFP/IC Chip badge (top half)
	cx, cy := 128, 96
	icW, icH := 92, 68
	// IC gold/cyan legs on left, right, top, bottom
	for i := range 5 {
		off := -32 + i*16
		fillBox(img, cx+off-3, cy-icH/2-18, 6, 18, amber)
		fillBox(img, cx+off-3, cy+icH/2, 6, 18, amber)
	}
	for i := range 4 {
		off := -24 + i*16
		fillBox(img, cx-icW/2-18, cy+off-3, 18, 6, cyan)
		fillBox(img, cx+icW/2, cy+off-3, 18, 6, emerald)
	}
	fillBox(img, cx-icW/2, cy-icH/2, icW, icH, surfAlt)
	strokeBox(img, cx-icW/2, cy-icH/2, icW, icH, 4, cyan)
	// Pin 1 notch dot
	drawDisc(img, cx-icW/2+14, cy-icH/2+14, 6, emerald)

	// Mini I2C/SPI bus dots inside IC
	drawDisc(img, cx-14, cy+6, 6, cyan)
	drawDisc(img, cx+4, cy+6, 6, emerald)
	drawDisc(img, cx+22, cy+6, 6, magenta)
	fillBox(img, cx-14, cy+4, 36, 4, cyan)

	// Bottom dual digital logic square waves (cyan + emerald + amber)
	drawSquareWave(img, 28, 178, 200, 22, []int{0, 1, 1, 0, 1, 0, 1, 1, 0, 1}, cyan, 4)
	drawSquareWave(img, 28, 210, 200, 18, []int{1, 0, 1, 1, 0, 0, 1, 0, 1, 0}, emerald, 4)
	// Probe pads on sides
	drawDisc(img, 36, 44, 8, magenta)
	drawDisc(img, 36, 44, 3, bg)
	drawDisc(img, 220, 44, 8, amber)
	drawDisc(img, 220, 44, 3, bg)

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func fillBox(img *image.RGBA, x, y, w, h int, col color.RGBA) {
	b := img.Bounds()
	x0, y0 := max(b.Min.X, x), max(b.Min.Y, y)
	x1, y1 := min(b.Max.X, x+w), min(b.Max.Y, y+h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			img.SetRGBA(px, py, col)
		}
	}
}

func strokeBox(img *image.RGBA, x, y, w, h, thick int, col color.RGBA) {
	fillBox(img, x, y, w, thick, col)
	fillBox(img, x, y+h-thick, w, thick, col)
	fillBox(img, x, y, thick, h, col)
	fillBox(img, x+w-thick, y, thick, h, col)
}

func drawDisc(img *image.RGBA, cx, cy, r int, col color.RGBA) {
	b := img.Bounds()
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r*r {
				px, py := cx+dx, cy+dy
				if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
					img.SetRGBA(px, py, col)
				}
			}
		}
	}
}

func drawSquareWave(img *image.RGBA, x, y, w, h int, bits []int, col color.RGBA, thick int) {
	if len(bits) == 0 {
		return
	}
	seg := w / len(bits)
	prevY := y + h
	if bits[0] != 0 {
		prevY = y
	}
	for i, b := range bits {
		curY := y + h
		if b != 0 {
			curY = y
		}
		sx := x + i*seg
		if i > 0 && curY != prevY {
			top, bot := min(prevY, curY), max(prevY, curY)
			fillBox(img, sx-thick/2, top, thick, bot-top+thick, col)
		}
		fillBox(img, sx, curY, seg+1, thick, col)
		prevY = curY
	}
}
