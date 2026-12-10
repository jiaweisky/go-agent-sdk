package computer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	maxTransitions = 2000
	maxRoutes      = 500
	maxRouteSteps  = 100
)

// Transition records one verified action: the scene before, the action taken on
// a located element, and the scene after.
type Transition struct {
	App        string          `json:"app"`
	Window     string          `json:"window,omitempty"`
	Version    string          `json:"version,omitempty"`
	From       string          `json:"from"`
	Event      string          `json:"event"`
	Label      string          `json:"label"`
	Locator    Locator         `json:"locator"`
	Args       map[string]any  `json:"args,omitempty"`
	Synthetic  *SyntheticEvent `json:"synthetic,omitempty"`
	To         string          `json:"to"`
	Goal       string          `json:"goal,omitempty"`
	Run        string          `json:"run,omitempty"`
	Secret     bool            `json:"secret,omitempty"`
	Verified   bool            `json:"verified"`
	ObservedAt int64           `json:"observedAt"`
}

// Step is one action in a route.
type Step struct {
	Event     string          `json:"event"`
	Locator   Locator         `json:"locator"`
	Label     string          `json:"label,omitempty"`
	Args      map[string]any  `json:"args,omitempty"`
	Synthetic *SyntheticEvent `json:"synthetic,omitempty"`
	Secret    bool            `json:"secret,omitempty"`
}

// Route is a chain of verified transitions with the same goal and run.
type Route struct {
	ID           string            `json:"id"`
	App          string            `json:"app"`
	Goal         string            `json:"goal,omitempty"`
	Template     string            `json:"template,omitempty"`
	Slots        int               `json:"slots,omitempty"`
	SlotNames    []string          `json:"slotNames,omitempty"`
	Run          string            `json:"run,omitempty"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Steps        []Step            `json:"steps"`
	Successes    int               `json:"successes,omitempty"`
	Misses       int               `json:"misses,omitempty"`
	MissStep     int               `json:"missStep,omitempty"`
	Disabled     bool              `json:"disabled,omitempty"`
	AppVersions  map[string]string `json:"appVersions,omitempty"`
	LastVerified int64             `json:"lastVerified"`
	Stale        bool              `json:"stale,omitempty"`
}

// Graph stores transitions and the routes derived from them.
type Graph interface {
	Record(Transition) error
	Transitions(app string) []Transition
	Routes(app string) []Route
	UpdateRoute(Route) error
	UpdateRoutes([]Route) error
}

// JSONGraph persists transitions and routes in a JSON file.
type JSONGraph struct {
	mu          sync.Mutex
	path        string
	transitions []Transition
	routes      []Route
}

type graphFile struct {
	Transitions []Transition `json:"transitions"`
	Routes      []Route      `json:"routes"`
}

// OpenGraph loads a graph from path, returning an empty graph when the file does
// not exist yet. It also accepts the legacy transition-array format.
func OpenGraph(path string) (Graph, error) {
	graph := &JSONGraph{path: path}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return graph, nil
		}

		return nil, err
	}

	var file graphFile
	if err := json.Unmarshal(data, &file); err != nil {
		var legacy []Transition
		if legacyErr := json.Unmarshal(data, &legacy); legacyErr != nil {
			return nil, err
		}

		file.Transitions = legacy
	}

	graph.transitions = file.Transitions
	graph.routes = file.Routes
	graph.assignRouteIDsLocked()
	graph.capLocked()

	if graph.redactLegacyLabelsLocked() {
		_ = graph.saveLocked()
	}

	return graph, nil
}

// Record appends a transition, extends the matching route, and persists.
func (g *JSONGraph) Record(transition Transition) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.transitions = append(g.transitions, transition)
	if transition.Goal != "" {
		g.chainLocked(transition)
	}
	g.capLocked()

	return g.saveLocked()
}

// Transitions returns the recorded transitions for app, or all when app is
// empty.
func (g *JSONGraph) Transitions(app string) []Transition {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := make([]Transition, 0, len(g.transitions))
	for _, transition := range g.transitions {
		if app == "" || transition.App == app {
			out = append(out, transition)
		}
	}

	return out
}

// Routes returns copies of the recorded routes for app, or all when app is
// empty.
func (g *JSONGraph) Routes(app string) []Route {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := make([]Route, 0, len(g.routes))
	for _, route := range g.routes {
		if app == "" || route.App == app {
			out = append(out, cloneRoute(route))
		}
	}

	return out
}

// UpdateRoute replaces the route with the same identity, or appends it.
func (g *JSONGraph) UpdateRoute(route Route) error {
	return g.UpdateRoutes([]Route{route})
}

// UpdateRoutes applies several route updates and persists once.
func (g *JSONGraph) UpdateRoutes(routes []Route) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, route := range routes {
		replaced := false

		for i := range g.routes {
			if route.ID != "" && g.routes[i].ID == route.ID {
				g.routes[i] = cloneRoute(route)
				replaced = true

				break
			}
		}

		if replaced {
			continue
		}

		for i := range g.routes {
			if sameRoute(g.routes[i], route) {
				g.routes[i] = cloneRoute(route)
				replaced = true

				break
			}
		}

		if !replaced {
			g.routes = append(g.routes, cloneRoute(route))
		}
	}

	g.capLocked()

	return g.saveLocked()
}

func (g *JSONGraph) chainLocked(transition Transition) {
	step := Step{
		Event:     transition.Event,
		Locator:   transition.Locator,
		Label:     transition.Label,
		Args:      transition.Args,
		Synthetic: transition.Synthetic,
		Secret:    transition.Secret,
	}

	for i := range g.routes {
		route := &g.routes[i]
		if route.Stale || route.App != transition.App || route.Goal != transition.Goal ||
			route.Run != transition.Run || route.To != transition.From ||
			len(route.Steps) >= maxRouteSteps {
			continue
		}

		route.Steps = append(route.Steps, step)
		route.To = transition.To
		route.LastVerified = transition.ObservedAt
		refreshRouteTemplate(route)

		return
	}

	g.routes = append(g.routes, Route{
		ID:           fmt.Sprintf("%s|%s|%d", transition.App, transition.Goal, time.Now().UnixNano()),
		App:          transition.App,
		Goal:         transition.Goal,
		Run:          transition.Run,
		From:         transition.From,
		To:           transition.To,
		Steps:        []Step{step},
		LastVerified: transition.ObservedAt,
	})

	refreshRouteTemplate(&g.routes[len(g.routes)-1])
}

// redactLegacyLabelsLocked replaces element labels recorded before values were
// excluded, so old graphs stop carrying field contents.
func (g *JSONGraph) redactLegacyLabelsLocked() bool {
	changed := false

	for i := range g.transitions {
		transition := &g.transitions[i]
		if transition.Locator == (Locator{}) {
			continue
		}

		if label := transition.Locator.GraphLabel(); label != transition.Label {
			transition.Label = label
			changed = true
		}
	}

	for i := range g.routes {
		for j := range g.routes[i].Steps {
			step := &g.routes[i].Steps[j]
			if step.Locator == (Locator{}) {
				continue
			}

			if label := step.Locator.GraphLabel(); label != step.Label {
				step.Label = label
				changed = true
			}
		}
	}

	return changed
}

func (g *JSONGraph) assignRouteIDsLocked() {
	for i := range g.routes {
		if g.routes[i].ID == "" {
			g.routes[i].ID = fmt.Sprintf("%s|%s|legacy-%d", g.routes[i].App, g.routes[i].Goal, i)
		}
	}
}

func (g *JSONGraph) capLocked() {
	if len(g.transitions) > maxTransitions {
		g.transitions = g.transitions[len(g.transitions)-maxTransitions:]
	}

	if len(g.routes) > maxRoutes {
		g.routes = g.routes[len(g.routes)-maxRoutes:]
	}
}

func (g *JSONGraph) saveLocked() error {
	if g.path == "" {
		return nil
	}

	data, err := json.MarshalIndent(graphFile{Transitions: g.transitions, Routes: g.routes}, "", "  ")
	if err != nil {
		return err
	}

	file, err := os.CreateTemp(filepath.Dir(g.path), ".computer-graph-*.tmp")
	if err != nil {
		return err
	}

	tmp := file.Name()
	if _, err := file.Write(data); err != nil {
		file.Close()
		os.Remove(tmp)

		return err
	}

	if err := file.Close(); err != nil {
		os.Remove(tmp)

		return err
	}

	return os.Rename(tmp, g.path)
}

func sameRoute(a, b Route) bool {
	return a.App == b.App && a.Goal == b.Goal && a.Run == b.Run && a.From == b.From
}

func cloneRoute(route Route) Route {
	cloned := route
	cloned.Steps = append([]Step(nil), route.Steps...)
	cloned.SlotNames = append([]string(nil), route.SlotNames...)

	if route.AppVersions != nil {
		cloned.AppVersions = make(map[string]string, len(route.AppVersions))
		for key, value := range route.AppVersions {
			cloned.AppVersions[key] = value
		}
	}

	for i := range cloned.Steps {
		if cloned.Steps[i].Synthetic != nil {
			event := *cloned.Steps[i].Synthetic
			cloned.Steps[i].Synthetic = &event
		}
	}

	return cloned
}

func newTransition(app, window, version, from, event, label, to, goal, run string,
	locator Locator, args map[string]any) Transition {
	return Transition{
		App:        app,
		Window:     window,
		Version:    version,
		From:       from,
		Event:      event,
		Label:      label,
		Locator:    locator,
		Args:       args,
		To:         to,
		Goal:       goal,
		Run:        run,
		Verified:   true,
		ObservedAt: time.Now().Unix(),
	}
}
