//go:build linux

package computer

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	atspiBusName      = "org.a11y.Bus"
	atspiBusPath      = dbus.ObjectPath("/org/a11y/bus")
	atspiRegistryName = "org.a11y.atspi.Registry"
	atspiDesktopRoot  = dbus.ObjectPath("/org/a11y/atspi/accessible/root")

	atspiAccessible   = "org.a11y.atspi.Accessible"
	atspiComponent    = "org.a11y.atspi.Component"
	atspiEditableText = "org.a11y.atspi.EditableText"
	atspiText         = "org.a11y.atspi.Text"
	atspiValue        = "org.a11y.atspi.Value"
	dbusProperties    = "org.freedesktop.DBus.Properties"

	atspiCoordScreen = 0
	atspiTextLimit   = 2000
)

// lxObject is one AT-SPI object reference on the accessibility bus.
type lxObject struct {
	Bus  string
	Path dbus.ObjectPath
}

// atspiClient talks to the AT-SPI accessibility bus.
type atspiClient struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

func (a *atspiClient) ensure(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.conn != nil {
		return nil
	}

	address, err := a.busAddress(ctx)
	if err != nil {
		return err
	}

	conn, err := dbus.Dial(address)
	if err != nil {
		return fmt.Errorf("computer: connect accessibility bus: %w", err)
	}

	if err := conn.Auth(nil); err != nil {
		conn.Close()

		return fmt.Errorf("computer: authenticate accessibility bus: %w", err)
	}

	if err := conn.Hello(); err != nil {
		conn.Close()

		return fmt.Errorf("computer: hello accessibility bus: %w", err)
	}

	a.conn = conn

	return nil
}

func (a *atspiClient) busAddress(ctx context.Context) (string, error) {
	session, err := dbus.SessionBus()
	if err != nil {
		return "", fmt.Errorf("computer: session bus: %w", err)
	}

	var address string

	call := session.Object(atspiBusName, atspiBusPath).
		CallWithContext(ctx, atspiBusName+".GetAddress", 0)
	if err := call.Store(&address); err != nil {
		return "", fmt.Errorf("computer: accessibility bus address: %w", err)
	}

	if strings.TrimSpace(address) == "" {
		return "", fmt.Errorf("computer: accessibility bus address is empty")
	}

	return address, nil
}

func (a *atspiClient) close() {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.conn != nil {
		a.conn.Close()
		a.conn = nil
	}
}

func (a *atspiClient) call(ctx context.Context, object lxObject, iface, method string,
	args ...any) *dbus.Call {
	return a.conn.Object(object.Bus, object.Path).
		CallWithContext(ctx, iface+"."+method, 0, args...)
}

func (a *atspiClient) registry(ctx context.Context) ([]lxObject, error) {
	return a.children(ctx, lxObject{Bus: atspiRegistryName, Path: atspiDesktopRoot})
}

func (a *atspiClient) children(ctx context.Context, object lxObject) ([]lxObject, error) {
	var out []lxObject

	call := a.call(ctx, object, atspiAccessible, "GetChildren")
	if err := call.Store(&out); err != nil {
		return nil, err
	}

	return out, nil
}

func (a *atspiClient) roleName(ctx context.Context, object lxObject) string {
	var role string

	call := a.call(ctx, object, atspiAccessible, "GetRoleName")
	if err := call.Store(&role); err != nil {
		return ""
	}

	return role
}

type lxAttrs struct {
	Name        string
	Description string
}

// attrs reads Accessible.Name and Accessible.Description one at a time.
// Properties.GetAll returns a{sv}, which some older atk-bridge versions
// (notably gnome-terminal 3.36) serialize incorrectly and abort on.
func (a *atspiClient) attrs(ctx context.Context, object lxObject) lxAttrs {
	return lxAttrs{
		Name:        a.property(ctx, object, atspiAccessible, "Name"),
		Description: a.property(ctx, object, atspiAccessible, "Description"),
	}
}

func (a *atspiClient) property(ctx context.Context, object lxObject, iface, name string) string {
	var value dbus.Variant

	call := a.call(ctx, object, dbusProperties, "Get", iface, name)
	if err := call.Store(&value); err != nil {
		return ""
	}

	var text string
	if err := value.Store(&text); err != nil {
		return ""
	}

	return text
}

type lxStates []uint32

func (s lxStates) has(bit uint) bool {
	index := bit / 32
	if index >= uint(len(s)) {
		return false
	}

	return s[index]&(1<<(bit%32)) != 0
}

const (
	lxStateChecked   = 4
	lxStateEnabled   = 8
	lxStateFocused   = 12
	lxStateMultiLine = 17
	lxStateSelected  = 23
	lxStateShowing   = 25
	lxStateVisible   = 30
)

func (a *atspiClient) states(ctx context.Context, object lxObject) lxStates {
	var states []uint32

	call := a.call(ctx, object, atspiAccessible, "GetState")
	if err := call.Store(&states); err != nil {
		return nil
	}

	return states
}

type lxExtents struct {
	X      int32
	Y      int32
	Width  int32
	Height int32
}

func (a *atspiClient) extents(ctx context.Context, object lxObject) (Rect, bool) {
	var extents lxExtents

	call := a.call(ctx, object, atspiComponent, "GetExtents", uint32(atspiCoordScreen))
	if err := call.Store(&extents); err != nil {
		return Rect{}, false
	}

	return Rect{
		X: float64(extents.X),
		Y: float64(extents.Y),
		W: float64(extents.Width),
		H: float64(extents.Height),
	}, true
}

func (a *atspiClient) grabFocus(ctx context.Context, object lxObject) error {
	var ok bool

	call := a.call(ctx, object, atspiComponent, "GrabFocus")
	if err := call.Store(&ok); err != nil {
		return err
	}

	if !ok {
		return fmt.Errorf("computer: focus was rejected")
	}

	return nil
}

func (a *atspiClient) text(ctx context.Context, object lxObject, limit int) (string, error) {
	if limit <= 0 {
		limit = atspiTextLimit
	}

	var text string

	call := a.call(ctx, object, atspiText, "GetText", int32(0), int32(limit))
	if err := call.Store(&text); err != nil {
		return "", err
	}

	return text, nil
}

func (a *atspiClient) value(ctx context.Context, object lxObject) (string, bool) {
	var value float64

	call := a.call(ctx, object, dbusProperties, "Get", atspiValue, "CurrentValue")
	if err := call.Store(&value); err != nil {
		return "", false
	}

	return trimFloat(value), true
}

func (a *atspiClient) setText(ctx context.Context, object lxObject, text string) error {
	var ok bool

	call := a.call(ctx, object, atspiEditableText, "SetTextContents", text)
	if err := call.Store(&ok); err != nil {
		return err
	}

	if !ok {
		return fmt.Errorf("computer: SetTextContents was rejected")
	}

	return nil
}

func (a *atspiClient) elementAt(ctx context.Context, object lxObject, x, y int) (lxObject, error) {
	var hit lxObject

	call := a.call(ctx, object, atspiComponent, "GetAccessibleAtPoint",
		int32(x), int32(y), uint32(atspiCoordScreen))
	if err := call.Store(&hit); err != nil {
		return lxObject{}, err
	}

	if hit.Bus == "" || hit.Path == "" {
		return lxObject{}, ErrElementNotFound
	}

	return hit, nil
}

// childPID reports the process that owns an accessibility bus connection.
func (a *atspiClient) childPID(ctx context.Context, bus string) (int, error) {
	var pid uint32

	call := a.conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").
		CallWithContext(ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, bus)
	if err := call.Store(&pid); err != nil {
		return 0, err
	}

	return int(pid), nil
}

// application returns the registered application object for a process.
func (a *atspiClient) application(ctx context.Context, pid int) (lxObject, bool) {
	apps, err := a.registry(ctx)
	if err != nil {
		return lxObject{}, false
	}

	for _, app := range apps {
		appPID, err := a.childPID(ctx, app.Bus)
		if err == nil && appPID == pid {
			return app, true
		}
	}

	return lxObject{}, false
}

// applicationByTitle finds an application whose frame title matches title.
func (a *atspiClient) applicationByTitle(ctx context.Context, title string) (lxObject, bool) {
	if strings.TrimSpace(title) == "" {
		return lxObject{}, false
	}

	apps, err := a.registry(ctx)
	if err != nil {
		return lxObject{}, false
	}

	for _, app := range apps {
		frames, err := a.children(ctx, app)
		if err != nil {
			continue
		}

		for _, frame := range frames {
			if strings.EqualFold(a.attrs(ctx, frame).Name, title) {
				return app, true
			}
		}
	}

	return lxObject{}, false
}

// frame picks the AT-SPI frame that best matches a target window.
func (a *atspiClient) frame(ctx context.Context, app lxObject, title string, bounds Rect,
	haveBounds bool) (lxObject, bool) {
	frames, err := a.children(ctx, app)
	if err != nil || len(frames) == 0 {
		return lxObject{}, false
	}

	var best lxObject
	bestScore := -1.0

	for _, frame := range frames {
		score := 0.0

		attrs := a.attrs(ctx, frame)
		if title != "" && strings.EqualFold(attrs.Name, title) {
			score += 4
		}

		states := a.states(ctx, frame)
		if states.has(lxStateFocused) {
			score += 2
		}

		if haveBounds {
			if extents, ok := a.extents(ctx, frame); ok {
				score += 6 * rectangleSimilarity(extents, bounds)
			}
		}

		if score > bestScore {
			best = frame
			bestScore = score
		}
	}

	if bestScore > 0 || len(frames) == 1 {
		return best, true
	}

	return lxObject{}, false
}

func rectanglesOverlap(left, right Rect) bool {
	return rectangleSimilarity(left, right) > 0
}

// rectangleSimilarity scores how closely two rectangles match. Exact geometry
// wins over partial overlap so same-title windows can be told apart by bounds.
func rectangleSimilarity(left, right Rect) float64 {
	if left.W <= 0 || left.H <= 0 || right.W <= 0 || right.H <= 0 {
		return 0
	}

	x0 := math.Max(left.X, right.X)
	y0 := math.Max(left.Y, right.Y)
	x1 := math.Min(left.X+left.W, right.X+right.W)
	y1 := math.Min(left.Y+left.H, right.Y+right.H)

	intersection := math.Max(0, x1-x0) * math.Max(0, y1-y0)
	if intersection == 0 {
		return 0
	}

	const tolerance = 3.0
	if math.Abs(left.X-right.X) <= tolerance && math.Abs(left.Y-right.Y) <= tolerance &&
		math.Abs(left.W-right.W) <= tolerance && math.Abs(left.H-right.H) <= tolerance {
		return 1
	}

	union := left.W*left.H + right.W*right.H - intersection

	return intersection / union
}

func trimFloat(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", value), "0"), ".")
}
