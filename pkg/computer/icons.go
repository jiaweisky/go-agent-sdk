package computer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
)

// PickResult reports the icons that were clicked, in order.
type PickResult struct {
	Icons      []Point   `json:"icons"`
	Scores     []float64 `json:"scores"`
	Image      Rect      `json:"image"`
	Templates  []Rect    `json:"templates,omitempty"`
	Auto       bool      `json:"auto,omitempty"`
	Confidence float64   `json:"confidence"`
	Clicked    bool      `json:"clicked"`
	Confirmed  bool      `json:"confirmed"`
	Confirm    *Point    `json:"confirm,omitempty"`
	Status     string    `json:"status,omitempty"`
	Message    string    `json:"message,omitempty"`
	Hint       string    `json:"hint,omitempty"`
}

// PickIcons matches the title template icons inside imageRegion and clicks the
// matches in order, then submits through the confirm button. When confirm is
// nil the button is looked up in the accessibility tree.
func (c *Controller) PickIcons(ctx context.Context, templates []Rect, imageRegion Rect,
	confirm *Point) (*PickResult, error) {
	captured, err := c.captureScreenshot(ctx)
	if err != nil {
		return nil, err
	}

	defer captured.close()

	return c.pickIconsCaptured(ctx, captured, templates, imageRegion, confirm)
}

func (c *Controller) pickIconsCaptured(ctx context.Context, captured *capturedScreenshot,
	templates []Rect, imageRegion Rect, confirm *Point) (*PickResult, error) {

	if len(templates) == 0 {
		return nil, errors.New("computer: no icon templates")
	}

	shot := captured.shot
	img := captured.img

	if shot.Window == nil || shot.Scale <= 0 {
		return nil, fmt.Errorf("computer: screenshot has no window mapping")
	}

	region := img.clampBounds(imageBounds(imageRegion, shot.Window, shot.Scale))
	if region.W() < 20 || region.H() < 20 {
		return nil, fmt.Errorf("computer: icon image region too small")
	}

	result := &PickResult{Confidence: 1, Image: imageRegion}

	photo := img.crop(region)
	photoEdge := edgeMagnitude(photo.graySlice(), photo.W, photo.H)

	for _, templateRect := range templates {
		templateBounds := img.clampBounds(imageBounds(templateRect, shot.Window, shot.Scale))
		template := img.crop(templateBounds)
		if template.W < 4 || template.H < 4 {
			return nil, fmt.Errorf("computer: icon template too small")
		}

		bestScore := -1.0
		bestX, bestY := 0, 0
		bestW, bestH := template.W, template.H

		for _, scale := range []float64{1, 1.25, 1.5, 1.75, 2, 2.25, 2.5} {
			scaled := resizeNearest(template, int(math.Round(float64(template.W)*scale)),
				int(math.Round(float64(template.H)*scale)))
			if scaled.W > region.W() || scaled.H > region.H() {
				continue
			}

			scaledEdge := edgeMagnitude(scaled.graySlice(), scaled.W, scaled.H)
			score, x, y := nccGray(photoEdge, photo.W, photo.H, scaledEdge, scaled.W, scaled.H, 3)
			if score > bestScore {
				bestScore = score
				bestX = region.X0 + x
				bestY = region.Y0 + y
				bestW, bestH = scaled.W, scaled.H
			}
		}

		if bestScore < 0.2 {
			if bestScore < result.Confidence {
				result.Confidence = bestScore
			}

			result.Icons = append(result.Icons,
				globalPoint(shot.Window, shot.Scale, bestX+bestW/2, bestY+bestH/2))
			result.Scores = append(result.Scores, bestScore)
			result.Status = "low_confidence"
			result.Hint = fmt.Sprintf("icon %d matched only %.2f; tighten the template box to the icon glyph, "+
				"expand the image region, or click the icons visually", len(result.Icons), bestScore)

			return result, nil
		}

		result.Icons = append(result.Icons,
			globalPoint(shot.Window, shot.Scale, bestX+bestW/2, bestY+bestH/2))
		result.Scores = append(result.Scores, bestScore)

		if bestScore < result.Confidence {
			result.Confidence = bestScore
		}
	}

	for _, icon := range result.Icons {
		if err := c.Synthesize(ctx, SyntheticEvent{Kind: "click", X: icon.X, Y: icon.Y}); err != nil {
			return nil, err
		}
	}

	result.Clicked = true

	if ok, hint := c.verifyIconSelection(ctx, result.Icons); !ok {
		result.Status = "selection_unverified"
		result.Hint = hint

		return result, nil
	}

	if confirm == nil {
		if point, ok := c.findConfirmButton(ctx); ok {
			confirm = &point
		} else if local, ok := detectConfirmBelow(img, region); ok {
			point := globalPoint(shot.Window, shot.Scale, local.X, local.Y)
			confirm = &point
		}
	}

	if confirm != nil {
		if err := c.Synthesize(ctx, SyntheticEvent{Kind: "click", X: confirm.X, Y: confirm.Y}); err != nil {
			return nil, err
		}

		result.Confirmed = true
		result.Confirm = confirm
	}

	if !result.Confirmed {
		result.Status = "unconfirmed"
		result.Hint = "icons were clicked but no confirm button was found; click confirm to submit"
	}

	return result, nil
}

// verifyIconSelection checks the green numbered badges that ordered-icon
// captchas show after a click. When badges are visible near some clicks but not
// all, the selection is incomplete; the tool must not confirm and refresh the
// whole captcha.
func (c *Controller) verifyIconSelection(ctx context.Context, icons []Point) (bool, string) {
	if len(icons) == 0 {
		return true, ""
	}

	captured, err := c.captureScreenshot(ctx)
	if err != nil {
		return true, ""
	}

	defer captured.close()

	if captured.shot.Window == nil || captured.shot.Scale <= 0 {
		return true, ""
	}

	centers := greenBadgeCenters(captured.img)
	if len(centers) == 0 {
		return true, ""
	}

	radius := 45 * captured.shot.Scale
	matched := make([]bool, len(icons))
	any := false

	for _, center := range centers {
		for i, icon := range icons {
			px := float64(center.X) - (float64(icon.X)-captured.shot.Window.X)*captured.shot.Scale
			py := float64(center.Y) - (float64(icon.Y)-captured.shot.Window.Y)*captured.shot.Scale

			if math.Hypot(px, py) <= radius {
				matched[i] = true
				any = true
			}
		}
	}

	if !any {
		return true, ""
	}

	missing := 0
	for _, ok := range matched {
		if !ok {
			missing++
		}
	}

	if missing == 0 {
		return true, ""
	}

	return false, fmt.Sprintf("green selection badges were detected but not near %d of %d clicked icons; "+
		"do not confirm yet. Verify the click coordinates/template matches, or click the missing icons manually",
		missing, len(icons))
}

func greenBadgeCenters(img *rgbImage) []Point {
	mask := make([]bool, img.W*img.H)
	for y := 0; y < img.H; y++ {
		for x := 0; x < img.W; x++ {
			r, g, b := img.at(x, y)
			mask[y*img.W+x] = g > 150 && g > r+35 && g > b+35
		}
	}

	var centers []Point
	for _, blob := range componentsMask(img.W, img.H, mask) {
		if blob.Area < 80 || blob.Area > 5000 {
			continue
		}

		w, h := blob.W(), blob.H()
		if w < 10 || h < 10 || w > 90 || h > 90 {
			continue
		}

		if aspect := float64(w) / float64(h); aspect < 0.5 || aspect > 2 {
			continue
		}

		centers = append(centers, Point{X: int(blob.CX()), Y: int(blob.CY())})
	}

	return centers
}

// findConfirmButton locates the visible confirm/submit button and returns its
// center in global points.
func (c *Controller) findConfirmButton(ctx context.Context) (Point, bool) {
	scene, err := c.observeTarget(ctx)
	if err != nil {
		return Point{}, false
	}

	words := []string{"确认", "确定", "提交", "完成", "confirm", "submit", "verify"}

	var point Point
	found := false

	scene.Walk(func(node *Node) {
		if found || !strings.Contains(strings.ToLower(node.Role), "button") {
			return
		}

		label := strings.ToLower(node.Name + " " + node.Value + " " + node.Semantic)
		if !containsAny(label, words) {
			return
		}

		point = Point{
			X: int(node.Bounds.X + node.Bounds.W/2),
			Y: int(node.Bounds.Y + node.Bounds.H/2),
		}
		found = true
	})

	return point, found
}

func resizeNearest(src *rgbImage, w, h int) *rgbImage {
	if w <= 0 || h <= 0 {
		return &rgbImage{}
	}

	dst := &rgbImage{W: w, H: h, Pix: make([]uint8, w*h*3)}

	for y := 0; y < h; y++ {
		sy := int(float64(y) * float64(src.H) / float64(h))
		for x := 0; x < w; x++ {
			sx := int(float64(x) * float64(src.W) / float64(w))
			si := (sy*src.W + sx) * 3
			di := (y*w + x) * 3
			copy(dst.Pix[di:di+3], src.Pix[si:si+3])
		}
	}

	return dst
}
