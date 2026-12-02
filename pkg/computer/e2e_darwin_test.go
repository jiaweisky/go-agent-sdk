//go:build darwin && cgo

package computer

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

// TestFixtureE2E drives a purpose-built AppKit app over the real Accessibility
// API. It needs Accessibility permission for the test process, so it is opt-in.
func TestFixtureE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixturemain"

	binary := buildFixture(t, appName)
	vision := buildVision(t)
	state := filepath.Join(t.TempDir(), "state.log")

	cmd := exec.Command(binary)
	cmd.Env = append(os.Environ(), "FIXTURE_STATE="+state)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	provider, err := NewOCRProvider(vision)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	controller, err := New(Options{Vision: provider})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	scene := waitForScene(t, ctx, controller, appName)
	nameField := scene.Find("AXTextField")
	if len(nameField) == 0 {
		t.Fatalf("Name field not found in %d nodes", scene.Count())
	}

	if _, err := controller.Act(ctx, nameField[0].ID, "setValue", map[string]any{"value": "hello"}); err != nil {
		t.Fatalf("setValue: %v", err)
	}

	scene = waitForValue(t, ctx, controller, appName, "hello")
	save := scene.Find("Save")
	if len(save) == 0 {
		t.Fatalf("Save button not found in %d nodes", scene.Count())
	}

	x := int(save[0].Bounds.X + save[0].Bounds.W/2)
	y := int(save[0].Bounds.Y + save[0].Bounds.H/2)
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

	candidates, err := controller.OCR(ctx, 20)
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}

	var saveCandidate *Candidate
	for i := range candidates {
		if strings.EqualFold(candidates[i].Text, "Save") {
			saveCandidate = &candidates[i]
			break
		}
	}

	if saveCandidate == nil {
		t.Fatalf("OCR did not find Save: %+v", candidates)
	}

	if saveCandidate.Ref == "" {
		t.Fatalf("OCR Save has no accessibility ref: %+v", saveCandidate)
	}

	if err := pressFixture(t, ctx, controller, appName, save[0].ID); err != nil {
		t.Fatalf("press: %v", err)
	}

	waitForState(t, state, "save")

	rightClick := scene.Find("Right Click")
	if len(rightClick) == 0 {
		t.Fatalf("Right Click button not found")
	}

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind: "click", Button: "right",
		X: int(rightClick[0].Bounds.X + rightClick[0].Bounds.W/2),
		Y: int(rightClick[0].Bounds.Y + rightClick[0].Bounds.H/2),
	}); err != nil {
		t.Fatalf("right click: %v", err)
	}

	waitForState(t, state, "right")
}

func startFixtureProcess(t *testing.T, binary, state string, args ...string) *exec.Cmd {
	t.Helper()

	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), "FIXTURE_STATE="+state)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}

	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	return cmd
}

func TestLaunchThenClickE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appA = "fixturelauncha"
	const appB = "fixturelaunchb"

	binaryA := buildFixture(t, appA)
	binaryB := buildFixture(t, appB)

	stateA := filepath.Join(t.TempDir(), "state-a.log")
	stateB := filepath.Join(t.TempDir(), "state-b.log")

	startFixtureProcess(t, binaryA, stateA, "--title", "Fixture A")

	startedB := false
	controller, err := New(Options{
		Launch: func(context.Context, string, string) error {
			if !startedB {
				startFixtureProcess(t, binaryB, stateB, "--title", "Fixture B")
				startedB = true
			}

			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForTitle(t, ctx, controller, appA, "Fixture A", nil)

	window, err := controller.Launch(ctx, appB)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	if window == nil || window.PID == 0 {
		t.Fatalf("launched window = %+v", window)
	}

	scene := waitForTitle(t, ctx, controller, appB, "Fixture B", nil)
	shot, err := controller.Screenshot(ctx)
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	if shot.Window == nil {
		t.Fatal("screenshot has no window bounds")
	}

	save := scene.Find("Save")
	if len(save) == 0 {
		t.Fatal("Save button not found after launch")
	}

	if err := pressFixture(t, ctx, controller, appB, save[0].ID); err != nil {
		t.Fatalf("press: %v", err)
	}

	waitForState(t, stateB, "save")
}

func TestFindKeepsTargetE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixturefind"

	binary := buildFixture(t, appName)
	state := filepath.Join(t.TempDir(), "state.log")
	startFixtureProcess(t, binary, state)

	controller, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	waitForTitle(t, ctx, controller, appName, "Computer Fixture", nil)
	before := controller.Target()

	if _, err := controller.Find(ctx, "Save"); err != nil {
		t.Fatalf("Find: %v", err)
	}

	after := controller.Target()
	if before == nil || after == nil || before.PID != after.PID ||
		before.App != after.App || before.Title != after.Title {
		t.Fatalf("target changed: before=%+v after=%+v", before, after)
	}
}

func windowWidth(scene *Scene) float64 {
	if scene == nil || len(scene.Nodes) == 0 {
		return -1
	}

	return scene.Nodes[0].Bounds.W
}

func TestSamePIDWindowSwitchE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixturewindows"

	binary := buildFixture(t, appName)
	state := filepath.Join(t.TempDir(), "state.log")
	startFixtureProcess(t, binary, state)

	controller, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	mainScene := waitForTitle(t, ctx, controller, appName, "Computer Fixture", func(scene *Scene) bool {
		w := windowWidth(scene)

		return w >= 0 && w > 460
	})
	mainTarget := controller.Target()

	captchaButton := mainScene.Find("Captcha")
	if len(captchaButton) == 0 {
		t.Fatal("Captcha button not found")
	}

	if _, err := controller.Act(ctx, captchaButton[0].ID, "press", nil); err != nil {
		t.Fatalf("open captcha: %v", err)
	}

	sliderScene := waitForTitle(t, ctx, controller, appName, "请完成拼图验证", func(scene *Scene) bool {
		w := windowWidth(scene)

		return w >= 0 && w < 460
	})
	sliderTarget := controller.Target()

	if mainTarget == nil || sliderTarget == nil || mainTarget.PID != sliderTarget.PID {
		t.Fatalf("targets = %+v / %+v, want the same PID", mainTarget, sliderTarget)
	}

	if mainScene.Window == sliderScene.Window {
		t.Fatalf("window title did not change: %+v", mainScene.Window)
	}

	var closeButton *Node
	for _, node := range sliderScene.Find("AXButton") {
		if node.Bounds.W > 24 || node.Bounds.H > 24 {
			continue
		}

		if closeButton == nil || node.Bounds.X < closeButton.Bounds.X {
			closeButton = node
		}
	}

	if closeButton == nil {
		t.Fatalf("slider close button not found: %v", sliderScene.Nodes)
	}

	if _, err := controller.Act(ctx, closeButton.ID, "press", nil); err != nil {
		t.Fatalf("close slider: %v", err)
	}

	scene := waitForTitle(t, ctx, controller, appName, "Computer Fixture", func(scene *Scene) bool {
		w := windowWidth(scene)

		return w >= 0 && w > 460
	})
	save := scene.Find("Save")
	if len(save) == 0 {
		t.Fatal("Save button not found after closing slider")
	}

	if err := pressFixture(t, ctx, controller, appName, save[0].ID); err != nil {
		t.Fatalf("press: %v", err)
	}

	waitForState(t, state, "save")
}

func TestSameTitleWindowE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixturesametitle"

	binary := buildFixture(t, appName)
	state := filepath.Join(t.TempDir(), "state.log")
	startFixtureProcess(t, binary, state, "--captcha", "--same-title")

	controller, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForTitle(t, ctx, controller, appName, "Computer Fixture", func(scene *Scene) bool {
		w := windowWidth(scene)

		return w >= 0 && w < 460
	})
	_, track := captchaRegions(scene.Nodes[0].Bounds)

	if err := controller.Synthesize(ctx, SyntheticEvent{
		Kind: "click",
		X:    int(track.X + track.W/2),
		Y:    int(track.Y + track.H/2),
	}); err != nil {
		t.Fatalf("click same-title track: %v", err)
	}

	waitForState(t, state, "slider-track")
}

func buildFixture(t *testing.T, name string) string {
	t.Helper()

	source := filepath.Join("..", "..", "testdata", "fixtureapp", "main.swift")
	binary := filepath.Join(t.TempDir(), name)

	cmd := exec.Command("swiftc", "-o", binary, source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}

	return binary
}

func buildVision(t *testing.T) string {
	t.Helper()

	source := filepath.Join("..", "..", "cmd", "visionocr", "main.swift")
	binary := filepath.Join(t.TempDir(), "visionocr")

	cmd := exec.Command("swiftc", "-O", "-o", binary, source, "-framework", "Vision", "-framework", "AppKit")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build visionocr: %v\n%s", err, out)
	}

	return binary
}

func waitForScene(t *testing.T, ctx context.Context, controller *Controller, appName string) *Scene {
	t.Helper()

	var last error
	for attempt := 0; attempt < 100; attempt++ {
		scene, err := controller.ObserveApp(ctx, appName)
		if err == nil && scene.Count() > 0 {
			return scene
		}

		last = err
		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("fixture window never appeared: %v", last)

	return nil
}

func pressFixture(t *testing.T, ctx context.Context, controller *Controller, appName, ref string) error {
	t.Helper()

	var last error
	for attempt := 0; attempt < 20; attempt++ {
		if _, err := controller.Activate(ctx, appName); err != nil {
			return err
		}

		if _, err := controller.Act(ctx, ref, "press", nil); err == nil {
			return nil
		} else if !errors.Is(err, ErrAppChanged) {
			return err
		} else {
			last = err
		}

		time.Sleep(100 * time.Millisecond)
	}

	return last
}

func waitForState(t *testing.T, path, want string) {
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

func waitForTitle(t *testing.T, ctx context.Context, controller *Controller, appName, title string,
	ready func(*Scene) bool) *Scene {
	t.Helper()

	var last string
	for attempt := 0; attempt < 100; attempt++ {
		scene, err := controller.ObserveApp(ctx, appName)
		if err == nil && strings.Contains(scene.Window, title) && (ready == nil || ready(scene)) {
			return scene
		}

		if err == nil {
			last = scene.Window
		} else {
			last = err.Error()
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("window %q never became ready: %s", title, last)

	return nil
}

func waitForValue(t *testing.T, ctx context.Context, controller *Controller, appName, value string) *Scene {
	t.Helper()

	var last string
	for attempt := 0; attempt < 100; attempt++ {
		scene, err := controller.ObserveApp(ctx, appName)
		if err == nil && len(scene.Find(value)) > 0 {
			return scene
		}

		if err == nil {
			last = scene.Window
		} else {
			last = err.Error()
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("value %q never appeared: %s", value, last)

	return nil
}

// TestCaptchaE2E drives the simulated slide-to-fit captcha in the fixture
// app: a wrong drag is rejected (验证拒绝/-1204), then a correct drag solves it.
func TestCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixturecaptcha"

	binary := buildFixture(t, appName)
	vision := buildVision(t)
	provider, err := NewOCRProvider(vision)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	cmd := exec.Command(binary, "--captcha")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	controller, err := New(Options{Vision: provider})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForCaptcha(t, ctx, controller, appName)
	window := scene.Nodes[0].Bounds
	photo, track := captchaRegions(window)

	target, err := controller.SliderTargetTrack(ctx, photo, track)
	if err != nil {
		t.Fatalf("SliderTargetTrack: %v", err)
	}

	// A deliberately wrong drag must be rejected with 验证拒绝(-1204).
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

	// Wait for the fixture to reset with a new gap, then solve it with the
	// fully auto-detected slider tool (no image/track/piece/gap arguments).
	time.Sleep(2200 * time.Millisecond)

	scene = waitForCaptcha(t, ctx, controller, appName)
	_ = scene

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

func waitForCaptcha(t *testing.T, ctx context.Context, controller *Controller, appName string) *Scene {
	t.Helper()

	var last string
	for attempt := 0; attempt < 100; attempt++ {
		scene, err := controller.ObserveApp(ctx, appName)
		if err == nil && strings.Contains(scene.Window, "请完成拼图验证") && scene.Count() > 0 {
			return scene
		}

		if err == nil {
			last = scene.Window
		} else {
			last = err.Error()
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("captcha window never appeared: %s", last)

	return nil
}

// captchaRegions mirrors testdata/fixtureapp/main.swift's captcha layout.
func captchaRegions(window Rect) (photo, track Rect) {
	const titleBar = 32.0

	contentHeight := window.H - titleBar

	photo = Rect{
		X: window.X + 30,
		Y: window.Y + titleBar + (contentHeight - (88 + 180)),
		W: 360,
		H: 180,
	}
	track = Rect{
		X: window.X + 30,
		Y: window.Y + titleBar + (contentHeight - (48 + 26)),
		W: 360,
		H: 26,
	}

	return photo, track
}

// TestIconCaptchaE2E drives the simulated ordered-icon captcha: the tool matches
// the title icons inside the photo, clicks them in order, confirms, and the
// captcha closes.
func TestIconCaptchaE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixtureicons"

	binary := buildFixture(t, appName)
	vision := buildVision(t)
	provider, err := NewOCRProvider(vision)
	if err != nil {
		t.Fatalf("NewOCRProvider: %v", err)
	}

	cmd := exec.Command(binary, "--icon-captcha")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	controller, err := New(Options{Vision: provider})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForWindowTitle(t, ctx, controller, appName, "示例应用")
	templates, image, confirm := iconCaptchaRegions(scene.Nodes[0].Bounds)

	if err := controller.Synthesize(ctx, SyntheticEvent{Kind: "click", X: confirm.X, Y: confirm.Y}); err != nil {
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

	_ = templates
	_ = image
}

func waitForWindowTitle(t *testing.T, ctx context.Context, controller *Controller, appName, title string) *Scene {
	t.Helper()

	var last string
	for attempt := 0; attempt < 100; attempt++ {
		scene, err := controller.ObserveApp(ctx, appName)
		if err == nil && strings.Contains(scene.Window, title) && scene.Count() > 0 {
			return scene
		}

		if err == nil {
			last = scene.Window
		} else {
			last = err.Error()
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("window %q never appeared: %s", title, last)

	return nil
}

// iconCaptchaRegions mirrors testdata/fixtureapp/main.swift's icon-captcha layout.
func iconCaptchaRegions(window Rect) (templates []Rect, image Rect, confirm Point) {
	const titleBar = 32.0

	contentHeight := window.H - titleBar

	global := func(x, y, w, h float64) Rect {
		return Rect{
			X: window.X + x,
			Y: window.Y + titleBar + (contentHeight - (y + h)),
			W: w,
			H: h,
		}
	}

	templates = []Rect{
		global(32, 332, 28, 28),
		global(72, 332, 28, 28),
		global(112, 332, 28, 28),
	}
	image = global(30, 90, 460, 220)
	confirm = Point{
		X: int(window.X + 260),
		Y: int(window.Y + titleBar + (contentHeight - 50)),
	}

	return templates, image, confirm
}

// TestSliderOverrideE2E passes measured piece/gap points (the fallback for
// outline/ghost pieces) and lets the tool auto-detect the image and track.
func TestSliderOverrideE2E(t *testing.T) {
	if os.Getenv("COMPUTER_E2E") == "" {
		t.Skip("set COMPUTER_E2E=1 to run the desktop integration test")
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not available")
	}

	const appName = "fixtureoverride"

	binary := buildFixture(t, appName)
	cmd := exec.Command(binary, "--captcha")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	controller, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scene := waitForCaptcha(t, ctx, controller, appName)
	photo, track := captchaRegions(scene.Nodes[0].Bounds)

	target, err := controller.SliderTargetTrack(ctx, photo, track)
	if err != nil {
		t.Fatalf("SliderTargetTrack: %v", err)
	}

	out, err := controller.sliderSolveTool().Handler(ctx, map[string]any{
		"x": photo.X, "y": photo.Y, "w": photo.W, "h": photo.H,
		"piece": map[string]any{"x": target.Piece.X, "y": target.Piece.Y},
		"gap":   map[string]any{"x": target.Gap.X, "y": target.Gap.Y},
		"track": map[string]any{"x": track.X, "y": track.Y, "w": track.W, "h": track.H},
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
