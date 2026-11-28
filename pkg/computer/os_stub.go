//go:build !darwin || !cgo

package computer

// NewOSBackend reports that the current platform has no computer backend.
func NewOSBackend() (Backend, error) {
	return nil, ErrUnsupported
}
