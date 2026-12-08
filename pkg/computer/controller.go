package computer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options configures a Controller.
type Options struct {
	// Backend overrides the platform backend; nil uses NewOSBackend.
	Backend Backend
	// Allow restricts control to these app names, matched case-insensitively,
	// or to bundle ids on backends that report them (macOS reports names only).
	// Empty allows every application; that default is convenient for a demo but
	// broad.
	Allow []string
	// MaxNodes caps the compacted scene. Zero uses 200.
	MaxNodes int
	// MaxScan caps the accessibility scan feeding the scene. Zero uses 800,
	// raised to MaxNodes when MaxNodes is larger.
	MaxScan int
	// ScreenshotDir holds captured PNGs. Zero uses a directory under the OS
	// temp dir; files older than an hour are pruned on each capture.
	ScreenshotDir string
	// Graph records verified transitions. Nil disables recording.
	Graph Graph
	// Profiles annotates scenes with curated per-app knowledge. Nil disables it.
	Profiles *ProfileSet
	// Vision enables computer_ocr. Nil disables it.
	Vision Vision
	// Launch overrides the platform launcher. Nil uses open on macOS.
	Launch LaunchFunc
	// PollInterval is WaitFor's polling period. Zero uses 200ms.
	PollInterval time.Duration
}

// Controller perceives the frontmost window and performs actions on it. Its
// methods are serialized by a mutex; a route replay is a sequence of calls and
// should not run concurrently with other controller use.
type Controller struct {
	mu            sync.Mutex
	backend       Backend
	allow         map[string]bool
	restrict      bool
	maxNodes      int
	maxScan       int
	screenshotDir string
	poll          time.Duration
	scene         *Scene
	target        *Window
	lastShot      *ScreenshotResult
	graph         Graph
	profiles      *ProfileSet
	vision        Vision
	launch        LaunchFunc
	runID         string
	partial       map[string]bool
	activeGoal    goalRef
	closed        bool
}

type backendCloser interface {
	Close() error
}

// Close releases the backend's cached native resources.
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}

	c.closed = true
	c.scene = nil
	c.target = nil
	c.lastShot = nil

	if closer, ok := c.backend.(backendCloser); ok {
		return closer.Close()
	}

	return nil
}

// New builds a Controller from opts.
func New(opts Options) (*Controller, error) {
	backend := opts.Backend
	if backend == nil {
		if err := CheckGUI(); err != nil {
			return nil, err
		}

		var err error
		backend, err = NewOSBackend()
		if err != nil {
			return nil, err
		}
	}

	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 200
	}

	maxScan := opts.MaxScan
	if maxScan <= 0 {
		maxScan = 800
	}

	if maxScan < maxNodes {
		maxScan = maxNodes
	}

	screenshotDir := opts.ScreenshotDir
	if screenshotDir == "" {
		screenshotDir = filepath.Join(os.TempDir(), "go-agent-sdk-computer")
	}

	poll := opts.PollInterval
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}

	allow := make(map[string]bool, len(opts.Allow))
	for _, item := range opts.Allow {
		if name := strings.TrimSpace(item); name != "" {
			allow[name] = true
		}
	}

	if opts.Launch == nil {
		opts.Launch = launchApp
	}

	return &Controller{
		backend:       backend,
		allow:         allow,
		restrict:      len(opts.Allow) > 0,
		maxNodes:      maxNodes,
		maxScan:       maxScan,
		screenshotDir: screenshotDir,
		poll:          poll,
		graph:         opts.Graph,
		profiles:      opts.Profiles,
		vision:        opts.Vision,
		launch:        opts.Launch,
		runID:         fmt.Sprintf("run-%d", time.Now().UnixNano()),
		partial:       map[string]bool{},
	}, nil
}

// Allow adds an app (name, or bundle id where supported) to the allow list.
func (c *Controller) Allow(app string) {
	name := strings.TrimSpace(app)
	if name == "" {
		return
	}

	c.mu.Lock()
	c.allow[name] = true
	c.restrict = true
	c.scene = nil
	c.target = nil
	c.mu.Unlock()
}

// ResetAllow clears the allow list, which allows every application.
func (c *Controller) ResetAllow() {
	c.mu.Lock()
	c.allow = map[string]bool{}
	c.restrict = false
	c.scene = nil
	c.target = nil
	c.mu.Unlock()
}

// Restricted reports whether an allow list is active. An active list denies
// every app not named in it, even when it contains no usable names.
func (c *Controller) Restricted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.restrict
}

// Allowed returns the current allow list (empty with Restricted false means
// allow all).
func (c *Controller) Allowed() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]string, 0, len(c.allow))
	for app := range c.allow {
		out = append(out, app)
	}

	return out
}

// Frontmost reports the application that would be controlled.
func (c *Controller) Frontmost(ctx context.Context) (*Window, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.backend.Frontmost(ctx)
}

func (c *Controller) appAllowed(w *Window) bool {
	if !c.restrict {
		return true
	}

	for allowed := range c.allow {
		name := strings.TrimSpace(allowed)
		if name == "" {
			continue
		}

		if strings.EqualFold(name, w.App) || strings.EqualFold(name, w.BundleID) {
			return true
		}

		if profile := c.profiles.For(name); profile != nil && strings.EqualFold(profile.App, w.App) {
			return true
		}
	}

	return false
}

// observeTarget snapshots the last observed target even when another app is
// frontmost. Captcha checks must not retarget the controller to the terminal
// or any other frontmost app before an auto-activating action.
func (c *Controller) observeTarget(ctx context.Context) (*Scene, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target != nil {
		scene, err := c.observeWindowLocked(ctx, c.target)
		if err == nil {
			return scene, nil
		}

		// The target window may have closed (for example after a captcha was
		// accepted). Fall back to the frontmost window only on error; a target
		// that is merely backgrounded must not be replaced.
	}

	return c.observeLocked(ctx)
}

// Observe snapshots the frontmost window as a compacted scene.
func (c *Controller) Observe(ctx context.Context) (*Scene, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.observeLocked(ctx)
}

// ObserveApp snapshots the named app even when it is not frontmost. An empty
// name observes the frontmost window.
func (c *Controller) ObserveApp(ctx context.Context, app string) (*Scene, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if app == "" {
		return c.observeLocked(ctx)
	}

	w, err := c.findAppLocked(ctx, app)
	if err != nil {
		if errors.Is(err, ErrAppNotFound) {
			return nil, fmt.Errorf("%w; call computer_launch to open it", err)
		}

		return nil, err
	}

	scene, err := c.observeWindowLocked(ctx, w)
	if err != nil {
		hint := "if the app is hidden, call computer_activate or computer_observe with no app for the frontmost window"
		if profile := c.profiles.For(app); profile != nil && len(profile.Notes) > 0 {
			hint += "; " + strings.Join(profile.Notes, " ")
		}

		return nil, fmt.Errorf("%w; %s", err, hint)
	}

	return scene, nil
}

// findAppLocked resolves an app by owner name, falling back to a profile alias.
func (c *Controller) findAppLocked(ctx context.Context, app string) (*Window, error) {
	window, err := c.backend.Find(ctx, app)
	if err == nil {
		return window, nil
	}

	profile := c.profiles.For(app)
	if profile == nil || strings.EqualFold(profile.App, app) {
		return nil, err
	}

	return c.backend.Find(ctx, profile.App)
}

func (c *Controller) observeLocked(ctx context.Context) (*Scene, error) {
	w, err := c.backend.Frontmost(ctx)
	if err != nil {
		return nil, err
	}

	return c.observeWindowLocked(ctx, w)
}

func (c *Controller) observeWindowLocked(ctx context.Context, w *Window) (*Scene, error) {
	if !c.appAllowed(w) {
		c.scene = nil
		c.target = nil

		return nil, fmt.Errorf("%w: %s (%s); use /computer allow", ErrAppNotAllowed, w.App, w.BundleID)
	}

	scene, err := c.backend.Snapshot(ctx, w, ScanOptions{MaxNodes: c.maxScan})
	if err != nil {
		return nil, err
	}

	if profile := c.profiles.For(w.App); profile != nil {
		annotateScene(scene, profile)
	}

	scene.InputMode = scene.detectInputMode()
	scene.Fingerprint = scene.computeFingerprint()
	scene.Compact(c.maxNodes)

	target := &Window{PID: w.PID, App: w.App, BundleID: w.BundleID, Title: w.Title, handle: w.handle}
	if !sameScreenTarget(c.target, target) {
		c.lastShot = nil
	}

	c.scene = scene
	c.target = target

	return scene, nil
}

// Target reports the app of the last observed scene.
func (c *Controller) Target() *Window {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target == nil {
		return nil
	}

	target := *c.target

	return &target
}

// Activate brings an app to the front and waits for it to become frontmost. An
// empty name activates the last observed target.
func (c *Controller) Activate(ctx context.Context, app string) (*Window, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.activateLocked(ctx, app)
}

type windowActivator interface {
	activateWindow(ctx context.Context, window *Window) error
}

type windowVisibility interface {
	windowVisible(ctx context.Context, window *Window) (bool, error)
}

type windowSynthesizer interface {
	synthesizeWindow(ctx context.Context, window *Window, event SyntheticEvent) error
}

type windowTargeter interface {
	setTarget(window *Window)
}

func (c *Controller) activateLocked(ctx context.Context, app string) (*Window, error) {
	previous := c.target
	target := c.target
	if app != "" {
		found, err := c.findAppLocked(ctx, app)
		if err != nil {
			return nil, err
		}

		target = found
	}

	if target == nil {
		return nil, ErrNoScene
	}

	if !c.appAllowed(target) {
		return nil, fmt.Errorf("%w: %s (%s)", ErrAppNotAllowed, target.App, target.BundleID)
	}

	if err := c.activateBackend(ctx, target); err != nil {
		requested := app
		if requested == "" {
			requested = target.App
		}

		profile := c.profiles.For(requested)
		if profile == nil || profile.BundleID == "" {
			return nil, err
		}

		if bundleErr := activateBundle(ctx, profile.BundleID); bundleErr != nil {
			return nil, err
		}
	}

	requested := app
	if requested == "" {
		requested = target.App
	}

	if front, err := c.backend.Frontmost(ctx); err == nil &&
		c.windowMatches(front, requested) &&
		(target.handle == 0 || front.handle == 0 || front.handle == target.handle) {
		target = &Window{
			PID:      front.PID,
			App:      front.App,
			BundleID: firstNonEmpty(front.BundleID, target.BundleID),
			Title:    firstNonEmpty(front.Title, target.Title),
			handle:   front.handle,
		}
	}

	if c.scene != nil && targetWindowChanged(previous, target) {
		c.scene = nil
	}

	if !sameScreenTarget(previous, target) {
		// A screenshot of a different window must not be used to map imageX/
		// imageY or to compare visual changes on the new target.
		c.lastShot = nil
	}

	c.target = &Window{PID: target.PID, App: target.App, BundleID: target.BundleID, Title: target.Title, handle: target.handle}
	activated := *c.target

	return &activated, nil
}

// sameScreenTarget reports whether two windows are the same screen target for
// screenshot mapping purposes: same process and (when known) same window handle.
// Title changes on one window (for example a browser tab) keep the same target.
func sameScreenTarget(a, b *Window) bool {
	if a == nil || b == nil {
		return a == b
	}

	if a.PID != b.PID {
		return false
	}

	if a.handle != 0 && b.handle != 0 && a.handle != b.handle {
		return false
	}

	return true
}

func (c *Controller) activateBackend(ctx context.Context, window *Window) error {
	if activator, ok := c.backend.(windowActivator); ok {
		return activator.activateWindow(ctx, window)
	}

	return c.backend.Activate(ctx, window.PID)
}

func (c *Controller) synthesizeBackend(ctx context.Context, window *Window, event SyntheticEvent) error {
	if synthesizer, ok := c.backend.(windowSynthesizer); ok {
		return synthesizer.synthesizeWindow(ctx, window, event)
	}

	return c.backend.Synthesize(ctx, window.PID, event)
}

func targetWindowChanged(previous, current *Window) bool {
	if previous == nil || current == nil {
		return previous != current
	}

	if previous.handle != 0 && current.handle != 0 {
		return previous.handle != current.handle || previous.PID != current.PID
	}

	if previous.PID != current.PID || !strings.EqualFold(previous.App, current.App) {
		return true
	}

	return !strings.EqualFold(previous.Title, current.Title)
}

func (c *Controller) ensureFrontmostLocked(ctx context.Context) error {
	if c.target == nil {
		return ErrNoScene
	}

	if !c.appAllowed(c.target) {
		app := c.target.App
		c.scene = nil
		c.target = nil

		return fmt.Errorf("%w: %s; use /computer allow", ErrAppNotAllowed, app)
	}

	current, err := c.backend.Frontmost(ctx)
	if err != nil {
		return err
	}

	if c.target.handle != 0 && current.handle != 0 {
		if c.target.handle != current.handle {
			return fmt.Errorf("%w: target %q (pid %d), frontmost %q (pid %d); "+
				"call computer_activate or observe the frontmost window",
				ErrAppChanged, c.target.App, c.target.PID, current.App, current.PID)
		}

		return nil
	}

	titleChanged := c.target.Title != "" && current.Title != "" &&
		!strings.EqualFold(current.Title, c.target.Title)

	if current.PID != c.target.PID || titleChanged {
		return fmt.Errorf("%w: target %q (pid %d), frontmost %q (pid %d); "+
			"call computer_activate or observe the frontmost window",
			ErrAppChanged, c.target.App, c.target.PID, current.App, current.PID)
	}

	return nil
}

// observeTargetLocked re-reads the app the action was aimed at, even if the
// action moved focus elsewhere, so the diff stays within one app.
func (c *Controller) observeTargetLocked(ctx context.Context, target *Window) (*Scene, error) {
	if target.PID == 0 {
		return c.observeLocked(ctx)
	}

	return c.observeWindowLocked(ctx, target)
}

// ElementAt resolves a screen point to the element under it, so a vision layer
// can turn a detected box into an actionable ref.
func (c *Controller) ElementAt(ctx context.Context, x, y int) (*Node, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target == nil {
		return nil, ErrNoScene
	}

	if !c.appAllowed(c.target) {
		return nil, fmt.Errorf("%w: %s; use /computer allow", ErrAppNotAllowed, c.target.App)
	}

	return c.backend.ElementAt(ctx, c.target.PID, x, y)
}

// OCR captures the target window, runs the configured vision provider, and maps
// each detection to a global point and, when possible, an accessible ref.
func (c *Controller) OCR(ctx context.Context, limit int) ([]Candidate, error) {
	if c.vision == nil {
		return nil, ErrNoVision
	}

	shot, err := c.Screenshot(ctx)
	if err != nil {
		return nil, err
	}

	defer os.Remove(shot.Path)

	if shot.Window == nil || shot.Scale <= 0 {
		return nil, fmt.Errorf("computer: screenshot has no window mapping")
	}

	image, err := os.ReadFile(shot.Path)
	if err != nil {
		return nil, err
	}

	detections, err := c.vision.Detect(ctx, image)
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = 30
	}

	candidates := make([]Candidate, 0, len(detections))
	for _, detection := range detections {
		if len(candidates) >= limit {
			break
		}

		rect := Rect{
			X: shot.Window.X + detection.Rect.X/shot.Scale,
			Y: shot.Window.Y + detection.Rect.Y/shot.Scale,
			W: detection.Rect.W / shot.Scale,
			H: detection.Rect.H / shot.Scale,
		}
		point := Point{X: int(rect.X + rect.W/2), Y: int(rect.Y + rect.H/2)}

		candidate := Candidate{
			Text:       detection.Text,
			Rect:       rect,
			Point:      point,
			Confidence: detection.Confidence,
		}

		if node, err := c.ElementAt(ctx, point.X, point.Y); err == nil && node != nil {
			candidate.Ref = node.ID
			candidate.Role = node.Role
			candidate.Name = node.Name
		}

		candidates = append(candidates, candidate)
	}

	return candidates, nil
}

// History returns the recorded transitions for app, or all when app is empty.
func (c *Controller) History(app string) []Transition {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.graph == nil {
		return nil
	}

	return c.graph.Transitions(app)
}

func (c *Controller) partialKey(app, goal string) string {
	return c.runID + "|" + app + "|" + goal
}

func (c *Controller) markPartialLocked(app, goal string) {
	if goal == "" {
		return
	}

	c.partial[c.partialKey(app, goal)] = true
}

// setActiveGoalLocked switches the active goal, breaking the previous one when
// it is interrupted by a goal-less action or a different goal.
func (c *Controller) setActiveGoalLocked(app, goal string) {
	if goal == "" {
		if c.activeGoal.Goal != "" {
			c.markPartialLocked(c.activeGoal.App, c.activeGoal.Goal)
		}

		c.activeGoal = goalRef{}

		return
	}

	next := goalRef{App: app, Goal: goal}
	if c.activeGoal.Goal != "" && c.activeGoal != next {
		c.markPartialLocked(c.activeGoal.App, c.activeGoal.Goal)
	}

	c.activeGoal = next
}

func (c *Controller) breakActiveGoalLocked() {
	if c.activeGoal.Goal == "" {
		return
	}

	c.markPartialLocked(c.activeGoal.App, c.activeGoal.Goal)
	c.activeGoal = goalRef{}
}

// recordLocked stores a verified transition; recording is best-effort and never
// fails the action itself.
func (c *Controller) recordLocked(before, after *Scene, ref, action, goal string, args map[string]any) {
	if c.graph == nil || c.target == nil {
		return
	}

	label := ""
	locator := Locator{}
	before.Walk(func(n *Node) {
		if n.ID == ref {
			label = n.GraphLabel()
			locator = LocatorFromNode(n)
		}
	})

	key := c.partialKey(c.target.App, goal)
	if goal != "" && c.partial[key] {
		return
	}

	// Refs created by computer_element_at are not part of the scene, so there is
	// no durable locator to record and the step would be unreplayable. Break the
	// goal's route rather than recording a partial sequence that starts mid-flow.
	if locator == (Locator{}) {
		c.markPartialLocked(c.target.App, goal)

		return
	}

	recordedArgs := args
	secret := false

	if action == "setValue" {
		if value, ok := args["value"].(string); ok && value != "" {
			copyArgs := make(map[string]any, len(args))
			for key, item := range args {
				copyArgs[key] = item
			}

			delete(copyArgs, "value")
			recordedArgs = copyArgs
			secret = true
		}
	}

	transition := newTransition(c.target.App, before.Window, "", before.Fingerprint,
		action, label, after.Fingerprint, goal, c.runID, locator, recordedArgs)
	transition.Secret = secret
	_ = c.graph.Record(transition)
}

// Profile returns the loaded profile for app, or the target's when app is
// empty.
func (c *Controller) Profile(app string) *Profile {
	c.mu.Lock()
	defer c.mu.Unlock()

	if app == "" && c.target != nil {
		app = c.target.App
	}

	return c.profiles.For(app)
}

// LaunchFunc opens an app by display name and, when available, bundle id.
type LaunchFunc func(ctx context.Context, name, bundle string) error

// Launch opens an app that is not running, waits for a window, and targets it.
func (c *Controller) Launch(ctx context.Context, app string) (*Window, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	name := app
	bundle := ""

	if profile := c.profiles.For(app); profile != nil {
		name = profile.App
		bundle = profile.BundleID
	}

	if name == "" {
		return nil, ErrAppNotFound
	}

	if !c.appAllowed(&Window{App: name, BundleID: bundle}) {
		return nil, fmt.Errorf("%w: %s (%s)", ErrAppNotAllowed, name, bundle)
	}

	if window, err := c.findAppLocked(ctx, name); err == nil {
		c.setTargetLocked(window)

		return window, nil
	}

	if err := c.launch(ctx, name, bundle); err != nil {
		return nil, fmt.Errorf("computer: launch %s: %w", name, err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		window, err := c.findAppLocked(ctx, name)
		if err == nil {
			c.setTargetLocked(window)

			return window, nil
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %s", ErrAppNotFound, name)
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (c *Controller) setTargetLocked(window *Window) {
	c.target = window
	c.scene = nil

	if targeter, ok := c.backend.(windowTargeter); ok {
		targeter.setTarget(window)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}

func (c *Controller) windowMatches(w *Window, app string) bool {
	if w == nil || app == "" {
		return false
	}

	if strings.EqualFold(w.App, app) {
		return true
	}

	profile := c.profiles.For(app)

	return profile != nil && strings.EqualFold(profile.App, w.App)
}

// Routes returns the recorded routes for app, or all when app is empty.
func (c *Controller) Routes(app string) []Route {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.graph == nil {
		return nil
	}

	return c.graph.Routes(app)
}

// FindLocator resolves a durable locator against the current scene.
func (c *Controller) FindLocator(ctx context.Context, locator Locator) (*Node, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.scene == nil {
		var err error
		if c.target != nil {
			_, err = c.observeWindowLocked(ctx, c.target)
		} else {
			_, err = c.observeLocked(ctx)
		}

		if err != nil {
			return nil, err
		}
	}

	node, ok := locator.Resolve(c.scene)
	if !ok {
		return nil, ErrElementNotFound
	}

	return node, nil
}

// RouteByGoal picks the most recently verified, non-stale route for goal.
func (c *Controller) RouteByGoal(app, goal string) (*Route, error) {
	routes := c.Routes(app)

	var best *Route
	for i := range routes {
		route := &routes[i]
		if route.Stale || route.Goal != goal || len(route.Steps) == 0 {
			continue
		}

		if best == nil || route.LastVerified > best.LastVerified {
			best = route
		}
	}

	if best == nil {
		return nil, fmt.Errorf("%w: %q", ErrNoRoute, goal)
	}

	return best, nil
}

// Repair revalidates the target app's routes against the current window,
// refreshing the routes whose first step resolves and marking the rest stale.
func (c *Controller) Repair(ctx context.Context) (repaired, stale int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target == nil {
		return 0, 0, ErrNoScene
	}

	if c.graph == nil {
		return 0, 0, nil
	}

	scene, err := c.observeWindowLocked(ctx, c.target)
	if err != nil {
		return 0, 0, err
	}

	var updates []Route

	for _, route := range c.graph.Routes(c.target.App) {
		if len(route.Steps) == 0 {
			continue
		}

		if route.Steps[0].Synthetic != nil {
			// Routes starting with a coordinate step cannot be validated without
			// replaying them, so leave them untouched.
			continue
		}

		if _, ok := route.Steps[0].Locator.Resolve(scene); ok {
			route.From = scene.Fingerprint
			route.LastVerified = time.Now().Unix()
			route.Stale = false
			repaired++
		} else {
			route.Stale = true
			stale++
		}

		updates = append(updates, route)
	}

	if len(updates) > 0 {
		_ = c.graph.UpdateRoutes(updates)
	}

	return repaired, stale, nil
}

// RunRoute activates app and replays the route step by step, resolving each
// durable locator against the fresh scene.
func (c *Controller) RunRoute(ctx context.Context, route Route) error {
	if len(route.Steps) == 0 {
		return fmt.Errorf("computer: route has no steps")
	}

	if _, err := c.Activate(ctx, route.App); err != nil {
		return err
	}

	if _, err := c.ObserveApp(ctx, route.App); err != nil {
		return err
	}

	for i, step := range route.Steps {
		if step.Secret {
			return fmt.Errorf("computer: route step %d contains redacted text; provide it again", i+1)
		}

		if step.Synthetic != nil {
			if err := c.runSyntheticStep(ctx, route.App, *step.Synthetic); err != nil {
				return fmt.Errorf("computer: route step %d (%s): %w", i+1, step.Label, err)
			}

			continue
		}

		if err := validateAction(step.Event); err != nil {
			return fmt.Errorf("computer: route step %d: %w", i+1, err)
		}

		node, err := c.FindLocator(ctx, step.Locator)
		if err != nil {
			return fmt.Errorf("computer: route step %d (%s): %w", i+1, step.Label, err)
		}

		result, err := c.act(ctx, node.ID, step.Event, step.Args, "", false)
		if err != nil {
			return err
		}

		if !result.Verified {
			return fmt.Errorf("computer: route step %d not verified: %s", i+1, result.VerifyError)
		}
	}

	route.LastVerified = time.Now().Unix()
	route.Stale = false

	if c.graph != nil {
		_ = c.graph.UpdateRoute(route)
	}

	return nil
}

// Synthesize posts a low-level input event to the target app. The target must
// be frontmost, so a stale focus never receives the event.
func (c *Controller) Synthesize(ctx context.Context, event SyntheticEvent) error {
	return c.synthesize(ctx, event, "")
}

// SynthesizeWithGoal is Synthesize with a goal label. When goal is set the
// action is observed and recorded as a route step with window-relative
// coordinates.
func (c *Controller) SynthesizeWithGoal(ctx context.Context, event SyntheticEvent, goal string) error {
	return c.synthesize(ctx, event, goal)
}

func (c *Controller) synthesize(ctx context.Context, event SyntheticEvent, goal string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target == nil {
		return ErrNoScene
	}

	original := *c.target

	if err := c.ensureFrontmostLocked(ctx); err != nil {
		if !errors.Is(err, ErrAppChanged) {
			return err
		}

		if _, activateErr := c.activateLocked(ctx, ""); activateErr != nil {
			// Keep the observed window when possible; re-resolve by app if it is gone.
			if _, fallbackErr := c.activateLocked(ctx, c.target.App); fallbackErr != nil {
				return err
			}
		}

		if err := c.ensureFrontmostLocked(ctx); err != nil {
			return err
		}
	}

	if original.handle != 0 && c.target.handle != 0 && original.handle != c.target.handle {
		return fmt.Errorf("%w: target window changed; observe again", ErrAppChanged)
	}

	before := c.scene
	target := *c.target

	if err := c.synthesizeBackend(ctx, &target, event); err != nil {
		c.markPartialLocked(target.App, goal)

		return err
	}

	if goal == "" {
		c.setActiveGoalLocked(target.App, "")
		c.scene = nil

		return nil
	}

	if c.graph == nil {
		c.setActiveGoalLocked(target.App, goal)
		c.scene = nil

		return nil
	}

	c.setActiveGoalLocked(target.App, goal)

	if c.partial[c.partialKey(target.App, goal)] {
		c.scene = nil

		return nil
	}

	if before == nil || len(before.Nodes) == 0 {
		c.markPartialLocked(target.App, goal)
		c.scene = nil

		return nil
	}

	relative := event
	secret := false

	if event.Kind == "paste" && event.Text != "" {
		relative.Text = ""
		secret = true
	}

	if event.Kind == "click" || event.Kind == "scroll" || event.Kind == "drag" {
		originX := int(before.Nodes[0].Bounds.X)
		originY := int(before.Nodes[0].Bounds.Y)
		relative.X -= originX
		relative.Y -= originY

		if event.Kind == "drag" {
			relative.ToX -= originX
			relative.ToY -= originY
		}
	}

	after, err := c.observeTargetLocked(ctx, &target)
	if err != nil {
		c.scene = nil
		c.markPartialLocked(target.App, goal)

		return nil
	}

	from := before.Fingerprint

	transition := newTransition(target.App, after.Window, "", from, event.Kind,
		syntheticLabel(event), after.Fingerprint, goal, c.runID, Locator{}, nil)
	transition.Synthetic = &relative
	transition.Secret = secret
	_ = c.graph.Record(transition)

	return nil
}

func syntheticLabel(event SyntheticEvent) string {
	switch event.Kind {
	case "click", "scroll":
		return fmt.Sprintf("%s(%d,%d)", event.Kind, event.X, event.Y)
	case "drag":
		return fmt.Sprintf("drag(%d,%d -> %d,%d)", event.X, event.Y, event.ToX, event.ToY)
	case "key":
		return "key " + event.Combo
	case "paste":
		return fmt.Sprintf("paste %d chars", len([]rune(event.Text)))
	default:
		return event.Kind
	}
}

func (c *Controller) runSyntheticStep(ctx context.Context, app string, event SyntheticEvent) error {
	c.mu.Lock()
	scene := c.scene
	c.mu.Unlock()

	if event.Kind == "click" || event.Kind == "scroll" || event.Kind == "drag" {
		if scene == nil || len(scene.Nodes) == 0 {
			return fmt.Errorf("%w: coordinate step needs a window", ErrNoScene)
		}

		originX := int(scene.Nodes[0].Bounds.X)
		originY := int(scene.Nodes[0].Bounds.Y)
		event.X += originX
		event.Y += originY

		if event.Kind == "drag" {
			event.ToX += originX
			event.ToY += originY
		}
	}

	if err := c.Synthesize(ctx, event); err != nil {
		return err
	}

	_, err := c.ObserveApp(ctx, app)

	return err
}

// goalRef scopes an active goal to the app it belongs to.
type goalRef struct {
	App  string
	Goal string
}

// RouteSummary is a compact route listing for the routes tool.
type RouteSummary struct {
	App          string `json:"app"`
	Goal         string `json:"goal,omitempty"`
	Steps        int    `json:"steps"`
	LastVerified int64  `json:"lastVerified"`
	Stale        bool   `json:"stale,omitempty"`
}

// RouteSummaries returns the newest routes for app, capped at limit (default
// 20).
func (c *Controller) RouteSummaries(app string, limit int) []RouteSummary {
	routes := c.Routes(app)

	sort.SliceStable(routes, func(i, j int) bool {
		return routes[i].LastVerified > routes[j].LastVerified
	})

	if limit <= 0 {
		limit = 20
	}

	if len(routes) > limit {
		routes = routes[:limit]
	}

	summaries := make([]RouteSummary, 0, len(routes))
	for _, route := range routes {
		summaries = append(summaries, RouteSummary{
			App:          route.App,
			Goal:         route.Goal,
			Steps:        len(route.Steps),
			LastVerified: route.LastVerified,
			Stale:        route.Stale,
		})
	}

	return summaries
}

// Find returns the matches in the last scene, observing first when there is no
// scene yet.
func (c *Controller) Find(ctx context.Context, query string) ([]Node, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target != nil && !c.appAllowed(c.target) {
		app := c.target.App
		c.scene = nil
		c.target = nil

		return nil, fmt.Errorf("%w: %s; use /computer allow", ErrAppNotAllowed, app)
	}

	if c.scene == nil {
		var err error
		if c.target != nil {
			_, err = c.observeWindowLocked(ctx, c.target)
		} else {
			_, err = c.observeLocked(ctx)
		}

		if err != nil {
			return nil, err
		}
	}

	nodes := c.scene.Find(query)
	out := make([]Node, 0, len(nodes))

	for _, n := range nodes {
		match := *n
		match.Children = nil
		out = append(out, match)
	}

	return out, nil
}

// Act performs action on ref and returns the difference it caused. It observes
// the window again afterwards so the caller can verify the effect.
func (c *Controller) Act(ctx context.Context, ref, action string, args map[string]any) (*ActResult, error) {
	return c.act(ctx, ref, action, args, "", true)
}

// ActWithGoal is Act with a goal label, which groups verified transitions into
// a reusable route.
func (c *Controller) ActWithGoal(ctx context.Context, ref, action string,
	args map[string]any, goal string) (*ActResult, error) {
	return c.act(ctx, ref, action, args, goal, true)
}

func (c *Controller) act(ctx context.Context, ref, action string,
	args map[string]any, goal string, record bool) (*ActResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.scene == nil {
		return nil, ErrNoScene
	}

	target := Window{}
	if c.target != nil {
		target = *c.target
	}

	if err := c.ensureFrontmostLocked(ctx); err != nil {
		c.markPartialLocked(target.App, goal)

		return nil, err
	}

	before := c.scene
	if err := c.backend.Perform(ctx, ref, action, args); err != nil {
		c.markPartialLocked(target.App, goal)

		return nil, err
	}

	if record {
		c.setActiveGoalLocked(target.App, goal)
	}

	after, err := c.observeTargetLocked(ctx, &target)
	if err != nil {
		c.scene = nil
		c.markPartialLocked(target.App, goal)

		return &ActResult{OK: true, Ref: ref, Action: action, VerifyError: err.Error()}, nil
	}

	if record {
		c.recordLocked(before, after, ref, action, goal, args)
	}

	return &ActResult{
		OK:       true,
		Verified: true,
		Ref:      ref,
		Action:   action,
		Diff:     diffScenes(before, after),
	}, nil
}

// WaitFor polls until the last scene contains a node matching query.
func (c *Controller) WaitFor(ctx context.Context, query string, timeout time.Duration) (*Node, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	deadline := time.Now().Add(timeout)

	for {
		c.mu.Lock()
		var scene *Scene
		var err error
		if c.target != nil {
			scene, err = c.observeWindowLocked(ctx, c.target)
		} else {
			scene, err = c.observeLocked(ctx)
		}
		c.mu.Unlock()

		if err != nil {
			c.mu.Lock()
			c.markPartialLocked(c.activeGoal.App, c.activeGoal.Goal)
			c.mu.Unlock()

			return nil, err
		}

		if matches := scene.Find(query); len(matches) > 0 {
			return matches[0], nil
		}

		if time.Now().After(deadline) {
			c.mu.Lock()
			c.breakActiveGoalLocked()
			c.mu.Unlock()

			return nil, ErrTimeout
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.poll):
		}
	}
}

// activateForCaptureLocked guarantees the observed target is frontmost before a
// capture, reporting whether it had to re-activate the target. A screenshot must
// never silently record whichever app currently covers the target: when the
// target lost focus it is re-activated, and when it cannot be foregrounded the
// capture fails instead of returning another app's pixels.
func (c *Controller) activateForCaptureLocked(ctx context.Context) (bool, error) {
	if c.target == nil {
		return false, nil
	}

	err := c.ensureFrontmostLocked(ctx)
	if err == nil {
		return false, nil
	}

	if !errors.Is(err, ErrAppChanged) {
		return false, err
	}

	app := c.target.App

	if _, activateErr := c.activateLocked(ctx, ""); activateErr != nil {
		return false, fmt.Errorf("%w: %q is not frontmost and could not be activated: %v",
			ErrAppChanged, app, activateErr)
	}

	if err := c.ensureFrontmostLocked(ctx); err != nil {
		return false, err
	}

	return true, nil
}

// captureLocked resolves the target, ensures it is frontmost, captures it, and
// retries once on a blank frame. It does not write a file or update lastShot.
func (c *Controller) captureLocked(ctx context.Context) (data []byte, mime string, window *Rect, w *Window, activated bool, err error) {
	w = c.target
	adopted := false
	if w == nil {
		front, frontErr := c.backend.Frontmost(ctx)
		if frontErr != nil {
			return nil, "", nil, nil, false, frontErr
		}

		w = front
		adopted = true
	}

	if !c.appAllowed(w) {
		return nil, "", nil, nil, false, fmt.Errorf("%w: %s (%s)", ErrAppNotAllowed, w.App, w.BundleID)
	}

	if adopted {
		c.target = w
	}

	activated, err = c.activateForCaptureLocked(ctx)
	if err != nil {
		return nil, "", nil, nil, false, err
	}

	w = c.target

	data, mime, window, err = c.backend.Screenshot(ctx, w)
	if errors.Is(err, ErrCaptureBlank) && w != nil {
		// A GPU-composited window that is minimized or occluded yields a blank
		// frame. Bring the target forward and capture again before giving up.
		if _, activateErr := c.activateLocked(ctx, ""); activateErr == nil && c.target != nil {
			w = c.target
			activated = true
			data, mime, window, err = c.backend.Screenshot(ctx, w)
		}
	}
	if err != nil {
		return nil, "", nil, nil, false, err
	}

	return data, mime, window, w, activated, nil
}

// Screenshot captures the last observed target window and writes it to a
// managed PNG file under Options.ScreenshotDir. The target is activated first so
// the capture reflects that app rather than whatever currently covers it.
func (c *Controller) Screenshot(ctx context.Context) (ScreenshotResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, mime, window, w, activated, err := c.captureLocked(ctx)
	if err != nil {
		return ScreenshotResult{}, err
	}

	if err := os.MkdirAll(c.screenshotDir, 0o700); err != nil {
		return ScreenshotResult{}, err
	}

	pruneScreenshots(c.screenshotDir)

	file, err := os.CreateTemp(c.screenshotDir, "computer-*.png")
	if err != nil {
		return ScreenshotResult{}, err
	}

	path := file.Name()
	if _, err := file.Write(data); err != nil {
		file.Close()
		os.Remove(path)

		return ScreenshotResult{}, err
	}

	if err := file.Close(); err != nil {
		os.Remove(path)

		return ScreenshotResult{}, err
	}

	result := ScreenshotResult{Path: path, MIME: mime, Bytes: len(data), Activated: activated, imageData: data}
	if w != nil {
		result.App = w.App
		result.Title = w.Title
	}

	if config, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		result.PixelWidth = config.Width
		result.PixelHeight = config.Height
	}

	if window != nil {
		result.Window = window

		if window.W > 0 {
			result.Scale = float64(result.PixelWidth) / window.W

			if model, modelMIME, modelWidth, modelHeight, ok := buildModelScreenshot(data); ok {
				result.modelImage = model
				result.modelMIME = modelMIME
				result.modelScale = float64(modelWidth) / window.W
				result.modelWidth = modelWidth
				result.modelHeight = modelHeight
			}
		}
	}

	c.lastShot = &result

	return result, nil
}

// pruneScreenshots deletes captures older than an hour so the managed directory
// does not grow without bound.
func pruneScreenshots(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "computer-") || !strings.HasSuffix(name, ".png") {
			continue
		}

		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}

		os.Remove(filepath.Join(dir, name))
	}
}

// ActResult reports the outcome of an action and its scene difference. When
// Verified is false the action ran but the window could not be re-read, so Diff
// is empty and VerifyError explains why.
type ActResult struct {
	OK          bool   `json:"ok"`
	Verified    bool   `json:"verified"`
	Ref         string `json:"ref"`
	Action      string `json:"action"`
	VerifyError string `json:"verifyError,omitempty"`
	Diff        Diff   `json:"diff"`
}

// Diff summarizes how a scene changed across an action.
type Diff struct {
	WindowChanged bool     `json:"windowChanged"`
	NodesBefore   int      `json:"nodesBefore"`
	NodesAfter    int      `json:"nodesAfter"`
	Added         []string `json:"added,omitempty"`
	Removed       []string `json:"removed,omitempty"`
}

func (c *Controller) lastScreenshot() *ScreenshotResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.lastShot == nil {
		return nil
	}

	shot := *c.lastShot
	return &shot
}

func mapScreenshotPoint(shot ScreenshotResult, imageX, imageY int) (int, int, error) {
	if shot.Window == nil {
		return 0, 0, errors.New("computer: screenshot has no window mapping")
	}

	// imageX/imageY are pixels in the image the model saw, which is the
	// downscaled modelImage when present; otherwise the raw capture.
	scale := shot.modelScale
	if scale <= 0 {
		scale = shot.Scale
	}
	if scale <= 0 {
		scale = 1
	}

	return int(math.Round(shot.Window.X + float64(imageX)/scale)),
		int(math.Round(shot.Window.Y + float64(imageY)/scale)), nil
}

// ScreenshotResult is the location of a captured screen image. Window and Scale
// map image pixels to global screen points: point = Window.X + pixel/Scale.
type ScreenshotResult struct {
	Path        string  `json:"path"`
	MIME        string  `json:"mime"`
	Bytes       int     `json:"bytes"`
	App         string  `json:"app,omitempty"`
	Title       string  `json:"title,omitempty"`
	Activated   bool    `json:"activated,omitempty"`
	Window      *Rect   `json:"window,omitempty"`
	PixelWidth  int     `json:"pixelWidth,omitempty"`
	PixelHeight int     `json:"pixelHeight,omitempty"`
	Scale       float64 `json:"scale,omitempty"`
	UserVisible bool    `json:"userVisible,omitempty"`

	// imageData is the raw PNG kept only so the screenshot tool can hand the
	// image to the model without a second read; modelImage is the downscaled,
	// gridded JPEG actually sent to the model. Neither is serialized.
	imageData []byte

	modelImage  []byte
	modelMIME   string
	modelScale  float64
	modelWidth  int
	modelHeight int
}

func diffScenes(before, after *Scene) Diff {
	diff := Diff{
		WindowChanged: before.Window != after.Window,
		NodesBefore:   before.Count(),
		NodesAfter:    after.Count(),
	}

	beforeCounts := labelCounts(before)
	afterCounts := labelCounts(after)

	for label, n := range afterCounts {
		if extra := n - beforeCounts[label]; extra > 0 {
			diff.Added = appendRepeated(diff.Added, label, extra)
		}
	}

	for label, n := range beforeCounts {
		if gone := n - afterCounts[label]; gone > 0 {
			diff.Removed = appendRepeated(diff.Removed, label, gone)
		}
	}

	return diff
}

func labelCounts(s *Scene) map[string]int {
	counts := map[string]int{}
	s.Walk(func(n *Node) { counts[n.Label()]++ })

	return counts
}

func appendRepeated(dst []string, label string, n int) []string {
	for i := 0; i < n; i++ {
		dst = append(dst, label)
	}

	return dst
}
