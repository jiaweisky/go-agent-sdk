//go:build !darwin && !windows

package computer

import "context"

func launchApp(context.Context, string, string) error {
	return ErrUnsupported
}
