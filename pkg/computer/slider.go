package computer

import (
	"context"
	"fmt"
	"math"
	"os"
)

// SliderResult describes a solved slider puzzle.
type SliderResult struct {
	Piece      Point   `json:"piece"`
	Gap        Point   `json:"gap"`
	From       Point   `json:"from"`
	To         Point   `json:"to"`
	DeltaPx    int     `json:"deltaPx"`
	Gain       float64 `json:"gain"`
	Region     Rect    `json:"region"`
	Track      *Rect   `json:"track,omitempty"`
	Auto       bool    `json:"auto,omitempty"`
	Confidence float64 `json:"confidence"`
	Dragged    bool    `json:"dragged"`
	Status     string  `json:"status,omitempty"`
	Message    string  `json:"message,omitempty"`
	Hint       string  `json:"hint,omitempty"`
}

// DetectionError reports which detection stage failed and how to retry.
type DetectionError struct {
	Stage  string
	Region Rect
	Detail string
	Hint   string
}

func (e *DetectionError) Error() string {
	return fmt.Sprintf("computer: %s failed (region %.0f,%.0f %.0fx%.0f): %s; hint: %s",
		e.Stage, e.Region.X, e.Region.Y, e.Region.W, e.Region.H, e.Detail, e.Hint)
}

// SliderTarget detects the puzzle piece/gap and the slider geometry, returning
// the thumb start and target points. It does not drag.
func (c *Controller) SliderTarget(ctx context.Context, region Rect) (*SliderResult, error) {
	return c.sliderTarget(ctx, region, nil)
}

// SliderTargetTrack is SliderTarget with an explicit slider bar region.
func (c *Controller) SliderTargetTrack(ctx context.Context, region, track Rect) (*SliderResult, error) {
	return c.sliderTarget(ctx, region, &track)
}

func (c *Controller) sliderTarget(ctx context.Context, region Rect, track *Rect) (*SliderResult, error) {
	shot, img, bounds, err := c.sliderScreenshot(ctx, region)
	if err != nil {
		return nil, err
	}

	photo := img.crop(bounds)
	piece, gap, confidence, ok := findPieceGap(photo)
	if !ok {
		return nil, &DetectionError{
			Stage:  "piece/gap detection",
			Region: region,
			Detail: fmt.Sprintf("no matching bright blob pair in the %dx%d photo crop", photo.W, photo.H),
			Hint: "pass `piece` and `gap` points measured from the screenshot, or a tighter image " +
				"region containing only the puzzle photo; refresh if the puzzle changed",
		}
	}

	return c.sliderResult(shot, img, bounds, piece, gap, track, confidence, gap.CX()-piece.CX())
}

// SliderTargetPoints computes the drag from explicit piece and gap centres. It
// uses the gap blob around the point only to size the item; the centres come
// from the caller. This covers outline/ghost pieces that the bright-blob pair
// detector cannot match.
func (c *Controller) SliderTargetPoints(ctx context.Context, region Rect, track *Rect,
	piece, gap Point) (*SliderResult, error) {
	shot, img, bounds, err := c.sliderScreenshot(ctx, region)
	if err != nil {
		return nil, err
	}

	photo := img.crop(bounds)

	gx := int(math.Round((float64(gap.X)-shot.Window.X)*shot.Scale)) - bounds.X0
	gy := int(math.Round((float64(gap.Y)-shot.Window.Y)*shot.Scale)) - bounds.Y0
	px := int(math.Round((float64(piece.X)-shot.Window.X)*shot.Scale)) - bounds.X0
	py := int(math.Round((float64(piece.Y)-shot.Window.Y)*shot.Scale)) - bounds.Y0

	if gx < 0 || gy < 0 || gx >= photo.W || gy >= photo.H {
		return nil, &DetectionError{
			Stage:  "gap point",
			Region: region,
			Detail: fmt.Sprintf("gap (%d,%d) is outside the %dx%d photo crop", gap.X, gap.Y, photo.W, photo.H),
			Hint:   "pass a `gap` point inside the puzzle photo, or a wider image region",
		}
	}

	width, height, confidence := photo.W/12, photo.H/8, 0.45
	if blob, ok := findGapBlobAt(photo, gx, gy); ok {
		width, height, confidence = blob.W(), blob.H(), 0.9
	}

	pieceBlob := imgBlob{X0: px - width/2, Y0: py - height/2, X1: px + width/2 - 1, Y1: py + height/2 - 1}
	gapBlob := imgBlob{X0: gx - width/2, Y0: gy - height/2, X1: gx + width/2 - 1, Y1: gy + height/2 - 1}

	return c.sliderResult(shot, img, bounds, pieceBlob, gapBlob, track, confidence, float64(gx-px))
}

func (c *Controller) sliderScreenshot(ctx context.Context, region Rect) (
	ScreenshotResult, *rgbImage, imgBounds, error) {
	shot, err := c.Screenshot(ctx)
	if err != nil {
		return ScreenshotResult{}, nil, imgBounds{}, err
	}

	defer os.Remove(shot.Path)

	if shot.Window == nil || shot.Scale <= 0 {
		return ScreenshotResult{}, nil, imgBounds{}, fmt.Errorf("computer: screenshot has no window mapping")
	}

	data, err := os.ReadFile(shot.Path)
	if err != nil {
		return ScreenshotResult{}, nil, imgBounds{}, err
	}

	img, err := decodeRGB(data)
	if err != nil {
		return ScreenshotResult{}, nil, imgBounds{}, fmt.Errorf("computer: decode screenshot: %w", err)
	}

	bounds := img.clampBounds(imageBounds(region, shot.Window, shot.Scale))
	if bounds.W() < 40 || bounds.H() < 40 {
		return ScreenshotResult{}, nil, imgBounds{}, fmt.Errorf("computer: puzzle region too small")
	}

	return shot, img, bounds, nil
}

func findGapBlobAt(photo *rgbImage, x, y int) (imgBlob, bool) {
	best := imgBlob{}
	bestDistance := 1 << 30
	found := false

	for _, blob := range findGapCandidates(photo) {
		if blob.W() > photo.W/3 || blob.H() > photo.H/3 {
			continue
		}

		cx, cy := int(blob.CX()), int(blob.CY())
		distance := absInt(cx-x) + absInt(cy-y)
		if !found || distance < bestDistance {
			best = blob
			bestDistance = distance
			found = true
		}
	}

	if found && bestDistance < photo.W/4 {
		return best, true
	}

	return findBlobNear(photo, x, y)
}

func findBlobNear(photo *rgbImage, x, y int) (imgBlob, bool) {
	radiusX := max(24, photo.W/6)
	radiusY := max(24, photo.H/6)

	b := imgBounds{
		X0: max(0, x-radiusX),
		Y0: max(0, y-radiusY),
		X1: min(photo.W, x+radiusX),
		Y1: min(photo.H, y+radiusY),
	}

	blobs := components(photo, b, func(r, g, bl int) bool {
		v := max(r, max(g, bl))
		s := v - min(r, min(g, bl))

		return v >= 150 && s <= 75
	})

	best := imgBlob{}
	bestDistance := 1 << 30
	found := false

	for _, blob := range blobs {
		if blob.Area < 24 || blob.W() < 6 || blob.H() < 6 {
			continue
		}

		cx, cy := b.X0+int(blob.CX()), b.Y0+int(blob.CY())
		distance := absInt(cx-x) + absInt(cy-y)
		if !found || distance < bestDistance {
			best = blob
			bestDistance = distance
			found = true
		}
	}

	return best, found
}

func (c *Controller) sliderResult(shot ScreenshotResult, img *rgbImage, bounds imgBounds,
	piece, gap imgBlob, track *Rect, confidence, deltaPx float64) (*SliderResult, error) {

	var thumb imgBlob
	trackStart, trackEnd := 0, 0
	found := false

	if track != nil {
		trackBounds := img.clampBounds(imageBounds(*track, shot.Window, shot.Scale))
		thumb, found = findBlueThumb(img, trackBounds.X0, trackBounds.X1, trackBounds.Y0, trackBounds.Y1)
		trackStart, trackEnd = trackBounds.X0, trackBounds.X1-1
	} else {
		margin := int(30 * shot.Scale)
		x0 := max(0, bounds.X0-margin)
		x1 := min(img.W, bounds.X1+margin)
		y0 := bounds.Y1
		y1 := min(img.H, bounds.Y1+int(160*shot.Scale))
		thumb, found = findBlueThumb(img, x0, x1, y0, y1)
		if found {
			var trackFound bool
			trackStart, trackEnd, trackFound = findTrack(img, int(thumb.CY()), thumb.X0, thumb.X1)
			if !trackFound {
				// Many sliders draw the groove behind overlaid hint text, so
				// the neutral run is interrupted. The track width matches the
				// puzzle image width; use that instead of failing.
				trackStart, trackEnd = bounds.X0, bounds.X1-1
			}
		}
	}

	piecePoint := globalPoint(shot.Window, shot.Scale, bounds.X0+int(piece.CX()), bounds.Y0+int(piece.CY()))
	gapPoint := globalPoint(shot.Window, shot.Scale, bounds.X0+int(gap.CX()), bounds.Y0+int(gap.CY()))

	if !found {
		stage := "thumb/track detection"
		detail := fmt.Sprintf("piece near (%d,%d) and gap near (%d,%d), but no blue thumb and neutral track were found",
			piecePoint.X, piecePoint.Y, gapPoint.X, gapPoint.Y)
		hint := "pass the track rectangle around the slider bar (include the blue thumb), " +
			"or widen the image region; then retry"

		if track != nil {
			detail = fmt.Sprintf("piece near (%d,%d) and gap near (%d,%d), but the thumb is missing "+
				"inside the given track region %.0f,%.0f %.0fx%.0f",
				piecePoint.X, piecePoint.Y, gapPoint.X, gapPoint.Y, track.X, track.Y, track.W, track.H)
		}

		photoRegion := Rect{
			X: shot.Window.X, Y: shot.Window.Y,
			W: float64(img.W) / shot.Scale, H: float64(img.H) / shot.Scale,
		}

		return nil, &DetectionError{Stage: stage, Region: photoRegion, Detail: detail, Hint: hint}
	}

	pieceWidth := piece.W()
	if gap.W() > pieceWidth {
		pieceWidth = gap.W()
	}
	pieceRange := float64(bounds.W() - pieceWidth)
	thumbTravel := float64((trackEnd - trackStart + 1) - thumb.W())
	if pieceRange <= 0 || thumbTravel <= 0 {
		photoRegion := Rect{
			X: shot.Window.X + float64(bounds.X0)/shot.Scale,
			Y: shot.Window.Y + float64(bounds.Y0)/shot.Scale,
			W: float64(bounds.W()) / shot.Scale, H: float64(bounds.H()) / shot.Scale,
		}

		return nil, &DetectionError{
			Stage:  "slider geometry",
			Region: photoRegion,
			Detail: fmt.Sprintf("piece range %.0f and thumb travel %.0f are not positive "+
				"(piece/gap near %d,%d / %d,%d)",
				pieceRange, thumbTravel, piecePoint.X, piecePoint.Y, gapPoint.X, gapPoint.Y),
			Hint: "tighten the image region to the puzzle photo and pass the track rectangle " +
				"around the slider bar; refresh if the layout changed",
		}
	}

	if deltaPx <= 0 {
		photoRegion := Rect{
			X: shot.Window.X + float64(bounds.X0)/shot.Scale,
			Y: shot.Window.Y + float64(bounds.Y0)/shot.Scale,
			W: float64(bounds.W()) / shot.Scale, H: float64(bounds.H()) / shot.Scale,
		}

		return nil, &DetectionError{
			Stage:  "piece/gap order",
			Region: photoRegion,
			Detail: fmt.Sprintf("detected piece (%d,%d) is not left of gap (%d,%d); "+
				"the pair may be reversed or measured on the wrong shapes",
				piecePoint.X, piecePoint.Y, gapPoint.X, gapPoint.Y),
			Hint: "swap the piece/gap points, tighten the image region to the puzzle photo, " +
				"or refresh the puzzle",
		}
	}

	gain := thumbTravel / pieceRange
	deltaThumb := deltaPx * gain

	fromX := shot.Window.X + thumb.CX()/shot.Scale
	fromY := shot.Window.Y + thumb.CY()/shot.Scale
	toX := fromX + deltaThumb/shot.Scale

	minX := shot.Window.X + (float64(trackStart)+float64(thumb.W())/2)/shot.Scale
	maxX := shot.Window.X + (float64(trackEnd)-float64(thumb.W())/2)/shot.Scale
	toX = math.Max(minX, math.Min(maxX, toX))

	photoRegion := Rect{
		X: shot.Window.X + float64(bounds.X0)/shot.Scale,
		Y: shot.Window.Y + float64(bounds.Y0)/shot.Scale,
		W: float64(bounds.W()) / shot.Scale,
		H: float64(bounds.H()) / shot.Scale,
	}

	trackRect := Rect{
		X: shot.Window.X + float64(trackStart)/shot.Scale,
		Y: shot.Window.Y + (thumb.CY()-float64(thumb.H())/2)/shot.Scale,
		W: float64(trackEnd-trackStart+1) / shot.Scale,
		H: float64(thumb.H()) / shot.Scale,
	}

	result := &SliderResult{
		Piece:      piecePoint,
		Gap:        gapPoint,
		From:       Point{X: int(math.Round(fromX)), Y: int(math.Round(fromY))},
		To:         Point{X: int(math.Round(toX)), Y: int(math.Round(fromY))},
		DeltaPx:    int(math.Round(deltaPx)),
		Gain:       gain,
		Region:     photoRegion,
		Track:      &trackRect,
		Confidence: confidence,
	}

	return result, nil
}

func globalPoint(window *Rect, scale float64, x, y int) Point {
	return Point{
		X: int(math.Round(window.X + float64(x)/scale)),
		Y: int(math.Round(window.Y + float64(y)/scale)),
	}
}

func findPieceGap(photo *rgbImage) (imgBlob, imgBlob, float64, bool) {
	for _, threshold := range []int{160, 130} {
		blobs := components(photo, imgBounds{X0: 0, Y0: 0, X1: photo.W, Y1: photo.H},
			func(r, g, b int) bool {
				v := max(r, max(g, b))
				s := v - min(r, min(g, b))

				return v >= threshold && s <= 55
			})

		candidates := make([]imgBlob, 0, len(blobs))
		for _, blob := range blobs {
			if blob.Area < 60 || blob.W() < 8 || blob.H() < 8 ||
				blob.W() > photo.W/2 || blob.H() > photo.H/2 {
				continue
			}

			candidates = append(candidates, blob)
		}

		bestScore := 0.0
		var bestPiece, bestGap imgBlob
		found := false

		for i := 0; i < len(candidates); i++ {
			for j := i + 1; j < len(candidates); j++ {
				left, right := candidates[i], candidates[j]
				if left.CX() > right.CX() {
					left, right = right, left
				}

				dx := right.CX() - left.CX()
				if dx < float64(photo.W)*0.15 {
					continue
				}

				dy := math.Abs(left.CY() - right.CY())
				if dy > float64(photo.H)*0.2 {
					continue
				}

				widthDelta := math.Abs(float64(left.W()-right.W())) / float64(max(left.W(), right.W()))
				heightDelta := math.Abs(float64(left.H()-right.H())) / float64(max(left.H(), right.H()))
				if widthDelta > 0.6 || heightDelta > 0.6 {
					continue
				}

				score := 1 - dy/(float64(photo.H)*0.2)*0.4 - widthDelta*0.3 - heightDelta*0.3
				if !found || score > bestScore {
					bestScore = score
					bestPiece = left
					bestGap = right
					found = true
				}
			}
		}

		if found {
			return bestPiece, bestGap, math.Max(0, math.Min(1, bestScore)), true
		}
	}

	return findGhostPair(photo)
}

func findBlueThumb(img *rgbImage, x0, x1, y0, y1 int) (imgBlob, bool) {
	x0 = max(0, x0)
	x1 = min(img.W, x1)
	y0 = max(0, y0)
	y1 = min(img.H, y1)

	minX, minY := x1, y1
	maxX, maxY := -1, -1

	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b := img.at(x, y)
			if b < 170 || b-r < 50 || g < 50 || g > 200 {
				continue
			}

			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}

	if maxX < 0 || maxX-minX < 8 || maxY-minY < 8 {
		return imgBlob{}, false
	}

	return imgBlob{X0: minX, Y0: minY, X1: maxX, Y1: maxY, Area: (maxX - minX) * (maxY - minY)}, true
}

func findTrack(img *rgbImage, row, thumbLeft, thumbRight int) (int, int, bool) {
	if row < 0 || row >= img.H {
		return 0, 0, false
	}

	track := func(x int) bool {
		r, g, b := img.at(x, row)
		v := max(r, max(g, b))
		s := v - min(r, min(g, b))

		return s <= 16 && v >= 220 && v <= 252
	}

	start := thumbLeft
	for start > 0 && track(start-1) {
		start--
	}

	end := thumbRight
	for end < img.W-1 && track(end+1) {
		end++
	}

	if start == thumbLeft && end == thumbRight {
		return 0, 0, false
	}

	return start, end, true
}

// findGhostPair handles captchas where the moving piece is an outline/ghost
// rather than a filled bright blob. The gap is found as a flat bright region
// and the piece by matching a bright outline of the same size to its left.
func findGhostPair(photo *rgbImage) (imgBlob, imgBlob, float64, bool) {
	gaps := findGapCandidates(photo)
	if len(gaps) == 0 {
		return imgBlob{}, imgBlob{}, 0, false
	}

	bestPiece := imgBlob{}
	bestGap := imgBlob{}
	bestScore := 0.0
	found := false

	for _, gap := range gaps {
		piece, score, ok := findGhostFor(photo, gap)
		if !ok {
			continue
		}

		if !found || score > bestScore {
			bestPiece, bestGap, bestScore, found = piece, gap, score, true
		}
	}

	if !found {
		return imgBlob{}, imgBlob{}, 0, false
	}

	return bestPiece, bestGap, math.Max(0.3, math.Min(0.8, bestScore)), true
}

func findGapCandidates(photo *rgbImage) []imgBlob {
	gray := photo.graySlice()
	sum, sum2 := integral(gray, photo.W, photo.H)

	radius := 2
	window := float64((2*radius + 1) * (2*radius + 1))

	flat := make([]bool, photo.W*photo.H)
	for y := 0; y < photo.H; y++ {
		for x := 0; x < photo.W; x++ {
			x0, y0 := max(0, x-radius), max(0, y-radius)
			x1, y1 := min(photo.W, x+radius+1), min(photo.H, y+radius+1)

			s := rectSum(sum, photo.W, x0, y0, x1, y1)
			s2 := rectSum(sum2, photo.W, x0, y0, x1, y1)
			n := window
			mean := s / n
			variance := s2/n - mean*mean

			r, g, b := photo.at(x, y)
			v := max(r, max(g, b))
			sat := v - min(r, min(g, b))

			flat[y*photo.W+x] = v >= 165 && sat <= 55 && variance <= 260
		}
	}

	var candidates []imgBlob
	for _, blob := range componentsMask(photo.W, photo.H, flat) {
		if blob.Area < 60 || blob.W() < 8 || blob.H() < 8 ||
			blob.W() > photo.W/2 || blob.H() > photo.H/2 {
			continue
		}

		if dx := float64(blob.W()) / float64(blob.H()); dx < 0.25 || dx > 4 {
			continue
		}

		candidates = append(candidates, blob)
	}

	return candidates
}

func findGhostFor(photo *rgbImage, gap imgBlob) (imgBlob, float64, bool) {
	margin := max(3, gap.W()/8)
	exclude := imgBounds{
		X0: max(0, gap.X0-margin),
		Y0: max(0, gap.Y0-margin),
		X1: min(photo.W, gap.X1+margin+1),
		Y1: min(photo.H, gap.Y1+margin+1),
	}

	mask := make([]bool, photo.W*photo.H)
	for y := 0; y < photo.H; y++ {
		for x := 0; x < photo.W; x++ {
			if x >= exclude.X0 && x < exclude.X1 && y >= exclude.Y0 && y < exclude.Y1 {
				continue
			}

			found := false
			for dy := -1; dy <= 1 && !found; dy++ {
				for dx := -1; dx <= 1 && !found; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || ny < 0 || nx >= photo.W || ny >= photo.H {
						continue
					}

					r, g, b := photo.at(nx, ny)
					v := max(r, max(g, b))
					s := v - min(r, min(g, b))
					found = v >= 145 && s <= 90
				}
			}

			mask[y*photo.W+x] = found
		}
	}

	best := imgBlob{}
	bestScore := 0.0
	found := false

	for _, blob := range componentsMask(photo.W, photo.H, mask) {
		if blob.Area < 20 || blob.W() < 6 || blob.H() < 6 {
			continue
		}

		if blob.CX() >= gap.CX()-float64(photo.W)*0.05 {
			continue
		}

		if abs(blob.CY()-gap.CY()) > float64(gap.H())*0.35 {
			continue
		}

		wRatio := float64(blob.W()) / float64(gap.W())
		hRatio := float64(blob.H()) / float64(gap.H())
		if wRatio < 0.45 || wRatio > 2.2 || hRatio < 0.45 || hRatio > 2.2 {
			continue
		}

		dx := abs(blob.CX() - gap.CX())
		if dx < float64(photo.W)*0.1 {
			continue
		}

		sizeScore := 1 - math.Abs(1-wRatio)*0.5 - math.Abs(1-hRatio)*0.5
		yScore := 1 - abs(blob.CY()-gap.CY())/float64(gap.H())*0.4
		score := sizeScore*0.65 + yScore*0.35

		if !found || score > bestScore {
			best, bestScore, found = blob, score, true
		}
	}

	return best, bestScore, found
}
