//go:build linux

package computer

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/BurntSushi/xgb/xproto"
)

const (
	lxScanBudget = 800
	lxScanDepth  = 15
	lxHitLimit   = 200
)

// linuxBackend drives AT-SPI for the accessibility tree and X11/XTEST for
// window discovery, screen capture, and synthetic input.
type linuxBackend struct {
	mu      sync.Mutex
	initMu  sync.Mutex
	x       *x11Client
	atspi   *atspiClient
	refs    map[string]lxObject
	hitRefs []string
	counter int
	root    lxObject
	pid     int
	handle  uintptr
	title   string
}

// NewOSBackend returns the Linux AT-SPI and X11 backend.
func NewOSBackend() (Backend, error) {
	backend := &linuxBackend{refs: map[string]lxObject{}}

	if err := backend.ensure(context.Background()); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_ = backend.atspi.ensure(ctx)

	return backend, nil
}

// NewLinuxBackend returns a Linux backend that connects lazily. It is used by
// tests and explicit injection.
func NewLinuxBackend() Backend {
	return &linuxBackend{refs: map[string]lxObject{}}
}

// SurfaceCapabilities reports the Linux execution surface. AT-SPI provides
// semantic actions and X11 can capture windows, but input goes through XTEST
// (the focused window), so targeted (background) input is not available.
func (b *linuxBackend) SurfaceCapabilities() SurfaceCapabilities {
	return SurfaceCapabilities{SemanticActions: true}
}

// setTarget records the controller's current window without activating it.
// ElementAt later uses this to resolve the right AT-SPI frame.
func (b *linuxBackend) setTarget(window *Window) {
	if window == nil {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.pid != window.PID || b.handle != window.handle {
		b.root = lxObject{}
	}

	b.pid = window.PID
	b.handle = window.handle
	b.title = window.Title
}

// Close releases the X11 and AT-SPI connections held by the backend.
func (b *linuxBackend) Close() error {
	b.initMu.Lock()
	defer b.initMu.Unlock()

	if b.atspi != nil {
		b.atspi.close()
		b.atspi = nil
	}

	if b.x != nil {
		b.x.close()
		b.x = nil
	}

	return nil
}

func (b *linuxBackend) ensure(ctx context.Context) error {
	b.initMu.Lock()
	defer b.initMu.Unlock()

	if b.x != nil {
		return nil
	}

	x, err := newX11Client()
	if err != nil {
		return err
	}

	b.x = x
	b.atspi = &atspiClient{}

	if b.refs == nil {
		b.refs = map[string]lxObject{}
	}

	return nil
}

func (b *linuxBackend) active(ctx context.Context) (*lxWindow, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}

	window := b.x.activeWindow()
	if window == 0 {
		return nil, ErrNoFrontmost
	}

	info := b.x.windowInfo(window)
	if info.PID == 0 {
		// The active window may be a window-manager frame; pick a client that
		// is currently viewable instead.
		for _, candidate := range b.x.clientWindows() {
			candidateInfo := b.x.windowInfo(candidate)
			if candidateInfo.PID != 0 && b.x.isActive(candidate) {
				info = candidateInfo
				window = candidate

				break
			}
		}
	}

	if info.PID == 0 {
		return nil, ErrNoFrontmost
	}

	info.ID = window

	return &info, nil
}

func (b *linuxBackend) Frontmost(ctx context.Context) (*Window, error) {
	info, err := b.active(ctx)
	if err != nil {
		return nil, err
	}

	return info.window(), nil
}

func (b *linuxBackend) Find(ctx context.Context, app string) (*Window, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}

	info := b.x.findWindow(app)
	if info == nil {
		return nil, fmt.Errorf("%w: %s", ErrAppNotFound, app)
	}

	return info.window(), nil
}

func (b *linuxBackend) Activate(ctx context.Context, pid int) error {
	return b.activateWindow(ctx, &Window{PID: pid})
}

func (b *linuxBackend) activateWindow(ctx context.Context, window *Window) error {
	if err := b.ensure(ctx); err != nil {
		return err
	}

	if window == nil || window.PID <= 0 {
		return ErrNoWindow
	}

	top := b.x.topLevel(window.PID, window.Title, window.handle)
	if top == 0 {
		return fmt.Errorf("%w: pid %d", ErrNoWindow, window.PID)
	}

	if err := b.x.activateWindow(top); err != nil {
		return err
	}

	for attempt := 0; attempt < 50; attempt++ {
		if b.x.isActive(top) {
			b.mu.Lock()
			if b.pid != window.PID || b.handle != uintptr(top) {
				b.root = lxObject{}
			}

			b.pid = window.PID
			b.handle = uintptr(top)
			b.title = window.Title
			b.mu.Unlock()

			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}

	return fmt.Errorf("%w: pid %d did not come to the front", ErrAppChanged, window.PID)
}

func (b *linuxBackend) Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	pid := 0
	title := ""
	handle := uintptr(0)

	if w != nil {
		pid = w.PID
		title = w.Title
		handle = w.handle
	}

	var (
		info lxWindow
		top  xproto.Window
	)

	if pid == 0 && title == "" && handle == 0 {
		active, err := b.active(ctx)
		if err != nil {
			return nil, err
		}

		info = *active
		top = info.ID
	} else {
		top = b.x.topLevel(pid, title, handle)
		if top == 0 {
			if pid == 0 && title == "" {
				return nil, ErrNoFrontmost
			}

			return nil, ErrNoWindow
		}

		info = b.x.windowInfo(top)
		if info.PID == 0 {
			info.PID = b.x.windowPID(top)
		}
	}

	b.pid = info.PID
	b.handle = uintptr(top)
	b.title = info.Title
	b.resetLocked()

	scene := b.syntheticScene(&info)

	budget := opts.MaxNodes
	if budget <= 0 {
		budget = lxScanBudget
	}

	if frame, ok := b.frameRef(ctx, info, top); ok {
		b.root = frame

		if budget > 0 {
			budget--
		}

		root, _ := b.scan(ctx, frame, 0, &budget)
		if root.Role == "" {
			root.Role = "AXWindow"
		}

		if root.Name == "" {
			root.Name = info.Title
		}

		if root.Bounds.W <= 0 || root.Bounds.H <= 0 {
			root.Bounds = info.Bounds
		}

		scene.Nodes = []Node{root}
		scene.Window = firstNonEmpty(root.Name, info.Title)
	} else {
		b.root = lxObject{}
	}

	return scene, nil
}

func (b *linuxBackend) syntheticScene(info *lxWindow) *Scene {
	return &Scene{
		App:      info.App,
		BundleID: info.BundleID,
		Window:   info.Title,
		Nodes: []Node{{
			ID:     b.nextID(),
			Role:   "AXWindow",
			Name:   info.Title,
			Bounds: info.Bounds,
			States: []string{"enabled"},
		}},
	}
}

func (b *linuxBackend) frameRef(ctx context.Context, info lxWindow, top xproto.Window) (lxObject, bool) {
	if b.atspi == nil {
		return lxObject{}, false
	}

	if err := b.atspi.ensure(ctx); err != nil {
		return lxObject{}, false
	}

	app, ok := b.atspi.application(ctx, info.PID)
	if !ok {
		app, ok = b.atspi.applicationByTitle(ctx, info.Title)
	}

	if !ok {
		return lxObject{}, false
	}

	bounds := info.Bounds
	if bounds.W <= 0 || bounds.H <= 0 {
		if value, ok := b.x.windowBounds(top); ok {
			bounds = value
		}
	}

	frame, ok := b.atspi.frame(ctx, app, info.Title, bounds, bounds.W > 0)
	if !ok {
		return lxObject{}, false
	}

	return frame, true
}

func (b *linuxBackend) scan(ctx context.Context, object lxObject, depth int,
	budget *int) (Node, bool) {
	node, states := b.node(ctx, object, depth)

	offstage := node.Bounds.W <= 0 || node.Bounds.H <= 0 ||
		node.Bounds.X < -1e8 || node.Bounds.Y < -1e8
	hidden := depth > 0 && !states.has(lxStateShowing) && !states.has(lxStateVisible) && offstage
	if hidden {
		return Node{}, false
	}

	if depth >= lxScanDepth || *budget <= 0 {
		return node, true
	}

	children, err := b.atspi.children(ctx, object)
	if err != nil {
		return node, true
	}

	for _, child := range children {
		if *budget <= 0 {
			break
		}

		*budget = *budget - 1

		if childNode, ok := b.scan(ctx, child, depth+1, budget); ok {
			node.Children = append(node.Children, childNode)
		}
	}

	return node, true
}

func (b *linuxBackend) node(ctx context.Context, object lxObject, depth int) (Node, lxStates) {
	id := b.nextID()
	b.refs[id] = object

	node := Node{ID: id}

	attrs := b.atspi.attrs(ctx, object)
	roleName := b.atspi.roleName(ctx, object)
	states := b.atspi.states(ctx, object)

	node.Role = lxRole(roleName, states)
	node.Name = attrs.Name

	interactive := interactiveRole(node.Role)

	if node.Name == "" && (interactive || keepValue(node.Role) || depth == 0) {
		node.Name = attrs.Description
	}

	if bounds, ok := b.atspi.extents(ctx, object); ok &&
		(interactive || node.Name != "" || depth == 0) {
		node.Bounds = bounds
	}

	if keepValue(node.Role) {
		node.Value = b.nodeValue(ctx, object, node.Role, states)
	}

	if interactive {
		if states.has(lxStateEnabled) {
			node.States = append(node.States, "enabled")
		}

		if states.has(lxStateFocused) {
			node.States = append(node.States, "focused")
		}
	}

	if selectableRole(node.Role) && states.has(lxStateSelected) {
		node.States = append(node.States, "selected")
	}

	if interactive {
		node.Actions = lxActions(node.Role)
	}

	return node, states
}

// lxActions derives the available actions from the role. It deliberately does
// not call org.a11y.atspi.Action.GetActions: atk-bridge in older GNOME releases
// (notably gnome-terminal 3.36) can abort while serializing that reply.
func lxActions(role string) []string {
	switch role {
	case "AXButton", "AXCheckBox", "AXRadioButton", "AXMenuItem",
		"AXTab", "AXRow", "AXCell", "AXLink", "AXListItem":
		return []string{"AXPress"}
	case "AXMenuButton", "AXPopUpButton", "AXComboBox":
		return []string{"AXPress", "AXShowMenu"}
	default:
		return nil
	}
}

func (b *linuxBackend) nodeValue(ctx context.Context, object lxObject, role string,
	states lxStates) string {
	switch role {
	case "AXCheckBox", "AXRadioButton":
		if states.has(lxStateChecked) {
			return "1"
		}

		return "0"
	case "AXSlider", "AXScrollBar", "AXProgressIndicator":
		value, _ := b.atspi.value(ctx, object)

		return value
	case "AXTextField", "AXTextArea", "AXComboBox", "AXStaticText":
		text, err := b.atspi.text(ctx, object, atspiTextLimit)
		if err != nil {
			return ""
		}

		return truncateText(text, atspiTextLimit)
	default:
		return ""
	}
}

func (b *linuxBackend) ElementAt(ctx context.Context, pid, x, y int) (*Node, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.atspi == nil {
		return nil, ErrElementNotFound
	}

	if b.root.Bus == "" || b.pid != pid {
		if err := b.atspi.ensure(ctx); err != nil {
			return nil, ErrElementNotFound
		}

		app, ok := b.atspi.application(ctx, pid)
		if !ok {
			return nil, ErrElementNotFound
		}

		var bounds Rect
		haveBounds := false

		if b.handle != 0 {
			if value, ok := b.x.windowBounds(xproto.Window(b.handle)); ok {
				bounds = value
				haveBounds = true
			}
		}

		frame, ok := b.atspi.frame(ctx, app, b.title, bounds, haveBounds)
		if !ok {
			return nil, ErrElementNotFound
		}

		b.root = frame
		b.pid = pid
	}

	hit, err := b.atspi.elementAt(ctx, b.root, x, y)
	if err != nil || hit.Bus == "" {
		return nil, ErrElementNotFound
	}

	roleName := b.atspi.roleName(ctx, hit)
	if roleName == "" {
		return nil, ErrElementNotFound
	}

	node, _ := b.node(ctx, hit, 0)
	b.trackHit(node.ID)

	return &node, nil
}

func (b *linuxBackend) trackHit(id string) {
	b.hitRefs = append(b.hitRefs, id)

	if len(b.hitRefs) > lxHitLimit {
		oldest := b.hitRefs[0]
		b.hitRefs = b.hitRefs[1:]

		delete(b.refs, oldest)
	}
}

func (b *linuxBackend) nextID() string {
	b.counter++

	return fmt.Sprintf("n%d", b.counter)
}

func (b *linuxBackend) resetLocked() {
	b.refs = map[string]lxObject{}
	b.hitRefs = nil
}

func (b *linuxBackend) checkFrontmost(ctx context.Context) error {
	if b.pid == 0 {
		return nil
	}

	if b.x.isActive(xproto.Window(b.handle)) {
		return nil
	}

	active := b.x.activeWindow()
	info := b.x.windowInfo(active)

	return fmt.Errorf("%w: target pid %d, frontmost %q (pid %d); call computer_activate",
		ErrAppChanged, b.pid, info.App, info.PID)
}

func (b *linuxBackend) Perform(ctx context.Context, ref, action string, args map[string]any) error {
	if err := b.ensure(ctx); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.checkFrontmost(ctx); err != nil {
		return err
	}

	object, ok := b.refs[ref]
	if !ok {
		return fmt.Errorf("%w: %s", ErrElementNotFound, ref)
	}

	switch action {
	case "showMenu":
		return b.clickElement(ctx, object, ref, "right")
	case "press":
		return b.clickElement(ctx, object, ref, "left")
	case "focus":
		if err := b.atspi.grabFocus(ctx, object); err == nil {
			return nil
		}

		return b.clickElement(ctx, object, ref, "left")
	case "setValue":
		value, _ := args["value"].(string)
		if err := b.atspi.setText(ctx, object, value); err == nil {
			return nil
		}

		return b.setValueWithInput(ctx, object, ref, value)
	case "scroll":
		delta := lxDelta(args)
		if delta == 0 {
			delta = 3
		}

		bounds, ok := b.atspi.extents(ctx, object)
		if !ok || bounds.W <= 0 || bounds.H <= 0 {
			return fmt.Errorf("computer: scroll unavailable for %s", ref)
		}

		return b.x.scroll(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2), delta, 0)
	default:
		return fmt.Errorf("computer: unknown action %q", action)
	}
}

func (b *linuxBackend) clickElement(ctx context.Context, object lxObject, label, button string) error {
	bounds, ok := b.atspi.extents(ctx, object)
	if !ok || bounds.W <= 0 || bounds.H <= 0 {
		if label == "" {
			label = "element"
		}

		return fmt.Errorf("computer: no bounds for %s (%s click)", label, button)
	}

	return b.x.click(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2), button)
}

func (b *linuxBackend) setValueWithInput(ctx context.Context, object lxObject, label, value string) error {
	if err := b.atspi.grabFocus(ctx, object); err != nil {
		if err := b.clickElement(ctx, object, label, "left"); err != nil {
			return err
		}
	}

	if err := b.x.sendCombo("ctrl+a"); err != nil {
		return err
	}

	if value == "" {
		return b.x.sendCombo("delete")
	}

	return b.x.typeText(ctx, value)
}

func (b *linuxBackend) Synthesize(ctx context.Context, pid int, event SyntheticEvent) error {
	return b.synthesizeWindow(ctx, &Window{PID: pid}, event)
}

func (b *linuxBackend) synthesizeWindow(ctx context.Context, window *Window, event SyntheticEvent) error {
	if err := b.ensure(ctx); err != nil {
		return err
	}

	expected := 0
	title := ""
	handle := uintptr(0)

	if window != nil {
		expected = window.PID
		title = window.Title
		handle = window.handle
	}

	b.mu.Lock()
	if expected == 0 {
		expected = b.pid
	}

	if expected == 0 {
		b.mu.Unlock()

		return ErrNoFrontmost
	}

	if handle == 0 {
		handle = b.handle
	}
	b.mu.Unlock()

	top := b.x.topLevel(expected, title, handle)
	if top == 0 {
		return fmt.Errorf("%w: pid %d", ErrNoWindow, expected)
	}

	if !b.x.isActive(top) {
		return fmt.Errorf("%w: target pid %d; call computer_activate", ErrAppChanged, expected)
	}

	switch event.Kind {
	case "click":
		return b.x.click(event.X, event.Y, event.Button)
	case "scroll":
		return b.x.scroll(event.X, event.Y, event.Delta, event.DeltaX)
	case "drag":
		return b.x.drag(ctx, event)
	case "key":
		return b.x.sendCombo(event.Combo)
	case "paste":
		// Linux types directly rather than using the clipboard so it does not
		// depend on xclip/xsel. Embedded newlines are sent as Return, matching
		// the literal text.
		return b.x.typeText(ctx, event.Text)
	default:
		return fmt.Errorf("computer: unknown synthetic event %q", event.Kind)
	}
}

func (b *linuxBackend) Screenshot(ctx context.Context, w *Window) ([]byte, string, *Rect, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, "", nil, err
	}

	pid := 0
	title := ""
	handle := uintptr(0)

	if w != nil {
		pid = w.PID
		title = w.Title
		handle = w.handle
	}

	if pid == 0 {
		info, err := b.active(ctx)
		if err != nil {
			return nil, "", nil, err
		}

		pid = info.PID
		title = info.Title
		handle = uintptr(info.ID)
	}

	top := b.x.topLevel(pid, title, handle)
	if top == 0 {
		return nil, "", nil, fmt.Errorf("computer: no capturable window")
	}

	data, bounds, err := b.x.capture(top)
	if err != nil {
		return nil, "", nil, err
	}

	return data, "image/png", &bounds, nil
}

func (info *lxWindow) window() *Window {
	return &Window{
		PID:      info.PID,
		App:      info.App,
		BundleID: info.BundleID,
		Title:    info.Title,
		handle:   uintptr(info.ID),
	}
}

func lxDelta(args map[string]any) int {
	switch value := args["delta"].(type) {
	case int:
		return value
	case float64:
		return int(value)
	default:
		return 0
	}
}

// lxRole maps an AT-SPI role name onto the AX-style role vocabulary used by the
// rest of the package (scene heuristics, profiles, and route labels).
func lxRole(name string, states lxStates) string {
	switch name {
	case "frame", "window", "dialog", "alert", "alert dialog",
		"file chooser", "color chooser", "font chooser":
		return "AXWindow"
	case "push button":
		return "AXButton"
	case "toggle button":
		return "AXCheckBox"
	case "check box":
		return "AXCheckBox"
	case "radio button":
		return "AXRadioButton"
	case "combo box":
		return "AXComboBox"
	case "menu":
		return "AXMenu"
	case "menu bar":
		return "AXMenuBar"
	case "menu item", "check menu item", "radio menu item", "tearoff menu item":
		return "AXMenuItem"
	case "entry", "password text":
		if states.has(lxStateMultiLine) {
			return "AXTextArea"
		}

		return "AXTextField"
	case "text":
		if states.has(lxStateMultiLine) {
			return "AXTextArea"
		}

		return "AXTextField"
	case "terminal":
		return "AXGroup"
	case "label":
		return "AXStaticText"
	case "list":
		return "AXList"
	case "list item":
		return "AXRow"
	case "table":
		return "AXTable"
	case "table cell":
		return "AXCell"
	case "table row":
		return "AXRow"
	case "table column header":
		return "AXColumn"
	case "tree":
		return "AXOutline"
	case "tree item":
		return "AXRow"
	case "page tab":
		return "AXTab"
	case "page tab list":
		return "AXTabGroup"
	case "slider", "spin button":
		return "AXSlider"
	case "scroll bar":
		return "AXScrollBar"
	case "progress bar":
		return "AXProgressIndicator"
	case "link":
		return "AXLink"
	case "image", "icon", "animation":
		return "AXImage"
	case "viewport", "scroll pane":
		return "AXScrollArea"
	case "tool bar":
		return "AXToolbar"
	case "status bar":
		return "AXStatusBar"
	case "separator":
		return "AXSplitter"
	case "tool tip":
		return "AXHelpTag"
	case "heading":
		return "AXHeading"
	case "paragraph":
		return "AXStaticText"
	case "panel", "filler", "section", "application", "desktop frame",
		"document frame", "document web", "html container", "canvas",
		"list box", "math", "embedded", "autocomplete", "editbar":
		return "AXGroup"
	default:
		return "AXUnknown"
	}
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit])
}
