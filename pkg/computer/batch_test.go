package computer

import (
	"context"
	"testing"
)

func TestClassifyEffect(t *testing.T) {
	base := &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
		}},
	}}
	same := &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
		}},
	}}
	small := &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
			{ID: "n3", Role: "AXButton", Name: "Saved"},
		}},
	}}
	moved := &Scene{App: "Fake", Window: "Dialog", Nodes: base.Nodes}

	if got := classifyEffect(base, same, diffScenes(base, same)); got != EffectNoEffect {
		t.Fatalf("same effect = %q, want no_effect", got)
	}
	if got := classifyEffect(base, small, diffScenes(base, small)); got != EffectSmallChange {
		t.Fatalf("small effect = %q, want small_change", got)
	}
	if got := classifyEffect(base, moved, diffScenes(base, moved)); got != EffectPlaceChanged {
		t.Fatalf("moved effect = %q, want place_changed", got)
	}
}

func TestDoStepsValidates(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	if _, err := controller.runDoSteps(context.Background(), doStepsInput{}); err == nil {
		t.Fatal("empty batch should be rejected")
	}

	if _, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{
		{Action: "wait"},
	}}); err == nil {
		t.Fatal("wait without expect should be rejected")
	}

	if _, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{
		{Action: "explode", Target: &Locator{Role: "AXButton", Name: "Save"}},
	}}); err == nil {
		t.Fatal("unknown action should be rejected")
	}
}

func TestDoStepsStopsOnNoEffect(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	result, err := controller.runDoSteps(context.Background(), doStepsInput{
		Goal: "press save",
		Steps: []doStep{{
			Target: &Locator{Role: "AXButton", Name: "Save"},
			Action: "press",
		}},
	})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}

	if result.OK {
		t.Fatalf("batch should not report OK on no_effect: %+v", result)
	}
	if result.Reason != "no_effect" || result.StoppedAt != 0 {
		t.Fatalf("result = %+v, want no_effect at 0", result)
	}
	if result.Steps[0].Effect != EffectNoEffect {
		t.Fatalf("step effect = %q, want no_effect", result.Steps[0].Effect)
	}
}

func TestDoStepsHappyPathWithExpectation(t *testing.T) {
	backend := newFakeBackend()
	backend.after = &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
			{ID: "n3", Role: "AXButton", Name: "Saved"},
		}},
	}}
	controller := newTestController(t, backend)

	result, err := controller.runDoSteps(context.Background(), doStepsInput{
		Goal: "press save",
		Steps: []doStep{{
			Target: &Locator{Role: "AXButton", Name: "Save"},
			Action: "press",
			Expect: &stepExpect{Type: "text_present", Text: "Saved"},
		}},
	})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}

	if !result.OK || result.Completed != 1 || result.StoppedAt != -1 {
		t.Fatalf("result = %+v, want OK completed=1", result)
	}
	if result.Steps[0].Effect != EffectSmallChange {
		t.Fatalf("step effect = %q, want small_change", result.Steps[0].Effect)
	}
	if result.Steps[0].ExpectMet == nil || !*result.Steps[0].ExpectMet {
		t.Fatalf("expectation not met: %+v", result.Steps[0])
	}
}

func TestDoStepsAllowsFocusNoEffect(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{{
		Target: &Locator{Role: "AXButton", Name: "Save"},
		Action: "focus",
	}}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if !result.OK || result.Completed != 1 {
		t.Fatalf("result = %+v, want OK completed=1", result)
	}
	if result.Steps[0].Effect != EffectNoEffect {
		t.Fatalf("focus effect = %q, want no_effect", result.Steps[0].Effect)
	}
}

func intPtr(value int) *int { return &value }

func TestDoStepsSyntheticSequence(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{
		{Action: "click_at", X: intPtr(10), Y: intPtr(20)},
		{Action: "key", Combo: "ctrl+l"},
		{Action: "type", Text: "https://example.com"},
		{Action: "key", Combo: "enter"},
	}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if !result.OK || result.Completed != 4 || result.StoppedAt != -1 {
		t.Fatalf("result = %+v, want OK completed=4", result)
	}

	want := []string{"click", "key", "paste", "key"}
	if len(backend.synthesized) != len(want) {
		t.Fatalf("synthesized = %d, want %d", len(backend.synthesized), len(want))
	}
	for i, kind := range want {
		if backend.synthesized[i].Kind != kind {
			t.Fatalf("event %d kind = %q, want %q", i, backend.synthesized[i].Kind, kind)
		}
	}
	if backend.synthesized[0].X != 10 || backend.synthesized[0].Y != 20 {
		t.Fatalf("click point = %d,%d, want 10,20", backend.synthesized[0].X, backend.synthesized[0].Y)
	}
}

func TestDoStepsSyntheticImageCoordinates(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)
	controller.screenshotDir = t.TempDir()

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Screenshot(context.Background()); err != nil {
		t.Fatalf("Screenshot: %v", err)
	}

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{{
		Action: "click_at",
		ImageX: intPtr(12),
		ImageY: intPtr(34),
	}}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %+v, want OK", result)
	}
	if len(backend.synthesized) != 1 || backend.synthesized[0].X != 12 || backend.synthesized[0].Y != 34 {
		t.Fatalf("synthesized = %+v, want click at 12,34", backend.synthesized)
	}
}

func TestDoStepsValidatesSynthetic(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	for _, step := range []doStep{
		{Action: "click_at"},
		{Action: "key"},
		{Action: "type"},
		{Action: "drag_at", X: intPtr(1), Y: intPtr(2)},
	} {
		if _, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{step}}); err == nil {
			t.Fatalf("accepted invalid synthetic step %+v", step)
		}
	}
}

func TestDoStepsSetValueShorthand(t *testing.T) {
	backend := newFakeBackend()
	controller := newTestController(t, backend)

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	_, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{{
		Target: &Locator{Role: "AXButton", Name: "Save"},
		Action: "setValue",
		Value:  "hello",
	}}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if len(backend.performedArgs) != 1 {
		t.Fatalf("performed = %v, want one action", backend.performed)
	}
	if backend.performedArgs[0]["value"] != "hello" {
		t.Fatalf("setValue arg = %v, want hello", backend.performedArgs[0])
	}
}

func TestDoStepsTimedWait(t *testing.T) {
	controller := newTestController(t, newFakeBackend())

	result, err := controller.runDoSteps(context.Background(), doStepsInput{Steps: []doStep{
		{Action: "wait", Millis: 30},
	}})
	if err != nil {
		t.Fatalf("runDoSteps: %v", err)
	}
	if !result.OK || result.Completed != 1 || result.StoppedAt != -1 {
		t.Fatalf("result = %+v, want OK completed=1", result)
	}
}
