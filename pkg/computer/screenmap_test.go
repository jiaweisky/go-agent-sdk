package computer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func screenTestScene(saveName string) *Scene {
	return &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Bounds: Rect{X: 0, Y: 0, W: 1200, H: 800}, Children: []Node{
			{ID: "n2", Role: "AXButton", Name: saveName, Bounds: Rect{X: 100, Y: 100, W: 80, H: 30}},
			{ID: "n3", Role: "AXButton", Name: "Cancel", Bounds: Rect{X: 200, Y: 100, W: 80, H: 30}},
			{ID: "n4", Role: "AXButton", Name: "Help", Bounds: Rect{X: 300, Y: 700, W: 80, H: 30}},
		}},
	}}
}

func TestScreenMapRecordRecognizePersist(t *testing.T) {
	dir := t.TempDir()

	m, err := OpenScreenMap(dir)
	if err != nil {
		t.Fatalf("OpenScreenMap: %v", err)
	}

	scene := screenTestScene("Save")
	m.Record(scene)
	m.Record(scene) // second visit

	screens := m.Screens("Fake")
	if len(screens) != 1 {
		t.Fatalf("screens = %d, want 1", len(screens))
	}
	if screens[0].Visits != 2 || screens[0].Status != screenStatusProvisional {
		t.Fatalf("screen = %+v, want 2 provisional visits", screens[0])
	}

	if got, ok := m.Recognize(scene); !ok || got.Signature != screens[0].Signature {
		t.Fatalf("recognize = %+v ok=%v", got, ok)
	}

	// A different screen for the same app must not match.
	if _, ok := m.Recognize(&Scene{App: "Fake", Nodes: []Node{
		{ID: "x1", Role: "AXWindow", Name: "Other"},
		{ID: "x2", Role: "AXButton", Name: "Something else"},
		{ID: "x3", Role: "AXButton", Name: "Totally different"},
	}}); ok {
		t.Fatal("unrelated scene should not match")
	}

	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := OpenScreenMap(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	if got, ok := reopened.Recognize(scene); !ok {
		t.Fatalf("recognize after reopen failed: %+v", got)
	}
}

func newReplayController(t *testing.T, backend *fakeBackend, route Route) (*Controller, Graph) {
	t.Helper()

	graph, err := OpenGraph(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatalf("OpenGraph: %v", err)
	}
	if err := graph.UpdateRoute(route); err != nil {
		t.Fatalf("UpdateRoute: %v", err)
	}

	controller, err := New(Options{Backend: backend, Graph: graph})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return controller, graph
}

func TestReplayRouteSucceeds(t *testing.T) {
	backend := newFakeBackend()
	backend.after = &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
			{ID: "n3", Role: "AXButton", Name: "Saved"},
		}},
	}}

	route := Route{
		ID: "r1", App: "Fake", Goal: "save", From: "a", To: "b", LastVerified: 1,
		Steps: []Step{{Event: "press", Locator: Locator{Role: "AXButton", Name: "Save"}, Label: "AXButton:Save"}},
	}
	controller, _ := newReplayController(t, backend, route)

	result, err := controller.ReplayRoute(context.Background(), "Fake", "save")
	if err != nil {
		t.Fatalf("ReplayRoute: %v", err)
	}
	if !result.Completed {
		t.Fatalf("replay did not complete: %+v", result)
	}

	routes := controller.Routes("Fake")
	if len(routes) != 1 || routes[0].Successes != 1 {
		t.Fatalf("routes = %+v, want successes=1", routes)
	}
}

func TestReplayRouteDivergesAndDisables(t *testing.T) {
	backend := newFakeBackend()
	route := Route{
		ID: "r1", App: "Fake", Goal: "save", From: "a", To: "b", LastVerified: 1,
		Steps: []Step{{Event: "press", Locator: Locator{Role: "AXButton", Name: "Missing"}, Label: "AXButton:Missing"}},
	}
	controller, _ := newReplayController(t, backend, route)

	first, err := controller.ReplayRoute(context.Background(), "Fake", "save")
	if err != nil {
		t.Fatalf("first replay: %v", err)
	}
	if first.Completed || first.DivergedAt != 0 {
		t.Fatalf("first replay = %+v, want divergence at 0", first)
	}

	routes := controller.Routes("Fake")
	if len(routes) != 1 || routes[0].Misses != 1 || routes[0].Disabled {
		t.Fatalf("after first miss routes = %+v", routes)
	}

	second, err := controller.ReplayRoute(context.Background(), "Fake", "save")
	if err != nil {
		t.Fatalf("second replay: %v", err)
	}
	if second.Completed {
		t.Fatalf("second replay should diverge")
	}

	routes = controller.Routes("Fake")
	if len(routes) != 1 || !routes[0].Disabled {
		t.Fatalf("route should be disabled after two misses at the same step: %+v", routes)
	}

	if _, err := controller.ReplayRoute(context.Background(), "Fake", "save"); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("disabled route replay err = %v, want ErrNoRoute", err)
	}
}

func TestScreenMapRecordEdgeMerges(t *testing.T) {
	m, err := OpenScreenMap(t.TempDir())
	if err != nil {
		t.Fatalf("OpenScreenMap: %v", err)
	}

	edge := ScreenEdge{From: "a", To: "b", Action: "press", Target: Locator{Role: "AXButton", Name: "Save"}, LastSeenSeconds: 1}
	m.RecordEdge("Fake", edge)
	m.RecordEdge("Fake", edge)

	edges := m.Edges("Fake")
	if len(edges) != 1 || edges[0].Count != 2 {
		t.Fatalf("edges = %+v, want one edge count 2", edges)
	}
}

func TestActRecordsScreenEdge(t *testing.T) {
	backend := newFakeBackend()
	backend.after = &Scene{App: "Fake", Window: "Main", Nodes: []Node{
		{ID: "n1", Role: "AXWindow", Name: "Main", Children: []Node{
			{ID: "n2", Role: "AXButton", Name: "Save"},
			{ID: "n3", Role: "AXButton", Name: "Saved"},
		}},
	}}

	controller, err := New(Options{Backend: backend, ScreenMapDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := controller.Observe(context.Background()); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if _, err := controller.Act(context.Background(), "n2", "press", nil); err != nil {
		t.Fatalf("Act: %v", err)
	}

	edges := controller.screenMap.Edges("Fake")
	if len(edges) != 1 {
		t.Fatalf("edges = %d, want 1", len(edges))
	}
	if edges[0].Action != "press" || edges[0].From == "" || edges[0].To == "" || edges[0].Target.Name != "Save" {
		t.Fatalf("edge = %+v", edges[0])
	}
}

func TestReplaySecretStepDoesNotDisable(t *testing.T) {
	backend := newFakeBackend()
	route := Route{
		ID: "r1", App: "Fake", Goal: "secret task", From: "a", To: "b", LastVerified: 1,
		Steps: []Step{{Event: "type", Secret: true, Label: "secret"}},
	}
	controller, _ := newReplayController(t, backend, route)

	result, err := controller.ReplayRoute(context.Background(), "Fake", "secret task")
	if err != nil {
		t.Fatalf("ReplayRoute: %v", err)
	}
	if result.Completed {
		t.Fatalf("secret replay should not complete: %+v", result)
	}

	routes := controller.Routes("Fake")
	if len(routes) != 1 || routes[0].Misses != 0 || routes[0].Disabled {
		t.Fatalf("secret step must not count a miss: %+v", routes)
	}
}
