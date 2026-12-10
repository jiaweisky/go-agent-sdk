package computer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiaweisky/go-agent-sdk/pkg/agent"
)

type fakeBackend struct {
	window           *Window
	front            *Window
	scene            *Scene
	performed        []string
	performedArgs    []map[string]any
	performErr       error
	activated        []int
	activateErr      error
	after            *Scene
	afterFront       *Window
	snapshots        int
	scanLimits       []int
	snapshotPIDs     []int
	screenshotPID    int
	screenshotData   []byte
	screenshotBounds *Rect
	snapshotErr      error
	snapshotFailures int
	synthesized      []SyntheticEvent
	synthFront       *Window
	findAllowed      map[string]bool
	findFailures     int
	closeCalls       int
	closeErr         error
	surfaceCaps      SurfaceCapabilities
}

func (f *fakeBackend) SurfaceCapabilities() SurfaceCapabilities { return f.surfaceCaps }

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		window: &Window{PID: 1, App: "Fake", BundleID: "test.fake"},
		scene: &Scene{
			App: "Fake", BundleID: "test.fake", Window: "Main",
			Nodes: []Node{{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
				{ID: "n2", Role: "AXButton", Name: "Save", Actions: []string{"AXPress"}},
			}}},
		},
	}
}

func (f *fakeBackend) Close() error {
	f.closeCalls++

	return f.closeErr
}

func (f *fakeBackend) Frontmost(context.Context) (*Window, error) {
	if f.front != nil {
		return f.front, nil
	}
	return f.window, nil
}

func (f *fakeBackend) Find(_ context.Context, app string) (*Window, error) {
	if app == "" {
		return nil, ErrAppNotFound
	}

	if f.findFailures > 0 {
		f.findFailures--

		return nil, ErrAppNotFound
	}

	if f.findAllowed != nil && !f.findAllowed[app] {
		return nil, ErrAppNotFound
	}

	found := *f.window
	found.App = app
	return &found, nil
}

func (f *fakeBackend) Activate(_ context.Context, pid int) error {
	f.activated = append(f.activated, pid)
	if f.activateErr != nil {
		return f.activateErr
	}

	f.front = &Window{PID: pid, App: f.window.App}
	return nil
}

func (f *fakeBackend) Snapshot(_ context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	f.snapshots++

	if f.snapshotFailures > 0 {
		f.snapshotFailures--

		return nil, errors.New("no accessible window")
	}

	f.scanLimits = append(f.scanLimits, opts.MaxNodes)
	f.snapshotPIDs = append(f.snapshotPIDs, w.PID)

	if f.snapshotErr != nil && f.snapshots > 1 {
		return nil, f.snapshotErr
	}
	source := f.scene
	if f.snapshots > 1 && f.after != nil {
		source = f.after
	}
	data, _ := json.Marshal(source)
	var clone Scene
	_ = json.Unmarshal(data, &clone)
	return &clone, nil
}

func (f *fakeBackend) Perform(_ context.Context, ref, action string, args map[string]any) error {
	f.performed = append(f.performed, ref+":"+action)
	f.performedArgs = append(f.performedArgs, args)
	if f.afterFront != nil {
		f.front = f.afterFront
	}
	return f.performErr
}

func (f *fakeBackend) ElementAt(_ context.Context, pid, x, y int) (*Node, error) {
	return &Node{ID: "hit", Role: "AXButton", Name: "OK", Actions: []string{"AXPress"}}, nil
}

func (f *fakeBackend) Synthesize(_ context.Context, pid int, event SyntheticEvent) error {
	f.synthesized = append(f.synthesized, event)
	if f.synthFront != nil {
		f.front = f.synthFront
	}
	return nil
}

func (f *fakeBackend) Screenshot(_ context.Context, w *Window) ([]byte, string, *Rect, error) {
	f.screenshotPID = w.PID

	data := f.screenshotData
	if data == nil {
		data = []byte("png")
	}

	bounds := f.screenshotBounds
	if bounds == nil {
		bounds = &Rect{X: 0, Y: 0, W: 640, H: 480}
	}

	return data, "image/png", bounds, nil
}

func newTestController(t *testing.T, backend Backend) *Controller {
	t.Helper()
	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return controller
}

func TestObserveCompactsAndClassifies(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	scene, err := controller.Observe(context.Background())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if scene.InputMode == "" || scene.Fingerprint == "" {
		t.Fatalf("scene missing classification: %+v", scene)
	}
	if scene.Count() == 0 {
		t.Fatal("scene is empty")
	}
}

func TestFindRequiresObserve(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	controller.mu.Lock()
	controller.scene = nil
	controller.mu.Unlock()
	if _, err := controller.Find(context.Background(), "save"); err != nil {
		t.Fatalf("Find should observe first: %v", err)
	}
}

func TestActReturnsDiff(t *testing.T) {
	backend := newFakeBackend()
	backend.after = &Scene{
		App: "Fake", BundleID: "test.fake", Window: "Main",
		Nodes: []Node{{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save", Actions: []string{"AXPress"}},
			{ID: "n3", Role: "AXButton", Name: "Saved", Actions: []string{"AXPress"}},
		}}},
	}
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	result, err := controller.Act(context.Background(), "n2", "press", nil)
	if err != nil {
		t.Fatalf("Act: %v", err)
	}
	if len(backend.performed) != 1 || backend.performed[0] != "n2:press" {
		t.Fatalf("performed = %v", backend.performed)
	}
	if len(result.Diff.Added) != 1 || result.Diff.Added[0] != "AXButton:Saved" {
		t.Fatalf("diff added = %v", result.Diff.Added)
	}
}

func TestActBeforeObserve(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.Act(context.Background(), "n2", "press", nil); !errors.Is(err, ErrNoScene) {
		t.Fatalf("Act error = %v, want ErrNoScene", err)
	}
}

func TestAllowList(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	controller.Allow("com.apple.finder")
	if _, err := controller.Observe(context.Background()); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Observe error = %v, want ErrAppNotAllowed", err)
	}
	controller.ResetAllow()
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe after reset: %v", err)
	}
}

func TestWaitForTimeout(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	controller.poll = time.Millisecond
	_, err := controller.WaitFor(context.Background(), "does-not-exist", 5*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("WaitFor error = %v, want ErrTimeout", err)
	}
}

func TestTools(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	tools := controller.Tools()
	if len(tools) != 28 {
		t.Fatalf("Tools() = %d, want 28", len(tools))
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
		switch tool.Name {
		case "computer_act", "computer_do_steps", "computer_run_route", "computer_click_at", "computer_context_menu",
			"computer_drag_at", "computer_scroll_at", "computer_key", "computer_type", "computer_launch",
			"computer_slider_solve", "computer_pick_icons", "computer_click_text":
			if tool.Permission != PermissionAction {
				t.Fatalf("%s permission = %q, want %q", tool.Name, tool.Permission, PermissionAction)
			}
		}
	}
	for _, want := range []string{
		"computer_observe", "computer_find", "computer_find_text", "computer_element_at", "computer_activate", "computer_launch",
		"computer_ocr", "computer_click_text",
		"computer_act", "computer_do_steps", "computer_click_at", "computer_context_menu", "computer_drag_at",
		"computer_scroll_at", "computer_key",
		"computer_type", "computer_slider_solve", "computer_pick_icons",
		"computer_wait_for", "computer_read", "computer_screenshot", "computer_zoom", "computer_screens", "computer_evidence", "computer_routes",
		"computer_run_route", "computer_repair", "computer_profile",
	} {
		if !names[want] {
			t.Fatalf("missing tool %q (have %v)", want, names)
		}
	}

	readTools := map[string]bool{
		"computer_observe": true, "computer_find": true, "computer_find_text": true, "computer_element_at": true,
		"computer_ocr": true, "computer_read": true, "computer_screenshot": true, "computer_zoom": true, "computer_screens": true,
		"computer_evidence": true, "computer_wait_for": true, "computer_routes": true, "computer_profile": true,
	}
	for _, tool := range tools {
		if readTools[tool.Name] && tool.Permission != PermissionRead {
			t.Fatalf("%s permission = %q, want %q", tool.Name, tool.Permission, PermissionRead)
		}
	}
}

func TestActRefusesWhenTargetChanged(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	backend.front = &Window{PID: 99, App: "Other"}
	if _, err := controller.Act(context.Background(), "n2", "press", nil); !errors.Is(err, ErrAppChanged) {
		t.Fatalf("Act error = %v, want ErrAppChanged", err)
	}
	if len(backend.performed) != 0 {
		t.Fatalf("performed = %v, want none", backend.performed)
	}
}

func TestObserveAppTargetsBackgroundApp(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	scene, err := controller.ObserveApp(context.Background(), "WeCom")
	if err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}
	if scene.App != "Fake" {
		t.Fatalf("scene.App = %q", scene.App)
	}
	target := controller.Target()
	if target == nil || target.App != "WeCom" {
		t.Fatalf("target = %+v, want WeCom", target)
	}
}

func TestActivateBringsTargetForward(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Activate(context.Background(), "WeCom"); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if len(backend.activated) != 1 {
		t.Fatalf("activated = %v", backend.activated)
	}

	// Activating a different app drops the previous scene, so observe again.
	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp after activate: %v", err)
	}

	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act after activate: %v", err)
	}
}

func TestActReobservesOriginalTarget(t *testing.T) {
	backend := newFakeBackend()
	backend.afterFront = &Window{PID: 2, App: "Other"}
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act: %v", err)
	}
	if backend.front == nil || backend.front.PID != 2 {
		t.Fatalf("front = %+v, want pid 2", backend.front)
	}
	last := backend.snapshotPIDs[len(backend.snapshotPIDs)-1]
	if last != 1 {
		t.Fatalf("re-observe pid = %d, want original target 1", last)
	}
}

func TestScanLimitFollowsMaxNodes(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := backend.scanLimits[0]; got != 800 {
		t.Fatalf("scan limit = %d, want 800", got)
	}

	raised := newFakeBackend()
	wide, err := New(Options{Backend: raised, MaxNodes: 1000})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := wide.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := raised.scanLimits[0]; got != 1000 {
		t.Fatalf("raised scan limit = %d, want 1000", got)
	}
}

func TestScreenshotUsesTarget(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()
	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}
	result, err := controller.Screenshot(context.Background())
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}
	if backend.screenshotPID != 1 {
		t.Fatalf("screenshot pid = %d, want target 1", backend.screenshotPID)
	}
	if _, err := os.Stat(result.Path); err != nil {
		t.Fatalf("screenshot file: %v", err)
	}
}

func TestScreenshotActivatesTargetBeforeCapture(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()
	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}

	// Another app is covering the target; the capture must re-activate it first
	// instead of recording the covering app.
	backend.front = &Window{PID: 2, App: "Other"}

	result, err := controller.Screenshot(context.Background())
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	if backend.screenshotPID != 1 {
		t.Fatalf("screenshot pid = %d, want target 1", backend.screenshotPID)
	}

	if len(backend.activated) != 1 || backend.activated[0] != 1 {
		t.Fatalf("activated = %v, want [1]", backend.activated)
	}

	if !result.Activated || result.App != "WeCom" {
		t.Fatalf("result = %+v, want activated app WeCom", result)
	}
}

func TestScreenshotFailsWhenTargetCannotActivate(t *testing.T) {
	backend := newFakeBackend()
	backend.activateErr = errors.New("foreground lock")
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()
	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}

	backend.front = &Window{PID: 2, App: "Other"}

	_, err := controller.Screenshot(context.Background())
	if !errors.Is(err, ErrAppChanged) {
		t.Fatalf("Screenshot error = %v, want ErrAppChanged", err)
	}
	if backend.screenshotPID != 0 {
		t.Fatalf("screenshot ran on pid %d despite activation failure", backend.screenshotPID)
	}
}

func TestPruneScreenshots(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "computer-old.png")
	fresh := filepath.Join(dir, "computer-fresh.png")
	for _, path := range []string{old, fresh} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	pruneScreenshots(dir)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old screenshot still present: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh screenshot removed: %v", err)
	}
}

func TestActReportsUnverifiedWhenReobserveFails(t *testing.T) {
	backend := newFakeBackend()
	backend.snapshotErr = errors.New("window closed")
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	result, err := controller.Act(context.Background(), "n2", "press", nil)
	if err != nil {
		t.Fatalf("Act: %v", err)
	}
	if result.Verified {
		t.Fatal("Verified = true, want false")
	}
	if result.VerifyError == "" {
		t.Fatal("VerifyError is empty")
	}
	if controller.scene != nil {
		t.Fatal("scene was not cleared after a failed re-observe")
	}
}

func TestAllowIsCaseInsensitive(t *testing.T) {
	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Allow: []string{"fake"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe with lowercase allow: %v", err)
	}
}

func TestScreenshotDeniedByAllowList(t *testing.T) {
	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Allow: []string{"Other"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := controller.Screenshot(context.Background()); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Screenshot error = %v, want ErrAppNotAllowed", err)
	}
}

func TestActivateDeniedByAllowList(t *testing.T) {
	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Allow: []string{"Other"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := controller.Activate(context.Background(), "Fake"); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Activate error = %v, want ErrAppNotAllowed", err)
	}
}

func TestActDeniedAfterAllowNarrowing(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	controller.Allow("Other")
	if _, err := controller.Act(context.Background(), "n2", "press", nil); !errors.Is(err, ErrNoScene) {
		t.Fatalf("Act error = %v, want ErrNoScene after cached scene was cleared", err)
	}
}

func TestFindDeniedAfterAllowNarrowing(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	controller.Allow("Other")
	if _, err := controller.Find(context.Background(), "save"); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Find error = %v, want ErrAppNotAllowed", err)
	}
}

func TestWhitespaceAllowDoesNotMatchAll(t *testing.T) {
	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Allow: []string{"  "}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := controller.Observe(context.Background()); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Observe error = %v, want ErrAppNotAllowed", err)
	}
}

func TestDiffTracksValueChange(t *testing.T) {
	before := &Scene{Nodes: []Node{{Role: "AXTextField", Name: "Name", Value: "old"}}}
	after := &Scene{Nodes: []Node{{Role: "AXTextField", Name: "Name", Value: "new"}}}
	diff := diffScenes(before, after)
	if len(diff.Added) != 1 || diff.Added[0] != "AXTextField:Name=new" {
		t.Fatalf("added = %v", diff.Added)
	}
	if len(diff.Removed) != 1 || diff.Removed[0] != "AXTextField:Name=old" {
		t.Fatalf("removed = %v", diff.Removed)
	}
}

func TestElementAtRequiresTarget(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.ElementAt(context.Background(), 10, 20); !errors.Is(err, ErrNoScene) {
		t.Fatalf("ElementAt error = %v, want ErrNoScene", err)
	}
}

func TestElementAtResolvesNode(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	node, err := controller.ElementAt(context.Background(), 10, 20)
	if err != nil {
		t.Fatalf("ElementAt: %v", err)
	}
	if node.ID != "hit" || node.Name != "OK" {
		t.Fatalf("node = %+v", node)
	}
}

func TestRecordReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cassette.jsonl")
	recorder, err := Record(newFakeBackend(), path)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	recorded := newTestController(t, recorder)
	scene, err := recorded.Observe(context.Background())
	if err != nil {
		t.Fatalf("record Observe: %v", err)
	}

	if _, err := recorded.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("record Act: %v", err)
	}

	if _, err := recorded.Screenshot(context.Background()); err != nil {
		t.Fatalf("record Screenshot: %v", err)
	}

	if err := recorder.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	replay, err := ReplayFile(path)
	if err != nil {
		t.Fatalf("ReplayFile: %v", err)
	}

	replayed := newTestController(t, replay)
	replayedScene, err := replayed.Observe(context.Background())
	if err != nil {
		t.Fatalf("replay Observe: %v", err)
	}

	if replayedScene.Count() != scene.Count() {
		t.Fatalf("replayed nodes = %d, want %d", replayedScene.Count(), scene.Count())
	}

	if _, err := replayed.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("replay Act: %v", err)
	}

	if _, err := replayed.Screenshot(context.Background()); err != nil {
		t.Fatalf("replay Screenshot: %v", err)
	}
}

func TestReplayMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cassette.jsonl")
	recorder, err := Record(newFakeBackend(), path)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	controller := newTestController(t, recorder)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := recorder.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	replay, err := ReplayFile(path)
	if err != nil {
		t.Fatalf("ReplayFile: %v", err)
	}

	if _, err := replay.Snapshot(context.Background(), nil, ScanOptions{}); err == nil {
		t.Fatal("expected a frame-kind mismatch")
	}
}

func TestRoutePreservesArgs(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	args := map[string]any{"delta": 3}
	if _, err := controller.ActWithGoal(context.Background(), "n2", "scroll", args, "scroll"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "scroll")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	if route.Steps[0].Args["delta"] != 3 {
		t.Fatalf("step args = %v", route.Steps[0].Args)
	}

	backend.performedArgs = nil
	if err := controller.RunRoute(context.Background(), *route); err != nil {
		t.Fatalf("RunRoute: %v", err)
	}

	if len(backend.performedArgs) != 1 || backend.performedArgs[0]["delta"] != 3 {
		t.Fatalf("replayed args = %v", backend.performedArgs)
	}
}

func TestRedactsSetValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	graph, err := OpenGraph(path)
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	backend.scene.Nodes[0].Children[0].Value = "olds3cr3t"

	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "setValue",
		map[string]any{"value": "s3cr3t"}, "fill"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "fill")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	if !route.Steps[0].Secret || route.Steps[0].Args["value"] != nil {
		t.Fatalf("step = %+v", route.Steps[0])
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read graph: %v", err)
	}
	for _, secret := range []string{"s3cr3t", "olds3cr3t"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("secret %q was persisted in the graph", secret)
		}
	}

	if err := controller.RunRoute(context.Background(), *route); err == nil {
		t.Fatal("RunRoute replayed a redacted step")
	}
}

func TestRedactsPasteText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	graph, err := OpenGraph(path)
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := controller.SynthesizeWithGoal(context.Background(),
		SyntheticEvent{Kind: "paste", Text: "s3cr3t"}, "fill"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "fill")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	if !route.Steps[0].Secret || route.Steps[0].Synthetic == nil || route.Steps[0].Synthetic.Text != "" {
		t.Fatalf("step = %+v", route.Steps[0])
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read graph: %v", err)
	}
	if strings.Contains(string(data), "s3cr3t") {
		t.Fatal("paste text was persisted in the graph")
	}

	if err := controller.RunRoute(context.Background(), *route); err == nil {
		t.Fatal("RunRoute replayed a redacted step")
	}
}

func TestRecordSkipsUnknownRef(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "missing", "press", nil, "goal"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	// A skipped step breaks the goal, so the next known action must not start a
	// route that appears to begin at the goal's entry state.
	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "goal"); err != nil {
		t.Fatalf("second ActWithGoal: %v", err)
	}

	if history := controller.History("Fake"); len(history) != 0 {
		t.Fatalf("recorded %d transitions for a broken goal", len(history))
	}
}

func TestRunRouteRejectsUnknownAction(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	route := Route{
		App:   "Fake",
		Steps: []Step{{Event: "raw-ax-action", Locator: Locator{Role: "AXButton", Name: "Save"}}},
	}

	if err := controller.RunRoute(context.Background(), route); err == nil {
		t.Fatal("RunRoute accepted an unknown action")
	}
}

func TestCassetteReplayRejectsMismatchedArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cassette.jsonl")
	recorder, err := Record(newFakeBackend(), path)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	controller := newTestController(t, recorder)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := recorder.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	replay, err := ReplayFile(path)
	if err != nil {
		t.Fatalf("ReplayFile: %v", err)
	}

	if _, err := replay.Frontmost(context.Background()); err != nil {
		t.Fatalf("replay Frontmost: %v", err)
	}

	if _, err := replay.Snapshot(context.Background(), &Window{PID: 99}, ScanOptions{}); err == nil {
		t.Fatal("Snapshot accepted a different window")
	}
}

func TestLaunchTargetsApp(t *testing.T) {
	backend := newFakeBackend()
	backend.findFailures = 1

	launched := 0
	controller, err := New(Options{
		Backend: backend,
		Launch: func(context.Context, string, string) error {
			launched++

			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	window, err := controller.Launch(context.Background(), "Fake")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	if launched != 1 {
		t.Fatalf("launched = %d, want 1", launched)
	}

	if window.App != "Fake" {
		t.Fatalf("window = %+v", window)
	}

	if target := controller.Target(); target == nil || target.App != "Fake" {
		t.Fatalf("target = %+v, want Fake", target)
	}
}

func TestGoalLessActionBreaksGoal(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "g"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	// A goal-less action changes the UI and must break goal g.
	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "g"); err != nil {
		t.Fatalf("ActWithGoal after break: %v", err)
	}

	if history := controller.History("Fake"); len(history) != 2 {
		t.Fatalf("history = %d, want 2", len(history))
	}

	if routes := controller.Routes("Fake"); len(routes) != 1 || len(routes[0].Steps) != 1 {
		t.Fatalf("routes = %+v", routes)
	}
}

func TestPartialGoalScopedToApp(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.ObserveApp(context.Background(), "AppA"); err != nil {
		t.Fatalf("ObserveApp(AppA): %v", err)
	}

	// An unreplayable ref breaks goal g for AppA only.
	if _, err := controller.ActWithGoal(context.Background(), "missing", "press", nil, "g"); err != nil {
		t.Fatalf("ActWithGoal(AppA): %v", err)
	}

	if _, err := controller.ObserveApp(context.Background(), "AppB"); err != nil {
		t.Fatalf("ObserveApp(AppB): %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "g"); err != nil {
		t.Fatalf("ActWithGoal(AppB): %v", err)
	}

	if history := controller.History("AppA"); len(history) != 0 {
		t.Fatalf("AppA history = %d, want 0", len(history))
	}

	if history := controller.History("AppB"); len(history) != 1 {
		t.Fatalf("AppB history = %d, want 1", len(history))
	}
}

func TestRunRouteCoordinateNeedsScene(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := controller.SynthesizeWithGoal(context.Background(),
		SyntheticEvent{Kind: "click", X: 10, Y: 10}, "click"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "click")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	backend.scene = &Scene{App: "Fake"}

	if err := controller.RunRoute(context.Background(), *route); !errors.Is(err, ErrNoScene) {
		t.Fatalf("RunRoute error = %v, want ErrNoScene", err)
	}
}

func TestLaunchHonorsAllowList(t *testing.T) {
	backend := newFakeBackend()
	launched := 0

	controller, err := New(Options{
		Backend: backend,
		Allow:   []string{"Other"},
		Launch: func(context.Context, string, string) error {
			launched++

			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Launch(context.Background(), "Fake"); !errors.Is(err, ErrAppNotAllowed) {
		t.Fatalf("Launch error = %v, want ErrAppNotAllowed", err)
	}

	if launched != 0 {
		t.Fatalf("launched = %d, want 0", launched)
	}
}

func TestRouteSummariesLimit(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	locator := Locator{Role: "AXButton", Name: "Save"}
	if err := graph.Record(newTransition("Fake", "W", "", "s0", "press", "AXButton:Save",
		"s1", "a", "run", locator, nil)); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := graph.Record(newTransition("Fake", "W", "", "s1", "press", "AXButton:Next",
		"s2", "b", "run", locator, nil)); err != nil {
		t.Fatalf("Record: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	summaries := controller.RouteSummaries("Fake", 1)
	if len(summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(summaries))
	}

	if summaries[0].Steps != 1 {
		t.Fatalf("summary = %+v", summaries[0])
	}
}

func TestObserveAppDoesNotActivate(t *testing.T) {
	backend := newFakeBackend()
	backend.snapshotFailures = 1

	controller := newTestController(t, backend)
	_, err := controller.ObserveApp(context.Background(), "Fake")
	if err == nil {
		t.Fatal("ObserveApp succeeded without a window")
	}

	if !strings.Contains(err.Error(), "computer_activate") {
		t.Fatalf("error = %v, want an activate hint", err)
	}

	if len(backend.activated) != 0 {
		t.Fatalf("activated = %+v, want none", backend.activated)
	}
}

func TestObserveAppUsesProfileAlias(t *testing.T) {
	backend := newFakeBackend()
	backend.findAllowed = map[string]bool{"微信": true}

	set := &ProfileSet{profiles: []Profile{{App: "微信", Aliases: []string{"WeChat"}}}}
	controller, err := New(Options{Backend: backend, Profiles: set})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.ObserveApp(context.Background(), "WeChat"); err != nil {
		t.Fatalf("ObserveApp(alias): %v", err)
	}

	if target := controller.Target(); target == nil || target.App != "微信" {
		t.Fatalf("target = %+v, want 微信", target)
	}
}

func TestWaitForUsesTargetNotFrontmost(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	controller.poll = time.Millisecond

	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}

	controller.mu.Lock()
	controller.scene = nil
	controller.mu.Unlock()

	backend.front = &Window{PID: 2, App: "Other"}

	match, err := controller.WaitFor(context.Background(), "save", 100*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitFor: %v", err)
	}

	if match.Name != "Save" {
		t.Fatalf("match = %+v", match)
	}

	last := backend.snapshotPIDs[len(backend.snapshotPIDs)-1]
	if last != 1 {
		t.Fatalf("WaitFor observed pid %d, want target pid 1", last)
	}
}

func TestWaitForTimeoutBreaksGoal(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	controller.poll = time.Millisecond

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "goal"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	if _, err := controller.WaitFor(context.Background(), "missing", 5*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("WaitFor error = %v, want ErrTimeout", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "goal"); err != nil {
		t.Fatalf("second ActWithGoal: %v", err)
	}

	if history := controller.History("Fake"); len(history) != 1 {
		t.Fatalf("recorded %d transitions after a failed wait, want 1", len(history))
	}
}

func TestActivateDropsStaleScene(t *testing.T) {
	backend := newFakeBackend()
	backend.scene.App = "Input"

	controller := newTestController(t, backend)
	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}

	if _, err := controller.Activate(context.Background(), "Fake"); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	controller.mu.Lock()
	scene := controller.scene
	target := controller.target
	controller.mu.Unlock()

	if scene != nil {
		t.Fatalf("scene = %+v, want nil after switching apps", scene)
	}

	if target == nil || target.App != "Fake" {
		t.Fatalf("target = %+v, want Fake", target)
	}
}

type titleActivatingBackend struct {
	*fakeBackend
	activatedWindow *Window
}

func (b *titleActivatingBackend) activateWindow(_ context.Context, window *Window) error {
	b.activatedWindow = window
	return b.fakeBackend.Activate(context.Background(), window.PID)
}

func TestActivatePassesWindowToBackend(t *testing.T) {
	fake := newFakeBackend()
	fake.window.Title = "Main"
	fake.window.handle = 42
	backend := &titleActivatingBackend{fakeBackend: fake}
	controller := newTestController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Activate(context.Background(), ""); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	if backend.activatedWindow == nil || backend.activatedWindow.PID != 1 ||
		backend.activatedWindow.Title != "Main" || backend.activatedWindow.handle != 42 {
		t.Fatalf("activated window = %+v, want pid 1 title Main handle 42", backend.activatedWindow)
	}
}

func TestEnsureFrontmostRejectsSamePIDWindow(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	controller.mu.Lock()
	controller.target = &Window{PID: 1, App: "Fake", Title: "Main", handle: 1}
	controller.mu.Unlock()

	backend.front = &Window{PID: 1, App: "Fake", Title: "Main", handle: 2}

	controller.mu.Lock()
	err := controller.ensureFrontmostLocked(context.Background())
	controller.mu.Unlock()

	if !errors.Is(err, ErrAppChanged) {
		t.Fatalf("ensureFrontmost error = %v, want ErrAppChanged", err)
	}

	backend.front = &Window{PID: 1, App: "Fake", Title: "Dialog", handle: 1}

	controller.mu.Lock()
	err = controller.ensureFrontmostLocked(context.Background())
	controller.mu.Unlock()

	if err != nil {
		t.Fatalf("ensureFrontmost same handle error = %v, want nil", err)
	}
}

func TestTargetWindowChanged(t *testing.T) {
	same := &Window{PID: 1, App: "App", Title: "Main"}
	cases := []struct {
		name     string
		previous *Window
		current  *Window
		want     bool
	}{
		{"same", same, &Window{PID: 1, App: "app", Title: "main"}, false},
		{"pid", same, &Window{PID: 2, App: "App", Title: "Main"}, true},
		{"app", same, &Window{PID: 1, App: "Other", Title: "Main"}, true},
		{"title", same, &Window{PID: 1, App: "App", Title: "Dialog"}, true},
		{"empty titles", &Window{PID: 1, App: "App"}, &Window{PID: 1, App: "App"}, false},
		{"one empty title", same, &Window{PID: 1, App: "App"}, true},
		{"handle", &Window{PID: 1, App: "App", Title: "Main", handle: 1}, &Window{PID: 1, App: "App", Title: "Main", handle: 2}, true},
		{"same handle title", &Window{PID: 1, App: "App", Title: "Main", handle: 1}, &Window{PID: 1, App: "App", Title: "Dialog", handle: 1}, false},
		{"created", nil, same, true},
		{"removed", same, nil, true},
	}

	for _, test := range cases {
		if got := targetWindowChanged(test.previous, test.current); got != test.want {
			t.Fatalf("%s: targetWindowChanged = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestToolMetadata(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	byName := map[string]agent.ToolMeta{}
	for _, tool := range controller.Tools() {
		byName[tool.Name] = tool.Meta
	}

	if meta := byName["computer_observe"]; meta.Risk != "read" || !meta.Entry || meta.Concurrency != "serial" {
		t.Fatalf("computer_observe meta = %+v", meta)
	}
	if meta := byName["computer_act"]; meta.Risk != "write" || !meta.Batchable {
		t.Fatalf("computer_act meta = %+v", meta)
	}
	if meta := byName["computer_click_at"]; meta.Risk != "write" || meta.Batchable {
		t.Fatalf("computer_click_at meta = %+v", meta)
	}
	if meta := byName["computer_screenshot"]; meta.Risk != "read" {
		t.Fatalf("computer_screenshot meta = %+v", meta)
	}
}

func TestClickAtImageOnlySchema(t *testing.T) {
	// imageX/imageY alone must be accepted: x/y are optional now, so the
	// generated schema must not require them.
	clickTool := newTestController(t, newFakeBackend()).clickAtTool()

	encoded, err := json.Marshal(clickTool.Parameters.Model())
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}

	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(encoded, &schema); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	for _, field := range schema.Required {
		if field == "x" || field == "y" {
			t.Fatalf("schema still requires %q: %s", field, encoded)
		}
	}
}

func TestClickAtImageCoordinates(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	controller.lastShot = &ScreenshotResult{
		Window: &Rect{X: 100, Y: 200},
		Scale:  2,
	}

	out, err := controller.clickAtTool().Handler(context.Background(), map[string]any{
		"imageX": 20, "imageY": 40,
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("click handler: %v", err)
	}
	if result, ok := out.(syntheticOutput); !ok || !result.OK {
		t.Fatalf("output = %#v", out)
	}
	if len(backend.synthesized) != 1 {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}
	if got := backend.synthesized[0]; got.X != 110 || got.Y != 220 {
		t.Fatalf("click = (%d,%d), want (110,220)", got.X, got.Y)
	}
}

func TestClickAtRightButton(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	out, err := controller.clickAtTool().Handler(context.Background(), map[string]any{
		"x": 10, "y": 20, "button": "right",
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("click handler: %v", err)
	}

	if result, ok := out.(syntheticOutput); !ok || !result.OK {
		t.Fatalf("output = %#v", out)
	}

	if len(backend.synthesized) != 1 || backend.synthesized[0].Button != "right" {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}
}

func TestActShowMenu(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.actTool().Handler(context.Background(), map[string]any{
		"ref": "n2", "action": "showMenu",
	}, agent.ToolContext{}); err != nil {
		t.Fatalf("act handler: %v", err)
	}

	if len(backend.performed) != 1 || backend.performed[0] != "n2:showMenu" {
		t.Fatalf("performed = %+v", backend.performed)
	}
}

func TestContextMenuRequiresTarget(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if _, err := controller.contextMenuTool().Handler(context.Background(), map[string]any{},
		agent.ToolContext{}); err == nil {
		t.Fatal("context menu without ref or coordinates was accepted")
	}
}

func TestContextMenuTool(t *testing.T) {
	backend := newFakeBackend()
	backend.scene.Nodes = append(backend.scene.Nodes, Node{
		ID: "menu", Role: "AXMenuItem", Name: "Copy", Bounds: Rect{X: 10, Y: 20, W: 40, H: 20},
	})
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	out, err := controller.contextMenuTool().Handler(context.Background(), map[string]any{
		"x": 10, "y": 20,
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("context menu: %v", err)
	}

	result, ok := out.(contextMenuOutput)
	if !ok || !result.OK || len(result.Items) != 1 || result.Items[0].Name != "Copy" {
		t.Fatalf("output = %#v", out)
	}
}

func TestContextMenuFallsBackToRightClick(t *testing.T) {
	backend := newFakeBackend()
	backend.performErr = errors.New("AXShowMenu unsupported")
	backend.scene.Nodes = append(backend.scene.Nodes, Node{
		ID: "menu", Role: "AXMenuItem", Name: "Copy", Bounds: Rect{X: 10, Y: 20, W: 40, H: 20},
	})
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	out, err := controller.contextMenuTool().Handler(context.Background(), map[string]any{
		"ref": "n2",
	}, agent.ToolContext{})
	if err != nil {
		t.Fatalf("context menu fallback: %v", err)
	}

	result, ok := out.(contextMenuOutput)
	if !ok || !result.OK || len(result.Items) != 1 {
		t.Fatalf("output = %#v", out)
	}

	if len(backend.synthesized) != 1 || backend.synthesized[0].Button != "right" {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}
}

func TestSynthesizeAutoActivatesTarget(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	backend.front = &Window{PID: 99, App: "Other"}

	if err := controller.Synthesize(context.Background(),
		SyntheticEvent{Kind: "click", X: 10, Y: 20}); err != nil {
		t.Fatalf("Synthesize: %v", err)
	}

	if len(backend.synthesized) != 1 {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}

	if len(backend.activated) != 1 {
		t.Fatalf("activated = %+v", backend.activated)
	}
}

func TestSynthesizeRespectsPartialGoal(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "missing", "press", nil, "goal"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	if err := controller.SynthesizeWithGoal(context.Background(),
		SyntheticEvent{Kind: "click", X: 10, Y: 10}, "goal"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	if history := controller.History("Fake"); len(history) != 0 {
		t.Fatalf("recorded %d transitions for a partial goal", len(history))
	}
}

func TestSyntheticGoalWithoutSceneDoesNotRecord(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	controller.mu.Lock()
	controller.scene = nil
	controller.mu.Unlock()

	if err := controller.SynthesizeWithGoal(context.Background(),
		SyntheticEvent{Kind: "click", X: 10, Y: 10}, "goal"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	if history := controller.History("Fake"); len(history) != 0 {
		t.Fatalf("recorded %d transitions without a before scene", len(history))
	}
}

func TestGoalLessActionsDoNotChain(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	for i := 0; i < 2; i++ {
		if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
			t.Fatalf("Act: %v", err)
		}
	}

	if routes := controller.Routes("Fake"); len(routes) != 0 {
		t.Fatalf("goal-less actions created %d routes", len(routes))
	}

	if history := controller.History("Fake"); len(history) != 2 {
		t.Fatalf("history = %d, want 2", len(history))
	}
}

func TestSyntheticScrollKeepsDeltaX(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	event := SyntheticEvent{Kind: "scroll", X: 10, Y: 20, Delta: 3, DeltaX: -4}
	if err := controller.SynthesizeWithGoal(context.Background(), event, "scroll"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "scroll")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	step := route.Steps[0]
	if step.Synthetic == nil || step.Synthetic.DeltaX != -4 || step.Synthetic.Delta != 3 {
		t.Fatalf("step = %+v", step)
	}
}

func TestSyntheticDrag(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	backend.scene.Nodes[0].Bounds = Rect{X: 100, Y: 100, W: 400, H: 300}

	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	event := SyntheticEvent{Kind: "drag", X: 120, Y: 130, ToX: 180, ToY: 170, Steps: 3, Millis: 10}
	if err := controller.SynthesizeWithGoal(context.Background(), event, "drag"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "drag")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	step := route.Steps[0].Synthetic
	if step == nil || step.X != 20 || step.Y != 30 || step.ToX != 80 || step.ToY != 70 {
		t.Fatalf("step = %+v", step)
	}

	backend.synthesized = nil
	if err := controller.RunRoute(context.Background(), *route); err != nil {
		t.Fatalf("RunRoute: %v", err)
	}

	if len(backend.synthesized) != 1 {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}

	replayed := backend.synthesized[0]
	if replayed.X != 120 || replayed.Y != 130 || replayed.ToX != 180 || replayed.ToY != 170 {
		t.Fatalf("replayed = %+v", replayed)
	}
}

func TestSyntheticRouteRecordsAndReplays(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	backend.scene.Nodes[0].Bounds = Rect{X: 100, Y: 100, W: 400, H: 300}

	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := controller.SynthesizeWithGoal(context.Background(),
		SyntheticEvent{Kind: "click", X: 120, Y: 130}, "tap"); err != nil {
		t.Fatalf("SynthesizeWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "tap")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	if route.Steps[0].Synthetic == nil || route.Steps[0].Synthetic.X != 20 ||
		route.Steps[0].Synthetic.Y != 30 {
		t.Fatalf("step = %+v", route.Steps[0])
	}

	backend.synthesized = nil
	if err := controller.RunRoute(context.Background(), *route); err != nil {
		t.Fatalf("RunRoute: %v", err)
	}

	if len(backend.synthesized) != 1 || backend.synthesized[0].Kind != "click" {
		t.Fatalf("replayed = %+v", backend.synthesized)
	}

	if backend.synthesized[0].X != 120 || backend.synthesized[0].Y != 130 {
		t.Fatalf("replayed point = (%d,%d), want (120,130)", backend.synthesized[0].X, backend.synthesized[0].Y)
	}
}

func TestSynthesizeGuardsAndRecords(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if err := controller.Synthesize(context.Background(), SyntheticEvent{Kind: "click", X: 10, Y: 20}); err != nil {
		t.Fatalf("Synthesize: %v", err)
	}

	if len(backend.synthesized) != 1 || backend.synthesized[0].Kind != "click" {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}

	backend.front = &Window{PID: 99, App: "Other"}
	if err := controller.Synthesize(context.Background(), SyntheticEvent{Kind: "key", Combo: "cmd+f"}); err != nil {
		t.Fatalf("Synthesize after focus loss: %v", err)
	}

	if len(backend.synthesized) != 2 {
		t.Fatalf("synthesized = %+v", backend.synthesized)
	}

	if len(backend.activated) != 1 {
		t.Fatalf("activated = %+v", backend.activated)
	}
}

func TestFindUsesTargetNotFrontmost(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	if _, err := controller.ObserveApp(context.Background(), "WeCom"); err != nil {
		t.Fatalf("ObserveApp: %v", err)
	}

	controller.mu.Lock()
	controller.scene = nil
	controller.mu.Unlock()

	backend.front = &Window{PID: 2, App: "Other"}

	if _, err := controller.Find(context.Background(), "save"); err != nil {
		t.Fatalf("Find: %v", err)
	}

	last := backend.snapshotPIDs[len(backend.snapshotPIDs)-1]
	if last != 1 {
		t.Fatalf("Find observed pid %d, want the target pid 1", last)
	}
}

func TestMapScreenshotPoint(t *testing.T) {
	shot := ScreenshotResult{
		Window: &Rect{X: 227, Y: 351, W: 2400, H: 1350},
		Scale:  1,
	}

	x, y, err := mapScreenshotPoint(shot, 2050, 351)
	if err != nil {
		t.Fatal(err)
	}
	if x != 2277 || y != 702 {
		t.Fatalf("point = (%d,%d), want (2277,702)", x, y)
	}
}
func TestScreenshot(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	result, err := controller.Screenshot(context.Background())
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}
	defer os.Remove(result.Path)
	if result.MIME != "image/png" || result.Bytes != 3 {
		t.Fatalf("Screenshot = %+v", result)
	}
}

func TestControllerCloseCallsBackend(t *testing.T) {
	backend := newFakeBackend()

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := controller.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if backend.closeCalls != 1 {
		t.Fatalf("close calls = %d, want 1", backend.closeCalls)
	}
}
