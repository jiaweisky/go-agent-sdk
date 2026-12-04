//go:build linux

package computer

import "context"

func (b *linuxBackend) Windows(ctx context.Context) ([]Window, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	ids := b.x.clientWindows()
	out := make([]Window, 0, len(ids))
	for _, id := range ids {
		info := b.x.windowInfo(id)
		if info.Title == "" {
			continue
		}
		out = append(out, *info.window())
	}

	return out, nil
}
