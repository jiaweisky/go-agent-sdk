//go:build darwin && cgo

package computer

/*
#cgo CFLAGS: -Wno-deprecated-declarations -mmacosx-version-min=14.0
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework ImageIO

#include <ApplicationServices/ApplicationServices.h>
#include <CoreGraphics/CoreGraphics.h>
#include <ImageIO/ImageIO.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <stdint.h>

static CFStringRef goax_cfstr(const char *s) {
	return CFStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8);
}

static char *goax_cstr(CFStringRef s) {
	if (!s) return NULL;

	CFIndex max = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
	char *buf = (char *)malloc((size_t)max);
	if (!buf) return NULL;

	if (!CFStringGetCString(s, buf, max, kCFStringEncodingUTF8)) {
		free(buf);

		return NULL;
	}

	return buf;
}

static uintptr_t goax_frontmost_pid(void) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!windows) return 0;

	uintptr_t pid = 0;
	CFIndex n = CFArrayGetCount(windows);

	for (CFIndex i = 0; i < n; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);

		CFNumberRef layer = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer);
		int level = 0;
		if (layer) CFNumberGetValue(layer, kCFNumberIntType, &level);
		if (level != 0) continue;

		CFNumberRef pidRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (pidRef) {
			long long value = 0;
			CFNumberGetValue(pidRef, kCFNumberLongLongType, &value);
			pid = (uintptr_t)value;
		}

		break;
	}

	CFRelease(windows);

	return pid;
}

static char *goax_app_name(uintptr_t pid) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
	if (!windows) return NULL;

	char *name = NULL;
	CFIndex n = CFArrayGetCount(windows);

	for (CFIndex i = 0; i < n && !name; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);

		CFNumberRef pidRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (!pidRef) continue;

		long long value = 0;
		CFNumberGetValue(pidRef, kCFNumberLongLongType, &value);
		if ((uintptr_t)value != pid) continue;

		CFStringRef owner = (CFStringRef)CFDictionaryGetValue(info, kCGWindowOwnerName);
		if (owner) name = goax_cstr(owner);
	}

	CFRelease(windows);

	return name;
}

static uintptr_t goax_app(uintptr_t pid) {
	return (uintptr_t)AXUIElementCreateApplication((pid_t)pid);
}

static void goax_release(uintptr_t h) {
	if (h) CFRelease((CFTypeRef)h);
}

static uintptr_t goax_retain(uintptr_t h) {
	if (h) CFRetain((CFTypeRef)h);

	return h;
}

static uintptr_t goax_copy_attr(uintptr_t h, const char *name) {
	CFStringRef attr = goax_cfstr(name);

	CFTypeRef value = NULL;
	AXError err = AXUIElementCopyAttributeValue((AXUIElementRef)h, attr, &value);
	CFRelease(attr);

	if (err != kAXErrorSuccess) return 0;

	return (uintptr_t)value;
}

static char *goax_copy_string(uintptr_t h, const char *name) {
	uintptr_t value = goax_copy_attr(h, name);
	if (!value) return NULL;

	char *out = NULL;
	if (CFGetTypeID((CFTypeRef)value) == CFStringGetTypeID()) {
		out = goax_cstr((CFStringRef)value);
	}

	CFRelease((CFTypeRef)value);

	return out;
}

static int goax_copy_bool(uintptr_t h, const char *name) {
	uintptr_t value = goax_copy_attr(h, name);
	if (!value) return -1;

	int out = -1;
	if (CFGetTypeID((CFTypeRef)value) == CFBooleanGetTypeID()) {
		out = CFBooleanGetValue((CFBooleanRef)value) ? 1 : 0;
	}

	CFRelease((CFTypeRef)value);

	return out;
}

static int goax_geometry(uintptr_t h, double *x, double *y, double *w, double *hgt) {
	int ok = 0;

	uintptr_t pos = goax_copy_attr(h, "AXPosition");
	if (pos) {
		CGPoint point;
		if (AXValueGetValue((AXValueRef)pos, kAXValueCGPointType, &point)) {
			*x = point.x;
			*y = point.y;
			ok = 1;
		}

		CFRelease((CFTypeRef)pos);
	}

	uintptr_t size = goax_copy_attr(h, "AXSize");
	if (size) {
		CGSize extent;
		if (AXValueGetValue((AXValueRef)size, kAXValueCGSizeType, &extent)) {
			*w = extent.width;
			*hgt = extent.height;
		}

		CFRelease((CFTypeRef)size);
	}

	return ok;
}

static uintptr_t goax_children(uintptr_t h) {
	return goax_copy_attr(h, "AXChildren");
}

static uintptr_t goax_windows(uintptr_t h) {
	return goax_copy_attr(h, "AXWindows");
}

static long goax_count(uintptr_t arr) {
	if (!arr || CFGetTypeID((CFTypeRef)arr) != CFArrayGetTypeID()) return 0;

	return (long)CFArrayGetCount((CFArrayRef)arr);
}

static uintptr_t goax_at(uintptr_t arr, long i) {
	return (uintptr_t)CFArrayGetValueAtIndex((CFArrayRef)arr, (CFIndex)i);
}

static char *goax_cstr_of(uintptr_t h) {
	return goax_cstr((CFStringRef)h);
}

static uintptr_t goax_actions(uintptr_t h) {
	CFArrayRef arr = NULL;
	if (AXUIElementCopyActionNames((AXUIElementRef)h, &arr) != kAXErrorSuccess) return 0;

	return (uintptr_t)arr;
}

static int goax_perform(uintptr_t h, const char *action) {
	CFStringRef name = goax_cfstr(action);

	AXError err = AXUIElementPerformAction((AXUIElementRef)h, name);
	CFRelease(name);

	return (int)err;
}

static int goax_set_bool(uintptr_t h, const char *name, int value) {
	CFStringRef attr = goax_cfstr(name);

	AXError err = AXUIElementSetAttributeValue((AXUIElementRef)h, attr,
		value ? kCFBooleanTrue : kCFBooleanFalse);
	CFRelease(attr);

	return (int)err;
}

static int goax_set_string(uintptr_t h, const char *name, const char *value) {
	CFStringRef attr = goax_cfstr(name);
	CFStringRef text = goax_cfstr(value);

	AXError err = AXUIElementSetAttributeValue((AXUIElementRef)h, attr, text);
	CFRelease(attr);
	CFRelease(text);

	return (int)err;
}

static void goax_click(double x, double y) {
	CGPoint point = CGPointMake(x, y);

	CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, point, kCGMouseButtonLeft);
	CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, point, kCGMouseButtonLeft);

	CGEventPost(kCGHIDEventTap, down);
	CGEventPost(kCGHIDEventTap, up);

	CFRelease(down);
	CFRelease(up);
}

// CGWindowListCreateImage is obsolete in the macOS 15 SDK; the cgo CFLAGS pin
// an older deployment target so it still compiles. It is the only C-only window
// capture path short of ScreenCaptureKit, which requires Objective-C.
static int goax_write_png(CGImageRef image, const char *path) {
	CFStringRef p = CFStringCreateWithCString(kCFAllocatorDefault, path, kCFStringEncodingUTF8);
	CFURLRef url = CFURLCreateWithFileSystemPath(kCFAllocatorDefault, p, kCFURLPOSIXPathStyle, false);
	CFRelease(p);
	if (!url) return -2;

	CGImageDestinationRef dest = CGImageDestinationCreateWithURL(url, CFSTR("public.png"), 1, NULL);
	CFRelease(url);
	if (!dest) return -3;

	CGImageDestinationAddImage(dest, image, NULL);
	int ok = CGImageDestinationFinalize(dest) ? 0 : -4;
	CFRelease(dest);

	return ok;
}

static CGWindowID goax_window_id(uintptr_t pid) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!windows) return 0;

	CGWindowID windowID = 0;
	CFIndex n = CFArrayGetCount(windows);

	for (CFIndex i = 0; i < n; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);

		CFNumberRef pidRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (!pidRef) continue;

		long long value = 0;
		CFNumberGetValue(pidRef, kCFNumberLongLongType, &value);
		if ((uintptr_t)value != pid) continue;

		CFNumberRef layer = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer);
		int level = 0;
		if (layer) CFNumberGetValue(layer, kCFNumberIntType, &level);
		if (level != 0) continue;

		CFNumberRef number = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowNumber);
		if (number) {
			int id = 0;
			CFNumberGetValue(number, kCFNumberIntType, &id);
			windowID = (CGWindowID)id;
		}

		break;
	}

	CFRelease(windows);

	return windowID;
}

static int goax_capture_window(uintptr_t pid, const char *path) {
	CGWindowID windowID = goax_window_id(pid);
	if (windowID == 0) return -1;

	CGImageRef image = CGWindowListCreateImage(CGRectNull, kCGWindowListOptionIncludingWindow,
		windowID, kCGWindowImageBoundsIgnoreFraming);
	if (!image) return -1;

	int ok = goax_write_png(image, path);
	CGImageRelease(image);

	return ok;
}

static int goax_screen_access(void) {
	return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static void goax_request_screen_access(void) {
	CGRequestScreenCaptureAccess();
}

static int goax_match_score(const char *owner, const char *name) {
	if (strcasecmp(owner, name) == 0) return 2;

	size_t n = strlen(name);
	for (const char *p = owner; *p; p++) {
		if (strncasecmp(p, name, n) == 0) return 1;
	}

	return 0;
}

static uintptr_t goax_find_pid(const char *name) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
	if (!windows) return 0;

	uintptr_t pid = 0;
	int best = 0;
	CFIndex n = CFArrayGetCount(windows);

	for (CFIndex i = 0; i < n && best < 2; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);

		CFStringRef owner = (CFStringRef)CFDictionaryGetValue(info, kCGWindowOwnerName);
		if (!owner) continue;

		char *text = goax_cstr(owner);
		if (!text) continue;

		int score = goax_match_score(text, name);
		free(text);

		if (score <= best) continue;

		CFNumberRef pidRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (!pidRef) continue;

		long long value = 0;
		CFNumberGetValue(pidRef, kCFNumberLongLongType, &value);
		pid = (uintptr_t)value;
		best = score;
	}

	CFRelease(windows);

	return pid;
}

static int goax_activate(uintptr_t pid) {
	AXUIElementRef app = AXUIElementCreateApplication((pid_t)pid);
	if (!app) return -1;

	CFStringRef attr = goax_cfstr("AXFrontmost");
	AXError err = AXUIElementSetAttributeValue(app, attr, kCFBooleanTrue);

	CFRelease(attr);
	CFRelease(app);

	return (int)err;
}

static int goax_focused(uintptr_t h) {
	return goax_copy_bool(h, "AXFocused");
}

static char *goax_type_cstr(CFTypeRef value) {
	if (!value || value == kCFNull) return NULL;
	if (CFGetTypeID(value) == CFStringGetTypeID()) return goax_cstr((CFStringRef)value);

	return NULL;
}

static int goax_type_bool(CFTypeRef value) {
	if (!value || value == kCFNull) return -1;
	if (CFGetTypeID(value) == CFBooleanGetTypeID()) {
		return CFBooleanGetValue((CFBooleanRef)value) ? 1 : 0;
	}

	return -1;
}

static int goax_bulk(uintptr_t h, char **role, char **title, char **desc, char **value,
	double *x, double *y, double *w, double *hgt, int *enabled, int *focused, int *selected) {
	CFStringRef items[9] = {
		CFSTR("AXRole"), CFSTR("AXTitle"), CFSTR("AXDescription"), CFSTR("AXValue"),
		CFSTR("AXPosition"), CFSTR("AXSize"), CFSTR("AXEnabled"), CFSTR("AXFocused"),
		CFSTR("AXSelected")
	};

	CFArrayRef names = CFArrayCreate(kCFAllocatorDefault, (const void **)items, 9, &kCFTypeArrayCallBacks);
	CFArrayRef arr = NULL;
	AXError err = AXUIElementCopyMultipleAttributeValues((AXUIElementRef)h, names, 0, &arr);
	CFRelease(names);

	if (err != kAXErrorSuccess || !arr) return (int)err;
	if (CFArrayGetCount(arr) < 9) {
		CFRelease(arr);

		return -2;
	}

	*role = goax_type_cstr(CFArrayGetValueAtIndex(arr, 0));
	*title = goax_type_cstr(CFArrayGetValueAtIndex(arr, 1));
	*desc = goax_type_cstr(CFArrayGetValueAtIndex(arr, 2));
	*value = goax_type_cstr(CFArrayGetValueAtIndex(arr, 3));

	*x = 0;
	*y = 0;
	*w = 0;
	*hgt = 0;

	CFTypeRef pos = CFArrayGetValueAtIndex(arr, 4);
	CFTypeRef size = CFArrayGetValueAtIndex(arr, 5);
	if (pos != kCFNull && CFGetTypeID(pos) == AXValueGetTypeID()) {
		CGPoint point;
		if (AXValueGetValue((AXValueRef)pos, kAXValueCGPointType, &point)) {
			*x = point.x;
			*y = point.y;
		}
	}

	if (size != kCFNull && CFGetTypeID(size) == AXValueGetTypeID()) {
		CGSize extent;
		if (AXValueGetValue((AXValueRef)size, kAXValueCGSizeType, &extent)) {
			*w = extent.width;
			*hgt = extent.height;
		}
	}

	*enabled = goax_type_bool(CFArrayGetValueAtIndex(arr, 6));
	*focused = goax_type_bool(CFArrayGetValueAtIndex(arr, 7));
	*selected = goax_type_bool(CFArrayGetValueAtIndex(arr, 8));

	CFRelease(arr);

	return 0;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"
)

type axBackend struct {
	mu      sync.Mutex
	app     C.uintptr_t
	refs    map[string]C.uintptr_t
	counter int
	pid     C.uintptr_t
}

// NewOSBackend returns the macOS Accessibility backend.
func NewOSBackend() (Backend, error) {
	return &axBackend{refs: map[string]C.uintptr_t{}}, nil
}

func (b *axBackend) Frontmost(ctx context.Context) (*Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pid := C.goax_frontmost_pid()
	if pid == 0 {
		return nil, ErrNoFrontmost
	}

	app := takeCString(C.goax_app_name(pid))

	return &Window{PID: int(pid), App: app}, nil
}

func (b *axBackend) Find(ctx context.Context, app string) (*Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	name := C.CString(app)
	defer C.free(unsafe.Pointer(name))

	pid := C.goax_find_pid(name)
	if pid == 0 {
		return nil, fmt.Errorf("%w: %s", ErrAppNotFound, app)
	}

	resolved := takeCString(C.goax_app_name(pid))
	if resolved == "" {
		resolved = app
	}

	return &Window{PID: int(pid), App: resolved}, nil
}

func (b *axBackend) Activate(ctx context.Context, pid int) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if code := C.goax_activate(C.uintptr_t(pid)); code != 0 {
		return fmt.Errorf("computer: activate pid %d failed (code %d)", pid, int(code))
	}

	for attempt := 0; attempt < 50; attempt++ {
		if C.goax_frontmost_pid() == C.uintptr_t(pid) {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}

	return fmt.Errorf("%w: pid %d did not come to the front", ErrAppChanged, pid)
}

func (b *axBackend) Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	pid := C.uintptr_t(0)
	if w != nil {
		pid = C.uintptr_t(w.PID)
	}

	if pid == 0 {
		pid = C.goax_frontmost_pid()
	}

	if pid == 0 {
		return nil, ErrNoFrontmost
	}

	appName := takeCString(C.goax_app_name(pid))
	bundleID := ""
	b.pid = pid
	b.resetLocked()

	app := C.goax_app(pid)
	if app == 0 {
		return nil, fmt.Errorf("computer: create accessibility app for pid %d", int(pid))
	}
	b.app = app

	wins := C.goax_windows(app)
	if wins == 0 {
		return nil, ErrNoWindow
	}
	defer C.goax_release(wins)

	count := int(C.goax_count(wins))
	if count == 0 {
		return nil, ErrNoWindow
	}

	win := C.uintptr_t(0)
	for i := 0; i < count; i++ {
		candidate := C.goax_at(wins, C.long(i))
		if C.goax_focused(candidate) == 1 {
			win = candidate
			break
		}
	}

	if win == 0 {
		win = C.goax_at(wins, 0)
	}

	budget := opts.MaxNodes
	if budget <= 0 {
		budget = scanBudget
	}

	root := b.scanLocked(win, budget)
	scene := &Scene{
		App:      appName,
		BundleID: bundleID,
		Window:   root.Name,
		Nodes:    []Node{root},
	}

	if scene.Window == "" && w != nil {
		scene.Window = w.Title
	}

	return scene, nil
}

const (
	scanBudget = 800
	scanDepth  = 15
)

type scanItem struct {
	id     string
	h      C.uintptr_t
	depth  int
	parent int
	node   Node
}

func (b *axBackend) scanLocked(root C.uintptr_t, budget int) Node {
	items := make([]scanItem, 0, budget)
	add := func(h C.uintptr_t, depth, parent int) {
		b.counter++
		id := fmt.Sprintf("n%d", b.counter)
		retained := C.goax_retain(h)
		b.refs[id] = retained
		items = append(items, scanItem{id: id, h: retained, depth: depth, parent: parent})
	}

	add(root, 0, -1)

	for i := 0; i < len(items) && len(items) < budget; i++ {
		handle := items[i].h
		depth := items[i].depth
		if depth >= scanDepth {
			continue
		}

		children := C.goax_children(handle)
		if children == 0 {
			continue
		}

		count := int(C.goax_count(children))
		for j := 0; j < count && len(items) < budget; j++ {
			add(C.goax_at(children, C.long(j)), depth+1, i)
		}

		C.goax_release(children)
	}

	for i := range items {
		items[i].node = b.nodeAttrs(items[i].id, items[i].h, items[i].depth)
	}

	children := make([][]Node, len(items))
	var out Node

	for i := len(items) - 1; i >= 0; i-- {
		node := items[i].node
		node.Children = children[i]
		children[i] = nil

		if parent := items[i].parent; parent >= 0 {
			children[parent] = append(children[parent], node)
		} else {
			out = node
		}
	}

	reverseChildren(&out)

	return out
}

func reverseChildren(node *Node) {
	for i, j := 0, len(node.Children)-1; i < j; i, j = i+1, j-1 {
		node.Children[i], node.Children[j] = node.Children[j], node.Children[i]
	}

	for i := range node.Children {
		reverseChildren(&node.Children[i])
	}
}

func (b *axBackend) nodeAttrs(id string, h C.uintptr_t, depth int) Node {
	node := Node{ID: id}
	var role, title, desc, value *C.char
	var x, y, width, height C.double
	var enabled, focused, selected C.int

	if C.goax_bulk(h, &role, &title, &desc, &value, &x, &y, &width, &height,
		&enabled, &focused, &selected) != 0 {
		return node
	}

	node.Role = takeCString(role)
	node.Name = takeCString(title)
	description := takeCString(desc)
	valueText := takeCString(value)
	interactive := interactiveRole(node.Role)

	if node.Name == "" && (interactive || keepValue(node.Role) || depth == 0) {
		node.Name = description
	}

	if interactive || node.Name != "" || depth == 0 {
		node.Bounds = Rect{X: float64(x), Y: float64(y), W: float64(width), H: float64(height)}
	}

	if keepValue(node.Role) {
		node.Value = valueText
	}

	if interactive {
		if enabled == 1 {
			node.States = append(node.States, "enabled")
		}

		if focused == 1 {
			node.States = append(node.States, "focused")
		}
	}

	if selectableRole(node.Role) && selected == 1 {
		node.States = append(node.States, "selected")
	}

	if interactive || node.Role == "AXGroup" || node.Role == "AXUnknown" || depth == 0 {
		node.Actions = b.actionsLocked(h)
	}

	return node
}

func keepValue(role string) bool {
	switch role {
	case "AXTextField", "AXTextArea", "AXComboBox", "AXStaticText",
		"AXCheckBox", "AXRadioButton", "AXSlider", "AXMenuItem":
		return true
	default:
		return false
	}
}

func selectableRole(role string) bool {
	switch role {
	case "AXRow", "AXCell", "AXTab", "AXMenuItem", "AXListItem":
		return true
	default:
		return false
	}
}

func (b *axBackend) actionsLocked(h C.uintptr_t) []string {
	arr := C.goax_actions(h)
	if arr == 0 {
		return nil
	}

	defer C.goax_release(arr)

	count := int(C.goax_count(arr))
	out := make([]string, 0, count)

	for i := 0; i < count; i++ {
		name := takeCString(C.goax_cstr_of(C.goax_at(arr, C.long(i))))
		if name != "" {
			out = append(out, name)
		}
	}

	return out
}

func (b *axBackend) Perform(ctx context.Context, ref, action string, args map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.pid != 0 && C.goax_frontmost_pid() != b.pid {
		front := takeCString(C.goax_app_name(C.goax_frontmost_pid()))
		return fmt.Errorf("%w: target pid %d, frontmost %q; call computer_activate",
			ErrAppChanged, int(b.pid), front)
	}

	h := b.refs[ref]
	if h == 0 {
		return fmt.Errorf("%w: %s", ErrElementNotFound, ref)
	}

	switch action {
	case "press":
		for _, name := range []string{"AXPress", "AXConfirm", "AXOpen"} {
			if axPerform(h, name) == 0 {
				return nil
			}
		}

		return b.clickLocked(h, ref)
	case "focus":
		if axSetBool(h, "AXFocused", true) == 0 {
			return nil
		}

		if axPerform(h, "AXRaise") == 0 {
			return nil
		}

		return fmt.Errorf("computer: focus failed for %s", ref)
	case "setValue":
		value, _ := args["value"].(string)
		axSetBool(h, "AXFocused", true)
		if axSetString(h, "AXValue", value) == 0 {
			return nil
		}

		return fmt.Errorf("computer: setValue failed for %s", ref)
	case "scroll":
		name := "AXScrollDownByPage"
		if delta(args) < 0 {
			name = "AXScrollUpByPage"
		}

		if axPerform(h, name) == 0 {
			return nil
		}

		if axPerform(h, "AXScrollToVisible") == 0 {
			return nil
		}

		return fmt.Errorf("computer: scroll unavailable for %s", ref)
	default:
		if axPerform(h, action) == 0 {
			return nil
		}

		return fmt.Errorf("computer: action %q failed for %s", action, ref)
	}
}

func (b *axBackend) clickLocked(h C.uintptr_t, ref string) error {
	var x, y, width, height C.double
	if C.goax_geometry(h, &x, &y, &width, &height) == 0 || width == 0 || height == 0 {
		return fmt.Errorf("computer: no bounds for press on %s", ref)
	}

	if b.pid != 0 && C.goax_frontmost_pid() != b.pid {
		return fmt.Errorf("%w: focus moved before click on %s", ErrAppChanged, ref)
	}

	C.goax_click(x+width/2, y+height/2)

	return nil
}

func (b *axBackend) Screenshot(ctx context.Context, w *Window) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	if C.goax_screen_access() == 0 {
		C.goax_request_screen_access()
		return nil, "", errors.New(
			"computer: screen recording permission is not granted; enable it in System Settings and retry")
	}

	file, err := os.CreateTemp("", "computer-shot-*.png")
	if err != nil {
		return nil, "", err
	}

	path := file.Name()
	file.Close()
	defer os.Remove(path)

	pid := C.uintptr_t(0)
	if w != nil {
		pid = C.uintptr_t(w.PID)
	}

	if pid == 0 {
		pid = C.goax_frontmost_pid()
	}

	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	if code := C.goax_capture_window(pid, cpath); code != 0 {
		return nil, "", fmt.Errorf("computer: no capturable window for pid %d (code %d)", int(pid), int(code))
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}

	return data, "image/png", nil
}

func (b *axBackend) resetLocked() {
	for _, h := range b.refs {
		C.goax_release(h)
	}

	b.refs = map[string]C.uintptr_t{}
	if b.app != 0 {
		C.goax_release(b.app)
		b.app = 0
	}
}

func axPerform(h C.uintptr_t, action string) int {
	name := C.CString(action)
	defer C.free(unsafe.Pointer(name))

	return int(C.goax_perform(h, name))
}

func axSetBool(h C.uintptr_t, name string, value bool) int {
	attr := C.CString(name)
	defer C.free(unsafe.Pointer(attr))

	flag := C.int(0)
	if value {
		flag = 1
	}

	return int(C.goax_set_bool(h, attr, flag))
}

func axSetString(h C.uintptr_t, name, value string) int {
	attr := C.CString(name)
	defer C.free(unsafe.Pointer(attr))

	text := C.CString(value)
	defer C.free(unsafe.Pointer(text))

	return int(C.goax_set_string(h, attr, text))
}

func takeCString(p *C.char) string {
	if p == nil {
		return ""
	}

	s := C.GoString(p)
	C.free(unsafe.Pointer(p))

	return s
}

func delta(args map[string]any) int {
	switch value := args["delta"].(type) {
	case int:
		return value
	case float64:
		return int(value)
	default:
		return 0
	}
}
