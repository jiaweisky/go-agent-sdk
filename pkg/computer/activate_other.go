//go:build !darwin

package computer

import "context"

func activateBundle(context.Context, string) error {
	return ErrUnsupported
}
