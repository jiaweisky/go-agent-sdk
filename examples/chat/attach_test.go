package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAttachCommand guards that /attach queues an image as a base64 data URL and
// that takeAttachments clears it (sent once with the next message).
func TestAttachCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pic.png")
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runCommand(t, nil, func(c *chat) {
		handleCommand(c, "/attach "+path)
		handleCommand(c, "/attach")
		files := c.takeAttachments()
		if len(files) != 1 {
			t.Fatalf("files = %d, want 1", len(files))
		}
		if files[0].Mime != "image/png" || !strings.HasPrefix(files[0].URI, "data:image/png;base64,") {
			t.Fatalf("attachment = %+v", files[0])
		}
		if got := c.takeAttachments(); len(got) != 0 {
			t.Fatalf("attachments not cleared: %d", len(got))
		}
	})
	for _, want := range []string{"attached pic.png (image/png)", "Attachments (1):", "pic.png"} {
		if !strings.Contains(out, want) {
			t.Fatalf("out = %q, missing %q", out, want)
		}
	}
}

// TestReadAttachmentResizesLargeImage guards the vision-token limit: a large
// screenshot must be normalized before it becomes a prompt attachment.
func TestReadAttachmentResizesLargeImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.png")
	img := image.NewRGBA(image.Rect(0, 0, 2000, 2000))
	for y := 0; y < 2000; y++ {
		for x := 0; x < 2000; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	attachment, err := readAttachment(path)
	if err != nil {
		t.Fatal(err)
	}
	data := attachment.URI[strings.IndexByte(attachment.URI, ',')+1:]
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil {
		t.Fatal(err)
	}
	if config.Width > attachmentImageConfig.MaxWidth || config.Height > attachmentImageConfig.MaxHeight {
		t.Fatalf("image = %dx%d, exceeds %dx%d", config.Width, config.Height,
			attachmentImageConfig.MaxWidth, attachmentImageConfig.MaxHeight)
	}
}

// TestAttachRejectsUnsupportedType guards the MIME check.
func TestAttachRejectsUnsupportedType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runCommand(t, nil, func(c *chat) {
		handleCommand(c, "/attach "+path)
	})
	if !strings.Contains(out, "unsupported image type") {
		t.Fatalf("out = %q, want the unsupported-type error", out)
	}
}
