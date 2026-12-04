package computer

import "context"

type WindowLister interface {
	Windows(context.Context) ([]Window, error)
}

func (c *Controller) Windows(ctx context.Context) ([]Window, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil, ErrNoWindow
	}
	lister, ok := c.backend.(WindowLister)
	if !ok {
		return nil, ErrUnsupported
	}

	return lister.Windows(ctx)
}
