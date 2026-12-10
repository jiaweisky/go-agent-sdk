package computer

import (
	"context"
	"testing"
)

func newSurfaceController(t *testing.T, backend Backend) *Controller {
	t.Helper()

	controller, err := New(Options{Backend: backend})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return controller
}

func TestSynthesizeActivatesTarget(t *testing.T) {
	backend := newFakeBackend()
	controller := newSurfaceController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	backend.front = &Window{PID: 2, App: "Other"}

	if err := controller.Synthesize(context.Background(), SyntheticEvent{Kind: "click", X: 10, Y: 10}); err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if len(backend.activated) != 1 || backend.activated[0] != 1 {
		t.Fatalf("synthesize should activate the target: %v", backend.activated)
	}
	if len(backend.synthesized) != 1 {
		t.Fatalf("synthesized = %d, want 1", len(backend.synthesized))
	}
}

func TestSurfaceCapabilitiesReported(t *testing.T) {
	backend := newFakeBackend()
	backend.surfaceCaps = SurfaceCapabilities{SemanticActions: true}
	controller := newSurfaceController(t, backend)

	caps := controller.SurfaceCapabilities()
	if !caps.SemanticActions {
		t.Fatalf("caps = %+v", caps)
	}
}
