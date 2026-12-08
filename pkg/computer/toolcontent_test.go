package computer

import (
	"encoding/base64"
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
