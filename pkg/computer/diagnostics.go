package computer

import (
	"fmt"
	"strings"
)

// sliderResultHint returns the detected geometry plus concrete retry parameters
// so the next agent turn can adjust the drag instead of guessing.
func sliderResultHint(result *SliderResult) string {
	switch result.Status {
	case CaptchaRejected, CaptchaFailed:
	default:
		return captchaHint(result.Status)
	}

	base := fmt.Sprintf("detection: piece (%d,%d), gap (%d,%d), drag (%d,%d)->(%d,%d), "+
		"delta=%d px, gain=%.2f, confidence=%.2f",
		result.Piece.X, result.Piece.Y, result.Gap.X, result.Gap.Y,
		result.From.X, result.From.Y, result.To.X, result.To.Y,
		result.DeltaPx, result.Gain, result.Confidence)

	if result.Status == CaptchaRejected {
		return base + "; the server rejected it. Next: retry computer_drag_at from the same `from`; " +
			"if the piece overshot the gap, reduce `to.x`, if it fell short, increase `to.x`; " +
			"pass `track` to pin the slider bar, use a longer durationMillis/steps, or refresh the puzzle"
	}

	return base + "; the captcha is still visible. Next: verify the drag starts on the blue thumb and ends over " +
		"the gap; pass `track`, increase durationMillis/steps, or refresh the puzzle"
}

// pickResultHint lists the exact matches, scores, and confirm point, plus the
// next parameters to correct on failure.
func pickResultHint(result *PickResult) string {
	switch result.Status {
	case "", CaptchaSolved:
		return ""
	}

	parts := make([]string, 0, len(result.Icons)+1)
	for i, icon := range result.Icons {
		score := 0.0
		if i < len(result.Scores) {
			score = result.Scores[i]
		}

		parts = append(parts, fmt.Sprintf("#%d=(%d,%d) score=%.2f", i+1, icon.X, icon.Y, score))
	}

	if len(parts) == 0 {
		parts = append(parts, "no icons matched")
	}

	if result.Confirm != nil {
		parts = append(parts, fmt.Sprintf("confirm=(%d,%d)", result.Confirm.X, result.Confirm.Y))
	} else {
		parts = append(parts, "confirm=not-clicked")
	}

	base := fmt.Sprintf("confidence=%.2f; %s", result.Confidence, strings.Join(parts, ", "))

	switch result.Status {
	case "low_confidence":
		return base + "; tightening each `icons` template box around the glyph, expanding `image`, " +
			"or clicking the icons manually is more reliable"
	case CaptchaRejected:
		return base + "; the server rejected the selection. Next: verify the numbered badges 1..N follow the title " +
			"order (click a selected tile to deselect/reselect), tighten template boxes, and pass `confirm` if the " +
			"wrong button was pressed"
	case CaptchaFailed:
		return base + "; the captcha is still visible after confirm. Next: check each click landed on a tile and that " +
			"the confirm point is the button center; observe/screenshot the numbered badges and retry"
	case "selection_unverified":
		return base + "; green selection badges were not detected near every clicked icon, so confirm was skipped " +
			"to avoid refreshing the captcha. Next: verify the click points/templates or click the missing icons manually"
	case "unconfirmed":
		return base + "; no confirm button was found. Next: pass `confirm` as the confirm button center from " +
			"observe/screenshot"
	case CaptchaDispatched:
		return base + "; no captcha was visible before the pick, so nothing was verified"
	}

	return base
}
