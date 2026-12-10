package computer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Grounder locates a described target in an encoded image and returns its center
// in image pixels. It is the vision-grounding seam (for example a Moonshot/Kimi
// model); results are approximate and must be verified after acting.
type Grounder interface {
	Ground(ctx context.Context, imageBytes []byte, width, height int, query string) (Point, error)
}

// Reader returns the visible text of an encoded image. It lets a vision model
// transcribe a page in one call instead of many OCR/zoom/scroll rounds.
type Reader interface {
	Read(ctx context.Context, imageBytes []byte, width, height int, instruction string) (string, error)
}

// KimiGrounder grounds targets and reads text with a Moonshot (Kimi) vision model
// over the OpenAI-compatible chat endpoint.
type KimiGrounder struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

// Kimi returns a Moonshot vision client that implements Grounder and Reader.
func Kimi(apiKey string) (*KimiGrounder, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("computer: empty Moonshot API key")
	}

	return &KimiGrounder{
		BaseURL: "https://api.moonshot.cn/v1",
		Model:   "kimi-k3.1-pro-highspeed",
		APIKey:  apiKey,
		Client:  &http.Client{Timeout: 120 * time.Second},
	}, nil
}

// Ground asks the model for the target's center pixel coordinates.
func (g *KimiGrounder) Ground(ctx context.Context, imageBytes []byte, width, height int, query string) (Point, error) {
	if width <= 0 || height <= 0 {
		return Point{}, fmt.Errorf("computer: ground needs image dimensions")
	}

	prompt := fmt.Sprintf(
		"图片尺寸是 %dx%d。请给出「%s」在该图片中的中心像素坐标 x,y（整数）。只输出 x,y 两个整数，不要解释。",
		width, height, query)

	content, err := g.chat(ctx, prompt, imageBytes)
	if err != nil {
		return Point{}, err
	}

	return parseGroundPoint(content, width, height)
}

// Read transcribes the visible text of the image.
func (g *KimiGrounder) Read(ctx context.Context, imageBytes []byte, width, height int, instruction string) (string, error) {
	if width <= 0 || height <= 0 {
		return "", fmt.Errorf("computer: read needs image dimensions")
	}

	if strings.TrimSpace(instruction) == "" {
		instruction = "把图片中可见的文字尽量完整地转录出来，保持原有换行和结构，不要解释。"
	} else {
		instruction = instruction + "。只输出结果，不要解释。"
	}

	prompt := fmt.Sprintf("图片尺寸是 %dx%d。%s", width, height, instruction)

	return g.chat(ctx, prompt, imageBytes)
}

func (g *KimiGrounder) chat(ctx context.Context, prompt string, imageBytes []byte) (string, error) {
	mime := "image/png"
	if _, format, err := image.DecodeConfig(bytes.NewReader(imageBytes)); err == nil && format == "jpeg" {
		mime = "image/jpeg"
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(imageBytes)

	requestBody, err := json.Marshal(map[string]any{
		"model": g.Model,
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
					map[string]any{"type": "text", "text": prompt},
				},
			},
		},
	})
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(g.BaseURL, "/") + "/chat/completions"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+g.APIKey)
	request.Header.Set("Content-Type", "application/json")

	response, err := g.Client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	var payload struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error any `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("computer: vision response: %w", err)
	}
	if payload.Error != nil {
		return "", fmt.Errorf("computer: vision: %v", payload.Error)
	}
	if len(payload.Choices) == 0 {
		return "", fmt.Errorf("computer: vision: empty response")
	}

	return payload.Choices[0].Message.Content, nil
}

var (
	groundCommaRE = regexp.MustCompile(`(-?\d+)\s*[,，]\s*(-?\d+)`)
	groundXYRE    = regexp.MustCompile(`(?i)x\s*[:=]?\s*(-?\d+)\D+y\s*[:=]?\s*(-?\d+)`)
)

// parseGroundPoint extracts an x,y integer pair from model text and validates it
// against the image bounds.
func parseGroundPoint(content string, width, height int) (Point, error) {
	match := groundCommaRE.FindStringSubmatch(content)
	if match == nil {
		match = groundXYRE.FindStringSubmatch(content)
	}
	if match == nil {
		return Point{}, fmt.Errorf("computer: ground: no coordinates in %q", strings.TrimSpace(content))
	}

	x, errX := strconv.Atoi(match[1])
	y, errY := strconv.Atoi(match[2])
	if errX != nil || errY != nil {
		return Point{}, fmt.Errorf("computer: ground: bad coordinates %v,%v", match[1], match[2])
	}
	if x < 0 || y < 0 || x > width || y > height {
		return Point{}, fmt.Errorf("computer: ground: coordinates %d,%d outside %dx%d", x, y, width, height)
	}

	return Point{X: x, Y: y}, nil
}
