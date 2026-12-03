package computer

import (
	"context"
	"os"
	"strings"
	"time"
)

const (
	CaptchaSolved     = "solved"
	CaptchaRejected   = "rejected"
	CaptchaFailed     = "failed"
	CaptchaUnknown    = "unknown"
	CaptchaDispatched = "dispatched"
)

var (
	captchaPrompts = []string{
		"请完成拼图验证", "向右滑动填充拼图", "请按顺序点选图标", "请按顺序点击图标",
		"再次点击图标可取消重选",
	}
	captchaRejections = []string{
		"验证拒绝", "-1204", "验证失败", "请重试", "验证错误",
	}
	captchaSuccesses = []string{
		"验证成功", "验证通过", "校验成功", "验证已完成", "success", "verified",
	}
)

// captchaVisible reports whether a captcha prompt or rejection is on screen.
func (c *Controller) captchaVisible(ctx context.Context) bool {
	if texts, err := c.captchaAXTexts(ctx); err == nil {
		text := strings.Join(texts, " ")
		if containsAny(text, captchaPrompts) || containsAny(text, captchaRejections) {
			return true
		}
	}

	texts, err := c.captchaTexts(ctx)
	if err != nil {
		return false
	}

	text := strings.Join(texts, " ")

	return containsAny(text, captchaPrompts) || containsAny(text, captchaRejections)
}

// captchaStatus polls the screen after an action and reports whether the
// captcha was solved, rejected, or is still up. The first capture is immediate;
// success is primarily detected by the prompt disappearing, so apps that do not
// render a success message still work. An explicit success message is optional
// and short-circuits the poll.
func (c *Controller) captchaStatus(ctx context.Context) (string, string) {
	poll := c.poll
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}

	// Accessibility is much cheaper than OCR. A success or rejection message
	// is terminal; the absence of a prompt is not, because the AX tree may be
	// thin and hide the whole captcha.
	axExposes := false

	if texts, err := c.captchaAXTexts(ctx); err == nil {
		text := strings.Join(texts, " ")
		axExposes = containsAny(text, captchaPrompts) || containsAny(text, captchaRejections)

		if marker := firstContainingFold(text, captchaSuccesses); marker != "" {
			return CaptchaSolved, marker
		}
		if marker := firstContaining(text, captchaRejections); marker != "" {
			return CaptchaRejected, marker
		}
	}

	var lastErr error

	for attempt := 0; attempt < 10; attempt++ {
		if visible, checked := c.captchaWindowVisible(ctx); checked && !visible {
			return CaptchaSolved, "captcha window closed"
		}

		var (
			texts []string
			err   error
		)

		// The title/confirm nodes are often in AX. Prefer that cheap path and
		// only fall back to OCR, and to periodic OCR for visual-only rejection
		// messages.
		if axExposes && attempt%3 != 2 {
			texts, err = c.captchaAXTexts(ctx)
		} else {
			texts, err = c.captchaTexts(ctx)
		}

		if err == nil {
			if status, message, decided := classifyCaptcha(strings.Join(texts, " ")); decided {
				return status, message
			}
		} else {
			lastErr = err
		}

		select {
		case <-ctx.Done():
			return CaptchaUnknown, ctx.Err().Error()
		case <-time.After(poll):
		}
	}

	if lastErr != nil {
		return CaptchaUnknown, lastErr.Error()
	}

	return CaptchaFailed, "captcha still visible"
}

func (c *Controller) captchaWindowVisible(ctx context.Context) (bool, bool) {
	if c.target == nil || c.target.handle == 0 {
		return false, false
	}

	visibility, ok := c.backend.(windowVisibility)
	if !ok {
		return false, false
	}

	visible, err := visibility.windowVisible(ctx, c.target)
	if err != nil {
		return false, false
	}

	return visible, true
}

// classifyCaptcha inspects one screen snapshot. decided is false while the
// prompt is still up and no terminal result is visible.
func classifyCaptcha(text string) (status, message string, decided bool) {
	if marker := firstContainingFold(text, captchaSuccesses); marker != "" {
		return CaptchaSolved, marker, true
	}

	if marker := firstContaining(text, captchaRejections); marker != "" {
		return CaptchaRejected, marker, true
	}

	if !containsAny(text, captchaPrompts) {
		return CaptchaSolved, "", true
	}

	return "", "", false
}

// captchaTexts combines OCR and accessibility text. OCR covers apps with a thin
// AX tree; the AX tree catches small or transient messages that OCR misses.
func (c *Controller) captchaAXTexts(ctx context.Context) ([]string, error) {
	scene, err := c.observeTarget(ctx)
	if err != nil {
		return nil, err
	}

	var texts []string
	scene.Walk(func(node *Node) {
		texts = append(texts, node.Name, node.Value, node.Semantic)
	})

	return texts, nil
}

func (c *Controller) captchaTexts(ctx context.Context) ([]string, error) {
	var texts []string
	var lastErr error

	if c.vision != nil {
		ocr, err := c.screenTexts(ctx)
		if err == nil {
			texts = append(texts, ocr...)
		} else {
			lastErr = err
		}
	}

	scene, err := c.observeTarget(ctx)
	if err == nil {
		scene.Walk(func(node *Node) {
			texts = append(texts, node.Name, node.Value, node.Semantic)
		})
	} else {
		lastErr = err
	}

	if len(texts) == 0 && lastErr != nil {
		return nil, lastErr
	}

	return texts, nil
}

// screenTexts OCRs the target window without resolving elements.
func (c *Controller) screenTexts(ctx context.Context) ([]string, error) {
	if c.vision == nil {
		return nil, ErrNoVision
	}

	shot, err := c.Screenshot(ctx)
	if err != nil {
		return nil, err
	}

	defer os.Remove(shot.Path)

	data, err := os.ReadFile(shot.Path)
	if err != nil {
		return nil, err
	}

	detections, err := c.vision.Detect(ctx, data)
	if err != nil {
		return nil, err
	}

	texts := make([]string, 0, len(detections))
	for _, detection := range detections {
		if detection.Text != "" {
			texts = append(texts, detection.Text)
		}
	}

	return texts, nil
}

func captchaHint(status string) string {
	switch status {
	case CaptchaRejected:
		return "the server rejected the answer; verify the drop point or selected icons/order, retry with a " +
			"human-like action, and refresh if it repeats"
	case CaptchaFailed:
		return "the captcha is still visible after submitting; verify the drop point or icon selection/order, " +
			"then retry; refresh if needed"
	case CaptchaUnknown:
		return "could not read the result screen; ensure the Vision provider (bin/visionocr) or observe is available"
	case CaptchaDispatched:
		return "no captcha was detected before the drag, so no verification was performed"
	default:
		return ""
	}
}

func containsAny(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}

	return false
}

func firstContaining(text string, markers []string) string {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return marker
		}
	}

	return ""
}

func firstContainingFold(text string, markers []string) string {
	lower := strings.ToLower(text)
	for _, marker := range markers {
		if strings.Contains(lower, strings.ToLower(marker)) {
			return marker
		}
	}

	return ""
}
