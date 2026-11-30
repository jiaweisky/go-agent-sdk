//go:build !darwin && !windows && !linux

package computer

import (
	"fmt"
	"runtime"
)

// NewOSBackend reports that the current platform has no computer backend.
func NewOSBackend() (Backend, error) {
	return nil, fmt.Errorf("%w: %s", ErrUnsupported, runtime.GOOS)
}
