//go:build windows

package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

const (
	windowsFixtureTitle = "Computer Fixture"
	windowsSliderTitle  = "请完成拼图验证"
)

func startWindowsFixture(t *testing.T, flags ...string) string {
	t.Helper()

	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not available")
	}

	script, err := filepath.Abs(filepath.Join("..", "..", "testdata", "fixtureappwin", "fixture.ps1"))
	if err != nil {
		t.Fatalf("fixture path: %v", err)
	}

	state := filepath.Join(t.TempDir(), "state.log")

	args := append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}, flags...)
	cmd := exec.Command("powershell.exe", args...)
	cmd.Env = append(os.Environ(), "FIXTURE_STATE="+state)
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}

	t.Cleanup(func() {
		_ = exec.Command("taskkill", "/PID", fmt.Sprint(cmd.Process.Pid), "/T", "/F").Run()
		_, _ = cmd.Process.Wait()
	})

	return state
}

func newWindowsFixtureController(t *testing.T, vision Vision) *Controller {
	t.Helper()

	controller, err := New(Options{Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return controller
}

func waitForWindowsScene(t *testing.T, ctx context.Context, controller *Controller, title string,
	ready func(*Scene) bool) *Scene {
	t.Helper()

	if ready == nil {
		ready = func(*Scene) bool { return true }
	}

	var last error

	for attempt := 0; attempt < 150; attempt++ {
		scene, err := controller.ObserveApp(ctx, title)
		if err == nil && scene.Count() > 0 && ready(scene) {
			if _, activateErr := controller.Activate(ctx, title); activateErr == nil {
				return scene
			} else {
				last = activateErr
			}
		} else {
			last = err
		}

		select {
		case <-ctx.Done():
			t.Fatalf("%s window never appeared: %v", title, last)
		case <-time.After(100 * time.Millisecond):
		}
	}

	t.Fatalf("%s window never appeared: %v", title, last)

	return nil
}

func waitForWindowsState(t *testing.T, path, want string) {
	t.Helper()

	for attempt := 0; attempt < 50; attempt++ {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), want) {
			return
		}

		time.Sleep(100 * time.Millisecond)
	}

	data, _ := os.ReadFile(path)
	t.Fatalf("state %q not recorded; file=%q", want, string(data))
}

func findWindowsNode(scene *Scene, role, namePart string) *Node {
	var match *Node

	scene.Walk(func(node *Node) {
		if match != nil {
			return
		}

		if node.Role != role {
			return
		}

		if namePart != "" && !strings.Contains(strings.ToLower(node.Name), strings.ToLower(namePart)) {
			return
		}

		match = node
	})

	return match
}

func pressWindowsFixture(t *testing.T, ctx context.Context, controller *Controller, title, ref string) {
	t.Helper()

	var last error

	for attempt := 0; attempt < 20; attempt++ {
		if _, err := controller.Activate(ctx, title); err != nil {
			return
		}

		if _, err := controller.Act(ctx, ref, "press", nil); err == nil {
			return
		} else if !errors.Is(err, ErrAppChanged) {
			t.Fatalf("press: %v", err)
		} else {
			last = err
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("press: %v", last)
}

func sceneHasValue(scene *Scene, value string) bool {
	found := false

	scene.Walk(func(node *Node) {
		if node.Value == value {
			found = true
		}
	})

	return found
}

func windowsFixtureReady(scene *Scene) bool {
	return findWindowsNode(scene, "AXButton", "Save") != nil &&
		findWindowsNode(scene, "AXButton", "Captcha") != nil &&
		findWindowsNode(scene, "AXTextField", "Name") != nil
}

func windowsSliderReady(scene *Scene) bool {
	return findWindowsNode(scene, "AXGroup", "Puzzle Photo") != nil &&
		findWindowsNode(scene, "AXGroup", "Slider Track") != nil
}

func windowsIconReady(scene *Scene) bool {
	return findWindowsNode(scene, "AXButton", "确认") != nil
}

func waitForWindowsValue(t *testing.T, ctx context.Context, controller *Controller, title, value string) *Scene {
	t.Helper()

	var last *Scene

	for attempt := 0; attempt < 30; attempt++ {
		scene, err := controller.ObserveApp(ctx, title)
		if err == nil {
			last = scene
			if sceneHasValue(scene, value) {
				return scene
			}
		}

		select {
		case <-ctx.Done():
			t.Fatalf("value %q never appeared: %v", value, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}

	t.Fatalf("value %q never appeared: %+v", value, last)

	return nil
}

type windowsOCRBox struct {
	Text string `json:"text"`
}

func windowsOCRMatches(text, want string) bool {
	normalized := strings.ToLower(strings.TrimSpace(text))
	target := strings.ToLower(want)

	return normalized == target || strings.Contains(normalized, target)
}

func buildWindowsOCRHelper(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}

	helper := filepath.Join(t.TempDir(), "visionocr.exe")
	cmd := exec.Command("go", "build", "-o", helper, "./cmd/visionocrwin")
	cmd.Dir = root

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build visionocrwin: %v\n%s", err, out)
	}

	return helper
}

func runWindowsOCR(t *testing.T, helper, imagePath string) ([]windowsOCRBox, bool) {
	t.Helper()

	out, err := exec.Command(helper, imagePath).CombinedOutput()
	if err != nil {
		text := string(out)
		if strings.Contains(text, "no OCR language pack") ||
			strings.Contains(text, "Windows.Media.Ocr is unavailable") {
			t.Logf("Windows OCR unavailable: %s", strings.TrimSpace(text))

			return nil, false
		}

		t.Fatalf("visionocrwin: %v\n%s", err, out)
	}

	var boxes []windowsOCRBox
	if err := json.Unmarshal(out, &boxes); err != nil {
		t.Fatalf("visionocrwin output: %v\n%s", err, out)
	}

	return boxes, true
}

func TestWindowsFixtureE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	t.Setenv("VISIONOCR_LANGUAGES", "en-US,zh-Hans")

	state := startWindowsFixture(t)

	helper := buildWindowsOCRHelper(t)

	provider, err := NewOCRProvider(helper)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	controller := newWindowsFixtureController(t, provider)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)

	save := findWindowsNode(scene, "AXButton", "Save")
	if save == nil {
		t.Fatalf("Save button not found in %d nodes", scene.Count())

		return
	}

	captcha := findWindowsNode(scene, "AXButton", "Captcha")
	if captcha == nil {
		t.Fatalf("Captcha button not found in %d nodes", scene.Count())

		return
	}

	backend := controller.backend.(*windowsBackend)

	var invokePattern uintptr
	_ = winComRun(func() error {
		if element := backend.refs[save.ID]; element != 0 {
			invokePattern = winPattern(element, winPatternInvoke, winIIDInvokePattern)
		}

		return nil
	})
	if invokePattern == 0 {
		t.Fatalf("InvokePattern not available on Save")
	}
	_ = winComRun(func() error {
		winRelease(invokePattern)

		return nil
	})

	x := int(captcha.Bounds.X + captcha.Bounds.W/2)
	y := int(captcha.Bounds.Y + captcha.Bounds.H/2)

	hit, err := controller.ElementAt(ctx, x, y)
	if err != nil {
		t.Fatalf("ElementAt: %v", err)
	}

	if hit.ID == "" {
		t.Fatal("ElementAt returned an empty ref")
	}

	shot, err := controller.Screenshot(ctx)
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	if shot.Window == nil || shot.PixelWidth == 0 || shot.Scale <= 0 {
		t.Fatalf("screenshot metadata = %+v", shot)
	}

	boxes, ocrAvailable := runWindowsOCR(t, helper, shot.Path)
	if ocrAvailable {
		foundCaptcha := false

		for _, box := range boxes {
			if windowsOCRMatches(box.Text, "Captcha") {
				foundCaptcha = true
				break
			}
		}

		if !foundCaptcha {
			t.Fatalf("Windows OCR did not find Captcha: %+v", boxes)
		}

		candidates, err := controller.OCR(ctx, 20)
		if err != nil {
			t.Fatalf("OCR: %v", err)
		}

		var captchaCandidate *Candidate
		for i := range candidates {
			if windowsOCRMatches(candidates[i].Text, "Captcha") {
				captchaCandidate = &candidates[i]
				break
			}
		}

		if captchaCandidate == nil {
			t.Fatalf("OCR did not find Captcha: %+v", candidates)

			return
		}

		if captchaCandidate.Ref == "" {
			t.Fatalf("OCR Captcha has no accessibility ref: %+v", captchaCandidate)
		}
	}

	name := findWindowsNode(scene, "AXTextField", "Name")
	if name == nil {
		for _, node := range scene.Find("nameField") {
			if node.Role == "AXTextField" {
				name = node
				break
			}
		}
	}

	if name == nil {
		t.Fatalf("Name field not found in scene")

		return
	}

	if _, err := controller.Act(ctx, name.ID, "setValue", map[string]any{"value": "hello"}); err != nil {
		t.Fatalf("setValue: %v", err)
	}

	scene = waitForWindowsValue(t, ctx, controller, windowsFixtureTitle, "hello")

	save = findWindowsNode(scene, "AXButton", "Save")
	if save == nil {
		t.Fatalf("Save button not found after setValue")

		return
	}

	pressWindowsFixture(t, ctx, controller, windowsFixtureTitle, save.ID)
	waitForWindowsState(t, state, "save")

	scene = waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)

	right := findWindowsNode(scene, "AXButton", "Right Click")
	if right == nil {
		t.Fatalf("Right Click button not found")

		return
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind:   "click",
		Button: "right",
		X:      int(right.Bounds.X + right.Bounds.W/2),
		Y:      int(right.Bounds.Y + right.Bounds.H/2),
	}); err != nil {
		t.Fatalf("right click: %v", err)
	}

	waitForWindowsState(t, state, "right")
}

func TestWindowsSliderCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	state := startWindowsFixture(t, "-Captcha")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowsScene(t, ctx, controller, "请完成拼图验证", windowsSliderReady)

	photo := findWindowsNode(scene, "AXGroup", "Puzzle Photo")
	track := findWindowsNode(scene, "AXGroup", "Slider Track")

	if photo == nil || track == nil {
		t.Fatalf("captcha regions not found: photo=%+v track=%+v", photo, track)

		return
	}

	target, err := controller.SliderTargetTrack(ctx, photo.Bounds, track.Bounds)
	if err != nil {
		t.Fatalf("SliderTargetTrack: %v", err)
	}

	if err := controller.SynthesizeWithGoal(ctx, SyntheticEvent{
		Kind: "drag", X: target.From.X, Y: target.From.Y,
		ToX: target.From.X + 10, ToY: target.From.Y,
		Steps: 15, Millis: 300, Human: true,
	}, ""); err != nil {
		t.Fatalf("wrong drag: %v", err)
	}

	status, message := controller.captchaStatus(ctx)
	if status != CaptchaRejected {
		t.Fatalf("wrong drag status = %q (%q), want rejected", status, message)
	}

	time.Sleep(2200 * time.Millisecond)

	waitForWindowsScene(t, ctx, controller, "请完成拼图验证", windowsSliderReady)

	out, err := controller.sliderSolveTool().Handler(ctx, map[string]any{
		"steps": 30, "durationMillis": 700,
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("auto slider handler: %v", err)
	}

	result, ok := out.(*SliderResult)
	if !ok {
		t.Fatalf("auto slider output = %T", out)
	}

	if !result.Dragged || result.Status != CaptchaSolved {
		data, _ := os.ReadFile(state)
		t.Fatalf("auto slider result = %+v state=%s", result, data)
	}
}

func TestWindowsSliderOverrideE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	state := startWindowsFixture(t, "-Captcha")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowsScene(t, ctx, controller, "请完成拼图验证", windowsSliderReady)

	photo := findWindowsNode(scene, "AXGroup", "Puzzle Photo")
	track := findWindowsNode(scene, "AXGroup", "Slider Track")

	if photo == nil || track == nil {
		t.Fatalf("captcha regions not found: photo=%+v track=%+v", photo, track)

		return
	}

	target, err := controller.SliderTargetTrack(ctx, photo.Bounds, track.Bounds)
	if err != nil {
		t.Fatalf("SliderTargetTrack: %v", err)
	}

	out, err := controller.sliderSolveTool().Handler(ctx, map[string]any{
		"x": photo.Bounds.X, "y": photo.Bounds.Y, "w": photo.Bounds.W, "h": photo.Bounds.H,
		"piece": map[string]any{"x": target.Piece.X, "y": target.Piece.Y},
		"gap":   map[string]any{"x": target.Gap.X, "y": target.Gap.Y},
		"track": map[string]any{
			"x": track.Bounds.X, "y": track.Bounds.Y, "w": track.Bounds.W, "h": track.Bounds.H,
		},
		"steps": 30, "durationMillis": 700,
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("override handler: %v", err)
	}

	result, ok := out.(*SliderResult)
	if !ok {
		t.Fatalf("override output = %T", out)
	}

	if !result.Dragged || result.Status != CaptchaSolved {
		data, _ := os.ReadFile(state)
		t.Fatalf("override result = %+v state=%s", result, data)
	}
}

func TestWindowsIconCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	startWindowsFixture(t, "-IconCaptcha")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowsScene(t, ctx, controller, "示例应用", windowsIconReady)

	confirm := findWindowsNode(scene, "AXButton", "确认")
	if confirm == nil {
		t.Fatalf("confirm button not found")

		return
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind: "click",
		X:    int(confirm.Bounds.X + confirm.Bounds.W/2),
		Y:    int(confirm.Bounds.Y + confirm.Bounds.H/2),
	}); err != nil {
		t.Fatalf("submit empty selection: %v", err)
	}

	if status, message := controller.captchaStatus(ctx); status != CaptchaRejected {
		t.Fatalf("empty selection status = %q (%q), want rejected", status, message)
	}

	time.Sleep(1500 * time.Millisecond)

	out, err := controller.pickIconsTool().Handler(ctx, map[string]any{}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("auto pick handler: %v", err)
	}

	result, ok := out.(*PickResult)
	if !ok {
		t.Fatalf("auto pick output = %T", out)
	}

	if !result.Auto || !result.Clicked || !result.Confirmed || result.Confidence < 0.5 {
		t.Fatalf("result = %+v", result)
	}

	if result.Status != CaptchaSolved {
		t.Fatalf("status = %q (%q), want solved", result.Status, result.Message)
	}
}

func TestWindowsSamePIDWindowSwitchE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	state := startWindowsFixture(t, "-Captcha")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	mainScene := waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)
	mainTarget := controller.Target()
	if mainTarget == nil || mainTarget.handle == 0 {
		t.Fatalf("main target has no handle: %+v", mainTarget)
	}

	waitForWindowsScene(t, ctx, controller, windowsSliderTitle, windowsSliderReady)
	sliderTarget := controller.Target()
	if sliderTarget == nil || sliderTarget.handle == 0 {
		t.Fatalf("slider target has no handle: %+v", sliderTarget)
	}
	if sliderTarget.handle == mainTarget.handle {
		t.Fatalf("same window handle for main and slider: %#x", mainTarget.handle)
	}

	if _, err := controller.ObserveApp(ctx, windowsFixtureTitle); err != nil {
		t.Fatalf("ObserveApp(main): %v", err)
	}

	controller.mu.Lock()
	sceneBefore := controller.scene
	controller.mu.Unlock()
	if sceneBefore == nil {
		t.Fatal("main scene is nil before switching windows")
	}

	if _, err := controller.Activate(ctx, windowsSliderTitle); err != nil {
		t.Fatalf("Activate(slider): %v", err)
	}

	controller.mu.Lock()
	sceneAfter := controller.scene
	targetAfter := controller.target
	controller.mu.Unlock()

	if sceneAfter != nil {
		t.Fatalf("scene = %+v, want nil after switching windows", sceneAfter)
	}
	if targetAfter == nil || targetAfter.handle != sliderTarget.handle {
		t.Fatalf("target = %+v, want slider handle %#x", targetAfter, sliderTarget.handle)
	}

	mainScene = waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)
	save := findWindowsNode(mainScene, "AXButton", "Save")
	if save == nil {
		t.Fatal("Save button not found after switching back")
	}

	pressWindowsFixture(t, ctx, controller, windowsFixtureTitle, save.ID)
	waitForWindowsState(t, state, "save")
}

func TestWindowsFindKeepsTargetE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	startWindowsFixture(t, "-Captcha")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForWindowsScene(t, ctx, controller, windowsSliderTitle, windowsSliderReady)
	waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)

	backend := controller.backend.(*windowsBackend)

	controller.mu.Lock()
	pid, hwnd := backend.pid, backend.hwnd
	controller.mu.Unlock()

	window, err := backend.Find(ctx, windowsSliderTitle)
	if err != nil {
		t.Fatalf("Find(slider): %v", err)
	}
	if window.handle == 0 || window.handle == hwnd {
		t.Fatalf("found window = %+v, want a different slider handle", window)
	}

	controller.mu.Lock()
	defer controller.mu.Unlock()

	if backend.pid != pid || backend.hwnd != hwnd {
		t.Fatalf("Find changed target state: pid=%d hwnd=%#x, want pid=%d hwnd=%#x",
			backend.pid, backend.hwnd, pid, hwnd)
	}
	if backend.pendingHwnd != window.handle {
		t.Fatalf("pending = %#x, want %#x", backend.pendingHwnd, window.handle)
	}
}

func TestWindowsSameTitleWindowE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	state := startWindowsFixture(t, "-Captcha", "-SameTitle")
	controller := newWindowsFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsSliderReady)

	track := findWindowsNode(scene, "AXGroup", "Slider Track")
	if track == nil {
		t.Fatal("Slider Track not found in same-title scene")
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind: "click",
		X:    int(track.Bounds.X + track.Bounds.W/2),
		Y:    int(track.Bounds.Y + track.Bounds.H/2),
	}); err != nil {
		t.Fatalf("click same-title slider track: %v", err)
	}

	waitForWindowsState(t, state, "slider-track")
}

func TestWindowsLaunchThenClickE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Windows desktop integration test")
	}

	stateA := startWindowsFixture(t)
	var stateB string

	controller, err := New(Options{
		Launch: func(context.Context, string, string) error {
			stateB = startWindowsFixture(t, "-Title", "Fixture B")

			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForWindowsScene(t, ctx, controller, windowsFixtureTitle, windowsFixtureReady)

	window, err := controller.Launch(ctx, "Fixture B")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if window == nil || window.handle == 0 {
		t.Fatalf("launched window has no handle: %+v", window)
	}

	target := controller.Target()
	if target == nil || target.handle != window.handle {
		t.Fatalf("target = %+v, want launched handle %#x", target, window.handle)
	}

	shot, err := controller.Screenshot(ctx)
	if err != nil {
		t.Fatalf("Screenshot after launch: %v", err)
	}
	if shot.Window == nil {
		t.Fatalf("screenshot has no window bounds: %+v", shot)
	}

	x := int(shot.Window.X + shot.Window.W/2)
	y := int(shot.Window.Y + shot.Window.H/2)

	if err := controller.Synthesize(ctx, SyntheticEvent{Kind: "click", X: x, Y: y}); err != nil {
		t.Fatalf("click after launch: %v", err)
	}

	waitForWindowsState(t, stateB, "main-click")

	if data, err := os.ReadFile(stateA); err == nil && strings.Contains(string(data), "main-click") {
		t.Fatalf("click landed on the old window; state A = %q", string(data))
	}
}

func TestWindowsWindowFollowE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop E2E")
	}

	startWindowsFixture(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	controller := newWindowsFixtureController(t, nil)

	var scene *Scene

	deadline := time.Now().Add(30 * time.Second)
	for {
		observed, err := controller.ObserveApp(ctx, windowsFixtureTitle)
		if err == nil && observed.Count() > 0 && len(observed.Find("Captcha")) > 0 {
			scene = observed
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fixture window never appeared: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("fixture window never appeared: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}

	matches := scene.Find("Captcha")
	if len(matches) == 0 {
		t.Fatal("Captcha button not found")
	}

	if _, err := controller.Activate(ctx, windowsFixtureTitle); err != nil {
		if errors.Is(err, ErrAppChanged) || errors.Is(err, ErrNeedsElevation) {
			t.Skipf("cannot bring the fixture to the foreground in this desktop session: %v", err)
		}
		t.Fatalf("Activate: %v", err)
	}
	if _, err := controller.Act(ctx, matches[0].ID, "press", nil); err != nil {
		if errors.Is(err, ErrAppChanged) {
			t.Skipf("fixture lost the foreground during Act: %v", err)
		}
		t.Fatalf("Act: %v", err)
	}

	// The Captcha button opens the slider form: a new top-level window in the same
	// process. The controller should adopt it as the target.
	deadline = time.Now().Add(3 * time.Second)
	for {
		target := controller.Target()
		if target != nil && target.Title == windowsSliderTitle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("target did not follow the new window: %+v", target)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
