//go:build darwin && !cgo && cgo

package computer

import "context"

func (b *axBackend) Windows(ctx context.Context) ([]Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return nil, ErrUnsupported
}
