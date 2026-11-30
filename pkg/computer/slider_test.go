package computer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func syntheticPNG(t *testing.T, width, height int, background color.RGBA, draw func(*image.RGBA)) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, background)
		}
	}

	if draw != nil {
		draw(img)
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.Set(x, y, c)
		}
	}
}

func testPattern(id int) *rgbImage {
	img := &rgbImage{W: 10, H: 10, Pix: make([]uint8, 10*10*3)}

	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			value := uint8(40)
			switch id {
			case 0:
				if x == y || x == 0 {
					value = 240
				}
			case 1:
				if x == 4 || y == 4 {
					value = 240
				}
			default:
				if (x+y)%2 == 0 {
					value = 240
				}
			}

			i := (y*10 + x) * 3
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = value, value, value
		}
	}

	return img
}

func blitRGB(dst *rgbImage, src *rgbImage, x0, y0 int) {
	for y := 0; y < src.H; y++ {
		for x := 0; x < src.W; x++ {
			si := (y*src.W + x) * 3
			di := ((y0+y)*dst.W + x0 + x) * 3
			copy(dst.Pix[di:di+3], src.Pix[si:si+3])
		}
	}
}

func TestNCCMatch(t *testing.T) {
	img := &rgbImage{W: 100, H: 100, Pix: make([]uint8, 100*100*3)}
	for i := 0; i < len(img.Pix); i += 3 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 100, 100, 100
	}

	pattern := testPattern(0)
	blitRGB(img, pattern, 40, 30)

	score, x, y := nccMatch(img, pattern, 1)
	if score < 0.99 || x != 40 || y != 30 {
		t.Fatalf("nccMatch = %.3f (%d,%d), want 1 (40,30)", score, x, y)
	}
}

func TestSliderDetectionHint(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{40, 45, 50, 255}, func(img *image.RGBA) {
		fillRect(img, 40, 60, 60, 80, color.RGBA{200, 200, 200, 255})
		fillRect(img, 120, 60, 140, 80, color.RGBA{200, 200, 200, 255})
	})
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 200, H: 100}

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = controller.SliderTarget(context.Background(), Rect{X: 0, Y: 0, W: 200, H: 100})
	var detection *DetectionError
	if !errors.As(err, &detection) {
		t.Fatalf("error = %v, want DetectionError", err)
	}

	if detection.Hint == "" || detection.Stage == "" {
		t.Fatalf("detection = %+v", detection)
	}
}

func TestSliderTarget(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 400, 300, color.RGBA{40, 45, 50, 255}, func(img *image.RGBA) {
		fillRect(img, 40, 60, 80, 100, color.RGBA{200, 200, 200, 255})
		fillRect(img, 200, 60, 240, 100, color.RGBA{200, 200, 200, 255})
		fillRect(img, 30, 235, 330, 245, color.RGBA{240, 240, 240, 255})
		fillRect(img, 50, 230, 90, 250, color.RGBA{30, 80, 220, 255})
	})
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 400, H: 300}

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	result, err := controller.SliderTarget(context.Background(), Rect{X: 0, Y: 0, W: 300, H: 200})
	if err != nil {
		t.Fatalf("SliderTarget: %v", err)
	}

	if result.DeltaPx != 160 {
		t.Fatalf("DeltaPx = %d, want 160", result.DeltaPx)
	}

	if result.From.X != 70 || result.To.X != 230 {
		t.Fatalf("from/to = %+v/%+v", result.From, result.To)
	}

	if result.Confidence <= 0 {
		t.Fatalf("confidence = %f", result.Confidence)
	}

	tracked, err := controller.SliderTargetTrack(context.Background(), Rect{X: 0, Y: 0, W: 300, H: 200},
		Rect{X: 30, Y: 235, W: 300, H: 10})
	if err != nil {
		t.Fatalf("SliderTargetTrack: %v", err)
	}

	if tracked.DeltaPx != 160 || tracked.From.X != 70 || tracked.To.X != 230 {
		t.Fatalf("tracked = %+v", tracked)
	}
}

func TestSliderTargetTrackFallback(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 400, 300, color.RGBA{30, 35, 40, 255}, func(img *image.RGBA) {
		fillRect(img, 40, 60, 80, 100, color.RGBA{200, 200, 200, 255})
		fillRect(img, 200, 60, 240, 100, color.RGBA{200, 200, 200, 255})
		fillRect(img, 50, 230, 90, 250, color.RGBA{30, 80, 220, 255})
	})
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 400, H: 300}

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	result, err := controller.SliderTarget(context.Background(), Rect{X: 0, Y: 0, W: 300, H: 200})
	if err != nil {
		t.Fatalf("SliderTarget: %v", err)
	}

	if result.Track == nil || result.Track.W < 200 {
		t.Fatalf("track = %+v, want image-width fallback", result.Track)
	}

	if result.To.X <= result.From.X {
		t.Fatalf("from/to = %+v/%+v", result.From, result.To)
	}
}
