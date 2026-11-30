package computer

import (
	"math"
	"testing"
)

func TestFindGhostPair(t *testing.T) {
	img := &rgbImage{W: 300, H: 120, Pix: make([]uint8, 300*120*3)}

	for y := 0; y < 120; y++ {
		for x := 0; x < 300; x++ {
			i := (y*300 + x) * 3
			img.Pix[i] = uint8(20 + (x*40)/300)
			img.Pix[i+1] = uint8(60 + (y*50)/120)
			img.Pix[i+2] = uint8(150 + (x*60)/300)
		}
	}

	fill := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				i := (y*300 + x) * 3
				img.Pix[i] = 245
				img.Pix[i+1] = 238
				img.Pix[i+2] = 228
			}
		}
	}

	outline := func(x0, y0, x1, y1, width int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if x >= x0+width && x < x1-width && y >= y0+width && y < y1-width {
					continue
				}

				i := (y*300 + x) * 3
				img.Pix[i] = 250
				img.Pix[i+1] = 250
				img.Pix[i+2] = 248
			}
		}
	}

	outline(60, 40, 100, 85, 2)
	fill(200, 40, 240, 85)

	piece, gap, confidence, ok := findGhostPair(img)
	if !ok {
		t.Fatalf("findGhostPair failed")
	}

	if math.Abs(piece.CX()-80) > 6 || math.Abs(gap.CX()-220) > 6 {
		t.Fatalf("piece=%v gap=%v confidence=%.2f", piece, gap, confidence)
	}

	if confidence < 0.3 {
		t.Fatalf("confidence = %.2f", confidence)
	}
}
