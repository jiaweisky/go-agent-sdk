package computer

import (
	"context"
	"errors"
	"image/color"
	"strings"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

type staticRecognizer struct {
	blocks []TextBlock
}

func (s staticRecognizer) Recognize(context.Context, []byte, string) ([]TextBlock, error) {
	return s.blocks, nil
}

func TestOCRMapsRecognizerBoxes(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	recognizer := staticRecognizer{blocks: []TextBlock{{
		Text: "go",
		Rect: Rect{X: 100, Y: 50, W: 200, H: 100},
	}}}

	controller, err := New(Options{Backend: backend, Recognizer: recognizer})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	candidates, err := controller.OCR(context.Background(), 10)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}
	got := candidates[0]
	if got.Text != "go" || got.Point.X != 200 || got.Point.Y != 100 {
		t.Fatalf("candidate = %+v, want point 200,100", got)
	}
}

func TestDualRecognizerSplitsReadAndLocate(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	reader := staticRecognizer{blocks: []TextBlock{{Text: "机+酒"}}}
	locator := staticRecognizer{blocks: []TextBlock{{Text: "机十", Rect: Rect{X: 100, Y: 50, W: 200, H: 100}}}}

	controller, err := New(Options{Backend: backend, Recognizer: reader, Localizer: locator})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	candidates, err := controller.OCR(context.Background(), 10)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Text != "机+酒" {
		t.Fatalf("OCR should read via Recognizer, got %+v", candidates)
	}

	result, err := controller.findTextTool().Handler(context.Background(), findTextInput{Query: "机十"}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("find_text: %v", err)
	}
	out, ok := result.(findTextOutput)
	if !ok || len(out.Matches) == 0 {
		t.Fatalf("find_text should locate via Localizer, got %#v", result)
	}
	if out.Matches[0].Text != "机十" {
		t.Fatalf("locator match = %q, want 机十", out.Matches[0].Text)
	}
}

type fakeReader struct {
	text string
	err  error
}

func (f fakeReader) Read(context.Context, []byte, int, int, string) (string, error) {
	return f.text, f.err
}

func TestReadTarget(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	controller, err := New(Options{Backend: backend, Reader: fakeReader{text: "hello page"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	text, app, _, source, err := controller.ReadTarget(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadTarget: %v", err)
	}
	if text != "hello page" || app != "Fake" || source != "vision" {
		t.Fatalf("text=%q app=%q source=%q", text, app, source)
	}
}

func TestReadFallsBackToOCR(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	controller, err := New(Options{
		Backend:    backend,
		Reader:     fakeReader{err: errors.New("network down")},
		Recognizer: staticRecognizer{blocks: []TextBlock{{Text: "机票"}, {Text: "酒店"}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()

	text, _, _, source, err := controller.ReadTarget(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadTarget: %v", err)
	}
	if source != "ocr" || !strings.Contains(text, "机票") {
		t.Fatalf("source=%q text=%q, want ocr fallback", source, text)
	}
}

func TestKeyReportsWindowChange(t *testing.T) {
	backend := newFakeBackend()
	backend.synthFront = &Window{PID: 1, App: "Fake", Title: "New", handle: 99}

	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.keyTool().Handler(context.Background(), keyInput{Combo: "enter"}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	out, ok := result.(syntheticOutput)
	if !ok || !out.WindowChanged || out.ActiveTitle != "New" {
		t.Fatalf("output = %#v, want windowChanged with title New", result)
	}
	if target := controller.Target(); target == nil || target.Title != "New" {
		t.Fatalf("target = %+v, want adopted New", target)
	}
}

func TestClickTextRejectsTextOnlyMatch(t *testing.T) {
	backend := newFakeBackend()
	recognizer := staticRecognizer{blocks: []TextBlock{{Text: "go"}}}

	controller, err := New(Options{Backend: backend, Recognizer: recognizer})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.clickTextTool().Handler(context.Background(), clickTextInput{Query: "go"}, agent.ToolContext{}); err == nil {
		t.Fatal("click_text accepted a text-only match without coordinates")
	}
}

func TestActReportsWindowChange(t *testing.T) {
	backend := newFakeBackend()
	backend.afterFront = &Window{PID: 1, App: "Fake", Title: "New", handle: 99}

	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "")
	if err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}
	if !result.WindowChanged || result.ActiveTitle != "New" {
		t.Fatalf("result = %+v, want window change", result)
	}
	if target := controller.Target(); target == nil || target.Title != "New" {
		t.Fatalf("target = %+v, want adopted New", target)
	}
}

func TestDoStepsSyntheticReportsWindowChange(t *testing.T) {
	backend := newFakeBackend()
	backend.synthFront = &Window{PID: 1, App: "Fake", Title: "New", handle: 99}

	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{{
		Action: "click_at", X: intPtr(10), Y: intPtr(20),
	}}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if len(result.Steps) != 1 || !result.Steps[0].WindowChanged || result.Steps[0].ActiveTitle != "New" {
		t.Fatalf("steps = %+v, want window change", result.Steps)
	}
}

func TestDoStepsWindowChangeStops(t *testing.T) {
	backend := newFakeBackend()
	backend.afterFront = &Window{PID: 1, App: "Fake", Title: "New", handle: 99}

	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{{
		Target: &Locator{Role: "AXButton", Name: "Save"},
		Action: "press",
	}}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if result.Reason != "window_changed" || result.StoppedAt != 0 {
		t.Fatalf("result = %+v, want window_changed at 0", result)
	}
	if !result.Steps[0].WindowChanged || result.Steps[0].ActiveTitle != "New" {
		t.Fatalf("step = %+v, want window change", result.Steps[0])
	}
}

func TestActReportsCrossAppWindowChange(t *testing.T) {
	backend := newFakeBackend()
	backend.afterFront = &Window{PID: 2, App: "Other", Title: "Other", handle: 88}

	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "")
	if err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}
	if !result.WindowChanged || result.ActiveTitle != "Other" {
		t.Fatalf("result = %+v, want cross-app window change", result)
	}
	if target := controller.Target(); target == nil || target.PID != 2 {
		t.Fatalf("target = %+v, want pid 2", target)
	}
}

func TestReadPrefersFastOCR(t *testing.T) {
	backend := newFakeBackend()
	backend.screenshotData = syntheticPNG(t, 800, 400, color.RGBA{R: 10, G: 10, B: 10, A: 255}, nil)
	backend.screenshotBounds = &Rect{W: 800, H: 400}

	long := strings.Repeat("这是一段足够长的页面文字。", 10)
	controller, err := New(Options{
		Backend:    backend,
		Reader:     fakeReader{err: errors.New("vision should not be used")},
		Recognizer: staticRecognizer{blocks: []TextBlock{{Text: long}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	controller.screenshotDir = t.TempDir()

	text, _, _, source, err := controller.ReadTarget(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadTarget: %v", err)
	}
	if source != "ocr" || text != long {
		t.Fatalf("source=%q len=%d, want fast OCR", source, len([]rune(text)))
	}
}

func TestAdoptIgnoresHostTerminal(t *testing.T) {
	backend := newFakeBackend()
	backend.afterFront = &Window{PID: 2, App: "WindowsTerminal", Title: "管理员: Windows PowerShell", handle: 99}

	controller, err := New(Options{Backend: backend, IgnoreApps: []string{"WindowsTerminal", "powershell"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "")
	if err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}
	if result.WindowChanged {
		t.Fatal("following must not adopt the host terminal")
	}
	if target := controller.Target(); target == nil || target.PID != 1 {
		t.Fatalf("target = %+v, want unchanged fixture", target)
	}
}

func TestTightenCJK(t *testing.T) {
	cases := map[string]string{
		"机 票":         "机票",
		"瓦 尔 克 拉 斯":   "瓦尔克拉斯",
		"hello world": "hello world",
		"机 票 ABC":     "机票 ABC",
	}
	for in, want := range cases {
		if got := tightenCJK(in); got != want {
			t.Fatalf("tightenCJK(%q) = %q, want %q", in, got, want)
		}
	}
}
