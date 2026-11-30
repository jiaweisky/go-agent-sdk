//go:build darwin && !cgo

package computer

import "fmt"

// NewOSBackend reports that the macOS Accessibility backend requires cgo.
func NewOSBackend() (Backend, error) {
	return nil, fmt.Errorf("%w: macOS backend requires cgo", ErrUnsupported)
}
