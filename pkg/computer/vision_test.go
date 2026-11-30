package computer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type fakeVision struct {
	detections []Detection
	err        error
}

func (f *fakeVision) Detect(context.Context, []byte) ([]Detection, error) {
	return f.detections, f.err
}

func testPNG(t *testing.T) []byte {
	return testPNGSize(t, 20, 10)
}

func testPNGSize(t *testing.T, width, height int) []byte {
	t.Helper()

	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	picture.Set(0, 0, color.Black)

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func TestOCRBeforeObserveResolvesRefs(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = testPNG(t)
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 20, H: 10}

	vision := &fakeVision{detections: []Detection{{
		Text: "Save",
		Rect: Rect{X: 2, Y: 2, W: 4, H: 4},
	}}}

	controller, err := New(Options{Backend: backend, Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	candidates, err := controller.OCR(context.Background(), 10)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}

	if len(candidates) != 1 || candidates[0].Ref != "hit" {
		t.Fatalf("candidates = %+v", candidates)
	}
}

func TestOCRWithoutVision(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.OCR(context.Background(), 10); !errors.Is(err, ErrNoVision) {
		t.Fatalf("OCR error = %v, want ErrNoVision", err)
	}
}

func TestOCRConvertsAndResolves(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = testPNG(t)
	backend.screenshotBounds = &Rect{X: 100, Y: 50, W: 20, H: 10}

	vision := &fakeVision{detections: []Detection{{
		Text:       "Save",
		Rect:       Rect{X: 2, Y: 2, W: 4, H: 4},
		Confidence: 0.9,
	}}}

	controller, err := New(Options{Backend: backend, Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	candidates, err := controller.OCR(context.Background(), 10)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}

	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}

	candidate := candidates[0]
	if candidate.Text != "Save" {
		t.Fatalf("text = %q", candidate.Text)
	}

	if candidate.Rect != (Rect{X: 102, Y: 52, W: 4, H: 4}) {
		t.Fatalf("rect = %+v", candidate.Rect)
	}

	if candidate.Point != (Point{X: 104, Y: 54}) {
		t.Fatalf("point = %+v", candidate.Point)
	}

	if candidate.Ref != "hit" {
		t.Fatalf("ref = %q, want hit", candidate.Ref)
	}
}

func TestOCRScaleTwo(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = testPNGSize(t, 40, 20)
	backend.screenshotBounds = &Rect{X: 100, Y: 50, W: 20, H: 10}

	vision := &fakeVision{detections: []Detection{{
		Text: "Save",
		Rect: Rect{X: 2, Y: 2, W: 4, H: 4},
	}}}

	controller, err := New(Options{Backend: backend, Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	candidates, err := controller.OCR(context.Background(), 10)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}

	if len(candidates) != 1 {
		t.Fatalf("candidates = %d", len(candidates))
	}

	if candidates[0].Rect != (Rect{X: 101, Y: 51, W: 2, H: 2}) {
		t.Fatalf("rect = %+v", candidates[0].Rect)
	}

	if candidates[0].Point != (Point{X: 102, Y: 52}) {
		t.Fatalf("point = %+v", candidates[0].Point)
	}
}

func TestOCRProviderParsesHelperOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell helper is not portable to windows")
	}

	dir := t.TempDir()
	helper := filepath.Join(dir, "helper.sh")
	script := "#!/bin/sh\nprintf '[{\"text\":\"Save\",\"x\":1,\"y\":2,\"width\":3,\"height\":4,\"confidence\":0.8}]'\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	provider, err := NewOCRProvider(helper)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	detections, err := provider.Detect(context.Background(), []byte("image"))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}

	if len(detections) != 1 || detections[0].Text != "Save" {
		t.Fatalf("detections = %+v", detections)
	}

	if detections[0].Rect != (Rect{X: 1, Y: 2, W: 3, H: 4}) {
		t.Fatalf("rect = %+v", detections[0].Rect)
	}
}
