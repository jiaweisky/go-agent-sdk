package computer

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"strconv"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	gridSpacing   = 200
	gridLabelStep = 400

	// modelScreenshotMaxSide bounds the long side sent to the model. A full
	// desktop capture is several megabytes; inline as a data URL it floods the
	// context window (one 2.4k screenshot alone triggers repeated compaction).
	modelScreenshotMaxSide = 1400
	modelScreenshotQuality = 82
)

var (
	gridLineColor  = color.RGBA{R: 255, G: 60, B: 60, A: 255}
	gridLabelColor = color.RGBA{R: 255, G: 235, B: 40, A: 255}
	gridLabelBack  = color.RGBA{R: 0, G: 0, B: 0, A: 200}
)

// buildModelScreenshot prepares a screenshot for a vision model: it downscales
// the long side to modelScreenshotMaxSide, draws a labeled pixel grid, and
// encodes JPEG. Coordinates are in the returned image, so imageX/imageY still
// map through window.x + pixel/scale when scale reflects the returned width.
func buildModelScreenshot(data []byte) (out []byte, mime string, width, height int, ok bool) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, 0, false
	}

	bounds := src.Bounds()
	sourceWidth, sourceHeight := bounds.Dx(), bounds.Dy()
	if sourceWidth <= 0 || sourceHeight <= 0 {
		return nil, "", 0, 0, false
	}

	targetWidth, targetHeight := sourceWidth, sourceHeight
	if longest := max(sourceWidth, sourceHeight); longest > modelScreenshotMaxSide {
		scale := float64(modelScreenshotMaxSide) / float64(longest)
		targetWidth = max(1, int(math.Round(float64(sourceWidth)*scale)))
		targetHeight = max(1, int(math.Round(float64(sourceHeight)*scale)))
	}

	dst := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	if targetWidth == sourceWidth && targetHeight == sourceHeight {
		draw.Draw(dst, dst.Bounds(), src, bounds.Min, draw.Src)
	} else {
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, xdraw.Src, nil)
	}

	drawGrid(dst)

	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, dst, &jpeg.Options{Quality: modelScreenshotQuality}); err != nil {
		return nil, "", 0, 0, false
	}

	return buffer.Bytes(), "image/jpeg", targetWidth, targetHeight, true
}

func drawGrid(dst *image.RGBA) {
	width, height := dst.Bounds().Dx(), dst.Bounds().Dy()

	line := image.NewUniform(gridLineColor)
	for x := gridSpacing; x < width; x += gridSpacing {
		draw.Draw(dst, image.Rect(x, 0, x+1, height), line, image.Point{}, draw.Src)
	}
	for y := gridSpacing; y < height; y += gridSpacing {
		draw.Draw(dst, image.Rect(0, y, width, y+1), line, image.Point{}, draw.Src)
	}

	face := basicfont.Face7x13
	for x := 0; x < width; x += gridLabelStep {
		drawGridLabel(dst, face, strconv.Itoa(x), x+2, 12)
	}
	for y := gridLabelStep; y < height; y += gridLabelStep {
		drawGridLabel(dst, face, strconv.Itoa(y), 2, y+12)
	}
}

func drawGridLabel(dst *image.RGBA, face font.Face, text string, x, y int) {
	advance := font.MeasureString(face, text).Ceil()
	metrics := face.Metrics()
	top := y - metrics.Ascent.Ceil()
	height := (metrics.Ascent + metrics.Descent).Ceil()

	bounds := dst.Bounds()
	if x+advance+2 > bounds.Dx() {
		x = bounds.Dx() - advance - 2
	}
	if x < 0 {
		x = 0
	}
	if top < 0 {
		top = 0
	}

	draw.Draw(dst, image.Rect(x-1, top-1, x+advance+1, top+height+1),
		image.NewUniform(gridLabelBack), image.Point{}, draw.Over)

	drawer := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(gridLabelColor),
		Face: face,
		Dot:  fixed.P(x, top+metrics.Ascent.Ceil()),
	}
	drawer.DrawString(text)
}
