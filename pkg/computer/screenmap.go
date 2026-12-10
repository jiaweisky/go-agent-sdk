package computer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	screenStatusProvisional = "provisional"
	screenStatusConfirmed   = "confirmed"

	maxAnchorsPerScreen = 12
	screenMapTTL        = 720 * time.Hour
	recognizeThreshold  = 0.6
	recognizeMinAnchors = 2
)

// Anchor is one stable element on a screen, used for model-free recognition.
// Name is normalized (lowercased, digits/currency dropped); Bucket is a coarse
// 3x3 layout cell.
type Anchor struct {
	Identifier string `json:"identifier,omitempty"`
	Role       string `json:"role,omitempty"`
	Name       string `json:"name,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
}

func (a Anchor) key() string {
	if a.Identifier != "" {
		return "i:" + a.Identifier
	}

	return "r:" + a.Role + "|" + a.Name
}

// Screen is one recognized window state for an app.
type Screen struct {
	ID                string   `json:"id"`
	Label             string   `json:"label,omitempty"`
	App               string   `json:"app"`
	Signature         string   `json:"signature"`
	Anchors           []Anchor `json:"anchors"`
	Visits            int      `json:"visits"`
	Status            string   `json:"status"`
	ObservedAtSeconds int64    `json:"observedAtSeconds"`
	AppVersion        string   `json:"appVersion,omitempty"`
}

// ScreenEdge is a learned transition between two screens.
type ScreenEdge struct {
	From            string  `json:"from"`
	To              string  `json:"to"`
	Action          string  `json:"action"`
	Target          Locator `json:"target"`
	Count           int     `json:"count"`
	Misses          int     `json:"misses"`
	LastSeenSeconds int64   `json:"lastSeenSeconds"`
	AppVersion      string  `json:"appVersion,omitempty"`
}

type screenFile struct {
	Screens []Screen     `json:"screens"`
	Edges   []ScreenEdge `json:"edges,omitempty"`
}

// ScreenMap is the persistent, per-app screen map. It is learned from every
// observation (provisional) and promoted to confirmed on a successful replay.
type ScreenMap struct {
	mu    sync.Mutex
	dir   string
	byApp map[string][]Screen
	edges map[string][]ScreenEdge
}

// OpenScreenMap loads (or initializes) a screen map under dir.
func OpenScreenMap(dir string) (*ScreenMap, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	m := &ScreenMap{dir: dir, byApp: map[string][]Screen{}, edges: map[string][]ScreenEdge{}}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}

		var file screenFile
		if err := json.Unmarshal(data, &file); err != nil {
			// A corrupt file is ignored, not overwritten.
			continue
		}

		for _, screen := range file.Screens {
			if screen.App == "" {
				continue
			}

			m.byApp[screen.App] = append(m.byApp[screen.App], screen)
		}

		app := ""
		if len(file.Screens) > 0 {
			app = file.Screens[0].App
		}

		for _, edge := range file.Edges {
			if edge.From == "" && edge.To == "" {
				continue
			}

			m.edges[app] = append(m.edges[app], edge)
		}
	}

	return m, nil
}

// Close persists every app's screens.
func (m *ScreenMap) Close() error {
	if m == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var firstErr error
	for app := range m.byApp {
		if err := m.persistLocked(app); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// Persist edges whose app has no recorded screens (for example a partially
	// loaded file), so they are not dropped on close.
	for app := range m.edges {
		if _, ok := m.byApp[app]; ok {
			continue
		}

		if err := m.persistLocked(app); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

// Record learns a provisional screen from an observation. An existing screen
// with the same signature only increments its visit count.
func (m *ScreenMap) Record(scene *Scene) {
	if m == nil || scene == nil {
		return
	}

	anchors := sceneAnchors(scene)
	if len(anchors) == 0 {
		return
	}

	signature := screenSignature(scene.App, anchors)
	now := time.Now().Unix()

	m.mu.Lock()
	defer m.mu.Unlock()

	screens := m.byApp[scene.App]
	for i := range screens {
		if screens[i].Signature == signature {
			screens[i].Visits++
			screens[i].ObservedAtSeconds = now

			return
		}
	}

	m.byApp[scene.App] = append(screens, Screen{
		ID:                screenID(signature),
		App:               scene.App,
		Signature:         signature,
		Anchors:           anchors,
		Visits:            1,
		Status:            screenStatusProvisional,
		ObservedAtSeconds: now,
	})

	_ = m.persistLocked(scene.App)
}

// Screens returns copies of the known screens for app (or all when empty),
// most-visited first.
func (m *ScreenMap) Screens(app string) []Screen {
	if m == nil {
		return nil
	}

	m.mu.Lock()
	out := make([]Screen, 0)
	for name, screens := range m.byApp {
		if app != "" && !strings.EqualFold(name, app) {
			continue
		}

		out = append(out, screens...)
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Visits != out[j].Visits {
			return out[i].Visits > out[j].Visits
		}

		return out[i].ID < out[j].ID
	})

	return out
}

// Recognize returns the best-matching known screen for the current scene.
func (m *ScreenMap) Recognize(scene *Scene) (Screen, bool) {
	if m == nil || scene == nil {
		return Screen{}, false
	}

	current := map[string]bool{}
	for _, anchor := range sceneAnchors(scene) {
		current[anchor.key()] = true
	}
	if len(current) == 0 {
		return Screen{}, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	screens := m.byApp[scene.App]
	counts := anchorCounts(screens)

	var (
		best      Screen
		bestScore float64
	)

	for _, screen := range screens {
		if strings.EqualFold(screen.Status, "") {
			screen.Status = screenStatusProvisional
		}
		if screenExpired(screen) {
			continue
		}

		matched := 0
		var weightMatched, weightAll float64

		for _, anchor := range screen.Anchors {
			weight := 1.0 / float64(maxInt(counts[anchor.key()], 1))
			weightAll += weight

			if current[anchor.key()] {
				matched++
				weightMatched += weight
			}
		}

		if weightAll == 0 {
			continue
		}

		// Never recognize a screen from a single anchor: require at least two
		// stable anchors to match.
		if len(screen.Anchors) < recognizeMinAnchors || matched < recognizeMinAnchors {
			continue
		}

		if score := weightMatched / weightAll; score > bestScore {
			best = screen
			bestScore = score
		}
	}

	if bestScore < recognizeThreshold {
		return Screen{}, false
	}

	return best, true
}

// RecordEdge learns a transition from screen From to screen To for app. Repeated
// identical transitions increment Count instead of appending.
func (m *ScreenMap) RecordEdge(app string, edge ScreenEdge) {
	if m == nil || app == "" || edge.From == "" || edge.To == "" || edge.From == edge.To {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	edges := m.edges[app]
	for i := range edges {
		if edges[i].From == edge.From && edges[i].To == edge.To &&
			edges[i].Action == edge.Action && edges[i].Target == edge.Target {
			edges[i].Count++
			edges[i].LastSeenSeconds = edge.LastSeenSeconds
			m.edges[app] = edges

			return
		}
	}

	edge.Count = 1
	m.edges[app] = append(edges, edge)
	_ = m.persistLocked(app)
}

// Edges returns the learned transitions for app (or all when app is empty).
func (m *ScreenMap) Edges(app string) []ScreenEdge {
	if m == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var out []ScreenEdge
	for name, edges := range m.edges {
		if app != "" && !strings.EqualFold(name, app) {
			continue
		}

		out = append(out, edges...)
	}

	return out
}

// Confirm promotes the screen with signature to confirmed and persists.
func (m *ScreenMap) Confirm(signature string) {
	if m == nil || signature == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for app := range m.byApp {
		screens := m.byApp[app]
		for i := range screens {
			if screens[i].Signature != signature {
				continue
			}

			screens[i].Status = screenStatusConfirmed
			screens[i].ObservedAtSeconds = time.Now().Unix()
			m.byApp[app] = screens
			_ = m.persistLocked(app)

			return
		}
	}
}

func anchorCounts(screens []Screen) map[string]int {
	counts := map[string]int{}
	for _, screen := range screens {
		seen := map[string]bool{}
		for _, anchor := range screen.Anchors {
			key := anchor.key()
			if seen[key] {
				continue
			}

			seen[key] = true
			counts[key]++
		}
	}

	return counts
}

func screenExpired(screen Screen) bool {
	if screen.ObservedAtSeconds <= 0 {
		return false
	}

	return time.Since(time.Unix(screen.ObservedAtSeconds, 0)) > screenMapTTL
}

func (m *ScreenMap) persistLocked(app string) error {
	if m.dir == "" {
		return nil
	}

	data, err := json.MarshalIndent(screenFile{Screens: m.byApp[app], Edges: m.edges[app]}, "", "  ")
	if err != nil {
		return err
	}

	file, err := os.CreateTemp(m.dir, ".screen-*.tmp")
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

	return os.Rename(tmp, filepath.Join(m.dir, screenFilename(app)))
}

func screenFilename(app string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, app)

	sum := sha256.Sum256([]byte(app))

	return safe + "-" + hex.EncodeToString(sum[:4]) + ".json"
}

// sceneAnchors derives stable, value-free anchors from a scene: identifiers
// first, else role + normalized name, with a coarse layout bucket. Values, typed
// text, and the window root (title) are excluded.
func sceneAnchors(scene *Scene) []Anchor {
	if scene == nil || len(scene.Nodes) == 0 {
		return nil
	}

	window := scene.Nodes[0].Bounds
	seen := map[string]bool{}
	anchors := make([]Anchor, 0, maxAnchorsPerScreen)

	scene.Walk(func(n *Node) {
		if len(anchors) >= maxAnchorsPerScreen {
			return
		}
		if n.Role == "AXWindow" {
			return
		}

		identifier := strings.TrimSpace(n.Identifier)
		name := normalizeAnchorName(n.Name)
		if identifier == "" && (name == "" || n.Role == "") {
			return
		}

		anchor := Anchor{Identifier: identifier, Role: n.Role, Name: name, Bucket: layoutBucket(n.Bounds, window)}
		key := anchor.key()
		if seen[key] {
			return
		}

		seen[key] = true
		anchors = append(anchors, anchor)
	})

	sort.Slice(anchors, func(i, j int) bool { return anchors[i].key() < anchors[j].key() })

	return anchors
}

func screenSignature(app string, anchors []Anchor) string {
	h := sha256.New()
	h.Write([]byte(app))

	for _, anchor := range anchors {
		h.Write([]byte("\n" + anchor.Bucket + "|" + anchor.key()))
	}

	return hex.EncodeToString(h.Sum(nil))
}

func screenID(signature string) string {
	if len(signature) > 16 {
		return "scr_" + signature[:16]
	}

	return "scr_" + signature
}

func layoutBucket(bounds, window Rect) string {
	if bounds.W <= 0 || bounds.H <= 0 || window.W <= 0 || window.H <= 0 {
		return ""
	}

	cx := bounds.X + bounds.W/2
	cy := bounds.Y + bounds.H/2

	col := 1
	switch {
	case cx < window.X+window.W/3:
		col = 0
	case cx > window.X+2*window.W/3:
		col = 2
	}

	row := 1
	switch {
	case cy < window.Y+window.H/3:
		row = 0
	case cy > window.Y+2*window.H/3:
		row = 2
	}

	return string(rune('a' + row*3 + col))
}

func normalizeAnchorName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))

	var b strings.Builder

	space := false
	for _, r := range name {
		switch {
		case unicode.IsDigit(r):
			continue
		case unicode.IsSpace(r):
			space = true
		case strings.ContainsRune("¥$€£,.:;!?()[]{}<>/\\|", r):
			continue
		default:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
	}

	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}

	return b
}
