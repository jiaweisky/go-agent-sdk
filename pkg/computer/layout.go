package computer

import (
	"context"
	"fmt"
	"os"
)

// capturedScreenshot is a decoded target-window screenshot.
type capturedScreenshot struct {
	img  *rgbImage
	shot ScreenshotResult
}

func (c *Controller) captureScreenshot(ctx context.Context) (*capturedScreenshot, error) {
	shot, err := c.Screenshot(ctx)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(shot.Path)
	if err != nil {
		os.Remove(shot.Path)

		return nil, err
	}

	img, err := decodeRGB(data)
	if err != nil {
		os.Remove(shot.Path)

		return nil, fmt.Errorf("computer: decode screenshot: %w", err)
	}

	return &capturedScreenshot{img: img, shot: shot}, nil
}

func (c *capturedScreenshot) close() {
	os.Remove(c.shot.Path)
}

func (c *capturedScreenshot) globalRect(b imgBounds) Rect {
	if c.shot.Window == nil || c.shot.Scale <= 0 {
		return Rect{}
	}

	return Rect{
		X: c.shot.Window.X + float64(b.X0)/c.shot.Scale,
		Y: c.shot.Window.Y + float64(b.Y0)/c.shot.Scale,
		W: float64(b.W()) / c.shot.Scale,
		H: float64(b.H()) / c.shot.Scale,
	}
}

// busy reports whether a pixel belongs to content rather than a plain light
// background. It is used to find the captcha card and the puzzle image.
func busyPixel(r, g, b int) bool {
	hi := max(r, max(g, b))
	lo := min(r, min(g, b))

	return hi-lo > 18 || hi < 205
}

// detectCaptchaCard locates the bright modal card that holds the captcha. A
// dimmed page backdrop makes the card the largest bright component that does
// not touch the window edges. When the target is the captcha window itself,
// the whole window is returned.
func detectCaptchaCard(img *rgbImage) imgBounds {
	full := imgBounds{X0: 0, Y0: 0, X1: img.W, Y1: img.H}

	mask := make([]bool, img.W*img.H)
	for y := 0; y < img.H; y++ {
		for x := 0; x < img.W; x++ {
			r, g, b := img.at(x, y)
			mask[y*img.W+x] = r > 232 && g > 232 && b > 232 && max(r, max(g, b))-min(r, min(g, b)) < 16
		}
	}

	edgeX := img.W / 30
	edgeY := img.H / 30
	areaTotal := img.W * img.H

	best := imgBlob{}
	found := false

	for _, blob := range componentsMask(img.W, img.H, mask) {
		if blob.X0 < edgeX || blob.Y0 < edgeY || blob.X1 > img.W-edgeX || blob.Y1 > img.H-edgeY {
			continue
		}

		area := blob.Area
		if area < areaTotal/40 {
			continue
		}

		w, h := blob.W(), blob.H()
		aspect := float64(w) / float64(h)
		if w < img.W/4 || h < img.H/8 || aspect < 0.4 || aspect > 2.5 {
			continue
		}

		if !found || area > best.Area {
			best = blob
			found = true
		}
	}

	if !found {
		return full
	}

	return imgBounds{X0: best.X0, Y0: best.Y0, X1: best.X1 + 1, Y1: best.Y1 + 1}
}

// detectPuzzlePhoto finds the large, horizontally wide content band inside
// search. It prefers the largest such band, which is the puzzle photo rather
// than the title row or the confirm button.
func detectPuzzlePhoto(img *rgbImage, search imgBounds) (imgBounds, bool) {
	search = img.clampBounds(search)
	w, h := search.W(), search.H()
	if w < 40 || h < 40 {
		return imgBounds{}, false
	}

	step := 2
	rows := make([]int, h)
	for y := 0; y < h; y++ {
		count := 0
		for x := 0; x < w; x += step {
			r, g, b := img.at(search.X0+x, search.Y0+y)
			if busyPixel(r, g, b) {
				count++
			}
		}

		rows[y] = count
	}

	threshold := max(1, (w/step)*12/100)

	type band struct{ y0, y1 int }
	var bands []band
	start := -1
	for y := 0; y < h; y++ {
		busy := rows[y] >= threshold
		if busy && start < 0 {
			start = y
		}
		if !busy && start >= 0 {
			bands = append(bands, band{start, y})
			start = -1
		}
	}
	if start >= 0 {
		bands = append(bands, band{start, h})
	}

	best := imgBounds{}
	bestArea := 0
	found := false

	for _, b := range bands {
		bandH := b.y1 - b.y0
		if bandH < h/8 || bandH > h {
			continue
		}

		colStep := 2
		minX, maxX := w, -1
		for x := 0; x < w; x += colStep {
			count := 0
			for y := b.y0; y < b.y1; y += step {
				r, g, bl := img.at(search.X0+x, search.Y0+y)
				if busyPixel(r, g, bl) {
					count++
				}
			}
			if count >= max(1, (bandH/step)*10/100) {
				minX = min(minX, x)
				maxX = max(maxX, x)
			}
		}

		if maxX-minX < w*30/100 {
			continue
		}

		width := maxX - minX + 1
		height := b.y1 - b.y0
		area := width * height

		if width < 3*height/2 || height > 5*width {
			continue
		}

		if !found || area > bestArea {
			best = imgBounds{
				X0: search.X0 + minX,
				Y0: search.Y0 + b.y0,
				X1: search.X0 + maxX + 1,
				Y1: search.Y0 + b.y1,
			}
			bestArea = area
			found = true
		}
	}

	return best, found
}

// detectSequenceTemplates finds the small icon glyphs in the row immediately
// above the puzzle image. Multi-part glyphs (for example a building whose
// columns are separate strokes) are merged into one template.
func detectSequenceTemplates(img *rgbImage, image imgBounds) []imgBounds {
	bandTop := max(0, image.Y0-max(48, image.H()/2))
	bandBottom := max(0, image.Y0-2)
	if bandBottom <= bandTop {
		return nil
	}

	b := imgBounds{X0: max(0, image.X0), Y0: bandTop, X1: min(img.W, image.X1), Y1: bandBottom}
	blobs := components(img, b, func(r, g, bl int) bool {
		hi := max(r, max(g, bl))
		lo := min(r, min(g, bl))

		return hi < 170 || hi-lo > 45
	})

	var glyphs []imgBlob
	for _, blob := range blobs {
		w, h := blob.W(), blob.H()
		area := blob.Area
		if area < 24 || w < 6 || h < 6 || w > image.W()/3 || h > image.H()/2 {
			continue
		}

		if aspect := float64(w) / float64(h); aspect < 0.25 || aspect > 4 {
			continue
		}

		blob.X0 += b.X0
		blob.X1 += b.X0
		blob.Y0 += b.Y0
		blob.Y1 += b.Y0
		glyphs = append(glyphs, blob)
	}

	if len(glyphs) == 0 {
		return nil
	}

	// The sequence row is the glyph group closest to the image. Group by
	// vertical overlap so multi-stroke glyphs stay together while the hint
	// text (higher up) remains a separate group.
	type rowGroup struct {
		blobs  []imgBlob
		y0, y1 int
	}

	var groups []rowGroup
	for _, g := range glyphs {
		placed := false
		for i := range groups {
			overlap := min(groups[i].y1, g.Y1) - max(groups[i].y0, g.Y0)
			smallest := min(groups[i].y1-groups[i].y0, g.Y1-g.Y0)

			if overlap >= max(2, smallest*3/10) {
				groups[i].blobs = append(groups[i].blobs, g)
				groups[i].y0 = min(groups[i].y0, g.Y0)
				groups[i].y1 = max(groups[i].y1, g.Y1)
				placed = true

				break
			}
		}
		if !placed {
			groups = append(groups, rowGroup{blobs: []imgBlob{g}, y0: g.Y0, y1: g.Y1})
		}
	}

	var row []imgBlob
	rowY := -1.0
	for _, group := range groups {
		if len(group.blobs) == 0 {
			continue
		}

		cy := float64(group.y0+group.y1) / 2
		if cy > rowY {
			row = group.blobs
			rowY = cy
		}
	}

	if len(row) == 0 {
		return nil
	}

	// Merge strokes separated by a small horizontal gap into one icon.
	rowTop, rowBottom := row[0].Y0, row[0].Y1
	for _, g := range row {
		rowTop = min(rowTop, g.Y0)
		rowBottom = max(rowBottom, g.Y1)
	}

	gap := max(4, (rowBottom-rowTop)/4)

	sortBlobsByX(row)
	type run struct {
		blobs  []imgBlob
		x0, x1 int
		y0, y1 int
	}
	var runs []run
	for _, g := range row {
		if len(runs) == 0 || g.X0-runs[len(runs)-1].x1 > gap {
			runs = append(runs, run{blobs: []imgBlob{g}, x0: g.X0, x1: g.X1, y0: g.Y0, y1: g.Y1})
			continue
		}

		last := &runs[len(runs)-1]
		last.blobs = append(last.blobs, g)
		last.x0 = min(last.x0, g.X0)
		last.x1 = max(last.x1, g.X1)
		last.y0 = min(last.y0, g.Y0)
		last.y1 = max(last.y1, g.Y1)
	}

	var templates []imgBounds
	for _, r := range runs {
		w, h := r.x1-r.x0+1, r.y1-r.y0+1
		if w < 8 || h < 8 || w > image.W()/3 || h > image.H()/2 {
			continue
		}

		if aspect := float64(w) / float64(h); aspect < 0.35 || aspect > 3 {
			continue
		}

		templates = append(templates, imgBounds{
			X0: max(0, r.x0-2),
			Y0: max(0, r.y0-2),
			X1: min(img.W, r.x1+3),
			Y1: min(img.H, r.y1+3),
		})
	}

	if len(templates) >= 2 {
		left := templates[:0]
		for _, t := range templates {
			if t.X0 < image.X0+image.W()/2 {
				left = append(left, t)
			}
		}
		if len(left) >= 2 {
			templates = left
		}
	}

	return templates
}

// detectConfirmBelow finds a wide saturated button under the puzzle image.
func detectConfirmBelow(img *rgbImage, image imgBounds) (Point, bool) {
	y0 := image.Y1 + 4
	y1 := min(img.H, image.Y1+image.H())
	if y1 <= y0 {
		return Point{}, false
	}

	b := imgBounds{X0: image.X0, Y0: y0, X1: image.X1, Y1: y1}
	blobs := components(img, b, func(r, g, bl int) bool {
		return bl > r+30 && bl > 110
	})

	best := imgBlob{}
	found := false
	for _, blob := range blobs {
		w, h := blob.W(), blob.H()
		if w < image.W()/2 || h < 12 || h > image.H()/2 {
			continue
		}

		if !found || blob.Area > best.Area {
			best = blob
			found = true
		}
	}

	if !found {
		return Point{}, false
	}

	return Point{X: b.X0 + int(best.CX()), Y: b.Y0 + int(best.CY())}, true
}

func (c *Controller) detectCaptchaImage(ctx context.Context, dialog *Rect) (Rect, error) {
	captured, err := c.captureScreenshot(ctx)
	if err != nil {
		return Rect{}, err
	}

	defer captured.close()

	if captured.shot.Window == nil || captured.shot.Scale <= 0 {
		return Rect{}, fmt.Errorf("computer: screenshot has no window mapping")
	}

	var search imgBounds
	if dialog != nil {
		search = captured.img.clampBounds(imageBounds(*dialog, captured.shot.Window, captured.shot.Scale))
	} else {
		search = detectCaptchaCard(captured.img)
	}

	bounds, ok := detectPuzzlePhoto(captured.img, search)
	if !ok {
		return Rect{}, &DetectionError{
			Stage:  "puzzle image detection",
			Region: captured.globalRect(search),
			Detail: "no wide puzzle-photo band was found",
			Hint:   "pass the captcha dialog rectangle, or the puzzle image rectangle explicitly",
		}
	}

	return captured.globalRect(bounds), nil
}

// PickIconsAuto detects the puzzle image, the title icon sequence, and the
// confirm button, then solves the icon captcha. Passing dialog narrows the
// search to the captcha modal; passing confirm overrides auto-detection.
func (c *Controller) PickIconsAuto(ctx context.Context, dialog *Rect, confirm *Point) (*PickResult, error) {
	captured, err := c.captureScreenshot(ctx)
	if err != nil {
		return nil, err
	}

	defer captured.close()

	if captured.shot.Window == nil || captured.shot.Scale <= 0 {
		return nil, fmt.Errorf("computer: screenshot has no window mapping")
	}

	var search imgBounds
	if dialog != nil {
		search = captured.img.clampBounds(imageBounds(*dialog, captured.shot.Window, captured.shot.Scale))
	} else {
		search = detectCaptchaCard(captured.img)
	}

	image, ok := detectPuzzlePhoto(captured.img, search)
	if !ok {
		return &PickResult{
			Status: "detection_failed",
			Hint:   "no puzzle photo was found; pass the captcha dialog or image rectangle explicitly",
		}, nil
	}

	templates := detectSequenceTemplates(captured.img, image)
	if len(templates) < 2 {
		return &PickResult{
			Status: "detection_failed",
			Image:  captured.globalRect(image),
			Hint:   "no title icon row was found above the puzzle image; pass the icons and image explicitly",
		}, nil
	}

	region := captured.globalRect(image)
	globalTemplates := make([]Rect, 0, len(templates))
	for _, template := range templates {
		globalTemplates = append(globalTemplates, captured.globalRect(template))
	}

	result, err := c.pickIconsCaptured(ctx, captured, globalTemplates, region, confirm)
	if err != nil {
		return nil, err
	}

	result.Auto = true
	result.Templates = globalTemplates

	return result, nil
}

func componentsMask(w, h int, mask []bool) []imgBlob {
	seen := make([]bool, w*h)
	var blobs []imgBlob
	stack := make([]int, 0, 64)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			index := y*w + x
			if seen[index] || !mask[index] {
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
				blob.X0 = min(blob.X0, cx)
				blob.Y0 = min(blob.Y0, cy)
				blob.X1 = max(blob.X1, cx)
				blob.Y1 = max(blob.Y1, cy)

				for _, next := range [4]int{cur - 1, cur + 1, cur - w, cur + w} {
					if next < 0 || next >= w*h || seen[next] || !mask[next] {
						continue
					}

					nx, ny := next%w, next/w
					if absInt(nx-cx)+absInt(ny-cy) != 1 {
						continue
					}

					seen[next] = true
					stack = append(stack, next)
				}
			}

			blobs = append(blobs, blob)
		}
	}

	return blobs
}

func sortBlobsByX(blobs []imgBlob) {
	for i := 1; i < len(blobs); i++ {
		for j := i; j > 0 && blobs[j].X0 < blobs[j-1].X0; j-- {
			blobs[j], blobs[j-1] = blobs[j-1], blobs[j]
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}

	return v
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}

	return v
}
