//go:build windows

package computer

import "fmt"

// CheckGUI reports whether this process has an interactive desktop with a
// foreground window. Services and other session-0 processes do not.
func CheckGUI() error {
	if winCall(procGetForegroundWindow) == 0 {
		return fmt.Errorf("%w: no foreground window", ErrNoGUI)
	}

	return nil
}
