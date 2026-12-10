package computer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
)

// Point is a global screen coordinate in points.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Detection is one OCR result in image pixels.
type Detection struct {
	Text       string
	Rect       Rect
	Confidence float64
}

// Candidate is an OCR result mapped to global points and, when possible, to an
// actionable accessibility element.
type Candidate struct {
	Text       string  `json:"text"`
	Rect       Rect    `json:"rect"`
	Point      Point   `json:"point"`
	Confidence float64 `json:"confidence,omitempty"`
	Ref        string  `json:"ref,omitempty"`
	Role       string  `json:"role,omitempty"`
	Name       string  `json:"name,omitempty"`
}

// Vision detects text boxes in a window image. Detections are in image pixels;
// the controller converts them to global points.
type Vision interface {
	Detect(ctx context.Context, image []byte) ([]Detection, error)
}

// OCRProvider runs an external OCR helper (cmd/visionocr) on a PNG.
type OCRProvider struct {
	Helper string
}

// NewOCRProvider returns a provider that executes helper.
func NewOCRProvider(helper string) (*OCRProvider, error) {
	if helper == "" {
		return nil, fmt.Errorf("%w: empty helper", ErrNoVision)
	}

	return &OCRProvider{Helper: helper}, nil
}

// Detect writes image to a temp PNG, runs the helper, and parses its JSON.
func (p *OCRProvider) Detect(ctx context.Context, image []byte) ([]Detection, error) {
	file, err := os.CreateTemp("", "visionocr-*.png")
	if err != nil {
		return nil, err
	}

	path := file.Name()
	if _, err := file.Write(image); err != nil {
		file.Close()
		os.Remove(path)

		return nil, err
	}

	if err := file.Close(); err != nil {
		os.Remove(path)

		return nil, err
	}

	defer os.Remove(path)

	out, err := exec.CommandContext(ctx, p.Helper, path).Output()
	if err != nil {
		return nil, fmt.Errorf("computer: visionocr: %w", err)
	}

	var boxes []struct {
		Text       string  `json:"text"`
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
		Width      float64 `json:"width"`
		Height     float64 `json:"height"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal(out, &boxes); err != nil {
		return nil, fmt.Errorf("computer: visionocr output: %w", err)
	}

	detections := make([]Detection, 0, len(boxes))
	for _, box := range boxes {
		if box.Text == "" {
			continue
		}

		detections = append(detections, Detection{
			Text:       box.Text,
			Rect:       Rect{X: box.X, Y: box.Y, W: box.Width, H: box.Height},
			Confidence: box.Confidence,
		})
	}

	return detections, nil
}

// Recognize implements Recognizer using the external helper.
func (p *OCRProvider) Recognize(ctx context.Context, image []byte, _ string) ([]TextBlock, error) {
	detections, err := p.Detect(ctx, image)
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
