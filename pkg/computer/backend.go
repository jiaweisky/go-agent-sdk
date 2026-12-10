package computer

import (
	"context"
	"errors"
	"runtime"
)

// Window identifies a target application window.
type Window struct {
	PID      int    `json:"pid"`
	App      string `json:"app"`
	BundleID string `json:"bundleId,omitempty"`
	Title    string `json:"title,omitempty"`

	handle uintptr
}

// SyntheticEvent is a low-level input event for elements the accessibility tree
// does not expose.
type SyntheticEvent struct {
	Kind   string `json:"kind"`             // click, scroll, key, paste or drag
	Button string `json:"button,omitempty"` // click button: left (default), right or middle
	X      int    `json:"x,omitempty"`      // global screen point for click/scroll/drag
	Y      int    `json:"y,omitempty"`      // global screen point for click/scroll/drag
	Delta  int    `json:"delta,omitempty"`  // vertical scroll lines, positive down
	DeltaX int    `json:"deltaX,omitempty"` // horizontal scroll lines, positive right
	ToX    int    `json:"toX,omitempty"`    // drag end point
	ToY    int    `json:"toY,omitempty"`    // drag end point
	Steps  int    `json:"steps,omitempty"`  // drag interpolation steps
	Millis int    `json:"millis,omitempty"` // drag duration in milliseconds
	Human  bool   `json:"human,omitempty"`  // eased, jittered trajectory
	Combo  string `json:"combo,omitempty"`  // key combo, for example cmd+f
	Text   string `json:"text,omitempty"`   // text for the paste kind
}

// ScanOptions bounds one accessibility-tree traversal.
type ScanOptions struct {
	// MaxNodes caps how many elements are read per snapshot.
	MaxNodes int
}

// Backend is the platform layer the controller drives. macOS uses the
// Accessibility API, Windows uses UI Automation, and Linux uses AT-SPI over
// D-Bus with X11/XTEST for windows, capture, and input.
type Backend interface {
	Frontmost(ctx context.Context) (*Window, error)
	Find(ctx context.Context, app string) (*Window, error)
	Activate(ctx context.Context, pid int) error
	Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error)
	ElementAt(ctx context.Context, pid, x, y int) (*Node, error)
	Synthesize(ctx context.Context, pid int, event SyntheticEvent) error
	Perform(ctx context.Context, ref, action string, args map[string]any) error
	Screenshot(ctx context.Context, w *Window) ([]byte, string, *Rect, error)
}

// SurfaceCapabilities describes what a backend can do on the foreground surface.
type SurfaceCapabilities struct {
	SemanticActions bool `json:"semanticActions"`
}

// SurfaceReporter is implemented by backends that can describe their surface.
type SurfaceReporter interface {
	SurfaceCapabilities() SurfaceCapabilities
}

// Unavailable reports whether err means this host should skip computer tools
// instead of failing startup: no interactive GUI session, a Linux host without
// X11 or AT-SPI, or a Windows host without the UI Automation backend.
func Unavailable(err error) bool {
	if err == nil {
		return false
	}

	if errors.Is(err, ErrNoGUI) {
		return true
	}

	if runtime.GOOS == "linux" {
		return errors.Is(err, ErrUnsupported)
	}

	return runtime.GOOS == "windows" && errors.Is(err, ErrUnsupported)
}

var (
	// ErrUnsupported reports that no platform backend is available.
	ErrUnsupported = errors.New("computer: platform unsupported")
	// ErrNoFrontmost reports that no frontmost application could be found.
	ErrNoFrontmost = errors.New("computer: no frontmost application")
	// ErrNoWindow reports that the application exposes no accessible window.
	ErrNoWindow = errors.New("computer: no accessible window")
	// ErrCaptureBlank reports that the platform returned an empty (all-black)
	// frame, usually because a GPU-composited window was minimized or occluded.
	ErrCaptureBlank = errors.New("computer: capture is blank")
	// ErrNeedsElevation reports that input cannot reach the target because the
	// target process runs at a higher integrity level and Windows UIPI blocks the
	// injection. The host must run the agent elevated (or lower the target).
	ErrNeedsElevation = errors.New("computer: input blocked by UIPI; run the agent as administrator")
	// ErrElementNotFound reports that a ref is unknown in the current scene.
	ErrElementNotFound = errors.New("computer: element not found")
	// ErrAmbiguousTarget reports that a durable locator matched more than one
	// element, so the caller must be more specific.
	ErrAmbiguousTarget = errors.New("computer: target matched more than one element")
	// ErrNoScene reports that Act or Find ran before Observe.
	ErrNoScene = errors.New("computer: observe the window first")
	// ErrAppNotAllowed reports that the frontmost app is outside the allow list.
	ErrAppNotAllowed = errors.New("computer: app not allowed")
	// ErrAppChanged reports that the target app is no longer frontmost, so an
	// action would land on whichever app the user switched to.
	ErrAppChanged = errors.New("computer: target app is not frontmost")
	// ErrAppNotFound reports that no running application matches a name.
	ErrAppNotFound = errors.New("computer: app not running")
	// ErrTimeout reports that WaitFor's deadline expired.
	ErrTimeout = errors.New("computer: wait timed out")
	// ErrNoRoute reports that no usable route matches a goal.
	ErrNoRoute = errors.New("computer: no route for goal")
	// ErrNoProfile reports that no curated profile matches an app.
	ErrNoProfile = errors.New("computer: no profile for app")
	// ErrNoVision reports that OCR is not configured.
	ErrNoVision = errors.New("computer: no vision provider")
	// ErrNoGUI reports that no graphical desktop session is available.
	ErrNoGUI = errors.New("computer: no GUI session")
)
