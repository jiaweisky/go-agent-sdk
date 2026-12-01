//go:build !linux && !windows

package computer

// CheckGUI is a no-op outside Linux; Windows and macOS desktop sessions are
// assumed to exist when the configured process runs in a user session.
func CheckGUI() error { return nil }
