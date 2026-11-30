package computer

import (
	"context"
	"image"
	"image/color"
	"testing"
)

func TestPickIcons(t *testing.T) {
	patterns := []*rgbImage{testPattern(0), testPattern(1), testPattern(2)}

	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{100, 100, 100, 255}, func(img *image.RGBA) {
		draw := func(x, y int, pattern *rgbImage) {
			for py := 0; py < pattern.H; py++ {
				for px := 0; px < pattern.W; px++ {
					i := (py*pattern.W + px) * 3
					img.Set(x+px, y+py, color.RGBA{pattern.Pix[i], pattern.Pix[i+1], pattern.Pix[i+2], 255})
				}
			}
		}

		draw(5, 5, patterns[0])
		draw(20, 5, patterns[1])
		draw(35, 5, patterns[2])
		draw(60, 40, patterns[0])
		draw(100, 40, patterns[1])
		draw(140, 40, patterns[2])
	})
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 200, H: 100}

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	templates := []Rect{
		{X: 5, Y: 5, W: 10, H: 10},
		{X: 20, Y: 5, W: 10, H: 10},
		{X: 35, Y: 5, W: 10, H: 10},
	}

	result, err := controller.PickIcons(context.Background(), templates,
		Rect{X: 50, Y: 30, W: 120, H: 40}, nil)
	if err != nil {
		t.Fatalf("PickIcons: %v", err)
	}

	want := []Point{{X: 65, Y: 45}, {X: 105, Y: 45}, {X: 145, Y: 45}}
	if len(result.Icons) != len(want) {
		t.Fatalf("icons = %+v", result.Icons)
	}

	for i, point := range result.Icons {
		if absInt(point.X-want[i].X) > 1 || absInt(point.Y-want[i].Y) > 1 {
			t.Fatalf("icon %d = %+v, want %+v", i, point, want[i])
		}
	}

	if len(backend.synthesized) != 3 {
		t.Fatalf("clicks = %+v", backend.synthesized)
	}

	low, err := controller.PickIcons(context.Background(),
		[]Rect{{X: 80, Y: 5, W: 10, H: 10}},
		Rect{X: 50, Y: 30, W: 120, H: 40}, nil)
	if err != nil {
		t.Fatalf("PickIcons low confidence: %v", err)
	}

	if low.Status != "low_confidence" || low.Clicked || low.Hint == "" || low.Confidence >= 1 {
		t.Fatalf("low = %+v", low)
	}

	if len(backend.synthesized) != 3 {
		t.Fatalf("low-confidence matching clicked: %+v", backend.synthesized)
	}
}

func TestVerifyIconSelection(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 200, 100, color.RGBA{30, 40, 60, 255}, func(img *image.RGBA) {
		fillRect(img, 35, 35, 65, 65, color.RGBA{40, 190, 90, 255})
		fillRect(img, 85, 35, 115, 65, color.RGBA{40, 190, 90, 255})
		fillRect(img, 135, 35, 165, 65, color.RGBA{40, 190, 90, 255})
	})
	backend.screenshotBounds = &Rect{X: 0, Y: 0, W: 200, H: 100}

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	icons := []Point{{X: 50, Y: 50}, {X: 100, Y: 50}, {X: 150, Y: 50}}
	if ok, hint := controller.verifyIconSelection(context.Background(), icons); !ok {
		t.Fatalf("verify = false (%q)", hint)
	}

	missing := []Point{{X: 50, Y: 50}, {X: 100, Y: 50}, {X: 190, Y: 90}}
	if ok, hint := controller.verifyIconSelection(context.Background(), missing); ok || hint == "" {
		t.Fatalf("verify = true, want false")
	}
}
