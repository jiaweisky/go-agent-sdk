package computer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeBackend struct {
	window        *Window
	front         *Window
	scene         *Scene
	performed     []string
	activated     []int
	after         *Scene
	afterFront    *Window
	snapshots     int
	scanLimits    []int
	snapshotPIDs  []int
	screenshotPID int
	snapshotErr   error
}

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
	found := *f.window
	found.App = app
	return &found, nil
}

func (f *fakeBackend) Activate(_ context.Context, pid int) error {
	f.activated = append(f.activated, pid)
	f.front = &Window{PID: pid, App: f.window.App}
	return nil
}

func (f *fakeBackend) Snapshot(_ context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	f.snapshots++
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

func (f *fakeBackend) Perform(_ context.Context, ref, action string, _ map[string]any) error {
	f.performed = append(f.performed, ref+":"+action)
	if f.afterFront != nil {
		f.front = f.afterFront
	}
	return nil
}

func (f *fakeBackend) Screenshot(_ context.Context, w *Window) ([]byte, string, error) {
	f.screenshotPID = w.PID
	return []byte("png"), "image/png", nil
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
	if len(tools) != 6 {
		t.Fatalf("Tools() = %d, want 6", len(tools))
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
		if tool.Name == "computer_act" && tool.Permission != PermissionAction {
			t.Fatalf("computer_act permission = %q, want %q", tool.Permission, PermissionAction)
		}
	}
	for _, want := range []string{"computer_observe", "computer_find", "computer_activate", "computer_act",
		"computer_wait_for", "computer_screenshot"} {
		if !names[want] {
			t.Fatalf("missing tool %q (have %v)", want, names)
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
