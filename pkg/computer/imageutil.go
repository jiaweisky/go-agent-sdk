package computer

import (
	"bytes"
	"image"
	"math"
)

type rgbImage struct {
	W, H int
	Pix  []uint8
}

func decodeRGB(data []byte) (*rgbImage, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	out := &rgbImage{W: w, H: h, Pix: make([]uint8, w*h*3)}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			i := (y*w + x) * 3
			out.Pix[i] = uint8(r >> 8)
			out.Pix[i+1] = uint8(g >> 8)
			out.Pix[i+2] = uint8(b >> 8)
		}
	}

	return out, nil
}

func (m *rgbImage) at(x, y int) (int, int, int) {
	if x < 0 || y < 0 || x >= m.W || y >= m.H {
		return 0, 0, 0
	}

	i := (y*m.W + x) * 3

	return int(m.Pix[i]), int(m.Pix[i+1]), int(m.Pix[i+2])
}

func (m *rgbImage) gray(x, y int) float64 {
	r, g, b := m.at(x, y)

	return 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
}

type imgBounds struct {
	X0, Y0, X1, Y1 int
}

func (b imgBounds) W() int { return b.X1 - b.X0 }
func (b imgBounds) H() int { return b.Y1 - b.Y0 }

func imageBounds(region Rect, window *Rect, scale float64) imgBounds {
	x0 := int(math.Round((region.X - window.X) * scale))
	y0 := int(math.Round((region.Y - window.Y) * scale))
	x1 := int(math.Round((region.X + region.W - window.X) * scale))
	y1 := int(math.Round((region.Y + region.H - window.Y) * scale))

	return imgBounds{X0: x0, Y0: y0, X1: x1, Y1: y1}
}

func (m *rgbImage) clampBounds(b imgBounds) imgBounds {
	b.X0 = max(0, b.X0)
	b.Y0 = max(0, b.Y0)
	b.X1 = min(m.W, b.X1)
	b.Y1 = min(m.H, b.Y1)

	return b
}

func (m *rgbImage) crop(b imgBounds) *rgbImage {
	b = m.clampBounds(b)
	w, h := b.W(), b.H()
	out := &rgbImage{W: w, H: h, Pix: make([]uint8, w*h*3)}

	for y := 0; y < h; y++ {
		copy(out.Pix[y*w*3:(y+1)*w*3], m.Pix[((b.Y0+y)*m.W+b.X0)*3:((b.Y0+y)*m.W+b.X0+w)*3])
	}

	return out
}

type imgBlob struct {
	X0, Y0, X1, Y1 int
	Area           int
}

func (b imgBlob) W() int      { return b.X1 - b.X0 + 1 }
func (b imgBlob) H() int      { return b.Y1 - b.Y0 + 1 }
func (b imgBlob) CX() float64 { return float64(b.X0+b.X1) / 2 }
func (b imgBlob) CY() float64 { return float64(b.Y0+b.Y1) / 2 }

func components(m *rgbImage, b imgBounds, mask func(r, g, b int) bool) []imgBlob {
	b = m.clampBounds(b)
	w, h := b.W(), b.H()
	if w <= 0 || h <= 0 {
		return nil
	}

	seen := make([]bool, w*h)
	var blobs []imgBlob
	stack := make([]int, 0, 64)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			index := y*w + x
			if seen[index] {
				continue
			}

			r, g, bl := m.at(b.X0+x, b.Y0+y)
			if !mask(r, g, bl) {
				seen[index] = true

				continue
			}

			blob := imgBlob{X0: x, Y0: y, X1: x, Y1: y}
			stack = append(stack[:0], index)
			seen[index] = true

			for len(stack) > 0 {
				cur := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				cx, cy := cur%w, cur/w
				blob.Area++

				if cx < blob.X0 {
					blob.X0 = cx
				}
				if cx > blob.X1 {
					blob.X1 = cx
				}
				if cy < blob.Y0 {
					blob.Y0 = cy
				}
				if cy > blob.Y1 {
					blob.Y1 = cy
				}

				for _, delta := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nx, ny := cx+delta[0], cy+delta[1]
					if nx < 0 || ny < 0 || nx >= w || ny >= h {
						continue
					}

					ni := ny*w + nx
					if seen[ni] {
						continue
					}

					nr, ng, nb := m.at(b.X0+nx, b.Y0+ny)
					if mask(nr, ng, nb) {
						seen[ni] = true
						stack = append(stack, ni)
					} else {
						seen[ni] = true
					}
				}
			}

			blobs = append(blobs, blob)
		}
	}

	return blobs
}

func (m *rgbImage) graySlice() []float64 {
	out := make([]float64, m.W*m.H)
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			out[y*m.W+x] = m.gray(x, y)
		}
	}

	return out
}

// nccMatch finds the best normalized cross-correlation of template inside img.
// It scans coarsely then refines around the best match.
func nccMatch(img, template *rgbImage, step int) (float64, int, int) {
	if template.W > img.W || template.H > img.H || template.W < 2 || template.H < 2 {
		return -1, 0, 0
	}

	if step < 1 {
		step = 1
	}

	tw, th := template.W, template.H
	tmpl := template.graySlice()
	pixels := img.graySlice()

	var tsum, tsum2 float64
	for _, value := range tmpl {
		tsum += value
		tsum2 += value * value
	}

	n := float64(tw * th)
	tmean := tsum / n
	tvar := tsum2/n - tmean*tmean
	if tvar <= 1e-6 {
		return -1, 0, 0
	}

	sum, sum2 := integral(pixels, img.W, img.H)

	scoreAt := func(x, y int) float64 {
		windowSum := rectSum(sum, img.W, x, y, x+tw, y+th)
		windowSum2 := rectSum(sum2, img.W, x, y, x+tw, y+th)
		mean := windowSum / n
		variance := windowSum2/n - mean*mean
		if variance <= 1e-6 {
			return -1
		}

		var dot float64
		for ty := 0; ty < th; ty++ {
			row := (y+ty)*img.W + x
			base := ty * tw
			for tx := 0; tx < tw; tx++ {
				dot += pixels[row+tx] * tmpl[base+tx]
			}
		}

		return (dot/n - mean*tmean) / math.Sqrt(variance*tvar)
	}

	best := -1.0
	bestX, bestY := 0, 0

	for y := 0; y+th <= img.H; y += step {
		for x := 0; x+tw <= img.W; x += step {
			if score := scoreAt(x, y); score > best {
				best = score
				bestX, bestY = x, y
			}
		}
	}

	for y := max(0, bestY-step); y <= min(img.H-th, bestY+step); y++ {
		for x := max(0, bestX-step); x <= min(img.W-tw, bestX+step); x++ {
			if score := scoreAt(x, y); score > best {
				best = score
				bestX, bestY = x, y
			}
		}
	}

	return best, bestX, bestY
}

func integral(pixels []float64, w, h int) ([]float64, []float64) {
	sum := make([]float64, (w+1)*(h+1))
	sum2 := make([]float64, (w+1)*(h+1))

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			value := pixels[y*w+x]
			sum[(y+1)*(w+1)+x+1] = value + sum[y*(w+1)+x+1] + sum[(y+1)*(w+1)+x] - sum[y*(w+1)+x]
			sum2[(y+1)*(w+1)+x+1] = value*value + sum2[y*(w+1)+x+1] + sum2[(y+1)*(w+1)+x] - sum2[y*(w+1)+x]
		}
	}

	return sum, sum2
}

func rectSum(table []float64, w int, x0, y0, x1, y1 int) float64 {
	stride := w + 1
	return table[y1*stride+x1] - table[y0*stride+x1] - table[y1*stride+x0] + table[y0*stride+x0]
}

// edgeMagnitude returns a Sobel-style gradient magnitude map. Icon glyphs are
// dark on light in the title and light on a photo in the puzzle, so their raw
// intensities are opposite; matching edges is polarity independent.
func edgeMagnitude(gray []float64, w, h int) []float64 {
	out := make([]float64, w*h)

	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gx := gray[y*w+x+1] - gray[y*w+x-1]
			gy := gray[(y+1)*w+x] - gray[(y-1)*w+x]
			out[y*w+x] = math.Abs(gx) + math.Abs(gy)
		}
	}

	return out
}

// nccGray is normalized cross-correlation over scalar maps.
func nccGray(data []float64, w, h int, tmpl []float64, tw, th, step int) (float64, int, int) {
	if tw < 2 || th < 2 || tw > w || th > h {
		return -1, 0, 0
	}

	if step < 1 {
		step = 1
	}

	n := float64(tw * th)
	var tsum, tsum2 float64
	for _, value := range tmpl {
		tsum += value
		tsum2 += value * value
	}

	tmean := tsum / n
	tvar := tsum2/n - tmean*tmean
	if tvar <= 1e-9 {
		return -1, 0, 0
	}

	scoreAt := func(x, y int) float64 {
		var sum, sum2, dot float64
		for ty := 0; ty < th; ty++ {
			row := (y+ty)*w + x
			base := ty * tw
			for tx := 0; tx < tw; tx++ {
				value := data[row+tx]
				sum += value
				sum2 += value * value
				dot += value * tmpl[base+tx]
			}
		}

		mean := sum / n
		variance := sum2/n - mean*mean
		if variance <= 1e-9 {
			return -1
		}

		return (dot/n - mean*tmean) / math.Sqrt(variance*tvar)
	}

	best := -1.0
	bestX, bestY := 0, 0

	for y := 0; y+th <= h; y += step {
		for x := 0; x+tw <= w; x += step {
			if score := scoreAt(x, y); score > best {
				best = score
				bestX, bestY = x, y
			}
		}
	}

	for y := max(0, bestY-step); y <= min(h-th, bestY+step); y++ {
		for x := max(0, bestX-step); x <= min(w-tw, bestX+step); x++ {
			if score := scoreAt(x, y); score > best {
				best = score
				bestX, bestY = x, y
			}
		}
	}

	return best, bestX, bestY
}
