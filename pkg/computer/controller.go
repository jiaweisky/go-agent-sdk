package computer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	// PollInterval is WaitFor's polling period. Zero uses 200ms.
	PollInterval time.Duration
}

// Controller perceives the frontmost window and performs actions on it. It is
// safe for concurrent use; a single user chat serializes in practice.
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
}

// New builds a Controller from opts.
func New(opts Options) (*Controller, error) {
	backend := opts.Backend
	if backend == nil {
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

	return &Controller{
		backend:       backend,
		allow:         allow,
		restrict:      len(opts.Allow) > 0,
		maxNodes:      maxNodes,
		maxScan:       maxScan,
		screenshotDir: screenshotDir,
		poll:          poll,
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
	}

	return false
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

	w, err := c.backend.Find(ctx, app)
	if err != nil {
		return nil, err
	}

	return c.observeWindowLocked(ctx, w)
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

	scene.InputMode = scene.detectInputMode()
	scene.Fingerprint = scene.computeFingerprint()
	scene.Compact(c.maxNodes)
	c.scene = scene
	c.target = &Window{PID: w.PID, App: w.App, BundleID: w.BundleID, Title: w.Title}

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

	target := c.target
	if app != "" {
		found, err := c.backend.Find(ctx, app)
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

	if err := c.backend.Activate(ctx, target.PID); err != nil {
		return nil, err
	}

	activated := *target

	return &activated, nil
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

	if current.PID != c.target.PID {
		return fmt.Errorf("%w: target %q (pid %d), frontmost %q (pid %d); call computer_activate",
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
		if _, err := c.observeLocked(ctx); err != nil {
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
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.scene == nil {
		return nil, ErrNoScene
	}

	if err := c.ensureFrontmostLocked(ctx); err != nil {
		return nil, err
	}

	target := Window{}
	if c.target != nil {
		target = *c.target
	}

	before := c.scene
	if err := c.backend.Perform(ctx, ref, action, args); err != nil {
		return nil, err
	}

	after, err := c.observeTargetLocked(ctx, &target)
	if err != nil {
		c.scene = nil

		return &ActResult{OK: true, Ref: ref, Action: action, VerifyError: err.Error()}, nil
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
		scene, err := c.Observe(ctx)
		if err != nil {
			return nil, err
		}

		if matches := scene.Find(query); len(matches) > 0 {
			return matches[0], nil
		}

		if time.Now().After(deadline) {
			return nil, ErrTimeout
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.poll):
		}
	}
}

// Screenshot captures the last observed target window and writes it to a
// managed PNG file under Options.ScreenshotDir.
func (c *Controller) Screenshot(ctx context.Context) (ScreenshotResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	w := c.target
	if w == nil {
		front, err := c.backend.Frontmost(ctx)
		if err != nil {
			return ScreenshotResult{}, err
		}

		w = front
	}

	if !c.appAllowed(w) {
		return ScreenshotResult{}, fmt.Errorf("%w: %s (%s)", ErrAppNotAllowed, w.App, w.BundleID)
	}

	data, mime, err := c.backend.Screenshot(ctx, w)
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

	return ScreenshotResult{Path: path, MIME: mime, Bytes: len(data)}, nil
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

// ScreenshotResult is the location of a captured screen image.
type ScreenshotResult struct {
	Path  string `json:"path"`
	MIME  string `json:"mime"`
	Bytes int    `json:"bytes"`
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
