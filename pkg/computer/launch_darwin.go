//go:build darwin

package computer

import (
	"context"
	"fmt"
	"os/exec"
)

// launchApp opens an app by name, falling back to its bundle id.
func launchApp(ctx context.Context, name, bundle string) error {
	if name != "" {
		if err := exec.CommandContext(ctx, "open", "-a", name).Run(); err == nil {
			return nil
		}
	}

	if bundle != "" {
		if err := exec.CommandContext(ctx, "open", "-b", bundle).Run(); err == nil {
			return nil
		}
	}

	return fmt.Errorf("%w: %s", ErrAppNotFound, name)
}
