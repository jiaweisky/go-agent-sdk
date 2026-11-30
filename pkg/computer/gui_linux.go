//go:build linux

package computer

import (
	"fmt"
	"os"
)

// CheckGUI reports whether this Linux process has a graphical session. A
// headless server has no DISPLAY/WAYLAND_DISPLAY and cannot drive a desktop.
func CheckGUI() error {
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil
	}

	return fmt.Errorf("%w: DISPLAY and WAYLAND_DISPLAY are unset (headless Linux)", ErrNoGUI)
}
