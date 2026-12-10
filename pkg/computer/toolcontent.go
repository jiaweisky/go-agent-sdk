package computer

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/core/tool"
)

// screenshotView describes the downscaled, gridded image actually delivered to
// the model; its scale maps view pixels to global screen points.
type screenshotView struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale"`
	MIME   string  `json:"mime"`
	Bytes  int     `json:"bytes"`
}

// screenshotSummary keeps the on-disk capture fields (path/mime/bytes, full
// pixel size and scale) truthful, and adds the model view separately so a
// consumer never confuses the saved PNG with the downscaled inline JPEG.
type screenshotSummary struct {
	ScreenshotResult
	View *screenshotView `json:"view,omitempty"`
}

// ModelToolContent returns the screenshot as model content: a text summary
// (saved capture plus the model view's size/scale) and a downscaled, gridded
// JPEG of the image, so a vision model sees the screen without a separate read
// round-trip and without flooding the context with a multi-megabyte data URL.
// The raw bytes are kept off the JSON result.
func (r ScreenshotResult) ModelToolContent() []tool.Content {
	modelData := r.modelImage
	modelMIME := r.modelMIME
	modelWidth := r.modelWidth
	modelHeight := r.modelHeight
	modelScale := r.modelScale

	// A result built outside the capture path may have raw bytes but no prepared
	// view; build one so the summary's view stays consistent with the delivered
	// image.
	if len(modelData) == 0 && len(r.imageData) > 0 {
		if built, mime, width, height, ok := buildModelScreenshot(r.imageData); ok {
			modelData, modelMIME = built, mime
			modelWidth, modelHeight = width, height
			if r.Window != nil && r.Window.W > 0 {
				modelScale = float64(width) / float64(r.Window.W)
			}
		}
	}

	summaryShot := screenshotSummary{ScreenshotResult: r}
	if len(modelData) > 0 && modelWidth > 0 {
		summaryShot.View = &screenshotView{
			Width:  modelWidth,
			Height: modelHeight,
			Scale:  modelScale,
			MIME:   modelMIME,
			Bytes:  len(modelData),
		}
	}

	summary, err := json.Marshal(summaryShot)
	if err != nil {
		summary = []byte(`{"ok":true}`)
	}

	content := []tool.Content{tool.TextContent{Text: string(summary)}}

	if len(modelData) == 0 || !strings.HasPrefix(strings.ToLower(r.MIME), "image/") {
		return content
	}

	name := filepath.Base(r.Path)
	if name == "" || name == "." {
		name = "screenshot.jpg"
	}

	content = append(content, tool.FileContent{
		Data: base64.StdEncoding.EncodeToString(modelData),
		MIME: modelMIME,
		Name: &name,
		// This part is the downscaled, gridded image for the model. The clean,
		// full-resolution capture is delivered to the user through the
		// ScreenshotResult path, so do not mark the model image user-visible.
		UserVisible: false,
	})

	return content
}

// ModelToolContent keeps the OCR text summary and, when a screenshot was
// requested, delivers that image to the model as well.
func (o ocrOutput) ModelToolContent() []tool.Content {
	summary, err := json.Marshal(o)
	if err != nil {
		summary = []byte(`{"candidates":[]}`)
	}

	content := []tool.Content{tool.TextContent{Text: string(summary)}}

	if o.Screenshot == nil {
		return content
	}

	for _, part := range o.Screenshot.ModelToolContent() {
		if _, ok := part.(tool.FileContent); ok {
			content = append(content, part)
		}
	}

	return content
}
