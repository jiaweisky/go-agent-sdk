//go:build windows

package computer

import (
	"context"
	"fmt"
)

// windowsBackend is the Windows UI Automation skeleton. It satisfies Backend so
// the package and tools build on Windows; every call reports that UIA is not
// wired yet. The intended mapping:
//
//   - Frontmost: GetForegroundWindow + GetWindowThreadProcessId
//   - Snapshot: IUIAutomation.ElementFromHandle + TreeWalker.ControlView
//   - Perform: InvokePattern, ValuePattern, ScrollPattern
//   - Screenshot: Windows.Graphics.Capture or BitBlt
type windowsBackend struct{}

// NewOSBackend reports that Windows UI Automation is not wired yet.
func NewOSBackend() (Backend, error) {
	return nil, windowsUnsupported()
}

// NewWindowsBackend returns the UIA skeleton for tests and future wiring.
func NewWindowsBackend() Backend {
	return &windowsBackend{}
}

func windowsUnsupported() error {
	return fmt.Errorf("%w: windows UI Automation backend is a skeleton", ErrUnsupported)
}

func (b *windowsBackend) Frontmost(context.Context) (*Window, error) {
	return nil, windowsUnsupported()
}

func (b *windowsBackend) Find(context.Context, string) (*Window, error) {
	return nil, windowsUnsupported()
}

func (b *windowsBackend) Activate(context.Context, int) error {
	return windowsUnsupported()
}

func (b *windowsBackend) Snapshot(context.Context, *Window, ScanOptions) (*Scene, error) {
	return nil, windowsUnsupported()
}

func (b *windowsBackend) ElementAt(context.Context, int, int, int) (*Node, error) {
	return nil, windowsUnsupported()
}

func (b *windowsBackend) Synthesize(context.Context, int, SyntheticEvent) error {
	return windowsUnsupported()
}

func (b *windowsBackend) Perform(context.Context, string, string, map[string]any) error {
	return windowsUnsupported()
}

func (b *windowsBackend) Screenshot(context.Context, *Window) ([]byte, string, *Rect, error) {
	return nil, "", nil, windowsUnsupported()
}
