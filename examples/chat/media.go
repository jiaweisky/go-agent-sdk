package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
	llmschema "github.com/jiaweisky/go-agent-sdk/pkg/llm/schema"
	appschema "github.com/jiaweisky/go-agent-sdk/pkg/schema"
	"golang.org/x/image/draw"
	"golang.org/x/term"
)

const (
	maxInlineImageSide = 1024
	// defaultSixelImageWidth is the default cap for sixel images; larger values
	// are sharper but may overflow a narrow terminal. Override with --sixel-width.
	defaultSixelImageWidth = 1600
)

type mediaRef struct {
	path        string
	uri         string
	mime        string
	userVisible bool
}

func (c *chat) writeToolMedia(value any) {
	for _, ref := range mediaRefs(value) {
		c.presentMedia(ref)
	}
}

func (c *chat) presentMedia(ref mediaRef) {
	if !strings.HasPrefix(strings.ToLower(ref.mime), "image/") {
		return
	}

	key := ref.uri
	if key == "" {
		key = ref.path
	}
	if key == "" || c.mediaSeen[key] {
		return
	}
	c.mediaSeen[key] = true

	if supportsSixel() {
		img, err := decodeMedia(ref)
		if err != nil {
			c.console.write(fmt.Sprintf("%s[image unavailable] %s%s\n", yellow, imageLabel(ref), reset))
			return
		}

		width := c.sixelWidth
		if width <= 0 {
			width = defaultSixelImageWidth
		}
		img = fitImageWidth(img, width)
		c.console.write(renderSixel(img) + "\n")

		return
	}

	data, err := readMediaData(ref)
	if err != nil {
		c.console.write(fmt.Sprintf("%s[image unavailable] %s%s\n", yellow, imageLabel(ref), reset))
		return
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		c.console.write(fmt.Sprintf("%s[image unavailable] %s%s\n", yellow, imageLabel(ref), reset))
		return
	}
	if config.Width > maxInlineImageSide || config.Height > maxInlineImageSide {
		return
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		c.console.write(fmt.Sprintf("%s[image unavailable] %s%s\n", yellow, imageLabel(ref), reset))
		return
	}

	rendered := renderInlineImage(img, terminalWidth())
	if rendered == "" {
		c.console.write(fmt.Sprintf("%s[image unavailable] %s%s\n", yellow, imageLabel(ref), reset))
		return
	}

	c.console.write(rendered)
}

func mediaRefs(value any) []mediaRef {
	var refs []mediaRef
	appendRef := func(ref mediaRef) {
		if ref.userVisible && (ref.path != "" || ref.uri != "") {
			refs = append(refs, ref)
		}
	}

	switch item := value.(type) {
	case nil:
	case computer.ScreenshotResult:
		appendRef(mediaRef{path: item.Path, mime: item.MIME, userVisible: item.UserVisible})
	case *computer.ScreenshotResult:
		if item != nil {
			appendRef(mediaRef{path: item.Path, mime: item.MIME, userVisible: item.UserVisible})
		}
	case map[string]any:
		kind, _ := item["type"].(string)
		mime, _ := item["mime"].(string)
		path, _ := item["path"].(string)
		uri, _ := item["uri"].(string)
		userVisible, _ := item["userVisible"].(bool)
		if kind == "" || kind == "file" {
			appendRef(mediaRef{path: path, uri: uri, mime: mime, userVisible: userVisible})
		}
		if screenshot, ok := item["screenshot"]; ok {
			refs = append(refs, mediaRefs(screenshot)...)
		}
	case []any:
		for _, child := range item {
			refs = append(refs, mediaRefs(child)...)
		}
	case []map[string]any:
		for _, child := range item {
			refs = append(refs, mediaRefs(child)...)
		}
	case []llmschema.ToolContent:
		for _, child := range item {
			if file, ok := child.(llmschema.ToolFileContent); ok {
				appendRef(mediaRef{uri: file.URI, mime: file.Mime, userVisible: file.UserVisible})
			}
		}
	case []appschema.ToolContent:
		for _, child := range item {
			if file, ok := child.(appschema.ToolFileContent); ok {
				appendRef(mediaRef{uri: file.URI, mime: file.Mime, userVisible: file.UserVisible})
			}
		}
	}

	return refs
}

func decodeMedia(ref mediaRef) (image.Image, error) {
	data, err := readMediaData(ref)
	if err != nil {
		return nil, err
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	return img, nil
}

func readMediaData(ref mediaRef) ([]byte, error) {
	switch {
	case strings.HasPrefix(ref.uri, "data:"):
		_, encoded, ok := strings.Cut(ref.uri, ",")
		if !ok {
			return nil, fmt.Errorf("invalid data URI")
		}

		return base64.StdEncoding.DecodeString(encoded)
	case strings.HasPrefix(ref.uri, "file://"):
		parsed, err := url.Parse(ref.uri)
		if err != nil {
			return nil, err
		}

		path := parsed.Path
		if runtime.GOOS == "windows" {
			path = filepath.FromSlash(strings.TrimPrefix(path, "/"))
		}

		return os.ReadFile(path)
	case ref.path != "":
		return os.ReadFile(ref.path)
	default:
		return nil, fmt.Errorf("no image source")
	}
}

func imageLabel(ref mediaRef) string {
	if ref.path != "" {
		return ref.path
	}

	return "embedded image"
}

func terminalWidth() int {
	columns, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || columns <= 0 {
		return 80
	}

	return columns
}

func renderInlineImage(src image.Image, maxColumns int) string {
	if maxColumns <= 0 {
		maxColumns = 80
	}
	maxColumns -= 2
	if maxColumns < 4 {
		maxColumns = 4
	}

	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return ""
	}

	scale := minFloat(float64(maxColumns)/float64(width), float64(80)/float64(height))
	if scale <= 0 {
		scale = 1
	}

	targetWidth := max(1, int(float64(width)*scale))
	targetHeight := max(2, int(float64(height)*scale))
	targetHeight += targetHeight % 2

	dst := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	var out strings.Builder
	for y := 0; y < targetHeight; y += 2 {
		for x := 0; x < targetWidth; x++ {
			top := color.RGBAModel.Convert(dst.At(x, y)).(color.RGBA)
			bottom := color.RGBAModel.Convert(dst.At(x, y+1)).(color.RGBA)
			fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀",
				top.R, top.G, top.B, bottom.R, bottom.G, bottom.B)
		}
		out.WriteString("\x1b[0m\n")
	}

	return out.String()
}

func fitImageWidth(src image.Image, maxWidth int) image.Image {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= maxWidth || width <= 0 || height <= 0 {
		return src
	}

	targetHeight := max(1, height*maxWidth/width)
	dst := image.NewRGBA(image.Rect(0, 0, maxWidth, targetHeight))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	return dst
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}

	return b
}
