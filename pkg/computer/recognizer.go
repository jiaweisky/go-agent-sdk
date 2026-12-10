package computer

import "context"

// TextBlock is one recognized text region in image pixels. Rect is the zero
// value when a provider returns text without coordinates.
type TextBlock struct {
	Text       string
	Rect       Rect
	Confidence float64
}

// Recognizer turns an encoded image into text blocks in image pixels. It is the
// pluggable OCR seam: local helpers, HTTP OCR APIs, or host-provided engines
// implement it. A provider may return text-only blocks (no Rect), which are
// usable for reading but cannot be clicked.
type Recognizer interface {
	Recognize(ctx context.Context, image []byte, mime string) ([]TextBlock, error)
}

// visionRecognizer adapts a legacy Vision detector to Recognizer.
type visionRecognizer struct {
	vision Vision
}

func (v visionRecognizer) Recognize(ctx context.Context, image []byte, _ string) ([]TextBlock, error) {
	detections, err := v.vision.Detect(ctx, image)
	if err != nil {
		return nil, err
	}

	blocks := make([]TextBlock, 0, len(detections))
	for _, detection := range detections {
		blocks = append(blocks, TextBlock{
			Text:       detection.Text,
			Rect:       detection.Rect,
			Confidence: detection.Confidence,
		})
	}

	return blocks, nil
}
