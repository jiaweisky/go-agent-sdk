//go:build linux

package client

import (
	"errors"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/cmd/agentd/config"
	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

func TestNewComputerControllerHeadless(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	_, err := newComputerController(Params{
		Root:     t.TempDir(),
		Computer: &config.ComputerConfig{Enabled: true, Allow: []string{"Test"}},
	})
	if !errors.Is(err, computer.ErrNoGUI) {
		t.Fatalf("error = %v, want ErrNoGUI", err)
	}
}
