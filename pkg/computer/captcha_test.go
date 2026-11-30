package computer

import (
	"context"
	"testing"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

func TestCaptchaStatusRejected(t *testing.T) {
	vision := &fakeVision{detections: []Detection{{Text: "验证拒绝 (-1204)"}}}
	controller, err := New(Options{Backend: newFakeBackend(), Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	status, message := controller.captchaStatus(context.Background())
	if status != CaptchaRejected || message == "" {
		t.Fatalf("status = %q, message = %q", status, message)
	}
}

func TestCaptchaStatusSolved(t *testing.T) {
	vision := &fakeVision{detections: []Detection{{Text: "航班列表"}}}
	controller, err := New(Options{Backend: newFakeBackend(), Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	if status, _ := controller.captchaStatus(context.Background()); status != CaptchaSolved {
		t.Fatalf("status = %q, want solved", status)
	}
}

func TestCaptchaStatusFailed(t *testing.T) {
	vision := &fakeVision{detections: []Detection{{Text: "请完成拼图验证"}}}
	controller, err := New(Options{Backend: newFakeBackend(), Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	if status, _ := controller.captchaStatus(context.Background()); status != CaptchaFailed {
		t.Fatalf("status = %q, want failed", status)
	}
}

func TestClassifyCaptcha(t *testing.T) {
	cases := []struct {
		text    string
		status  string
		decided bool
	}{
		{"验证成功", CaptchaSolved, true},
		{"验证拒绝 (-1204)", CaptchaRejected, true},
		{"验证失败", CaptchaRejected, true},
		{"再次点击图标可取消重选", "", false},
		{"Computer Fixture", CaptchaSolved, true},
	}

	for _, tc := range cases {
		status, _, decided := classifyCaptcha(tc.text)
		if status != tc.status || decided != tc.decided {
			t.Fatalf("classifyCaptcha(%q) = %q/%v, want %q/%v", tc.text, status, decided, tc.status, tc.decided)
		}
	}
}

func TestCaptchaStatusSuccessMessage(t *testing.T) {
	vision := &fakeVision{detections: []Detection{{Text: "验证成功"}}}
	controller, err := New(Options{Backend: newFakeBackend(), Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	status, message := controller.captchaStatus(context.Background())
	if status != CaptchaSolved || message != "验证成功" {
		t.Fatalf("status = %q, message = %q", status, message)
	}
}

func TestDragReportsCaptchaRejection(t *testing.T) {
	vision := &fakeVision{detections: []Detection{
		{Text: "请完成拼图验证"},
		{Text: "验证拒绝 (-1204)"},
	}}
	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	tool := controller.dragAtTool()
	out, err := tool.Handler(context.Background(), map[string]any{
		"fromX": 10, "fromY": 10, "toX": 20, "toY": 10,
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("drag handler: %v", err)
	}

	result, ok := out.(syntheticOutput)
	if !ok {
		t.Fatalf("output = %T", out)
	}

	if !result.OK || result.Status != CaptchaRejected || result.Hint == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCaptchaVisibleKeepsTarget(t *testing.T) {
	backend := newFakeBackend()
	backend.scene.Nodes = append(backend.scene.Nodes, Node{
		ID: "prompt", Role: "AXStaticText", Name: "请完成拼图验证",
	})

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	backend.front = &Window{PID: 99, App: "Terminal", BundleID: "test.terminal"}

	if !controller.captchaVisible(context.Background()) {
		t.Fatal("captchaVisible = false, want true")
	}

	target := controller.Target()
	if target == nil || target.App != "Fake" {
		t.Fatalf("target = %+v, want the observed Fake window", target)
	}
}
