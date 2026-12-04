//go:build windows

package computer

import "context"

func (b *windowsBackend) Windows(ctx context.Context) ([]Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	windows := winEnumerate(0)
	out := make([]Window, 0, len(windows))
	for _, candidate := range windows {
		if candidate.title == "" {
			continue
		}
		out = append(out, Window{
			PID:   int(candidate.pid),
			App:   winAppName(candidate.pid, candidate.title),
			Title: candidate.title,
		})
	}

	return out, nil
}
