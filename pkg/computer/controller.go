package computer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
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
	// ScreenMapDir persists learned per-app screen maps, used by
	// computer_screens and route replay. Empty disables it.
	ScreenMapDir string
	// EvidenceMaxChars bounds the evidence ledger text. Zero uses 8000.
	EvidenceMaxChars int
	// Profiles annotates scenes with curated per-app knowledge. Nil disables it.
	Profiles *ProfileSet
	// Vision enables computer_ocr via a legacy detector. Prefer Recognizer.
	Vision Vision
	// Recognizer is the pluggable OCR provider. When nil, Vision is adapted.
	Recognizer Recognizer
	// Localizer is an optional box-capable recognizer used for locating text
	// (find/click). When nil, Recognizer is used. Set both to pair an accurate
	// text reader (Recognizer) with a coordinate source (Localizer).
	Localizer Recognizer
	// Grounder locates a described target by vision when OCR has no match.
	Grounder Grounder
	// Reader transcribes visible text by vision, for vision-only pages.
	Reader Reader
	// IgnoreApps excludes apps from automatic target following, so a closed window
	// does not hand the target to the chat host terminal.
	IgnoreApps []string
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
	screenMap     *ScreenMap
	ledger        *Ledger
	profiles      *ProfileSet
	vision        Vision
	recognizer    Recognizer
	localizer     Recognizer
	grounder      Grounder
	reader        Reader
	ignoreApps    map[string]struct{}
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

	if c.screenMap != nil {
		_ = c.screenMap.Close()
		c.screenMap = nil
	}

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

	var screenMap *ScreenMap
	if opts.ScreenMapDir != "" {
		var err error
		screenMap, err = OpenScreenMap(opts.ScreenMapDir)
		if err != nil {
			return nil, err
		}
	}

	var recognizer Recognizer
	if opts.Recognizer != nil {
		recognizer = opts.Recognizer
	} else if opts.Vision != nil {
		recognizer = visionRecognizer{vision: opts.Vision}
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
		screenMap:     screenMap,
		recognizer:    recognizer,
		localizer:     opts.Localizer,
		grounder:      opts.Grounder,
		reader:        opts.Reader,
		ignoreApps:    ignoreAppSet(opts.IgnoreApps),
		ledger:        NewLedger(opts.EvidenceMaxChars),
		profiles:      opts.Profiles,
		vision:        opts.Vision,
		launch:        opts.Launch,
		runID:         fmt.Sprintf("run-%d", time.Now().UnixNano()),
		partial:       map[string]bool{},
	}, nil
}

// SurfaceCapabilities reports the backend's background execution capabilities.
func (c *Controller) SurfaceCapabilities() SurfaceCapabilities {
	if reporter, ok := c.backend.(SurfaceReporter); ok {
		return reporter.SurfaceCapabilities()
	}

	return SurfaceCapabilities{}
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

// sceneURL extracts a browser address-bar value when the accessibility tree
// exposes it, so the agent can confirm which page/tab it is on.
func sceneURL(scene *Scene) string {
	if scene == nil {
		return ""
	}

	url := ""
	scene.Walk(func(node *Node) {
		if url != "" || node == nil || node.Value == "" {
			return
		}

		name := strings.ToLower(node.Name)
		role := strings.ToLower(node.Role)
		if !strings.Contains(name, "address") {
			return
		}
		if strings.Contains(role, "textfield") || strings.Contains(role, "edit") || strings.Contains(role, "combobox") {
			url = node.Value
		}
	})

	return url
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
	scene.URL = sceneURL(scene)

	target := &Window{PID: w.PID, App: w.App, BundleID: w.BundleID, Title: w.Title, handle: w.handle}
	if !sameScreenTarget(c.target, target) {
		c.lastShot = nil
	}

	c.scene = scene
	c.target = target

	if c.screenMap != nil {
		c.screenMap.Record(scene)
	}

	c.ledger.Record(Observation{
		Kind:   EvidenceRead,
		App:    scene.App,
		Window: scene.Window,
		Source: "computer_observe",
		Text:   fmt.Sprintf("%s / %s (%d nodes)", scene.App, scene.Window, scene.Count()),
	})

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
	return c.ocrWith(ctx, c.recognizer, limit)
}

// localizerRecognizer returns the box-capable recognizer used to locate text.
func (c *Controller) localizerRecognizer() Recognizer {
	if c.localizer != nil {
		return c.localizer
	}

	return c.recognizer
}

// GroundTarget locates a described target by vision and returns its global screen
// point. It captures the target (activating it) and maps the model's pixel
// coordinates through the capture's window and scale.
func (c *Controller) GroundTarget(ctx context.Context, query string) (Point, error) {
	if c.grounder == nil {
		return Point{}, fmt.Errorf("computer: no vision grounder configured")
	}

	c.mu.Lock()
	data, _, window, _, _, err := c.captureLocked(ctx)
	c.mu.Unlock()
	if err != nil {
		return Point{}, err
	}
	if window == nil || window.W <= 0 {
		return Point{}, fmt.Errorf("computer: screenshot has no window mapping")
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Point{}, fmt.Errorf("computer: decode capture: %w", err)
	}

	point, err := c.grounder.Ground(ctx, data, config.Width, config.Height, query)
	if err != nil {
		return Point{}, err
	}

	scale := float64(config.Width) / window.W
	if scale <= 0 {
		scale = 1
	}

	return Point{
		X: int(math.Round(window.X + float64(point.X)/scale)),
		Y: int(math.Round(window.Y + float64(point.Y)/scale)),
	}, nil
}

// ReadTarget transcribes the visible text of the target window. It prefers the
// vision reader and falls back to the local OCR recognizer when the reader is
// unavailable or fails, reporting the source ("vision" or "ocr").
func (c *Controller) ReadTarget(ctx context.Context, instruction string) (string, string, string, string, error) {
	c.mu.Lock()
	data, _, _, window, _, err := c.captureLocked(ctx)
	c.mu.Unlock()
	if err != nil {
		return "", "", "", "", err
	}

	app, title := "", ""
	if window != nil {
		app = window.App
		title = window.Title
	}

	config, _, decodeErr := image.DecodeConfig(bytes.NewReader(data))
	if decodeErr != nil {
		return "", app, title, "", fmt.Errorf("computer: decode capture: %w", decodeErr)
	}

	// Fast path: local OCR is much cheaper than a vision request, so prefer it
	// when it yields enough text; fall back to the vision reader for sparse or
	// vision-only screens.
	ocrText := ""
	if recognizer := c.localizerRecognizer(); recognizer != nil {
		if blocks, ocrErr := recognizer.Recognize(ctx, data, ""); ocrErr == nil {
			ocrText = joinBlockText(blocks)
		}
	}

	if utf8.RuneCountInString(strings.TrimSpace(ocrText)) >= readOCREnoughRunes {
		return ocrText, app, title, "ocr", nil
	}

	if c.reader != nil {
		text, readErr := c.reader.Read(ctx, data, config.Width, config.Height, instruction)
		if readErr == nil {
			return text, app, title, "vision", nil
		}
		if strings.TrimSpace(ocrText) != "" {
			return ocrText, app, title, "ocr", nil
		}

		return "", app, title, "", readErr
	}

	if strings.TrimSpace(ocrText) != "" {
		return ocrText, app, title, "ocr", nil
	}

	return "", app, title, "", fmt.Errorf("computer: no vision reader or OCR configured")
}

// readOCREnoughRunes is the OCR text length above which computer_read trusts the
// fast local OCR instead of calling the (slower) vision reader.
const readOCREnoughRunes = 80

// joinBlockText joins recognized text blocks into one block.
func joinBlockText(blocks []TextBlock) string {
	texts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if text := strings.TrimSpace(block.Text); text != "" {
			texts = append(texts, text)
		}
	}

	return tightenCJK(strings.Join(texts, "\n"))
}

// tightenCJK removes the spaces OCR inserts between CJK characters (and CJK
// punctuation), so the text is readable and matches plain queries like 机票.
// Spaces between Latin words are kept.
func tightenCJK(text string) string {
	if text == "" {
		return text
	}

	runes := []rune(text)
	out := make([]rune, 0, len(runes))
	for i, r := range runes {
		if r == ' ' && i > 0 && i+1 < len(runes) && isCJK(runes[i-1]) && isCJK(runes[i+1]) {
			continue
		}

		out = append(out, r)
	}

	return string(out)
}

func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF, // CJK Unified Ideographs
		r >= 0x3400 && r <= 0x4DBF, // Extension A
		r >= 0xF900 && r <= 0xFAFF, // Compatibility Ideographs
		r >= 0x3000 && r <= 0x303F, // CJK Symbols and Punctuation
		r >= 0xFF00 && r <= 0xFFEF: // Fullwidth forms
		return true
	default:
		return false
	}
}

func (c *Controller) ocrWith(ctx context.Context, recognizer Recognizer, limit int) ([]Candidate, error) {
	if recognizer == nil {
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

	blocks, err := recognizer.Recognize(ctx, image, "")
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = 30
	}

	candidates := make([]Candidate, 0, len(blocks))
	for _, block := range blocks {
		if len(candidates) >= limit {
			break
		}
		if block.Text == "" {
			continue
		}

		candidate := Candidate{Text: tightenCJK(block.Text), Confidence: block.Confidence}
		if block.Rect.W > 0 && block.Rect.H > 0 {
			rect := Rect{
				X: shot.Window.X + block.Rect.X/shot.Scale,
				Y: shot.Window.Y + block.Rect.Y/shot.Scale,
				W: block.Rect.W / shot.Scale,
				H: block.Rect.H / shot.Scale,
			}
			point := Point{X: int(rect.X + rect.W/2), Y: int(rect.Y + rect.H/2)}
			candidate.Rect = rect
			candidate.Point = point

			if node, nodeErr := c.ElementAt(ctx, point.X, point.Y); nodeErr == nil && node != nil {
				candidate.Ref = node.ID
				candidate.Role = node.Role
				candidate.Name = node.Name
			}
		}

		candidates = append(candidates, candidate)
	}

	texts := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Text != "" {
			texts = append(texts, candidate.Text)
		}
	}

	c.ledger.Record(Observation{
		Kind:   EvidenceOCR,
		App:    shot.App,
		Source: "computer_ocr",
		Text:   strings.Join(texts, " | "),
	})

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

// ReplayResult reports a route replay outcome. When Completed is false,
// DivergedAt is the step index that diverged and Expected/Seen explain it.
type ReplayResult struct {
	RouteID    string            `json:"routeId,omitempty"`
	Slots      map[string]string `json:"slots,omitempty"`
	Completed  bool              `json:"completed"`
	DivergedAt int               `json:"divergedAt,omitempty"`
	Expected   string            `json:"expected,omitempty"`
	Seen       string            `json:"seen,omitempty"`
	Scene      *Scene            `json:"scene,omitempty"`
}

// ReplayRoute replays the best non-stale, non-disabled route for app+goal,
// resolving each durable locator against a fresh scene and stopping at the first
// divergence. It tracks successes and misses; a route that misses twice at the
// same step is disabled. A successful replay confirms the current screen.
func (c *Controller) ReplayRoute(ctx context.Context, app, goal string) (ReplayResult, error) {
	routePtr, slotNames, slotValues, err := c.matchReplayRoute(app, goal)
	if err != nil {
		return ReplayResult{}, err
	}

	route := *routePtr
	if len(route.Steps) == 0 {
		return ReplayResult{RouteID: route.ID}, fmt.Errorf("%w: %q has no steps", ErrNoRoute, goal)
	}

	slots := map[string]string{}
	for i, name := range slotNames {
		if i < len(slotValues) {
			slots[name] = slotValues[i]
		}
	}

	// Activate/observe the route's own app: when app is empty, matchReplayRoute
	// may select a route for any app, so do not assume the caller's app.
	if _, err := c.Activate(ctx, route.App); err != nil {
		return ReplayResult{RouteID: route.ID, Slots: slots}, err
	}

	scene, err := c.ObserveApp(ctx, route.App)
	if err != nil {
		return ReplayResult{RouteID: route.ID, Slots: slots}, err
	}

	for i, step := range route.Steps {
		if step.Secret {
			// A redacted step is an expected stop, not a divergence: do not count a
			// miss or disable an otherwise-valid route.
			seen := ""
			if scene != nil {
				seen = scene.App + " / " + scene.Window
			}

			return ReplayResult{
				RouteID:    route.ID,
				Slots:      slots,
				Completed:  false,
				DivergedAt: i,
				Expected:   "redacted step; provide the text again",
				Seen:       seen,
				Scene:      scene,
			}, nil
		}

		if step.Synthetic != nil {
			if err := c.runSyntheticStep(ctx, route.App, *step.Synthetic); err != nil {
				return c.replayDiverged(route, i, err.Error(), scene), nil
			}

			scene = c.currentScene()

			continue
		}

		if err := validateAction(step.Event); err != nil {
			return c.replayDiverged(route, i, err.Error(), scene), nil
		}

		node, err := c.FindLocator(ctx, step.Locator)
		if err != nil {
			return c.replayDiverged(route, i, "element not found: "+step.Locator.GraphLabel(), scene), nil
		}

		acted, err := c.act(ctx, node.ID, step.Event, substituteSlots(step.Args, slotNames, slotValues), "", false)
		if err != nil {
			return c.replayDiverged(route, i, err.Error(), scene), nil
		}
		if !acted.Verified {
			return c.replayDiverged(route, i, acted.VerifyError, scene), nil
		}

		scene = c.currentScene()
	}

	route.Successes++
	route.MissStep = 0
	route.LastVerified = time.Now().Unix()
	route.Stale = false

	if c.graph != nil {
		_ = c.graph.UpdateRoute(route)
	}

	if c.screenMap != nil && scene != nil {
		c.screenMap.Confirm(screenSignature(scene.App, sceneAnchors(scene)))
	}

	return ReplayResult{RouteID: route.ID, Completed: true, Slots: slots, Scene: scene}, nil
}

// matchReplayRoute selects the most specific non-disabled, non-stale route whose
// template matches goal, returning the recorded slot values and the values
// extracted from this goal.
func (c *Controller) matchReplayRoute(app, goal string) (*Route, []string, []string, error) {
	routes := c.Routes(app)

	var (
		best         *Route
		bestNames    []string
		bestValues   []string
		bestScore    = -1
		bestVerified int64
	)

	for i := range routes {
		route := &routes[i]
		if route.Disabled || route.Stale || len(route.Steps) == 0 || route.Goal == "" {
			continue
		}

		template, names, slots := routeSlotTemplate(route.Goal, route.Steps)
		values, ok := matchRouteTemplate(template, slots, goal)
		if !ok {
			continue
		}

		score := len(template)
		if score > bestScore || (score == bestScore && route.LastVerified > bestVerified) {
			best = route
			bestNames = names
			bestValues = values
			bestScore = score
			bestVerified = route.LastVerified
		}
	}

	if best == nil {
		return nil, nil, nil, fmt.Errorf("%w: %q", ErrNoRoute, goal)
	}

	return best, bestNames, bestValues, nil
}

func (c *Controller) replayDiverged(route Route, step int, reason string, scene *Scene) ReplayResult {
	route.Misses++
	if route.MissStep == step+1 {
		// Two consecutive misses at the same step: stop trusting the route.
		route.Disabled = true
	} else {
		route.MissStep = step + 1
	}

	if c.graph != nil {
		_ = c.graph.UpdateRoute(route)
	}

	expected := reason
	if step < len(route.Steps) {
		if label := route.Steps[step].Label; label != "" {
			expected = label
		} else if label := route.Steps[step].Locator.GraphLabel(); label != "" {
			expected = label
		}
	}

	seen := ""
	if scene != nil {
		seen = scene.App + " / " + scene.Window
	}

	return ReplayResult{
		RouteID:    route.ID,
		Completed:  false,
		DivergedAt: step,
		Expected:   expected,
		Seen:       seen,
		Scene:      scene,
	}
}

// currentScene returns the last observed scene under the lock.
func (c *Controller) currentScene() *Scene {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.scene
}

// Screens returns the learned screens for app, or all when app is empty.
func (c *Controller) Screens(app string) []Screen {
	if c.screenMap == nil {
		return nil
	}

	return c.screenMap.Screens(app)
}

// CurrentScreen recognizes the current scene among the learned screens.
func (c *Controller) CurrentScreen(ctx context.Context) (Screen, bool, error) {
	if c.screenMap == nil {
		return Screen{}, false, nil
	}

	scene, err := c.Refresh(ctx)
	if err != nil {
		return Screen{}, false, err
	}

	screen, ok := c.screenMap.Recognize(scene)

	return screen, ok, nil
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

	if err := c.ensureSynthForegroundLocked(ctx); err != nil {
		return err
	}

	if original.handle != 0 && c.target.handle != 0 && original.handle != c.target.handle {
		return fmt.Errorf("%w: target window changed; observe again", ErrAppChanged)
	}

	before := c.scene
	target := *c.target

	if synthErr := c.synthesizeBackend(ctx, &target, event); synthErr != nil {
		c.markPartialLocked(target.App, goal)

		return synthErr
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

	c.recordScreenEdge(before, after, event.Kind, "")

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

	if performErr := c.backend.Perform(ctx, ref, action, args); performErr != nil {
		if errors.Is(performErr, ErrElementNotFound) {
			performErr = fmt.Errorf("%w; the ref is stale after navigation, call computer_observe again", performErr)
		}
		c.markPartialLocked(target.App, goal)

		return nil, performErr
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
		c.recordScreenEdge(before, after, action, ref)
	}

	diff := diffScenes(before, after)
	effect := classifyEffect(before, after, diff)

	c.ledger.Record(Observation{
		Kind:   EvidenceAction,
		App:    target.App,
		Source: "computer_act",
		Text:   action + " -> " + string(effect),
	})

	windowChanged, activeTitle := c.adoptActiveWindowLocked(ctx, &target)

	return &ActResult{
		OK:            true,
		Verified:      true,
		Effect:        effect,
		Ref:           ref,
		Action:        action,
		WindowChanged: windowChanged,
		ActiveTitle:   activeTitle,
		Diff:          diff,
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

// AdoptActiveWindow updates the target to the app's current foreground window when
// it changed and reports whether it did.
func (c *Controller) AdoptActiveWindow(ctx context.Context, before *Window) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	changed, _ := c.adoptActiveWindowLocked(ctx, before)

	return changed
}

// adoptActiveWindowLocked is AdoptActiveWindow for callers already holding c.mu.
// It also returns the active window title after the check.
// ignoreAppSet builds a lowercase set of apps excluded from target following.
func ignoreAppSet(apps []string) map[string]struct{} {
	if len(apps) == 0 {
		return nil
	}

	set := make(map[string]struct{}, len(apps))
	for _, app := range apps {
		if name := strings.ToLower(strings.TrimSpace(app)); name != "" {
			set[name] = struct{}{}
		}
	}

	return set
}

// appIgnored reports whether a window should not be adopted by following, for
// example the chat host terminal.
func (c *Controller) appIgnored(window *Window) bool {
	if window == nil || len(c.ignoreApps) == 0 {
		return false
	}
	if _, ok := c.ignoreApps[strings.ToLower(strings.TrimSpace(window.App))]; ok {
		return true
	}

	title := strings.ToLower(window.Title)
	for name := range c.ignoreApps {
		if strings.Contains(title, name) {
			return true
		}
	}

	return false
}

func (c *Controller) adoptActiveWindowLocked(ctx context.Context, before *Window) (bool, string) {
	if before == nil || c.target == nil {
		return false, ""
	}

	front, err := c.backend.Frontmost(ctx)
	if err != nil || front == nil {
		return false, c.target.Title
	}
	if c.appIgnored(front) {
		return false, c.target.Title
	}
	if !targetWindowChanged(before, front) {
		return false, c.target.Title
	}

	c.target = &Window{
		PID:      front.PID,
		App:      firstNonEmpty(front.App, before.App),
		BundleID: firstNonEmpty(front.BundleID, before.BundleID),
		Title:    front.Title,
		handle:   front.handle,
	}
	c.scene = nil

	return true, front.Title
}

// adoptAfterVisualChange adopts the app's active window now, waits for the
// caller's visual-change settle, then adopts again so a tab/window title that
// updates asynchronously is still detected. It returns whether the window changed,
// the active title, and the visual changed/ratio.
func (c *Controller) adoptAfterVisualChange(ctx context.Context, before *Window, previous *ScreenshotResult) (bool, string, *bool, float64) {
	windowChanged := c.AdoptActiveWindow(ctx, before)

	var changed *bool
	var ratio float64
	if previous != nil {
		changed, ratio = c.visualChanged(ctx, previous)
	}

	if c.AdoptActiveWindow(ctx, before) {
		windowChanged = true
	}

	// A page or window title often updates a little after the action; if the
	// screen changed but the window did not yet, poll briefly for the adoption.
	if !windowChanged && changed != nil && *changed {
		deadline := time.Now().Add(700 * time.Millisecond)
		for !windowChanged && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				deadline = time.Time{}
			case <-time.After(50 * time.Millisecond):
				windowChanged = c.AdoptActiveWindow(ctx, before)
			}
		}
	}

	title := ""
	if target := c.Target(); target != nil {
		title = target.Title
	}

	return windowChanged, title, changed, ratio
}

// ensureSynthForegroundLocked brings the target forward for a foreground action,
// activating it (and re-resolving by app if it changed) when needed.
func (c *Controller) ensureSynthForegroundLocked(ctx context.Context) error {
	err := c.ensureFrontmostLocked(ctx)
	if err == nil {
		return nil
	}
	if !errors.Is(err, ErrAppChanged) {
		return err
	}

	if _, activateErr := c.activateLocked(ctx, ""); activateErr != nil {
		if _, fallbackErr := c.activateLocked(ctx, c.target.App); fallbackErr != nil {
			return err
		}
	}

	return c.ensureFrontmostLocked(ctx)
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
// captureQuietLocked captures the target window without forcing it frontmost, so
// a visual comparison does not steal focus from a window an action just opened. It
// falls back to the foreground capture only when the quiet frame is blank.
func (c *Controller) captureQuietLocked(ctx context.Context) ([]byte, error) {
	if c.target == nil {
		return nil, ErrNoScene
	}

	data, _, _, err := c.backend.Screenshot(ctx, c.target)
	if err == nil && len(data) > 0 {
		return data, nil
	}
	if !errors.Is(err, ErrCaptureBlank) {
		return nil, err
	}

	if _, activateErr := c.activateForCaptureLocked(ctx); activateErr != nil {
		return nil, err
	}

	data, _, _, err = c.backend.Screenshot(ctx, c.target)

	return data, err
}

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

	// Follow the app's active window: when the app now shows a different
	// window/title in front (for example a page opened by the last action), adopt it
	// instead of pulling the stale target forward and capturing the old page.
	if front, frontErr := c.backend.Frontmost(ctx); frontErr == nil && front != nil &&
		w != nil && front.PID == w.PID && targetWindowChanged(w, front) {
		w = front
		c.target = front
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
// screenshotRegion is a crop of the last screenshot view, in view pixels.
type screenshotRegion struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func (c *Controller) Screenshot(ctx context.Context) (ScreenshotResult, error) {
	return c.screenshot(ctx, nil, nil)
}

// ScreenshotRegion captures the target and crops the given region of the last
// screenshot view, returning a readable zoom. Clicking imageX/imageY on the zoom
// maps back through the cropped window rect.
func (c *Controller) ScreenshotRegion(ctx context.Context, region screenshotRegion) (ScreenshotResult, error) {
	return c.screenshot(ctx, &region, nil)
}

// ScreenshotRect captures the target and crops a global screen rectangle (for
// example a find_text rect) at readable resolution.
func (c *Controller) ScreenshotRect(ctx context.Context, rect Rect) (ScreenshotResult, error) {
	if rect.W <= 0 || rect.H <= 0 {
		return ScreenshotResult{}, errors.New("computer: zoom needs positive width and height")
	}

	return c.screenshot(ctx, nil, &rect)
}

func (c *Controller) screenshot(ctx context.Context, region *screenshotRegion, globalCrop *Rect) (ScreenshotResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var cropRect *Rect
	switch {
	case globalCrop != nil:
		cropRect = globalCrop
	case region != nil:
		prev := c.lastShot
		if prev == nil || prev.Window == nil || prev.modelScale <= 0 {
			return ScreenshotResult{}, errors.New("computer: take a full screenshot before zooming")
		}
		if region.W <= 0 || region.H <= 0 {
			return ScreenshotResult{}, errors.New("computer: zoom region needs positive width and height")
		}

		scale := prev.modelScale
		cropRect = &Rect{
			X: prev.Window.X + float64(region.X)/scale,
			Y: prev.Window.Y + float64(region.Y)/scale,
			W: math.Max(1, float64(region.W)/scale),
			H: math.Max(1, float64(region.H)/scale),
		}
	}

	data, mime, window, w, activated, err := c.captureLocked(ctx)
	if err != nil {
		return ScreenshotResult{}, err
	}

	if cropRect != nil && window != nil {
		cropped, croppedMIME, cropErr := cropCapture(data, window, cropRect)
		if cropErr != nil {
			return ScreenshotResult{}, cropErr
		}

		data, mime = cropped, croppedMIME
		window = cropRect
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

	c.ledger.Record(Observation{
		Kind:    EvidenceShot,
		App:     result.App,
		Window:  result.Title,
		Source:  "computer_screenshot",
		MediaID: filepath.Base(path),
	})

	return result, nil
}

// cropCapture crops a global sub-rect from a full window capture and returns it
// as PNG pixels.
func cropCapture(data []byte, window, rect *Rect) ([]byte, string, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("computer: decode capture: %w", err)
	}
	if window.W <= 0 || window.H <= 0 {
		return data, "image/png", nil
	}

	bounds := img.Bounds()
	scaleX := float64(bounds.Dx()) / float64(window.W)
	scaleY := float64(bounds.Dy()) / float64(window.H)

	x0 := int(math.Round(float64(rect.X-window.X) * scaleX))
	y0 := int(math.Round(float64(rect.Y-window.Y) * scaleY))
	width := int(math.Round(float64(rect.W) * scaleX))
	height := int(math.Round(float64(rect.H) * scaleY))

	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x0+width > bounds.Dx() {
		width = bounds.Dx() - x0
	}
	if y0+height > bounds.Dy() {
		height = bounds.Dy() - y0
	}
	if width <= 0 || height <= 0 {
		return nil, "", errors.New("computer: zoom region is outside the window")
	}

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(dst, dst.Bounds(), img, image.Point{X: bounds.Min.X + x0, Y: bounds.Min.Y + y0}, draw.Src)

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, dst); err != nil {
		return nil, "", err
	}

	return buffer.Bytes(), "image/png", nil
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

// ActionEffect classifies what an action actually changed.
type ActionEffect string

const (
	// EffectDone reports a clear, intended change.
	EffectDone ActionEffect = "done"
	// EffectSmallChange reports a partial change (one or two nodes).
	EffectSmallChange ActionEffect = "small_change"
	// EffectNoEffect reports that the scene did not change.
	EffectNoEffect ActionEffect = "no_effect"
	// EffectPlaceChanged reports that the app or window changed.
	EffectPlaceChanged ActionEffect = "place_changed"
)

// ActResult reports the outcome of an action and its scene difference. When
// Verified is false the action ran but the window could not be re-read, so Diff
// is empty and VerifyError explains why.
type ActResult struct {
	OK            bool         `json:"ok"`
	Verified      bool         `json:"verified"`
	Effect        ActionEffect `json:"effect,omitempty"`
	Ref           string       `json:"ref"`
	Action        string       `json:"action"`
	VerifyError   string       `json:"verifyError,omitempty"`
	WindowChanged bool         `json:"windowChanged,omitempty"`
	ActiveTitle   string       `json:"activeTitle,omitempty"`
	Diff          Diff         `json:"diff"`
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

// ScreenshotResult describes a captured screen image. Path/MIME/Bytes and
// PixelWidth/PixelHeight/Scale describe the saved capture; point = Window.X +
// pixel/Scale maps capture pixels to global screen points. The model tool
// summary adds a separate View for the downscaled image the model actually sees.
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

// classifyEffect turns a scene diff into an ActionEffect, so callers can tell
// "tool returned" apart from "the UI changed".
func classifyEffect(before, after *Scene, diff Diff) ActionEffect {
	if before == nil || after == nil {
		return EffectNoEffect
	}

	if diff.WindowChanged ||
		!strings.EqualFold(before.App, after.App) ||
		!strings.EqualFold(before.Window, after.Window) {
		return EffectPlaceChanged
	}

	switch changed := len(diff.Added) + len(diff.Removed); {
	case changed == 0:
		return EffectNoEffect
	case changed <= 2:
		return EffectSmallChange
	default:
		return EffectDone
	}
}

// recordScreenEdge learns a screen transition when an action changed the app's
// screen signature.
func (c *Controller) recordScreenEdge(before, after *Scene, action, ref string) {
	if c.screenMap == nil || before == nil || after == nil || before.Fingerprint == after.Fingerprint {
		return
	}

	from := screenSignature(before.App, sceneAnchors(before))
	to := screenSignature(after.App, sceneAnchors(after))
	if from == "" || to == "" || from == to {
		return
	}

	target := Locator{}
	if ref != "" {
		if node := findNode(before, func(n *Node) bool { return n.ID == ref }); node != nil {
			target = LocatorFromNode(node)
		}
	}

	c.screenMap.RecordEdge(before.App, ScreenEdge{
		From:            from,
		To:              to,
		Action:          action,
		Target:          target,
		LastSeenSeconds: time.Now().Unix(),
	})
}

// Refresh re-observes the last target (or the frontmost window when there is
// none) and returns the fresh scene. Batch steps use it to resolve durable
// targets between actions.
func (c *Controller) Refresh(ctx context.Context) (*Scene, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.target != nil {
		return c.observeWindowLocked(ctx, c.target)
	}

	return c.observeLocked(ctx)
}
