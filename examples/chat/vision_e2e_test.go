package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/examples/internal/util"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
	"github.com/jiaweisky/go-agent-sdk/pkg/core/tool"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// TestVisionDeliveryE2E checks the real SDK→provider→model image path: a user
// attachment carrying an inline image must reach the model as an image it can
// actually describe. This is the same user-role media path the screenshot tool's
// tool-result image is hoisted onto. Set VISION_E2E=1 to run (needs a key).
func TestVisionDeliveryE2E(t *testing.T) {
	if os.Getenv("VISION_E2E") == "" {
		t.Skip("set VISION_E2E=1 to run against the live model")
	}

	util.LoadDotEnv()

	file := promptAttachment(t, threeColorSquares(t))

	client, err := util.Client(".", util.WithModel("deepseek-v4-flash"), util.DefaultCatalog.Option())
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer client.Close()

	session, err := client.CreateSession(context.Background(), nil)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	defer session.Close()

	var text strings.Builder
	prompt := "I attached an image with three squares. Name their colors from left to right, one short sentence."
	for event, err := range session.Send(context.Background(), agent.MessageOptions{Prompt: prompt, Files: []schema.PromptFileAttachment{file}}) {
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		if delta, ok := event.(agent.TextDelta); ok {
			text.WriteString(delta.Delta)
		}
	}

	answer := strings.ToLower(text.String())
	t.Logf("model answer: %q", answer)
	for _, want := range []string{"red", "green", "blue"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("answer %q missing %q (image not delivered/seen)", answer, want)
		}
	}
}

func threeColorSquares(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 450, 150))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	fill := func(x int, c color.RGBA) {
		draw.Draw(img, image.Rect(x, 25, x+120, 125), image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(15, color.RGBA{R: 220, A: 255})
	fill(165, color.RGBA{G: 200, A: 255})
	fill(315, color.RGBA{B: 220, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func promptAttachment(t *testing.T, data []byte) schema.PromptFileAttachment {
	t.Helper()
	name := "squares.png"
	return schema.PromptFileAttachment{
		URI:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(data),
		Mime: "image/png",
		Name: &name,
	}
}

type squaresImage struct{ data []byte }

func (s squaresImage) ModelToolContent() []tool.Content {
	name := "squares.png"
	return []tool.Content{
		tool.TextContent{Text: "Image of three colored squares attached."},
		tool.FileContent{Data: base64.StdEncoding.EncodeToString(s.data), MIME: "image/png", Name: &name},
	}
}

// TestVisionToolResultE2E proves a tool returning an image (via
// agent.ModelContentProvider) reaches the model as an image after the runner
// hoists the tool-result media onto a user message. Set VISION_E2E=1 to run.
func TestVisionToolResultE2E(t *testing.T) {
	if os.Getenv("VISION_E2E") == "" {
		t.Skip("set VISION_E2E=1 to run against the live model")
	}

	util.LoadDotEnv()
	png := threeColorSquares(t)

	showTool := agent.Tool{
		Name:        "show_squares",
		Description: "Show an image with three colored squares.",
		Parameters:  agent.SchemaForType(reflect.TypeOf(struct{}{})),
		Handler: func(context.Context, any, agent.ToolContext) (any, error) {
			return squaresImage{data: png}, nil
		},
		SkipPermission: true,
	}

	client, err := util.Client(".",
		util.WithModel("deepseek-v4-flash"),
		util.DefaultCatalog.Option(),
		util.WithPlugins([]agent.PluginConfig{{ID: "visiontools", Tools: []agent.Tool{showTool}}}),
	)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer client.Close()

	session, err := client.CreateSession(context.Background(), nil)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	defer session.Close()

	var text strings.Builder
	prompt := "Call the show_squares tool now. Then name the three square colors from left to right in one short sentence."
	for event, err := range session.Send(context.Background(), agent.MessageOptions{Prompt: prompt}) {
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		if delta, ok := event.(agent.TextDelta); ok {
			text.WriteString(delta.Delta)
		}
	}

	answer := strings.ToLower(text.String())
	t.Logf("model answer: %q", answer)
	for _, want := range []string{"red", "green", "blue"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("answer %q missing %q (tool-result image not delivered/seen)", answer, want)
		}
	}
}
