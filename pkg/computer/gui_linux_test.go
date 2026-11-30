//go:build linux

package computer

import (
	"errors"
	"testing"
)

func TestCheckGUI(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	if err := CheckGUI(); !errors.Is(err, ErrNoGUI) {
		t.Fatalf("headless CheckGUI = %v, want ErrNoGUI", err)
	}

	t.Setenv("DISPLAY", ":0")
	if err := CheckGUI(); err != nil {
		t.Fatalf("DISPLAY CheckGUI = %v", err)
	}

	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if err := CheckGUI(); err != nil {
		t.Fatalf("WAYLAND_DISPLAY CheckGUI = %v", err)
	}
}
