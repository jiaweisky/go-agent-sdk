//go:build linux

package computer

import (
	"context"
	"fmt"
)

// linuxBackend is the AT-SPI skeleton. It satisfies Backend so the package and
// tools build on Linux; every call reports that AT-SPI is not wired yet. The
// intended mapping:
//
//   - connect to the session bus, resolve org.a11y.Bus, then org.a11y.atspi
//   - Snapshot: Accessible.GetChildren + GetRoleName + GetInterfaces
//   - Perform: org.a11y.atspi.Action.DoAction / Component.GrabFocus
//   - Screenshot: xdg-desktop-portal Screenshot
type linuxBackend struct{}

// NewOSBackend reports that the AT-SPI backend is not wired yet.
func NewOSBackend() (Backend, error) {
	return nil, linuxUnsupported()
}

// NewLinuxBackend returns the AT-SPI skeleton for tests and future wiring.
func NewLinuxBackend() Backend {
	return &linuxBackend{}
}

func linuxUnsupported() error {
	return fmt.Errorf("%w: linux AT-SPI backend is a skeleton", ErrUnsupported)
}

func (b *linuxBackend) Frontmost(context.Context) (*Window, error) {
	return nil, linuxUnsupported()
}

func (b *linuxBackend) Find(context.Context, string) (*Window, error) {
	return nil, linuxUnsupported()
}

func (b *linuxBackend) Activate(context.Context, int) error {
	return linuxUnsupported()
}

func (b *linuxBackend) Snapshot(context.Context, *Window, ScanOptions) (*Scene, error) {
	return nil, linuxUnsupported()
}

func (b *linuxBackend) ElementAt(context.Context, int, int, int) (*Node, error) {
	return nil, linuxUnsupported()
}

func (b *linuxBackend) Synthesize(context.Context, int, SyntheticEvent) error {
	return linuxUnsupported()
}

func (b *linuxBackend) Perform(context.Context, string, string, map[string]any) error {
	return linuxUnsupported()
}

func (b *linuxBackend) Screenshot(context.Context, *Window) ([]byte, string, *Rect, error) {
	return nil, "", nil, linuxUnsupported()
}
