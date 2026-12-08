package computer

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"testing"
)

func TestBuildModelScreenshotDownscales(t *testing.T) {
	source := syntheticPNG(t, 2000, 1000, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)

	out, mime, width, height, ok := buildModelScreenshot(source)
	if !ok {
		t.Fatal("buildModelScreenshot failed")
	}
	if mime != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", mime)
	}
	if width != modelScreenshotMaxSide || height != modelScreenshotMaxSide/2 {
		t.Fatalf("model size = %dx%d", width, height)
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode model screenshot: %v", err)
	}
	if config.Width != modelScreenshotMaxSide || config.Height != modelScreenshotMaxSide/2 {
		t.Fatalf("model size = %dx%d", config.Width, config.Height)
	}
}

func TestImageDifference(t *testing.T) {
	black := syntheticPNG(t, 200, 100, color.RGBA{A: 255}, nil)
	white := syntheticPNG(t, 200, 100, color.RGBA{R: 255, G: 255, B: 255, A: 255}, nil)

	if ratio := imageDifference(black, black); ratio != 0 {
		t.Fatalf("identical ratio = %v, want 0", ratio)
	}

	if ratio := imageDifference(black, white); ratio < 0.9 {
		t.Fatalf("opposite ratio = %v, want near 1", ratio)
	}

	if ratio := imageDifference(black, []byte("not an image")); ratio != -1 {
		t.Fatalf("invalid ratio = %v, want -1", ratio)
	}
}

func TestVisualChangedDetectsChange(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{A: 255}, nil)
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Screenshot(context.Background()); err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	previous := controller.lastScreenshot()
	if previous == nil {
		t.Fatal("no previous screenshot")
	}

	// Same frame: no change.
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{A: 255}, nil)
	changed, _ := controller.visualChanged(context.Background(), previous)
	if changed == nil || *changed {
		t.Fatalf("unchanged frame reported changed=%v", changed)
	}

	// Different frame: change.
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{R: 255, G: 255, B: 255, A: 255}, nil)
	changed, ratio := controller.visualChanged(context.Background(), previous)
	if changed == nil || !*changed {
		t.Fatalf("changed frame reported changed=%v ratio=%v", changed, ratio)
	}
}
