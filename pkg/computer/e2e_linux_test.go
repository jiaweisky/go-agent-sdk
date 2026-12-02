//go:build linux

package computer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/xgb/xproto"
	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

const (
	linuxFixtureTitle = "Computer Fixture"
	linuxSliderTitle  = "请完成拼图验证"
	linuxIconTitle    = "示例应用"
)

// TestLinuxFixtureE2E mirrors the Windows fixture E2E: it drives the main
// window controls over real AT-SPI and X11/XTEST, and checks the Tesseract OCR
// helper when tesseract and the eng language pack are installed.
func TestLinuxFixtureE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	title, state := startLinuxFixture(t)

	var (
		helper string
		vision Vision
	)

	if linuxOCRAvailable(t) {
		helper = buildLinuxOCRHelper(t)

		provider, err := NewOCRProvider(helper)
		if err != nil {
			t.Fatalf("NewOCRProvider: %v", err)
		}

		vision = provider
	}

	controller := newLinuxFixtureController(t, vision)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, title, linuxFixtureReady)

	save := findLinuxNode(scene, "AXButton", "Save")
	if save == nil {
		t.Fatalf("Save button not found in %d nodes", scene.Count())
	}

	if len(save.Actions) == 0 {
		t.Fatalf("Save button exposes no actions: %+v", save)
	}

	captcha := findLinuxNode(scene, "AXButton", "Captcha")
	if captcha == nil {
		t.Fatalf("Captcha button not found in %d nodes", scene.Count())
	}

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

	data := readScreenshot(t, shot.Path)
	if !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Fatalf("screenshot is not a PNG (%d bytes)", len(data))
	}

	if helper != "" {
		boxes, available := runLinuxOCR(t, helper, shot.Path)

		if available {
			foundCaptcha := false

			for _, box := range boxes {
				if linuxOCRMatches(box.Text, "Captcha") {
					foundCaptcha = true

					break
				}
			}

			if !foundCaptcha {
				t.Fatalf("Linux OCR did not find Captcha: %+v", boxes)
			}

			candidates, err := controller.OCR(ctx, 20)
			if err != nil {
				t.Fatalf("OCR: %v", err)
			}

			var captchaCandidate *Candidate

			for index := range candidates {
				if linuxOCRMatches(candidates[index].Text, "Captcha") {
					captchaCandidate = &candidates[index]

					break
				}
			}

			if captchaCandidate == nil {
				t.Fatalf("OCR did not find Captcha: %+v", candidates)
			}

			if captchaCandidate.Ref == "" {
				t.Fatalf("OCR Captcha has no accessibility ref: %+v", captchaCandidate)
			}
		}
	}

	name := findLinuxTextField(scene, "Name")
	if name == nil {
		t.Fatalf("Name field not found in scene")
	}

	if _, err := controller.Act(ctx, name.ID, "setValue", map[string]any{"value": "hello"}); err != nil {
		t.Fatalf("setValue: %v", err)
	}

	scene = waitForLinuxValue(t, ctx, controller, title, "hello")

	save = findLinuxNode(scene, "AXButton", "Save")
	if save == nil {
		t.Fatalf("Save button not found after setValue")
	}

	pressLinuxFixture(t, ctx, controller, title, save.ID)
	waitForLinuxState(t, state, "save")

	scene = waitForLinuxScene(t, ctx, controller, title, linuxFixtureReady)

	right := findLinuxNode(scene, "AXButton", "Right Click")
	if right == nil {
		t.Fatalf("Right Click button not found")
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind:   "click",
		Button: "right",
		X:      int(right.Bounds.X + right.Bounds.W/2),
		Y:      int(right.Bounds.Y + right.Bounds.H/2),
	}); err != nil {
		t.Fatalf("right click: %v", err)
	}

	waitForLinuxState(t, state, "right")

	if findLinuxNode(scene, "AXGroup", "Canvas") == nil {
		t.Fatalf("Canvas group not found in scene")
	}
}

// TestLinuxSliderCaptchaE2E mirrors the Windows slider captcha E2E: a wrong
// drag is rejected, then the tool auto-detects and solves the puzzle.
func TestLinuxSliderCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	startLinuxFixture(t, "--captcha")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, linuxSliderTitle, linuxSliderReady)

	photo := findLinuxNode(scene, "AXGroup", "Puzzle Photo")
	track := findLinuxNode(scene, "AXGroup", "Slider Track")

	if photo == nil || track == nil {
		t.Fatalf("captcha regions not found: photo=%+v track=%+v", photo, track)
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

	waitForLinuxScene(t, ctx, controller, linuxSliderTitle, linuxSliderReady)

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
		t.Fatalf("auto slider result = %+v", result)
	}
}

// TestLinuxSliderOverrideE2E mirrors the Windows override test: measured
// piece/gap points are passed while the tool still auto-detects the image.
func TestLinuxSliderOverrideE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	startLinuxFixture(t, "--captcha")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, linuxSliderTitle, linuxSliderReady)

	photo := findLinuxNode(scene, "AXGroup", "Puzzle Photo")
	track := findLinuxNode(scene, "AXGroup", "Slider Track")

	if photo == nil || track == nil {
		t.Fatalf("captcha regions not found: photo=%+v track=%+v", photo, track)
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
		t.Fatalf("override result = %+v", result)
	}
}

// TestLinuxIconCaptchaE2E mirrors the Windows icon captcha E2E: submitting an
// empty selection is rejected, then the tool detects and picks the icons.
func TestLinuxIconCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	startLinuxFixture(t, "--icon-captcha")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, linuxIconTitle, linuxIconReady)

	confirm := findLinuxNode(scene, "AXButton", "确认")
	if confirm == nil {
		t.Fatalf("confirm button not found")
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

// TestLinuxSamePIDWindowSwitchE2E mirrors the Windows same-process window
// switch test using the main and slider windows from one fixture process.
func TestLinuxSamePIDWindowSwitchE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	_, state := startLinuxFixture(t, "--captcha")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	mainScene := waitForLinuxScene(t, ctx, controller, linuxFixtureTitle, linuxFixtureReady)
	mainSave := findLinuxNode(mainScene, "AXButton", "Save")
	if mainSave == nil {
		t.Fatal("main Save button not found")
	}

	mainTarget := controller.Target()
	if mainTarget == nil || mainTarget.handle == 0 {
		t.Fatalf("main target has no handle: %+v", mainTarget)
	}

	waitForLinuxScene(t, ctx, controller, linuxSliderTitle, linuxSliderReady)
	sliderTarget := controller.Target()
	if sliderTarget == nil || sliderTarget.handle == 0 {
		t.Fatalf("slider target has no handle: %+v", sliderTarget)
	}

	if sliderTarget.handle == mainTarget.handle {
		t.Fatalf("same window handle for main and slider: %#x", mainTarget.handle)
	}

	if _, err := controller.ObserveApp(ctx, linuxFixtureTitle); err != nil {
		t.Fatalf("ObserveApp(main): %v", err)
	}

	controller.mu.Lock()
	sceneBefore := controller.scene
	controller.mu.Unlock()
	if sceneBefore == nil {
		t.Fatal("main scene is nil before switching windows")
	}

	if _, err := controller.Activate(ctx, linuxSliderTitle); err != nil {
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

	hitX := int(mainSave.Bounds.X + mainSave.Bounds.W/2)
	hitY := int(mainSave.Bounds.Y + mainSave.Bounds.H/2)

	if hit, err := controller.ElementAt(ctx, hitX, hitY); err == nil {
		if hit.Role == "AXWindow" || strings.EqualFold(hit.Name, "Save") {
			t.Fatalf("ElementAt hit the old main window after switching to the slider: %+v", hit)
		}
	}

	scene := waitForLinuxScene(t, ctx, controller, linuxFixtureTitle, linuxFixtureReady)
	save := findLinuxNode(scene, "AXButton", "Save")
	if save == nil {
		t.Fatal("Save button not found after switching back")
	}

	pressLinuxFixture(t, ctx, controller, linuxFixtureTitle, save.ID)
	waitForLinuxState(t, state, "save")

	window, err := controller.Launch(ctx, linuxSliderTitle)
	if err != nil {
		t.Fatalf("Launch(slider): %v", err)
	}

	if window.handle != sliderTarget.handle {
		t.Fatalf("Launch target = %#x, want slider handle %#x", window.handle, sliderTarget.handle)
	}

	if hit, err := controller.ElementAt(ctx, hitX, hitY); err == nil {
		if hit.Role == "AXWindow" || strings.EqualFold(hit.Name, "Save") {
			t.Fatalf("ElementAt hit the old main window after Launch: %+v", hit)
		}
	}
}

// TestLinuxFindKeepsTargetE2E mirrors the Windows test that Find does not
// mutate the controller's active backend target.
func TestLinuxFindKeepsTargetE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	startLinuxFixture(t, "--captcha")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForLinuxScene(t, ctx, controller, linuxSliderTitle, linuxSliderReady)
	waitForLinuxScene(t, ctx, controller, linuxFixtureTitle, linuxFixtureReady)

	backend := controller.backend.(*linuxBackend)

	controller.mu.Lock()
	pid, handle := backend.pid, backend.handle
	controller.mu.Unlock()

	window, err := backend.Find(ctx, linuxSliderTitle)
	if err != nil {
		t.Fatalf("Find(slider): %v", err)
	}

	if window.handle == 0 || window.handle == handle {
		t.Fatalf("found window = %+v, want a different slider handle", window)
	}

	controller.mu.Lock()
	defer controller.mu.Unlock()

	if backend.pid != pid || backend.handle != handle {
		t.Fatalf("Find changed target state: pid=%d handle=%#x, want pid=%d handle=%#x",
			backend.pid, backend.handle, pid, handle)
	}
}

// TestLinuxSameTitleWindowE2E mirrors the Windows same-title test: the slider
// shares the main window title, and clicking its track must hit the slider.
func TestLinuxSameTitleWindowE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	_, state := startLinuxFixture(t, "--captcha", "--same-title")
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, linuxFixtureTitle, linuxSliderReady)

	track := findLinuxNode(scene, "AXGroup", "Slider Track")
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

	waitForLinuxState(t, state, "slider-track")
}

// TestLinuxLaunchThenClickE2E mirrors the Windows launch test: launching a
// second fixture retargets the controller and the click lands there.
func TestLinuxLaunchThenClickE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	_, stateA := startLinuxFixture(t)
	var stateB string

	controller, err := New(Options{
		Launch: func(context.Context, string, string) error {
			_, stateB = startLinuxFixture(t, "--title", "Fixture B")

			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForLinuxScene(t, ctx, controller, linuxFixtureTitle, linuxFixtureReady)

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

	waitForLinuxState(t, stateB, "main-click")

	if data, err := os.ReadFile(stateA); err == nil && strings.Contains(string(data), "main-click") {
		t.Fatalf("click landed on the old window; state A = %q", string(data))
	}
}

type linuxOCRBox struct {
	Text string `json:"text"`
}

func linuxOCRAvailable(t *testing.T) bool {
	t.Helper()

	path, err := exec.LookPath("tesseract")
	if err != nil {
		t.Log("tesseract not installed; skipping Linux OCR assertions")

		return false
	}

	out, err := exec.Command(path, "--list-langs").CombinedOutput()
	if err != nil {
		t.Logf("tesseract --list-langs failed; skipping OCR assertions: %v\n%s", err, out)

		return false
	}

	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "eng" {
			return true
		}
	}

	t.Log("tesseract eng language pack not installed; skipping OCR assertions")

	return false
}

func buildLinuxOCRHelper(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}

	helper := filepath.Join(t.TempDir(), "visionocr")

	cmd := exec.Command("go", "build", "-o", helper, "./cmd/visionocrlinux")
	cmd.Dir = root

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build visionocrlinux: %v\n%s", err, out)
	}

	return helper
}

func runLinuxOCR(t *testing.T, helper, imagePath string) ([]linuxOCRBox, bool) {
	t.Helper()

	out, err := exec.Command(helper, imagePath).CombinedOutput()
	if err != nil {
		text := string(out)
		if strings.Contains(text, "tesseract is not installed") ||
			strings.Contains(text, "Failed loading language") ||
			strings.Contains(text, "Error opening data file") {
			t.Logf("Linux OCR unavailable: %s", strings.TrimSpace(text))

			return nil, false
		}

		t.Fatalf("visionocrlinux: %v\n%s", err, out)
	}

	var boxes []linuxOCRBox
	if err := json.Unmarshal(out, &boxes); err != nil {
		t.Fatalf("visionocrlinux output: %v\n%s", err, out)
	}

	return boxes, true
}

func linuxOCRMatches(text, want string) bool {
	normalized := strings.ToLower(strings.TrimSpace(text))
	target := strings.ToLower(want)

	return normalized == target || strings.Contains(normalized, target)
}

func startLinuxFixture(t *testing.T, flags ...string) (string, string) {
	t.Helper()

	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}

	if out, err := exec.Command(python, "-c",
		"import gi; gi.require_version('Gtk','3.0'); from gi.repository import Gtk; import cairo").
		CombinedOutput(); err != nil {
		t.Skipf("python3-gi/GTK3/cairo not available: %v\n%s", err, out)
	}

	if err := CheckGUI(); err != nil {
		t.Skipf("no GUI session: %v", err)
	}

	script, err := filepath.Abs(filepath.Join("..", "..", "testdata", "fixtureapplinux", "fixture.py"))
	if err != nil {
		t.Fatalf("fixture path: %v", err)
	}

	title := linuxFixtureTitle

	for index, flag := range flags {
		if flag == "--title" && index+1 < len(flags) {
			title = flags[index+1]
		}
	}

	state := filepath.Join(t.TempDir(), "state.log")

	args := append([]string{script}, flags...)
	cmd := exec.Command(python, args...)
	cmd.Env = append(os.Environ(), "FIXTURE_STATE="+state)
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}

	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_, _ = cmd.Process.Wait()
	})

	return title, state
}

func newLinuxFixtureController(t *testing.T, vision Vision) *Controller {
	t.Helper()

	controller, err := New(Options{Vision: vision})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Cleanup(func() { _ = controller.Close() })

	return controller
}

func waitForLinuxScene(t *testing.T, ctx context.Context, controller *Controller, title string,
	ready func(*Scene) bool) *Scene {
	t.Helper()

	if ready == nil {
		ready = func(*Scene) bool { return true }
	}

	var last error

	for attempt := 0; attempt < 150; attempt++ {
		scene, err := controller.ObserveApp(ctx, title)
		if err == nil && scene.Count() > 0 && ready(scene) {
			return scene
		}

		last = err

		select {
		case <-ctx.Done():
			t.Fatalf("%s window never appeared: %v", title, last)
		case <-time.After(100 * time.Millisecond):
		}
	}

	t.Fatalf("%s window never appeared: %v", title, last)

	return nil
}

func linuxFixtureReady(scene *Scene) bool {
	return findLinuxNode(scene, "AXButton", "Save") != nil &&
		findLinuxNode(scene, "AXButton", "Captcha") != nil &&
		findLinuxTextField(scene, "Name") != nil
}

func linuxSliderReady(scene *Scene) bool {
	return findLinuxNode(scene, "AXGroup", "Puzzle Photo") != nil &&
		findLinuxNode(scene, "AXGroup", "Slider Track") != nil
}

func linuxIconReady(scene *Scene) bool {
	return findLinuxNode(scene, "AXButton", "确认") != nil
}

func findLinuxNode(scene *Scene, role, namePart string) *Node {
	var match *Node

	scene.Walk(func(node *Node) {
		if match != nil || node.Role != role {
			return
		}

		if namePart != "" && !strings.Contains(strings.ToLower(node.Name), strings.ToLower(namePart)) {
			return
		}

		match = node
	})

	return match
}

func findLinuxTextField(scene *Scene, name string) *Node {
	if node := findLinuxNode(scene, "AXTextField", name); node != nil {
		return node
	}

	return findLinuxNode(scene, "AXTextArea", name)
}

func pressLinuxFixture(t *testing.T, ctx context.Context, controller *Controller, title, ref string) {
	t.Helper()

	var last error

	for attempt := 0; attempt < 20; attempt++ {
		if _, err := controller.Activate(ctx, title); err != nil {
			return
		}

		if _, err := controller.Act(ctx, ref, "press", nil); err == nil {
			return
		} else {
			last = err
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("press: %v", last)
}

func waitForLinuxState(t *testing.T, path, want string) {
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

func waitForLinuxValue(t *testing.T, ctx context.Context, controller *Controller, title, want string) *Scene {
	t.Helper()

	var last *Scene

	for attempt := 0; attempt < 30; attempt++ {
		scene, err := controller.ObserveApp(ctx, title)
		if err == nil {
			last = scene

			found := false
			scene.Walk(func(node *Node) {
				if strings.Contains(node.Value, want) {
					found = true
				}
			})

			if found {
				return scene
			}
		}

		select {
		case <-ctx.Done():
			t.Fatalf("value %q never appeared: %v", want, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}

	t.Fatalf("value %q never appeared: %+v", want, last)

	return nil
}

func readScreenshot(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read screenshot %s: %v", path, err)
	}

	return data
}

// TestLinuxModifierAwareTypeE2E guards typing while Caps Lock or Shift is
// active: typeText must cancel the modifier effect for the duration of the
// synthetic text and restore the original state afterwards.
func TestLinuxModifierAwareTypeE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the Linux desktop integration test")
	}

	title, _ := startLinuxFixture(t)
	controller := newLinuxFixtureController(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForLinuxScene(t, ctx, controller, title, linuxFixtureReady)

	name := findLinuxTextField(scene, "Name")
	if name == nil || name.Bounds.W <= 0 {
		t.Fatalf("Name entry missing: %+v", name)
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind: "click",
		X:    int(name.Bounds.X + name.Bounds.W/2),
		Y:    int(name.Bounds.Y + name.Bounds.H/2),
	}); err != nil {
		t.Fatalf("click Name: %v", err)
	}

	backend := controller.backend.(*linuxBackend)

	reply, err := xproto.QueryPointer(backend.x.conn, backend.x.root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer: %v", err)
	}

	if reply.Mask&xproto.KeyButMaskLock == 0 {
		if err := controller.Synthesize(ctx, SyntheticEvent{Kind: "key", Combo: "capslock"}); err != nil {
			t.Fatalf("enable Caps Lock: %v", err)
		}

		t.Cleanup(func() {
			_ = controller.Synthesize(context.Background(), SyntheticEvent{Kind: "key", Combo: "capslock"})
		})
	}

	km, err := backend.x.keymap()
	if err != nil {
		t.Fatalf("keymap: %v", err)
	}

	shiftCode, _, ok := km.find(lxKeysymShift)
	if !ok {
		t.Fatal("Shift keycode not found")
	}

	if err := backend.x.sendKeycode(shiftCode, true); err != nil {
		t.Fatalf("press Shift: %v", err)
	}

	defer func() {
		_ = backend.x.sendKeycode(shiftCode, false)
		backend.x.Sync()
	}()

	if err := controller.Synthesize(ctx, SyntheticEvent{Kind: "key", Combo: "ctrl+a"}); err != nil {
		t.Fatalf("select Name: %v", err)
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{Kind: "paste", Text: "Hello"}); err != nil {
		t.Fatalf("type Name: %v", err)
	}

	waitForLinuxValue(t, ctx, controller, title, "Hello")
}
