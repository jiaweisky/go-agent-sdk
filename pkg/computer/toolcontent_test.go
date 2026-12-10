package computer

import (
	"encoding/base64"
	"encoding/json"
	"image/color"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/core/tool"
)

func TestScreenshotModelToolContentCarriesImage(t *testing.T) {
	shot := ScreenshotResult{
		Path:      "shot.png",
		MIME:      "image/png",
		imageData: syntheticPNG(t, 800, 400, color.RGBA{R: 20, G: 20, B: 20, A: 255}, nil),
	}

	content := shot.ModelToolContent()
	if len(content) != 2 {
		t.Fatalf("content parts = %d, want text + file", len(content))
	}

	if _, ok := content[0].(tool.TextContent); !ok {
		t.Fatalf("first part = %T, want text", content[0])
	}

	file, ok := content[1].(tool.FileContent)
	if !ok {
		t.Fatalf("second part = %T, want file", content[1])
	}

	if file.MIME != "image/jpeg" {
		t.Fatalf("file mime = %q, want image/jpeg", file.MIME)
	}

	if _, err := base64.StdEncoding.DecodeString(file.Data); err != nil {
		t.Fatalf("file data is not base64: %v", err)
	}

	if file.Name == nil || *file.Name != "shot.png" {
		t.Fatalf("file name = %v, want shot.png", file.Name)
	}
}

func TestScreenshotSummaryKeepsFileAndViewModelSeparate(t *testing.T) {
	shot := ScreenshotResult{
		Path:        "shot.png",
		MIME:        "image/png",
		Bytes:       9999,
		PixelWidth:  3840,
		PixelHeight: 2100,
		Scale:       1,
		imageData:   syntheticPNG(t, 800, 400, color.RGBA{R: 20, G: 20, B: 20, A: 255}, nil),
		modelImage:  []byte("jpeg-bytes"),
		modelMIME:   "image/jpeg",
		modelWidth:  1400,
		modelHeight: 766,
		modelScale:  1400.0 / 3840.0,
	}

	content := shot.ModelToolContent()
	text, ok := content[0].(tool.TextContent)
	if !ok {
		t.Fatalf("first part = %T, want text", content[0])
	}

	var summary struct {
		Path  string  `json:"path"`
		MIME  string  `json:"mime"`
		Bytes int     `json:"bytes"`
		Width int     `json:"pixelWidth"`
		Scale float64 `json:"scale"`
		View  *struct {
			Width  int     `json:"width"`
			Height int     `json:"height"`
			Scale  float64 `json:"scale"`
			MIME   string  `json:"mime"`
			Bytes  int     `json:"bytes"`
		} `json:"view"`
	}
	if err := json.Unmarshal([]byte(text.Text), &summary); err != nil {
		t.Fatalf("summary is not JSON: %v", err)
	}

	if summary.Path != "shot.png" || summary.MIME != "image/png" || summary.Bytes != 9999 || summary.Width != 3840 {
		t.Fatalf("capture fields not truthful: %+v", summary)
	}

	if summary.View == nil {
		t.Fatal("summary has no view")
	}
	if summary.View.Width != 1400 || summary.View.Height != 766 || summary.View.MIME != "image/jpeg" || summary.View.Bytes != len("jpeg-bytes") {
		t.Fatalf("view fields wrong: %+v", *summary.View)
	}
}

func TestScreenshotModelImageIsNotUserVisible(t *testing.T) {
	shot := ScreenshotResult{
		Path:        "shot.png",
		MIME:        "image/png",
		imageData:   syntheticPNG(t, 800, 400, color.RGBA{R: 20, G: 20, B: 20, A: 255}, nil),
		modelImage:  []byte("jpeg"),
		modelMIME:   "image/jpeg",
		modelWidth:  100,
		modelHeight: 50,
		modelScale:  0.1,
		UserVisible: true,
	}

	content := shot.ModelToolContent()
	file, ok := content[len(content)-1].(tool.FileContent)
	if !ok {
		t.Fatalf("last part = %T, want file", content[len(content)-1])
	}
	if file.UserVisible {
		t.Fatal("the downscaled model image must not be user-visible")
	}
}

func TestScreenshotModelToolContentWithoutBytesIsTextOnly(t *testing.T) {
	shot := ScreenshotResult{Path: "shot.png", MIME: "image/png"}

	content := shot.ModelToolContent()
	if len(content) != 1 {
		t.Fatalf("content parts = %d, want text only", len(content))
	}

	if _, ok := content[0].(tool.TextContent); !ok {
		t.Fatalf("first part = %T, want text", content[0])
	}
}
