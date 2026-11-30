//go:build !darwin

package computer

import "context"

func launchApp(context.Context, string, string) error {
	return ErrUnsupported
}
