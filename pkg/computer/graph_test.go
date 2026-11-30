package computer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONGraphRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")

	graph, err := OpenGraph(path)
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	if err := graph.Record(newTransition("App", "Window", "v1", "from", "press", "AXButton:Save", "to", "goal", "run", Locator{Role: "AXButton", Name: "Save"}, nil)); err != nil {
		t.Fatalf("Record: %v", err)
	}

	reopened, err := OpenGraph(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	transitions := reopened.Transitions("App")
	if len(transitions) != 1 {
		t.Fatalf("Transitions = %d, want 1", len(transitions))
	}

	if transitions[0].Label != "AXButton:Save" || !transitions[0].Verified {
		t.Fatalf("transition = %+v", transitions[0])
	}

	if all := reopened.Transitions(""); len(all) != 1 {
		t.Fatalf("all transitions = %d, want 1", len(all))
	}
}

func TestRouteChaining(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	locator := Locator{Role: "AXButton", Name: "Save"}
	graph.Record(newTransition("App", "W", "v", "s0", "press", "AXButton:Save", "s1", "goal", "run", locator, nil))
	graph.Record(newTransition("App", "W", "v", "s1", "press", "AXButton:Next", "s2", "goal", "run",
		Locator{Role: "AXButton", Name: "Next"}, nil))

	routes := graph.Routes("App")
	if len(routes) != 1 {
		t.Fatalf("routes = %d, want 1", len(routes))
	}

	if len(routes[0].Steps) != 2 || routes[0].From != "s0" || routes[0].To != "s2" {
		t.Fatalf("route = %+v", routes[0])
	}
}

func TestLocatorResolve(t *testing.T) {
	scene := &Scene{Nodes: []Node{{Role: "AXWindow", Name: "Main", Children: []Node{
		{ID: "a", Role: "AXButton", Name: "Save", Identifier: "save"},
		{ID: "b", Role: "AXButton", Name: "Cancel"},
	}}}}

	for _, tc := range []struct {
		name    string
		locator Locator
		want    string
	}{
		{"identifier", Locator{Identifier: "save"}, "a"},
		{"exact", Locator{Role: "AXButton", Name: "Cancel"}, "b"},
		{"case insensitive", Locator{Role: "AXButton", Name: "cancel"}, "b"},
		{"role fallback", Locator{Role: "AXButton"}, "a"},
	} {
		node, ok := tc.locator.Resolve(scene)
		if !ok || node.ID != tc.want {
			t.Errorf("%s: resolved %+v ok=%v, want %s", tc.name, node, ok, tc.want)
		}
	}

	if _, ok := (Locator{Identifier: "missing"}).Resolve(scene); ok {
		t.Fatal("missing identifier resolved")
	}

	if _, ok := (Locator{Role: "AXButton", Name: "Saving"}).Resolve(scene); ok {
		t.Fatal("renamed locator fell back to a different same-role node")
	}

	if _, ok := (Locator{Identifier: "missing", Role: "AXButton"}).Resolve(scene); ok {
		t.Fatal("identifier-only locator fell back to a bare role match")
	}
}

func TestControllerRecordsTransition(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	controller, err := New(Options{Backend: newFakeBackend(), Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act: %v", err)
	}

	history := controller.History("Fake")
	if len(history) != 1 {
		t.Fatalf("History = %d, want 1", len(history))
	}

	if history[0].Event != "press" || history[0].Label != "AXButton:Save" || !history[0].Verified {
		t.Fatalf("transition = %+v", history[0])
	}

	if history[0].Locator.Role != "AXButton" || history[0].Locator.Name != "Save" {
		t.Fatalf("locator = %+v", history[0].Locator)
	}
}

func TestRouteByGoalAndRun(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "save-file"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	route, err := controller.RouteByGoal("Fake", "save-file")
	if err != nil {
		t.Fatalf("RouteByGoal: %v", err)
	}

	if len(route.Steps) != 1 || route.Steps[0].Locator.Name != "Save" {
		t.Fatalf("route = %+v", route)
	}

	backend.performed = nil
	if err := controller.RunRoute(context.Background(), *route); err != nil {
		t.Fatalf("RunRoute: %v", err)
	}

	if len(backend.performed) != 1 {
		t.Fatalf("performed = %v, want one step", backend.performed)
	}
}

func TestRepairMarksStale(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "save-file"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	repaired, stale, err := controller.Repair(context.Background())
	if err != nil {
		t.Fatalf("Repair: %v", err)
	}

	if repaired != 1 || stale != 0 {
		t.Fatalf("repaired=%d stale=%d", repaired, stale)
	}

	routes := controller.Routes("Fake")
	if len(routes) != 1 {
		t.Fatalf("routes = %d, want 1 after repair", len(routes))
	}

	if routes[0].ID == "" || routes[0].Stale {
		t.Fatalf("repaired route = %+v", routes[0])
	}
}

func TestRepairRevalidatesStaleRoute(t *testing.T) {
	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	backend := newFakeBackend()
	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}

	if _, err := controller.ActWithGoal(context.Background(), "n2", "press", nil, "save-file"); err != nil {
		t.Fatalf("ActWithGoal: %v", err)
	}

	original := backend.scene
	backend.scene = &Scene{App: "Fake", Nodes: []Node{{ID: "only", Role: "AXWindow", Name: "Main"}}}
	if _, stale, err := controller.Repair(context.Background()); err != nil || stale != 1 {
		t.Fatalf("Repair without Save: stale=%d err=%v", stale, err)
	}

	backend.scene = original
	if repaired, _, err := controller.Repair(context.Background()); err != nil || repaired != 1 {
		t.Fatalf("Repair after restore: repaired=%d err=%v", repaired, err)
	}

	routes := controller.Routes("Fake")
	if len(routes) != 1 || routes[0].Stale {
		t.Fatalf("routes = %+v", routes)
	}
}

func TestControllerHistoryWithoutGraph(t *testing.T) {
	controller := newTestController(t, newFakeBackend())
	if history := controller.History("Fake"); history != nil {
		t.Fatalf("History = %v, want nil", history)
	}
}

func TestOpenGraphRedactsLegacyLabels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	transition := newTransition("App", "W", "", "s0", "setValue", "AXTextField:Name=secret",
		"s1", "", "", Locator{Role: "AXTextField", Name: "Name"}, nil)
	transition.Secret = true

	data, err := json.Marshal(graphFile{Transitions: []Transition{transition}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	graph, err := OpenGraph(path)
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}

	transitions := graph.Transitions("App")
	if len(transitions) != 1 || transitions[0].Label != "AXTextField:Name" {
		t.Fatalf("transitions = %+v", transitions)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Name=secret") {
		t.Fatalf("legacy secret survived the graph load: %s", raw)
	}
}
