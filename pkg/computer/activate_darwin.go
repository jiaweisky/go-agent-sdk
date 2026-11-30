//go:build darwin

package computer

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// activateBundle activates an app by bundle id, used when a helper process
// accepts AXFrontmost but never comes to the front.
func activateBundle(ctx context.Context, bundle string) error {
	if bundle == "" {
		return fmt.Errorf("%w: empty bundle id", ErrUnsupported)
	}

	command := exec.CommandContext(ctx, "osascript", "-e",
		fmt.Sprintf("tell application id %q to activate", bundle))
	if err := command.Run(); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}

	return nil
}
