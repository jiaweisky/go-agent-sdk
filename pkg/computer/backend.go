package computer

import (
	"context"
	"errors"
)

// Window identifies a target application window.
type Window struct {
	PID      int    `json:"pid"`
	App      string `json:"app"`
	BundleID string `json:"bundleId,omitempty"`
	Title    string `json:"title,omitempty"`
}

// ScanOptions bounds one accessibility-tree traversal.
type ScanOptions struct {
	// MaxNodes caps how many elements are read per snapshot.
	MaxNodes int
}

// Backend is the platform layer the controller drives. The macOS implementation
// walks the Accessibility tree; other platforms return ErrUnsupported.
type Backend interface {
	Frontmost(ctx context.Context) (*Window, error)
	Find(ctx context.Context, app string) (*Window, error)
	Activate(ctx context.Context, pid int) error
	Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error)
	Perform(ctx context.Context, ref, action string, args map[string]any) error
	Screenshot(ctx context.Context, w *Window) ([]byte, string, error)
}

var (
	// ErrUnsupported reports that no platform backend is available.
	ErrUnsupported = errors.New("computer: platform unsupported")
	// ErrNoFrontmost reports that no frontmost application could be found.
	ErrNoFrontmost = errors.New("computer: no frontmost application")
	// ErrNoWindow reports that the application exposes no accessible window.
	ErrNoWindow = errors.New("computer: no accessible window")
	// ErrElementNotFound reports that a ref is unknown in the current scene.
	ErrElementNotFound = errors.New("computer: element not found")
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
)
