package computer

import (
	"context"
	"testing"
)

func TestRouteSlotTemplate(t *testing.T) {
	steps := []Step{{Event: "setValue", Args: map[string]any{"value": "Mika"}}}
	template, names, slots := routeSlotTemplate("fill Name with Mika", steps)

	if template != "fill Name with {0}" || slots != 1 || len(names) != 1 || names[0] != "Mika" {
		t.Fatalf("template=%q names=%v slots=%d", template, names, slots)
	}
}

func TestMatchRouteTemplate(t *testing.T) {
	values, ok := matchRouteTemplate("fill Name with {0}", 1, "fill Name with Alice")
	if !ok || len(values) != 1 || values[0] != "Alice" {
		t.Fatalf("values=%v ok=%v", values, ok)
	}

	if _, ok := matchRouteTemplate("fill Name with {0}", 1, "something else"); ok {
		t.Fatal("unrelated goal should not match")
	}

	if _, ok := matchRouteTemplate("open settings", 0, "Open Settings"); !ok {
		t.Fatal("slotless template should match case-insensitively")
	}
}

func TestSubstituteSlots(t *testing.T) {
	args := map[string]any{"value": "Mika", "keep": 3}
	out := substituteSlots(args, []string{"Mika"}, []string{"Alice"})

	if out["value"] != "Alice" || out["keep"] != 3 {
		t.Fatalf("substituted args = %v", out)
	}
}

func TestReplayRouteUsesSlotValues(t *testing.T) {
	backend := newFakeBackend()
	backend.scene = &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Bounds: Rect{X: 0, Y: 0, W: 1000, H: 800}, Children: []Node{
			{ID: "n2", Role: "AXTextField", Name: "Name", Bounds: Rect{X: 10, Y: 10, W: 200, H: 30}},
		}},
	}}

	route := Route{
		ID: "r1", App: "Fake", Goal: "fill Name with Mika", From: "a", To: "b", LastVerified: 1,
		Steps: []Step{{
			Event: "setValue", Locator: Locator{Role: "AXTextField", Name: "Name"},
			Args: map[string]any{"value": "Mika"}, Label: "AXTextField:Name",
		}},
	}
	controller, _ := newReplayController(t, backend, route)

	result, err := controller.ReplayRoute(context.Background(), "Fake", "fill Name with Alice")
	if err != nil {
		t.Fatalf("ReplayRoute: %v", err)
	}
	if !result.Completed {
		t.Fatalf("replay did not complete: %+v", result)
	}
	if result.Slots["Mika"] != "Alice" {
		t.Fatalf("slots = %v, want Mika->Alice", result.Slots)
	}

	if len(backend.performedArgs) != 1 || backend.performedArgs[0]["value"] != "Alice" {
		t.Fatalf("performed args = %v, want value Alice", backend.performedArgs)
	}
}

func TestMultiSlotMapping(t *testing.T) {
	steps := []Step{
		{Event: "setValue", Args: map[string]any{"value": "Alice"}},
		{Event: "setValue", Args: map[string]any{"value": "alice@x"}},
	}

	template, names, slots := routeSlotTemplate("fill name Alice email alice@x", steps)
	if slots != 2 {
		t.Fatalf("slots = %d, template = %q", slots, template)
	}

	values, ok := matchRouteTemplate(template, slots, "fill name Bob email bob@y")
	if !ok {
		t.Fatalf("no match for template %q", template)
	}

	mapping := map[string]string{}
	for i, name := range names {
		mapping[name] = values[i]
	}
	if mapping["Alice"] != "Bob" || mapping["alice@x"] != "bob@y" {
		t.Fatalf("mapping = %v (template %q, values %v)", mapping, template, values)
	}
}

func TestRouteSlotTemplateRepeatedAndOverlap(t *testing.T) {
	// A value that appears more than once is not a slot (no duplicate placeholders).
	repeated := []Step{{Event: "setValue", Args: map[string]any{"value": "Save"}}}
	template, names, slots := routeSlotTemplate("click Save then Save", repeated)
	if slots != 0 || template != "click Save then Save" || names != nil {
		t.Fatalf("repeated value: template=%q names=%v slots=%d", template, names, slots)
	}

	// Overlapping values: the longer span wins, the shorter is skipped.
	overlap := []Step{
		{Event: "setValue", Args: map[string]any{"value": "Alice Smith"}},
		{Event: "setValue", Args: map[string]any{"value": "Smith"}},
	}
	template, names, slots = routeSlotTemplate("open Alice Smith profile", overlap)
	if slots != 1 || len(names) != 1 || names[0] != "Alice Smith" {
		t.Fatalf("overlap: template=%q names=%v slots=%d", template, names, slots)
	}

	values, ok := matchRouteTemplate(template, slots, "open Bob Jones profile")
	if !ok || len(values) != 1 || values[0] != "Bob Jones" {
		t.Fatalf("overlap match: values=%v ok=%v", values, ok)
	}
}
