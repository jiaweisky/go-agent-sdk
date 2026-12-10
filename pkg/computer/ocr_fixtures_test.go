package computer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func readOCRFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "ocr", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	return data
}

// TestLocalOCRHelperFixtures reads the two real screenshots with the local OCR
// helper, which returns text plus coordinates. Skips when no helper is built.
func TestLocalOCRHelperFixtures(t *testing.T) {
	helper := localOCRHelper()
	if helper == "" {
		t.Skip("no local OCR helper (build bin/visionocr)")
	}

	recognizer, err := NewOCRProvider(helper)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	cases := map[string][]string{
		"qunaer.png": {"机票"},
		"wegame.png": {"启动"},
	}
	for name, wants := range cases {
		blocks, err := recognizer.Recognize(context.Background(), readOCRFixture(t, name), "image/png")
		if err != nil {
			t.Fatalf("%s: Recognize: %v", name, err)
		}
		if len(blocks) == 0 {
			t.Fatalf("%s: no blocks", name)
		}

		var text strings.Builder
		withBox := false
		for _, block := range blocks {
			text.WriteString(strings.ReplaceAll(block.Text, " ", ""))
			text.WriteString("\n")
			if block.Rect.W > 0 && block.Rect.H > 0 {
				withBox = true
			}
		}

		found := false
		for _, want := range wants {
			if strings.Contains(text.String(), want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: OCR text missing any of %v", name, wants)
		}
		if !withBox {
			t.Errorf("%s: no block carried coordinates", name)
		}
	}
}

func localOCRHelper() string {
	candidates := []string{
		os.Getenv("VISIONOCR_HELPER"),
		filepath.Join("..", "..", "bin", "visionocr.exe"),
		filepath.Join("..", "..", "bin", "visionocr"),
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if resolved, err := exec.LookPath(candidate); err == nil {
			return resolved
		}
	}

	return ""
}
