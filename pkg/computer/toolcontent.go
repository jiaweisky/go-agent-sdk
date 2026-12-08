package computer

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/core/tool"
)

// ModelToolContent returns the screenshot as model content: a text summary
// (path, window frame, scale) plus a downscaled, gridded JPEG of the image, so a
// vision model sees the screen without a separate read round-trip and without
// flooding the context with a multi-megabyte data URL. The raw bytes are kept off
// the JSON result.
func (r ScreenshotResult) ModelToolContent() []tool.Content {
	summaryShot := r
	if len(r.modelImage) > 0 && r.modelWidth > 0 {
		// Describe the image the model actually receives, not the raw capture.
		summaryShot.PixelWidth = r.modelWidth
		summaryShot.PixelHeight = r.modelHeight
		summaryShot.Scale = r.modelScale
		summaryShot.MIME = r.modelMIME
		summaryShot.Bytes = len(r.modelImage)
	}

	summary, err := json.Marshal(summaryShot)
	if err != nil {
		summary = []byte(`{"ok":true}`)
	}

	content := []tool.Content{tool.TextContent{Text: string(summary)}}

	if len(r.imageData) == 0 || !strings.HasPrefix(strings.ToLower(r.MIME), "image/") {
		return content
	}

	modelData := r.modelImage
	modelMIME := r.modelMIME

	if len(modelData) == 0 {
		if built, mime, _, _, ok := buildModelScreenshot(r.imageData); ok {
			modelData, modelMIME = built, mime
		}
	}

	if len(modelData) == 0 {
		return content
	}

	name := filepath.Base(r.Path)
	if name == "" || name == "." {
		name = "screenshot.jpg"
	}

	content = append(content, tool.FileContent{
		Data:        base64.StdEncoding.EncodeToString(modelData),
		MIME:        modelMIME,
		Name:        &name,
		UserVisible: r.UserVisible,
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
