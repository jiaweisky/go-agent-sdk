//go:build windows

// Command visionocrwin is the Windows OCR helper for computer_ocr. It uses the
// Windows.Media.Ocr engine that ships with Windows 10/11 and emits the same JSON
// as cmd/visionocr on macOS.
package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
)

type box struct {
	Text       string  `json:"text"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	Confidence float64 `json:"confidence"`
}

func main() {
	if len(os.Args) < 2 {
		fail("usage: visionocr <image>", 2)
	}

	img, err := loadImage(os.Args[1])
	if err != nil {
		fail("visionocr: "+err.Error(), 3)
	}

	boxes, err := recognize(img, languages())
	if err != nil {
		fail("visionocr: "+err.Error(), 4)
	}

	if err := json.NewEncoder(os.Stdout).Encode(boxes); err != nil {
		fail("visionocr: "+err.Error(), 5)
	}
}

func loadImage(path string) (*image.RGBA, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	decoded, _, err := image.Decode(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read image: %w", err)
	}

	bounds := decoded.Bounds()
	frame := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(frame, frame.Bounds(), decoded, bounds.Min, draw.Src)

	return frame, nil
}

// languages reads an optional comma-separated language preference. With no
// preference the helper asks Windows for an engine built from the account's
// language profile, then falls back to English and Simplified Chinese.
func languages() []string {
	raw := strings.TrimSpace(os.Getenv("VISIONOCR_LANGUAGES"))
	if raw == "" {
		return nil
	}

	var tags []string

	for _, part := range strings.Split(raw, ",") {
		if tag := strings.TrimSpace(part); tag != "" {
			tags = append(tags, tag)
		}
	}

	return tags
}

func fail(message string, code int) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(code)
}
