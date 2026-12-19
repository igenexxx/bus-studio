package fb

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRGB565AndWaterfallColor(t *testing.T) {
	px := RGB565(0xFF, 0x00, 0x00)
	rgba := RGB565ToRGBA(px)
	if rgba.R != 255 || rgba.G != 0 || rgba.B != 0 || rgba.A != 255 {
		t.Fatalf("RGB565ToRGBA red = %+v", rgba)
	}
	if WaterfallColor(-0.5) != ColBg {
		t.Fatalf("WaterfallColor(-0.5) != ColBg")
	}
	if WaterfallColor(1.5) != RGB565(0xff, 0xf5, 0xc0) {
		t.Fatalf("WaterfallColor(1.5) mismatch")
	}
	if WaterfallColor(0.5) == ColBg {
		t.Fatalf("WaterfallColor(0.5) should not equal background")
	}
}

func TestCanvasPrimitivesAndClipping(t *testing.T) {
	c, err := NewCanvas("")
	if err != nil {
		t.Fatalf("NewCanvas headless error: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Flush(); err != nil {
		t.Fatalf("headless Flush error: %v", err)
	}

	c.Clear(ColBg)
	c.SetPixel(-5, -5, ColCyan)
	c.SetPixel(ScreenW+5, ScreenH+5, ColCyan)
	if c.PixelAt(-1, 0) != 0 || c.PixelAt(ScreenW, 0) != 0 {
		t.Fatal("out-of-bounds PixelAt should return 0")
	}

	c.FillRect(10, 10, 20, 15, ColSurface)
	if c.PixelAt(15, 15) != ColSurface {
		t.Fatal("FillRect pixel not set")
	}
	c.FillRect(10, 10, 0, 5, ColRed)
	c.DrawRect(10, 10, 20, 15, ColCyan)
	if c.PixelAt(10, 10) != ColCyan || c.PixelAt(29, 24) != ColCyan {
		t.Fatal("DrawRect border missing")
	}
	c.DrawRect(0, 0, -1, 5, ColRed)
	c.HLine(0, -1, 10, ColRed)
	c.VLine(-1, 0, 10, ColRed)

	c.DrawLine(5, 5, 25, 12, ColEmerald)
	c.DrawLine(25, 12, 5, 5, ColEmerald)
	if c.PixelAt(5, 5) != ColEmerald || c.PixelAt(25, 12) != ColEmerald {
		t.Fatal("DrawLine endpoints missing")
	}

	c.DrawText(4, 4, "IMU\nOK!", ColFg, 0)
	c.DrawTextCentered(160, 40, "STUDIO", ColAmber, 2)
	if Glyph5x7(0xFF) != Glyph5x7('?') {
		t.Fatal("unknown glyph must fallback to '?'")
	}
}

func TestIMUWidgetsCircleSparklineBadge(t *testing.T) {
	c, _ := NewCanvas("")
	c.Clear(ColBg)

	// DrawCircle outline must set cardinal rim pixels and leave center untouched.
	c.DrawCircle(80, 80, 20, ColCyan)
	if c.PixelAt(100, 80) != ColCyan || c.PixelAt(60, 80) != ColCyan || c.PixelAt(80, 60) != ColCyan || c.PixelAt(80, 100) != ColCyan {
		t.Fatal("DrawCircle cardinal points missing")
	}
	if c.PixelAt(80, 80) != ColBg {
		t.Fatal("DrawCircle must not fill center")
	}
	c.DrawCircle(10, 10, 0, ColAmber)
	c.DrawCircle(10, 10, -3, ColRed)

	// FillCircle must fill center and rim cleanly, including clipping near edge.
	c.FillCircle(200, 80, 12, ColEmerald)
	if c.PixelAt(200, 80) != ColEmerald || c.PixelAt(212, 80) != ColEmerald || c.PixelAt(200, 68) != ColEmerald {
		t.Fatal("FillCircle interior or rim missing")
	}
	c.FillCircle(2, 2, 10, ColMagenta) // clipped near top-left edge
	c.FillCircle(5, 5, 0, ColCyan)
	c.FillCircle(5, 5, -2, ColRed)

	// Sparkline: normal series, single point, flat min==max, empty.
	c.DrawSparkline(10, 20, 100, 40, []float32{0.0, 0.5, 1.0, 0.25}, 0, 1, ColAmber)
	if c.PixelAt(10, 59) != ColAmber {
		t.Errorf("expected sparkline start pixel (10,59) = ColAmber, got %x", c.PixelAt(10, 59))
	}
	c.DrawSparkline(10, 20, 100, 40, []float32{5.0}, 0, 10, ColAmber)
	c.DrawSparkline(10, 20, 100, 40, []float32{5.0, 5.0}, 5, 5, ColMagenta)
	c.DrawSparkline(10, 20, 100, 40, nil, 0, 10, ColRed)

	// Badge: pill background + text foreground.
	c.DrawBadge(220, 10, "ISO A", ColBg, ColEmerald)
	if c.PixelAt(220, 10) != ColEmerald {
		t.Errorf("badge corner = %x, want ColEmerald", c.PixelAt(220, 10))
	}
	c.DrawBadge(220, 10, "", ColFg, ColRed)
}

func TestCanvasFlushAndSavePNG(t *testing.T) {
	dir := t.TempDir()
	fbPath := filepath.Join(dir, "fake_fb0")
	if err := os.WriteFile(fbPath, make([]byte, ScreenW*ScreenH*2), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewCanvas(fbPath)
	if err != nil {
		t.Fatalf("NewCanvas fake fb error: %v", err)
	}
	c.Clear(ColCyan)
	if err := c.Flush(); err != nil {
		t.Fatalf("Flush error: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}

	if _, err := NewCanvas(filepath.Join(dir, "nonexistent")); err == nil {
		t.Fatal("expected error opening missing fb path")
	}

	pngPath := filepath.Join(dir, "shot.png")
	if err := c.SavePNG(pngPath, 1); err != nil {
		t.Fatalf("SavePNG error: %v", err)
	}
	f, err := os.Open(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("png.Decode error: %v", err)
	}
	if img.Bounds().Dx() != ScreenW || img.Bounds().Dy() != ScreenH {
		t.Fatalf("PNG bounds = %v, want %dx%d", img.Bounds(), ScreenW, ScreenH)
	}
}
