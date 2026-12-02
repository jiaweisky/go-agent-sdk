//go:build linux

// Command visionocrlinux is the Linux OCR helper for computer_ocr. It shells
// out to the Tesseract OCR engine and emits the same JSON as cmd/visionocr on
// macOS and cmd/visionocrwin on Windows.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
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

	path := os.Args[1]

	if _, err := os.Stat(path); err != nil {
		fail("visionocr: cannot read image: "+err.Error(), 3)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	boxes, err := recognize(ctx, path)
	if err != nil {
		fail("visionocr: "+err.Error(), 4)
	}

	if err := json.NewEncoder(os.Stdout).Encode(boxes); err != nil {
		fail("visionocr: "+err.Error(), 5)
	}
}

func recognize(ctx context.Context, path string) ([]box, error) {
	langs := languages()

	output, message, err := runTesseract(ctx, path, langs)
	if err == nil {
		return parseTSV(output)
	}

	if strings.Contains(err.Error(), "executable file not found") {
		return nil, fmt.Errorf("tesseract is not installed (install tesseract-ocr and a language pack)")
	}

	// The default is eng+chi_sim. If the Simplified Chinese pack is missing,
	// fall back to English so OCR still works with only tesseract-ocr-eng.
	if strings.TrimSpace(os.Getenv("VISIONOCR_LANGUAGES")) == "" && langs != "eng" {
		fallbackOutput, fallbackMessage, fallbackErr := runTesseract(ctx, path, "eng")
		if fallbackErr == nil {
			return parseTSV(fallbackOutput)
		}

		if fallbackMessage != "" {
			message = fallbackMessage
		}
	}

	if message == "" {
		message = err.Error()
	}

	return nil, fmt.Errorf("tesseract: %s", message)
}

func runTesseract(ctx context.Context, path, langs string) ([]byte, string, error) {
	args := []string{
		path,
		"stdout",
		"-l", langs,
		"--psm", psm(),
		"tsv",
	}

	var stderr bytes.Buffer

	command := exec.CommandContext(ctx, "tesseract", args...)
	command.Env = append(os.Environ(), "OMP_THREAD_LIMIT=1")
	command.Stderr = &stderr

	output, err := command.Output()
	if err != nil {
		return nil, strings.TrimSpace(stderr.String()), err
	}

	return output, "", nil
}

// languages maps BCP-47-ish tags (en-US, zh-Hans) and Tesseract names (eng,
// chi_sim) onto a Tesseract -l list. VISIONOCR_LANGUAGES accepts a comma list.
func languages() string {
	raw := strings.TrimSpace(os.Getenv("VISIONOCR_LANGUAGES"))
	if raw == "" {
		return "eng+chi_sim"
	}

	out := make([]string, 0, 4)

	for _, part := range strings.Split(raw, ",") {
		tag := strings.TrimSpace(part)
		if tag == "" {
			continue
		}

		out = append(out, tesseractLanguage(tag))
	}

	if len(out) == 0 {
		return "eng"
	}

	return strings.Join(out, "+")
}

func tesseractLanguage(tag string) string {
	normalized := strings.ToLower(strings.ReplaceAll(tag, "_", "-"))

	switch normalized {
	case "en", "en-us", "en-gb":
		return "eng"
	case "zh", "zh-hans", "zh-cn", "zh-sg":
		return "chi_sim"
	case "zh-hant", "zh-tw", "zh-hk":
		return "chi_tra"
	case "ja", "ja-jp":
		return "jpn"
	case "ko", "ko-kr":
		return "kor"
	case "de", "de-de":
		return "deu"
	case "fr", "fr-fr":
		return "fra"
	case "es", "es-es":
		return "spa"
	case "ru", "ru-ru":
		return "rus"
	default:
		return tag
	}
}

func psm() string {
	value := strings.TrimSpace(os.Getenv("VISIONOCR_PSM"))
	if value == "" {
		return "11"
	}

	return value
}

func parseTSV(data []byte) ([]box, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var (
		columns map[string]int
		boxes   []box
	)

	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")

		if columns == nil {
			if len(fields) > 0 && fields[0] == "level" {
				columns = make(map[string]int, len(fields))

				for index, name := range fields {
					columns[name] = index
				}
			}

			continue
		}

		get := func(name string) string {
			index, ok := columns[name]
			if !ok || index >= len(fields) {
				return ""
			}

			return fields[index]
		}

		level, err := strconv.Atoi(get("level"))
		if err != nil || level != 5 {
			continue
		}

		confidence, err := strconv.ParseFloat(get("conf"), 64)
		if err != nil || confidence < 0 {
			continue
		}

		text := strings.TrimSpace(get("text"))
		if text == "" {
			continue
		}

		left, _ := strconv.ParseFloat(get("left"), 64)
		top, _ := strconv.ParseFloat(get("top"), 64)
		width, _ := strconv.ParseFloat(get("width"), 64)
		height, _ := strconv.ParseFloat(get("height"), 64)

		boxes = append(boxes, box{
			Text:       text,
			X:          left,
			Y:          top,
			Width:      width,
			Height:     height,
			Confidence: confidence / 100,
		})
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if boxes == nil {
		boxes = []box{}
	}

	return boxes, nil
}

func fail(message string, code int) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(code)
}
