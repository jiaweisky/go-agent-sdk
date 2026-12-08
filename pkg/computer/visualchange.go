package computer

import (
	"bytes"
	"context"
	"image"
	"time"

	xdraw "golang.org/x/image/draw"
)

const (
	captureChangeThreshold = 0.02
	captureChangeSettle    = 250 * time.Millisecond
	changeThumbWidth       = 64
	changeThumbHeight      = 36
)

// visualChanged captures the target again after a short settle and reports
// whether the visible screen differs from the previous screenshot. A nil bool
// means the change could not be measured (no previous image or capture failed),
// so callers must not treat it as "no change".
func (c *Controller) visualChanged(ctx context.Context, previous *ScreenshotResult) (*bool, float64) {
	if previous == nil || len(previous.imageData) == 0 {
		return nil, 0
	}

	select {
	case <-ctx.Done():
		return nil, 0
	case <-time.After(captureChangeSettle):
	}

	c.mu.Lock()
	data, _, _, _, _, err := c.captureLocked(ctx)
	c.mu.Unlock()
	if err != nil || len(data) == 0 {
		return nil, 0
	}

	ratio := imageDifference(previous.imageData, data)
	if ratio < 0 {
		return nil, 0
	}

	changed := ratio >= captureChangeThreshold
	return &changed, ratio
}

// imageDifference returns the mean absolute grayscale difference of two encoded
// images on a fixed thumbnail, normalized to 0..1, or -1 if either cannot decode.
func imageDifference(a, b []byte) float64 {
	first, err := grayThumb(a)
	if err != nil {
		return -1
	}
	second, err := grayThumb(b)
	if err != nil {
		return -1
	}
	if len(first) != len(second) || len(first) == 0 {
		return -1
	}

	total := 0
	for i := range first {
		diff := int(first[i]) - int(second[i])
		if diff < 0 {
			diff = -diff
		}
		total += diff
	}

	return float64(total) / float64(len(first)) / 255.0
}

func grayThumb(data []byte) ([]uint8, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	dst := image.NewGray(image.Rect(0, 0, changeThumbWidth, changeThumbHeight))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)

	return dst.Pix, nil
}
