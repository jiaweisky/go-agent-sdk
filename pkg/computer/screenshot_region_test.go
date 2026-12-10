package computer

import (
	"context"
	"image/color"
	"testing"
)

func TestScreenshotRegionZoom(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 30, G: 30, B: 30, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Screenshot(context.Background()); err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	zoom, err := controller.ScreenshotRegion(context.Background(), screenshotRegion{X: 100, Y: 50, W: 200, H: 100})
	if err != nil {
		t.Fatalf("ScreenshotRegion: %v", err)
	}
	if zoom.Window == nil || zoom.Window.X != 100 || zoom.Window.Y != 50 || zoom.Window.W != 200 || zoom.Window.H != 100 {
		t.Fatalf("zoom window = %+v, want {100 50 200 100}", zoom.Window)
	}
	if zoom.modelWidth == 0 || zoom.modelScale <= 0 {
		t.Fatalf("zoom view missing: width=%d scale=%f", zoom.modelWidth, zoom.modelScale)
	}

	x, y, err := mapScreenshotPoint(zoom, 10, 10)
	if err != nil {
		t.Fatalf("mapScreenshotPoint: %v", err)
	}
	if x != 110 || y != 60 {
		t.Fatalf("mapped point = %d,%d, want 110,60", x, y)
	}
}
