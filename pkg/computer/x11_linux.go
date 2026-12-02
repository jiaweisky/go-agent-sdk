//go:build linux

package computer

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/xgb"
	"github.com/BurntSushi/xgb/xproto"
	"github.com/BurntSushi/xgb/xtest"
)

const (
	lxKeyPress         = 2
	lxKeyRelease       = 3
	lxButtonPress      = 4
	lxButtonRelease    = 5
	lxMotionNotify     = 6
	lxMotionAbsolute   = 0
	lxMotionRelative   = 1
	lxButtonLeft       = 1
	lxButtonMiddle     = 2
	lxButtonRight      = 3
	lxButtonWheelUp    = 4
	lxButtonWheelDown  = 5
	lxButtonWheelLeft  = 6
	lxButtonWheelRight = 7

	lxKeysymShift     = 0xffe1
	lxKeysymControl   = 0xffe3
	lxKeysymAlt       = 0xffe9
	lxKeysymSuper     = 0xffeb
	lxKeysymReturn    = 0xff0d
	lxKeysymTab       = 0xff09
	lxKeysymBackspace = 0xff08
)

type lxAtoms struct {
	activeWindow xproto.Atom
	clientList   xproto.Atom
	wmPID        xproto.Atom
	wmName       xproto.Atom
	wmWindowType xproto.Atom
	wmState      xproto.Atom
	wmClass      xproto.Atom
	gtkAppID     xproto.Atom
	utf8String   xproto.Atom
	netWmCmS0    xproto.Atom
}

type x11Client struct {
	conn     *xgb.Conn
	setup    *xproto.SetupInfo
	root     xproto.Window
	screen   *xproto.ScreenInfo
	atoms    lxAtoms
	xtestErr error
}

// lxWindow is one top-level X11 window and its process metadata.
type lxWindow struct {
	ID       xproto.Window
	PID      int
	Title    string
	App      string
	BundleID string
	Class    string
	Bounds   Rect
}

func newX11Client() (*x11Client, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("%w: open X display: %v", ErrUnsupported, err)
	}

	client := &x11Client{
		conn:   conn,
		setup:  xproto.Setup(conn),
		screen: xproto.Setup(conn).DefaultScreen(conn),
	}

	client.root = client.screen.Root

	if err := client.internAtoms(); err != nil {
		conn.Close()

		return nil, err
	}

	if err := xtest.Init(conn); err != nil {
		client.xtestErr = fmt.Errorf("computer: XTEST extension unavailable: %w", err)
	}

	return client, nil
}

func (x *x11Client) close() {
	if x.conn != nil {
		x.conn.Close()
		x.conn = nil
	}
}

func (x *x11Client) internAtoms() error {
	names := map[string]*xproto.Atom{
		"_NET_ACTIVE_WINDOW":  &x.atoms.activeWindow,
		"_NET_CLIENT_LIST":    &x.atoms.clientList,
		"_NET_WM_PID":         &x.atoms.wmPID,
		"_NET_WM_NAME":        &x.atoms.wmName,
		"_NET_WM_WINDOW_TYPE": &x.atoms.wmWindowType,
		"_NET_WM_STATE":       &x.atoms.wmState,
		"WM_CLASS":            &x.atoms.wmClass,
		"_GTK_APPLICATION_ID": &x.atoms.gtkAppID,
		"UTF8_STRING":         &x.atoms.utf8String,
	}

	for name, atom := range names {
		reply, err := xproto.InternAtom(x.conn, false, uint16(len(name)), name).Reply()
		if err != nil {
			return fmt.Errorf("computer: intern X atom %s: %w", name, err)
		}

		*atom = reply.Atom
	}

	return nil
}

func (x *x11Client) property(window xproto.Window, atom xproto.Atom) ([]byte, xproto.Atom, byte, bool) {
	if atom == 0 {
		return nil, 0, 0, false
	}

	reply, err := xproto.GetProperty(x.conn, false, window, atom,
		xproto.GetPropertyTypeAny, 0, 0x1fffffff).Reply()
	if err != nil || reply == nil || reply.Format == 0 {
		return nil, 0, 0, false
	}

	return reply.Value, reply.Type, reply.Format, true
}

func (x *x11Client) activeWindow() xproto.Window {
	value, _, _, ok := x.property(x.root, x.atoms.activeWindow)
	if !ok || len(value) < 4 {
		reply, err := xproto.GetInputFocus(x.conn).Reply()
		if err == nil {
			return reply.Focus
		}

		return 0
	}

	return xproto.Window(xgb.Get32(value))
}

func (x *x11Client) clientWindows() []xproto.Window {
	if value, _, _, ok := x.property(x.root, x.atoms.clientList); ok {
		out := make([]xproto.Window, 0, len(value)/4)

		for offset := 0; offset+4 <= len(value); offset += 4 {
			out = append(out, xproto.Window(xgb.Get32(value[offset:])))
		}

		return out
	}

	reply, err := xproto.QueryTree(x.conn, x.root).Reply()
	if err != nil {
		return nil
	}

	out := make([]xproto.Window, 0, len(reply.Children))

	for _, child := range reply.Children {
		attrs, err := xproto.GetWindowAttributes(x.conn, child).Reply()
		if err != nil || attrs.MapState != xproto.MapStateViewable || attrs.OverrideRedirect {
			continue
		}

		out = append(out, child)
	}

	return out
}

func (x *x11Client) windowPID(window xproto.Window) int {
	value, _, _, ok := x.property(window, x.atoms.wmPID)
	if !ok || len(value) < 4 {
		return 0
	}

	return int(xgb.Get32(value))
}

func (x *x11Client) windowTitle(window xproto.Window) string {
	if value, _, _, ok := x.property(window, x.atoms.wmName); ok {
		return strings.TrimRight(string(value), "\x00")
	}

	if value, _, _, ok := x.property(window, xproto.AtomWmName); ok {
		return strings.TrimRight(string(value), "\x00")
	}

	return ""
}

func (x *x11Client) windowClass(window xproto.Window) (string, string) {
	value, _, _, ok := x.property(window, x.atoms.wmClass)
	if !ok {
		return "", ""
	}

	parts := strings.Split(string(value), "\x00")
	if len(parts) < 2 {
		return strings.TrimSpace(parts[0]), ""
	}

	return parts[0], parts[1]
}

func (x *x11Client) windowAppID(window xproto.Window) string {
	value, _, _, ok := x.property(window, x.atoms.gtkAppID)
	if !ok {
		return ""
	}

	return strings.TrimRight(string(value), "\x00")
}

func (x *x11Client) windowBounds(window xproto.Window) (Rect, bool) {
	geometry, err := xproto.GetGeometry(x.conn, xproto.Drawable(window)).Reply()
	if err != nil || geometry.Width == 0 || geometry.Height == 0 {
		return Rect{}, false
	}

	translated, err := xproto.TranslateCoordinates(x.conn, window, x.root, 0, 0).Reply()
	if err != nil {
		return Rect{}, false
	}

	return Rect{
		X: float64(translated.DstX),
		Y: float64(translated.DstY),
		W: float64(geometry.Width),
		H: float64(geometry.Height),
	}, true
}

func (x *x11Client) windowInfo(window xproto.Window) lxWindow {
	instance, class := x.windowClass(window)
	title := x.windowTitle(window)
	pid := x.windowPID(window)
	appID := x.windowAppID(window)

	app := firstNonEmpty(class, processName(pid), instance, title)

	bounds, _ := x.windowBounds(window)

	return lxWindow{
		ID:       window,
		PID:      pid,
		Title:    title,
		App:      app,
		BundleID: appID,
		Class:    class,
		Bounds:   bounds,
	}
}

func (x *x11Client) topLevel(pid int, title string, handle uintptr) xproto.Window {
	if handle != 0 {
		window := xproto.Window(handle)
		if x.windowPID(window) == pid || pid == 0 {
			return window
		}
	}

	var (
		best     xproto.Window
		bestArea float64
	)

	for _, candidate := range x.clientWindows() {
		info := x.windowInfo(candidate)

		if pid != 0 && info.PID != pid {
			continue
		}

		if title != "" && !strings.EqualFold(info.Title, title) {
			continue
		}

		area := info.Bounds.W * info.Bounds.H
		if area > bestArea {
			best = candidate
			bestArea = area
		}
	}

	return best
}

func (x *x11Client) findWindow(query string) *lxWindow {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}

	active := x.activeWindow()

	var (
		best      lxWindow
		bestScore int
	)

	for _, candidate := range x.clientWindows() {
		info := x.windowInfo(candidate)
		score := lxMatchScore(query, info)
		if score == 0 {
			continue
		}

		if score > bestScore || (score == bestScore && candidate == active) {
			best = info
			bestScore = score
		}
	}

	if bestScore == 0 {
		return nil
	}

	return &best
}

func lxMatchScore(query string, info lxWindow) int {
	app := strings.ToLower(info.App)
	bundle := strings.ToLower(info.BundleID)
	class := strings.ToLower(info.Class)
	title := strings.ToLower(info.Title)
	path := strings.ToLower(processPath(info.PID))
	base := strings.ToLower(filepath.Base(path))

	switch {
	case query == app, query == bundle, query == class, query == base:
		return 3
	case strings.HasSuffix(path, "/"+query):
		return 3
	case query == title:
		return 2
	case strings.Contains(title, query), strings.Contains(app, query),
		strings.Contains(bundle, query), strings.Contains(class, query):
		return 1
	default:
		return 0
	}
}

func processName(pid int) string {
	if pid <= 0 {
		return ""
	}

	if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil {
		first := strings.SplitN(string(data), "\x00", 2)[0]
		if first != "" {
			return filepath.Base(first)
		}
	}

	if target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil {
		if name := filepath.Base(target); name != "" {
			return name
		}
	}

	if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm"); err == nil {
		return strings.TrimSpace(string(data))
	}

	return ""
}

func processPath(pid int) string {
	if pid <= 0 {
		return ""
	}

	if target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil {
		return target
	}

	return ""
}

// activateWindow asks the window manager to focus a top-level window.
func (x *x11Client) activateWindow(window xproto.Window) error {
	if window == 0 {
		return ErrNoWindow
	}

	if err := x.sendClientMessage(window, x.atoms.activeWindow,
		[]uint32{1, xproto.TimeCurrentTime, 0, 0, 0}, x.root); err != nil {
		return err
	}

	if err := xproto.ConfigureWindowChecked(x.conn, window, xproto.ConfigWindowStackMode,
		[]uint32{xproto.StackModeAbove}).Check(); err != nil {
		return fmt.Errorf("computer: raise window %d: %w", window, err)
	}

	if err := xproto.MapWindowChecked(x.conn, window).Check(); err != nil {
		return fmt.Errorf("computer: map window %d: %w", window, err)
	}

	if err := xproto.SetInputFocusChecked(x.conn, xproto.InputFocusParent, window,
		xproto.TimeCurrentTime).Check(); err != nil {
		return fmt.Errorf("computer: focus window %d: %w", window, err)
	}

	x.Sync()

	return nil
}

func (x *x11Client) sendClientMessage(window xproto.Window, kind xproto.Atom,
	data []uint32, destination xproto.Window) error {
	event := xproto.ClientMessageEvent{
		Format: 32,
		Window: window,
		Type:   kind,
		Data:   xproto.ClientMessageDataUnionData32New(data),
	}

	if err := xproto.SendEventChecked(x.conn, false, destination,
		xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify,
		string(event.Bytes())).Check(); err != nil {
		return fmt.Errorf("computer: send window message: %w", err)
	}

	x.Sync()

	return nil
}

func (x *x11Client) isActive(window xproto.Window) bool {
	active := x.activeWindow()
	if active == 0 || active == x.root {
		return false
	}

	if active == window {
		return true
	}

	// A window manager often reports a frame around the client as active, and a
	// popup may be a child of the client. Accept either an ancestor or a
	// descendant, but not a sibling window owned by the same process.
	return x.isAncestor(active, window) || x.isAncestor(window, active)
}

func (x *x11Client) isAncestor(ancestor, window xproto.Window) bool {
	current := window

	for depth := 0; depth < 16 && current != 0; depth++ {
		if current == ancestor {
			return true
		}

		reply, err := xproto.QueryTree(x.conn, current).Reply()
		if err != nil || reply.Parent == 0 || reply.Parent == current {
			break
		}

		current = reply.Parent
	}

	return current == ancestor
}

func (x *x11Client) Sync() {
	if x.conn != nil {
		x.conn.Sync()
	}
}

// movePointer warps the pointer with XTEST so relative motion is not needed.
func (x *x11Client) movePointer(px, py int) error {
	if x.xtestErr != nil {
		return x.xtestErr
	}

	if err := xtest.FakeInputChecked(x.conn, lxMotionNotify, lxMotionAbsolute,
		xproto.TimeCurrentTime, x.root, int16(px), int16(py), 0).Check(); err != nil {
		return fmt.Errorf("computer: move pointer: %w", err)
	}

	x.Sync()

	return nil
}

func (x *x11Client) sendButton(button, press int) error {
	if x.xtestErr != nil {
		return x.xtestErr
	}

	kind := byte(lxButtonPress)
	if press == 0 {
		kind = lxButtonRelease
	}

	if err := xtest.FakeInputChecked(x.conn, kind, byte(button), xproto.TimeCurrentTime,
		x.root, 0, 0, 0).Check(); err != nil {
		return fmt.Errorf("computer: mouse button: %w", err)
	}

	return nil
}

func (x *x11Client) click(px, py int, button string) error {
	number := lxButtonLeft

	switch strings.ToLower(button) {
	case "", "left":
	case "right":
		number = lxButtonRight
	case "middle":
		number = lxButtonMiddle
	default:
		return fmt.Errorf("computer: unknown mouse button %q", button)
	}

	if err := x.movePointer(px, py); err != nil {
		return err
	}

	if err := x.sendButton(number, 1); err != nil {
		return err
	}

	if err := x.sendButton(number, 0); err != nil {
		return err
	}

	x.Sync()

	return nil
}

func (x *x11Client) scroll(px, py, vertical, horizontal int) error {
	if err := x.movePointer(px, py); err != nil {
		return err
	}

	press := func(button int, count int) error {
		for i := 0; i < count; i++ {
			if err := x.sendButton(button, 1); err != nil {
				return err
			}

			if err := x.sendButton(button, 0); err != nil {
				return err
			}
		}

		return nil
	}

	if vertical > 0 {
		if err := press(lxButtonWheelDown, vertical); err != nil {
			return err
		}
	} else if vertical < 0 {
		if err := press(lxButtonWheelUp, -vertical); err != nil {
			return err
		}
	}

	if horizontal > 0 {
		if err := press(lxButtonWheelRight, horizontal); err != nil {
			return err
		}
	} else if horizontal < 0 {
		if err := press(lxButtonWheelLeft, -horizontal); err != nil {
			return err
		}
	}

	x.Sync()

	return nil
}

func (x *x11Client) drag(ctx context.Context, event SyntheticEvent) error {
	steps := event.Steps
	if steps <= 0 {
		steps = 20
	}

	if steps > 200 {
		steps = 200
	}

	duration := time.Duration(event.Millis) * time.Millisecond
	if duration <= 0 {
		duration = 300 * time.Millisecond
	}

	if duration > 5*time.Second {
		duration = 5 * time.Second
	}

	delay := duration / time.Duration(steps)
	if delay <= 0 {
		delay = time.Millisecond
	}

	if err := x.movePointer(event.X, event.Y); err != nil {
		return err
	}

	if err := x.sendButton(lxButtonLeft, 1); err != nil {
		return err
	}

	released := false
	release := func() {
		if !released {
			_ = x.sendButton(lxButtonLeft, 0)
			x.Sync()
			released = true
		}
	}

	defer release()

	hold := 20 * time.Millisecond
	if event.Human {
		hold = time.Duration(80+lxRand(70)) * time.Millisecond
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(hold):
	}

	for i := 1; i <= steps; i++ {
		progress := float64(i) / float64(steps)
		if event.Human {
			progress = lxEaseInOut(progress)
		}

		px := int(math.Round(float64(event.X) + (float64(event.ToX)-float64(event.X))*progress))
		py := int(math.Round(float64(event.Y) + (float64(event.ToY)-float64(event.Y))*progress))

		if event.Human {
			px += lxRand(3) - 1
			py += lxRand(3) - 1
		}

		if err := x.movePointer(px, py); err != nil {
			return err
		}

		stepDelay := delay
		if event.Human {
			stepDelay += time.Duration(lxRand(8)) * time.Millisecond
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(stepDelay):
		}
	}

	release()

	return nil
}

func lxEaseInOut(value float64) float64 {
	if value < 0.5 {
		return 4 * value * value * value
	}

	factor := -2*value + 2

	return 1 - factor*factor*factor/2
}

// lxRand returns a pseudo-random int in [0,n) for input jitter.
func lxRand(n int) int {
	if n <= 0 {
		return 0
	}

	return rand.IntN(n)
}

type lxKeymap struct {
	min    xproto.Keycode
	max    xproto.Keycode
	per    int
	values []xproto.Keysym
}

func (x *x11Client) keymap() (*lxKeymap, error) {
	min := x.setup.MinKeycode
	max := x.setup.MaxKeycode

	if max < min {
		return nil, fmt.Errorf("computer: invalid keyboard range")
	}

	count := byte(max - min + 1)

	reply, err := xproto.GetKeyboardMapping(x.conn, min, count).Reply()
	if err != nil {
		return nil, err
	}

	if reply.KeysymsPerKeycode == 0 {
		return nil, fmt.Errorf("computer: empty keyboard mapping")
	}

	return &lxKeymap{
		min:    min,
		max:    max,
		per:    int(reply.KeysymsPerKeycode),
		values: reply.Keysyms,
	}, nil
}

func (k *lxKeymap) keysyms(keycode xproto.Keycode) []xproto.Keysym {
	index := int(keycode-k.min) * k.per
	if index < 0 || index+k.per > len(k.values) {
		return nil
	}

	return k.values[index : index+k.per]
}

func (k *lxKeymap) find(keysym xproto.Keysym) (xproto.Keycode, bool, bool) {
	for code := int(k.min); code <= int(k.max); code++ {
		keycode := xproto.Keycode(code)

		for column, value := range k.keysyms(keycode) {
			if value != keysym {
				continue
			}

			// Only the unshifted and shifted levels type directly. Higher
			// levels (AltGr / level 3 and 4) need a different modifier state,
			// so let the caller remap a spare keycode instead.
			if column > 1 {
				continue
			}

			return keycode, column == 1, true
		}
	}

	return 0, false, false
}

func (k *lxKeymap) spare() xproto.Keycode {
	keycode, _ := k.spareExcept(nil)

	return keycode
}

func (k *lxKeymap) spareExcept(inUse map[xproto.Keycode]bool) (xproto.Keycode, bool) {
	for code := int(k.min); code <= int(k.max); code++ {
		keycode := xproto.Keycode(code)
		if inUse[keycode] {
			continue
		}

		free := true

		for _, value := range k.keysyms(keycode) {
			if value != 0 {
				free = false

				break
			}
		}

		if free {
			return keycode, true
		}
	}

	return 0, false
}

func (x *x11Client) sendKeycode(keycode xproto.Keycode, press bool) error {
	if x.xtestErr != nil {
		return x.xtestErr
	}

	kind := byte(lxKeyPress)
	if !press {
		kind = lxKeyRelease
	}

	if err := xtest.FakeInputChecked(x.conn, kind, byte(keycode), xproto.TimeCurrentTime,
		x.root, 0, 0, 0).Check(); err != nil {
		return fmt.Errorf("computer: key event: %w", err)
	}

	return nil
}

func (x *x11Client) tapKeycode(keycode xproto.Keycode) error {
	if err := x.sendKeycode(keycode, true); err != nil {
		return err
	}

	if err := x.sendKeycode(keycode, false); err != nil {
		return err
	}

	x.Sync()

	return nil
}

func (x *x11Client) typeUnmapped(km *lxKeymap, keysym xproto.Keysym) error {
	keycode := km.spare()
	original := append([]xproto.Keysym(nil), km.keysyms(keycode)...)
	if len(original) == 0 {
		original = make([]xproto.Keysym, km.per)
	}

	replacement := make([]xproto.Keysym, km.per)
	for i := range replacement {
		replacement[i] = keysym
	}

	if err := xproto.ChangeKeyboardMappingChecked(x.conn, 1, keycode,
		byte(km.per), replacement).Check(); err != nil {
		return err
	}

	x.Sync()

	sendErr := x.sendKeycode(keycode, true)
	if sendErr == nil {
		sendErr = x.sendKeycode(keycode, false)
	}

	x.Sync()

	// The client translates a keycode to a keysym when it processes the event,
	// not when the server queues it. Keep the temporary mapping in place long
	// enough for the focused widget to consume the key before restoring it.
	time.Sleep(40 * time.Millisecond)

	if err := xproto.ChangeKeyboardMappingChecked(x.conn, 1, keycode,
		byte(km.per), original).Check(); err != nil {
		return err
	}

	x.Sync()

	return sendErr
}

type lxRemap struct {
	keycode  xproto.Keycode
	original []xproto.Keysym
}

func (x *x11Client) typeText(ctx context.Context, text string) error {
	km, err := x.keymap()
	if err != nil {
		return err
	}

	released, lock, err := x.releaseHeldModifiers(km)
	if err != nil {
		return err
	}
	defer x.restoreHeldModifiers(released)

	inUse := map[xproto.Keycode]bool{}
	pending := make([]lxRemap, 0, 16)

	restore := func() error {
		for i := len(pending) - 1; i >= 0; i-- {
			if err := xproto.ChangeKeyboardMappingChecked(x.conn, 1, pending[i].keycode,
				byte(km.per), pending[i].original).Check(); err != nil {
				return err
			}
		}

		pending = pending[:0]
		inUse = map[xproto.Keycode]bool{}
		x.Sync()

		return nil
	}

	defer func() {
		_ = restore()
	}()

	for _, value := range text {
		if err := ctx.Err(); err != nil {
			return err
		}

		keysym := lxKeysymForRune(value)
		if keysym == 0 {
			continue
		}

		if keycode, shift, ok := km.find(keysym); ok {
			if lock && lxIsLetterKeysym(keysym) {
				shift = !shift
			}

			if err := x.typeDirect(keycode, shift, km); err != nil {
				return err
			}

			continue
		}

		keycode, ok := km.spareExcept(inUse)
		if !ok {
			// Let the focused widget consume the keys already queued, then
			// restore the temporary mappings so their keycodes can be reused.
			time.Sleep(80 * time.Millisecond)

			if err := restore(); err != nil {
				return err
			}

			km, err = x.keymap()
			if err != nil {
				return err
			}

			keycode, ok = km.spareExcept(inUse)
			if !ok {
				return fmt.Errorf("computer: no spare keycode for typing")
			}
		}

		original := append([]xproto.Keysym(nil), km.keysyms(keycode)...)
		replacement := make([]xproto.Keysym, km.per)

		for i := range replacement {
			replacement[i] = keysym
		}

		if err := xproto.ChangeKeyboardMappingChecked(x.conn, 1, keycode,
			byte(km.per), replacement).Check(); err != nil {
			return err
		}

		x.Sync()

		inUse[keycode] = true
		pending = append(pending, lxRemap{keycode: keycode, original: original})

		if err := x.sendKeycode(keycode, true); err != nil {
			return err
		}

		if err := x.sendKeycode(keycode, false); err != nil {
			return err
		}

		x.Sync()
	}

	// Key events are queued before the temporary mappings are restored; give
	// the focused widget time to translate and consume them.
	time.Sleep(80 * time.Millisecond)

	return restore()
}

func (x *x11Client) typeDirect(keycode xproto.Keycode, shift bool, km *lxKeymap) error {
	shiftCode, _, hasShift := km.find(lxKeysymShift)

	if shift && hasShift {
		if err := x.sendKeycode(shiftCode, true); err != nil {
			return err
		}
	}

	if err := x.tapKeycode(keycode); err != nil {
		return err
	}

	if shift && hasShift {
		if err := x.sendKeycode(shiftCode, false); err != nil {
			return err
		}

		x.Sync()
	}

	return nil
}

func lxIsLetterKeysym(keysym xproto.Keysym) bool {
	return (keysym >= 'a' && keysym <= 'z') || (keysym >= 'A' && keysym <= 'Z')
}

// releaseHeldModifiers releases Shift/Control/Alt/Super that the user is
// holding, so synthetic text is not modified by them. It returns the keycodes
// to press again and whether Caps Lock is active.
func (x *x11Client) releaseHeldModifiers(km *lxKeymap) ([]xproto.Keycode, bool, error) {
	reply, err := xproto.QueryPointer(x.conn, x.root).Reply()
	if err != nil {
		return nil, false, err
	}

	lock := reply.Mask&xproto.KeyButMaskLock != 0

	targets := []struct {
		mask   uint16
		keysym xproto.Keysym
	}{
		{xproto.KeyButMaskShift, lxKeysymShift},
		{xproto.KeyButMaskControl, lxKeysymControl},
		{xproto.KeyButMaskMod1, lxKeysymAlt},
		{xproto.KeyButMaskMod4, lxKeysymSuper},
	}

	var released []xproto.Keycode

	for _, target := range targets {
		if reply.Mask&target.mask == 0 {
			continue
		}

		keycode, _, ok := km.find(target.keysym)
		if !ok {
			continue
		}

		if err := x.sendKeycode(keycode, false); err != nil {
			x.restoreHeldModifiers(released)

			return nil, lock, err
		}

		released = append(released, keycode)
	}

	if len(released) > 0 {
		x.Sync()
	}

	return released, lock, nil
}

func (x *x11Client) restoreHeldModifiers(released []xproto.Keycode) {
	for _, keycode := range released {
		_ = x.sendKeycode(keycode, true)
	}

	if len(released) > 0 {
		x.Sync()
	}
}

func lxKeysymForRune(value rune) xproto.Keysym {
	switch value {
	case '\n', '\r':
		return lxKeysymReturn
	case '\t':
		return lxKeysymTab
	case '\b':
		return lxKeysymBackspace
	}

	if value < 0x20 {
		return 0
	}

	if value <= 0xff {
		return xproto.Keysym(value)
	}

	return xproto.Keysym(0x01000000 | value)
}

// lxCombo is a parsed keyboard shortcut.
type lxCombo struct {
	Modifiers []xproto.Keysym
	Key       xproto.Keysym
}

func lxParseCombo(combo string) (lxCombo, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+")
	if len(parts) == 0 {
		return lxCombo{}, fmt.Errorf("computer: empty key combo")
	}

	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" {
		return lxCombo{}, fmt.Errorf("computer: empty key combo")
	}

	keysym, ok := lxKeysymForName(key)
	if !ok {
		return lxCombo{}, fmt.Errorf("computer: unknown key %q", key)
	}

	out := lxCombo{Key: keysym}

	for _, name := range parts[:len(parts)-1] {
		switch strings.TrimSpace(name) {
		case "ctrl", "control", "cmd", "command", "meta":
			out.Modifiers = append(out.Modifiers, lxKeysymControl)
		case "shift":
			out.Modifiers = append(out.Modifiers, lxKeysymShift)
		case "alt", "option", "opt":
			out.Modifiers = append(out.Modifiers, lxKeysymAlt)
		case "super", "win", "windows":
			out.Modifiers = append(out.Modifiers, lxKeysymSuper)
		default:
			return lxCombo{}, fmt.Errorf("computer: unknown modifier %q", name)
		}
	}

	return out, nil
}

func lxKeysymForName(name string) (xproto.Keysym, bool) {
	if len([]rune(name)) == 1 {
		return xproto.Keysym([]rune(name)[0]), true
	}

	switch name {
	case "return", "enter":
		return lxKeysymReturn, true
	case "tab":
		return lxKeysymTab, true
	case "space", "spacebar":
		return 0x20, true
	case "backspace":
		return lxKeysymBackspace, true
	case "delete", "del":
		return 0xffff, true
	case "escape", "esc":
		return 0xff1b, true
	case "left":
		return 0xff51, true
	case "up":
		return 0xff52, true
	case "right":
		return 0xff53, true
	case "down":
		return 0xff54, true
	case "home":
		return 0xff50, true
	case "end":
		return 0xff57, true
	case "pageup", "page_up":
		return 0xff55, true
	case "pagedown", "page_down":
		return 0xff56, true
	case "insert":
		return 0xff63, true
	case "printscreen", "print":
		return 0xff61, true
	case "pause":
		return 0xff13, true
	case "capslock":
		return 0xffe5, true
	case "minus", "-":
		return 0x2d, true
	case "equal", "=":
		return 0x3d, true
	case "comma", ",":
		return 0x2c, true
	case "period", ".":
		return 0x2e, true
	case "slash", "/":
		return 0x2f, true
	case "semicolon", ";":
		return 0x3b, true
	case "apostrophe", "'":
		return 0x27, true
	case "leftbracket", "[":
		return 0x5b, true
	case "rightbracket", "]":
		return 0x5d, true
	case "backslash", "\\":
		return 0x5c, true
	case "grave", "`":
		return 0x60, true
	}

	if strings.HasPrefix(name, "f") && len(name) > 1 {
		if number, err := strconv.Atoi(name[1:]); err == nil && number >= 1 && number <= 24 {
			return xproto.Keysym(0xffbe + number - 1), true
		}
	}

	return 0, false
}

func (x *x11Client) sendCombo(combo string) error {
	parsed, err := lxParseCombo(combo)
	if err != nil {
		return err
	}

	km, err := x.keymap()
	if err != nil {
		return err
	}

	released, _, err := x.releaseHeldModifiers(km)
	if err != nil {
		return err
	}
	defer x.restoreHeldModifiers(released)

	pressed := make([]xproto.Keycode, 0, len(parsed.Modifiers))

	for _, modifier := range parsed.Modifiers {
		keycode, _, ok := km.find(modifier)
		if !ok {
			continue
		}

		if err := x.sendKeycode(keycode, true); err != nil {
			_ = x.releaseKeys(pressed)

			return err
		}

		pressed = append(pressed, keycode)
	}

	keycode, shift, ok := km.find(parsed.Key)
	if !ok {
		// No direct level-0/1 keycode: remap a spare keycode and tap it while
		// the combo modifiers are still held, then release them.
		remapErr := x.typeUnmapped(km, parsed.Key)
		releaseErr := x.releaseKeys(pressed)

		if remapErr != nil {
			return remapErr
		}

		return releaseErr
	}

	shiftCode, _, hasShift := km.find(lxKeysymShift)
	shiftPressed := false

	if shift && hasShift {
		if err := x.sendKeycode(shiftCode, true); err != nil {
			_ = x.releaseKeys(pressed)

			return err
		}

		shiftPressed = true
	}

	var firstErr error

	if err := x.sendKeycode(keycode, true); err != nil {
		firstErr = err
	} else if err := x.sendKeycode(keycode, false); err != nil {
		firstErr = err
	}

	if shiftPressed {
		if err := x.sendKeycode(shiftCode, false); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if err := x.releaseKeys(pressed); err != nil && firstErr == nil {
		firstErr = err
	}

	return firstErr
}

func (x *x11Client) releaseKeys(keys []xproto.Keycode) error {
	var firstErr error

	for i := len(keys) - 1; i >= 0; i-- {
		if err := x.sendKeycode(keys[i], false); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	x.Sync()

	return firstErr
}

// compositing reports whether an EWMH compositing manager owns the screen.
func (x *x11Client) compositing() bool {
	if x.atoms.netWmCmS0 == 0 {
		return false
	}

	reply, err := xproto.GetSelectionOwner(x.conn, x.atoms.netWmCmS0).Reply()

	return err == nil && reply.Owner != 0
}

// capture renders a window (or a root region when the window is not readable)
// as PNG bytes.
func (x *x11Client) capture(window xproto.Window) ([]byte, Rect, error) {
	geometry, err := xproto.GetGeometry(x.conn, xproto.Drawable(window)).Reply()
	if err != nil || geometry.Width == 0 || geometry.Height == 0 {
		return nil, Rect{}, fmt.Errorf("computer: window has no size")
	}

	bounds, ok := x.windowBounds(window)
	if !ok {
		bounds = Rect{W: float64(geometry.Width), H: float64(geometry.Height)}
	}

	img, imgErr := x.readImage(xproto.Drawable(window), 0, 0, geometry.Width, geometry.Height)
	if imgErr == nil && (x.isActive(window) || x.compositing()) {
		return img, bounds, nil
	}

	fx := int(bounds.X)
	fy := int(bounds.Y)
	width := int(geometry.Width)
	height := int(geometry.Height)

	if fx < 0 {
		width += fx
		fx = 0
	}

	if fy < 0 {
		height += fy
		fy = 0
	}

	if limit := int(x.screen.WidthInPixels) - fx; width > limit {
		width = limit
	}

	if limit := int(x.screen.HeightInPixels) - fy; height > limit {
		height = limit
	}

	if width <= 0 || height <= 0 {
		if imgErr == nil {
			return img, bounds, nil
		}

		return nil, Rect{}, fmt.Errorf("computer: capture window: %w", imgErr)
	}

	fallback, fallbackErr := x.readImage(xproto.Drawable(x.root),
		uint16(fx), uint16(fy), uint16(width), uint16(height))
	if fallbackErr != nil {
		if imgErr == nil {
			return img, bounds, nil
		}

		return nil, Rect{}, fmt.Errorf(
			"computer: capture window: %v (root fallback: %w)", imgErr, fallbackErr)
	}

	return fallback, Rect{
		X: float64(fx),
		Y: float64(fy),
		W: float64(width),
		H: float64(height),
	}, nil
}

func (x *x11Client) readImage(drawable xproto.Drawable, px, py, width, height uint16) ([]byte, error) {
	reply, err := xproto.GetImage(x.conn, xproto.ImageFormatZPixmap, drawable,
		int16(px), int16(py), width, height, ^uint32(0)).Reply()
	if err != nil {
		return nil, err
	}

	if reply == nil || len(reply.Data) == 0 {
		return nil, fmt.Errorf("computer: empty image")
	}

	bpp := x.bitsPerPixel(reply.Depth)
	if bpp <= 0 {
		bpp = 32
	}

	redMask, greenMask, blueMask := x.visualMasks(reply.Depth, reply.Visual)

	stride := ((int(width)*bpp + 31) / 32) * 4
	if stride <= 0 {
		return nil, fmt.Errorf("computer: invalid image stride")
	}

	img := image.NewNRGBA(image.Rect(0, 0, int(width), int(height)))
	littleEndian := x.setup.ImageByteOrder == 0

	for row := 0; row < int(height); row++ {
		offset := row * stride
		if offset+stride > len(reply.Data) {
			break
		}

		line := reply.Data[offset : offset+stride]
		for column := 0; column < int(width); column++ {
			pixel := lxPixel(line, column*bpp/8, bpp, littleEndian)

			target := img.PixOffset(column, row)
			img.Pix[target] = lxChannel(pixel, redMask)
			img.Pix[target+1] = lxChannel(pixel, greenMask)
			img.Pix[target+2] = lxChannel(pixel, blueMask)
			img.Pix[target+3] = 255
		}
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

func (x *x11Client) bitsPerPixel(depth byte) int {
	for _, format := range x.setup.PixmapFormats {
		if format.Depth == depth {
			return int(format.BitsPerPixel)
		}
	}

	return 32
}

func (x *x11Client) visualMasks(depth byte, visual xproto.Visualid) (uint32, uint32, uint32) {
	for _, candidate := range x.screen.AllowedDepths {
		if candidate.Depth != depth {
			continue
		}

		for _, info := range candidate.Visuals {
			if info.VisualId == visual {
				return info.RedMask, info.GreenMask, info.BlueMask
			}
		}
	}

	for _, candidate := range x.screen.AllowedDepths {
		for _, info := range candidate.Visuals {
			if info.VisualId == x.screen.RootVisual {
				return info.RedMask, info.GreenMask, info.BlueMask
			}
		}
	}

	return 0x00ff0000, 0x0000ff00, 0x000000ff
}

func lxPixel(line []byte, offset, bpp int, littleEndian bool) uint32 {
	size := bpp / 8
	if size <= 0 || offset+size > len(line) {
		return 0
	}

	switch size {
	case 1:
		return uint32(line[offset])
	case 2:
		if littleEndian {
			return uint32(line[offset]) | uint32(line[offset+1])<<8
		}

		return uint32(line[offset])<<8 | uint32(line[offset+1])
	case 3:
		if littleEndian {
			return uint32(line[offset]) | uint32(line[offset+1])<<8 | uint32(line[offset+2])<<16
		}

		return uint32(line[offset])<<16 | uint32(line[offset+1])<<8 | uint32(line[offset+2])
	default:
		if littleEndian {
			return xgb.Get32(line[offset:])
		}

		return uint32(line[offset])<<24 | uint32(line[offset+1])<<16 |
			uint32(line[offset+2])<<8 | uint32(line[offset+3])
	}
}

func lxChannel(pixel, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}

	shift := bits.TrailingZeros32(mask)
	maximum := mask >> shift
	value := (pixel & mask) >> shift

	return uint8((value * 255) / maximum)
}
