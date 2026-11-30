//go:build darwin && cgo

package computer

/*
#cgo CFLAGS: -Wno-deprecated-declarations -mmacosx-version-min=14.0
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework ImageIO

#include <ApplicationServices/ApplicationServices.h>
#include <CoreGraphics/CoreGraphics.h>
#include <ImageIO/ImageIO.h>
#include <stdlib.h>
#include <math.h>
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

static void goax_scroll_at(double x, double y, int vertical, int horizontal) {
	CGWarpMouseCursorPosition(CGPointMake(x, y));

	CGEventRef event;
	if (horizontal != 0) {
		event = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 2, vertical, horizontal);
	} else {
		event = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 1, vertical);
	}

	CGEventPost(kCGHIDEventTap, event);
	CFRelease(event);
}

static void goax_key(uint16_t code, uint64_t flags) {
	CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)code, true);
	CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)code, false);
	CGEventSetFlags(down, (CGEventFlags)flags);
	CGEventSetFlags(up, (CGEventFlags)flags);
	CGEventPost(kCGHIDEventTap, down);
	CGEventPost(kCGHIDEventTap, up);
	CFRelease(down);
	CFRelease(up);
}

static void goax_mouse_event(int kind, double x, double y) {
	CGEventType type;
	switch (kind) {
	case 0: type = kCGEventLeftMouseDown; break;
	case 1: type = kCGEventLeftMouseDragged; break;
	default: type = kCGEventLeftMouseUp; break;
	}

	CGEventRef event = CGEventCreateMouseEvent(NULL, type, CGPointMake(x, y), kCGMouseButtonLeft);
	CGEventSetIntegerValueField(event, kCGMouseEventClickState, 1);
	CGEventPost(kCGHIDEventTap, event);
	CFRelease(event);
}

static void goax_click(double x, double y, int button) {
	CGPoint point = CGPointMake(x, y);

	CGEventType downType = kCGEventLeftMouseDown;
	CGEventType upType = kCGEventLeftMouseUp;
	CGMouseButton mouseButton = kCGMouseButtonLeft;

	if (button == 1) {
		downType = kCGEventRightMouseDown;
		upType = kCGEventRightMouseUp;
		mouseButton = kCGMouseButtonRight;
	} else if (button == 2) {
		downType = kCGEventOtherMouseDown;
		upType = kCGEventOtherMouseUp;
		mouseButton = kCGMouseButtonCenter;
	}

	CGEventRef down = CGEventCreateMouseEvent(NULL, downType, point, mouseButton);
	CGEventRef up = CGEventCreateMouseEvent(NULL, upType, point, mouseButton);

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

static CGWindowID goax_window_id_for(uintptr_t pid, double x, double y, double w, double h) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!windows) return 0;

	CGWindowID fallback = 0;
	CGWindowID match = 0;
	CFIndex n = CFArrayGetCount(windows);

	for (CFIndex i = 0; i < n && match == 0; i++) {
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
		if (!number) continue;

		int id = 0;
		CFNumberGetValue(number, kCFNumberIntType, &id);
		if (fallback == 0) fallback = (CGWindowID)id;
		if (x == 0 && y == 0 && w == 0 && h == 0) { match = (CGWindowID)id; break; }

		CFDictionaryRef bounds = (CFDictionaryRef)CFDictionaryGetValue(info, kCGWindowBounds);
		CGRect rect;
		if (!bounds || !CGRectMakeWithDictionaryRepresentation(bounds, &rect)) continue;

		if (fabs(rect.origin.x - x) <= 2 && fabs(rect.origin.y - y) <= 2 &&
			fabs(rect.size.width - w) <= 2 && fabs(rect.size.height - h) <= 2) {
			match = (CGWindowID)id;
		}
	}

	CFRelease(windows);
	if (match != 0) return match;

	return fallback;
}

static int goax_window_bounds(uintptr_t windowID, double *x, double *y, double *w, double *h) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, (CGWindowID)windowID);
	if (!windows) return 0;

	int ok = 0;
	if (CFArrayGetCount(windows) > 0) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, 0);
		CFDictionaryRef bounds = (CFDictionaryRef)CFDictionaryGetValue(info, kCGWindowBounds);
		CGRect rect;
		if (bounds && CGRectMakeWithDictionaryRepresentation(bounds, &rect)) {
			*x = rect.origin.x;
			*y = rect.origin.y;
			*w = rect.size.width;
			*h = rect.size.height;
			ok = 1;
		}
	}

	CFRelease(windows);
	return ok;
}

static int goax_capture_id(uintptr_t windowID, const char *path) {
	CGImageRef image = CGWindowListCreateImage(CGRectNull, kCGWindowListOptionIncludingWindow,
		(CGWindowID)windowID, kCGWindowImageBoundsIgnoreFraming);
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

static int goax_is_helper(const char *owner) {
	if (strcasestr(owner, "AppEx") || strcasestr(owner, "Helper") || strcasestr(owner, "WebContent")) {
		return 1;
	}

	return 0;
}

static int goax_match_score(const char *owner, const char *name) {
	int score = 0;

	if (strcasecmp(owner, name) == 0) {
		score = 2;
	} else {
		size_t n = strlen(name);
		for (const char *p = owner; *p; p++) {
			if (strncasecmp(p, name, n) == 0) {
				score = 1;
				break;
			}
		}
	}

	if (score > 0 && goax_is_helper(owner)) {
		score = 1;
	}

	return score;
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

static uintptr_t goax_element_at(uintptr_t pid, double x, double y) {
	AXUIElementRef app = AXUIElementCreateApplication((pid_t)pid);
	if (!app) return 0;

	AXUIElementRef element = NULL;
	AXError err = AXUIElementCopyElementAtPosition(app, (float)x, (float)y, &element);
	CFRelease(app);

	if (err != kAXErrorSuccess) return 0;

	return (uintptr_t)element;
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
	char **identifier, double *x, double *y, double *w, double *hgt,
	int *enabled, int *focused, int *selected) {
	CFStringRef items[10] = {
		CFSTR("AXRole"), CFSTR("AXTitle"), CFSTR("AXDescription"), CFSTR("AXValue"),
		CFSTR("AXPosition"), CFSTR("AXSize"), CFSTR("AXEnabled"), CFSTR("AXFocused"),
		CFSTR("AXSelected"), CFSTR("AXIdentifier")
	};

	CFArrayRef names = CFArrayCreate(kCFAllocatorDefault, (const void **)items, 10, &kCFTypeArrayCallBacks);
	CFArrayRef arr = NULL;
	AXError err = AXUIElementCopyMultipleAttributeValues((AXUIElementRef)h, names, 0, &arr);
	CFRelease(names);

	if (err != kAXErrorSuccess || !arr) return (int)err;
	if (CFArrayGetCount(arr) < 10) {
		CFRelease(arr);

		return -2;
	}

	*role = goax_type_cstr(CFArrayGetValueAtIndex(arr, 0));
	*title = goax_type_cstr(CFArrayGetValueAtIndex(arr, 1));
	*desc = goax_type_cstr(CFArrayGetValueAtIndex(arr, 2));
	*value = goax_type_cstr(CFArrayGetValueAtIndex(arr, 3));
	*identifier = goax_type_cstr(CFArrayGetValueAtIndex(arr, 9));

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
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type axBackend struct {
	mu          sync.Mutex
	app         C.uintptr_t
	refs        map[string]C.uintptr_t
	counter     int
	pid         C.uintptr_t
	windowID    uint32
	windowIDPID C.uintptr_t
	hitRefs     []string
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

	var wx, wy, ww, wh C.double
	C.goax_geometry(win, &wx, &wy, &ww, &wh)
	b.windowID = uint32(C.goax_window_id_for(pid, wx, wy, ww, wh))
	b.windowIDPID = pid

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
	var role, title, desc, value, identifier *C.char
	var x, y, width, height C.double
	var enabled, focused, selected C.int

	if C.goax_bulk(h, &role, &title, &desc, &value, &identifier, &x, &y, &width, &height,
		&enabled, &focused, &selected) != 0 {
		return node
	}

	node.Role = takeCString(role)
	node.Name = takeCString(title)
	node.Identifier = takeCString(identifier)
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

func (b *axBackend) Synthesize(ctx context.Context, pid int, event SyntheticEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	expected := C.uintptr_t(pid)
	if expected == 0 {
		expected = b.pid
	}

	if expected != 0 && C.goax_frontmost_pid() != expected {
		front := takeCString(C.goax_app_name(C.goax_frontmost_pid()))

		return fmt.Errorf("%w: target pid %d, frontmost %q; call computer_activate",
			ErrAppChanged, int(expected), front)
	}

	switch event.Kind {
	case "click":
		button := 0

		switch strings.ToLower(event.Button) {
		case "", "left":
		case "right":
			button = 1
		case "middle":
			button = 2
		default:
			return fmt.Errorf("computer: unknown mouse button %q", event.Button)
		}

		C.goax_click(C.double(event.X), C.double(event.Y), C.int(button))

		return nil
	case "scroll":
		C.goax_scroll_at(C.double(event.X), C.double(event.Y), C.int(-event.Delta), C.int(-event.DeltaX))

		return nil
	case "drag":
		return b.dragLocked(ctx, event)
	case "key":
		code, flags, err := goaxParseCombo(event.Combo)
		if err != nil {
			return err
		}

		C.goax_key(C.uint16_t(code), C.uint64_t(flags))

		return nil
	case "paste":
		previous, readErr := exec.CommandContext(ctx, "pbpaste").Output()
		if err := clipboardWrite(ctx, event.Text); err != nil {
			return err
		}

		C.goax_key(9, 1<<20)

		select {
		case <-ctx.Done():
		case <-time.After(150 * time.Millisecond):
		}

		if readErr == nil {
			restoreCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = clipboardWrite(restoreCtx, string(previous))
		}

		return nil
	default:
		return fmt.Errorf("computer: unknown synthetic event %q", event.Kind)
	}
}

var goaxKeyCodes = map[string]uint16{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9,
	"b": 11, "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17,
	"1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25,
	"7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33,
	"i": 34, "p": 35, "return": 36, "enter": 36, "l": 37, "j": 38, "'": 39,
	"k": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46, ".": 47,
	"tab": 48, "space": 49, "`": 50, "delete": 51, "backspace": 51, "escape": 53, "esc": 53,
	"home": 115, "end": 119, "pageup": 116, "pagedown": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97,
	"f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
}

func goaxParseCombo(combo string) (uint16, uint64, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+")
	key := parts[len(parts)-1]
	if key == "" {
		return 0, 0, fmt.Errorf("computer: empty key combo")
	}

	code, ok := goaxKeyCodes[key]
	if !ok {
		return 0, 0, fmt.Errorf("computer: unknown key %q", key)
	}

	var flags uint64
	for _, mod := range parts[:len(parts)-1] {
		switch strings.TrimSpace(mod) {
		case "cmd", "command", "meta":
			flags |= 1 << 20
		case "shift":
			flags |= 1 << 17
		case "alt", "option", "opt":
			flags |= 1 << 19
		case "ctrl", "control":
			flags |= 1 << 18
		default:
			return 0, 0, fmt.Errorf("computer: unknown modifier %q", mod)
		}
	}

	return code, flags, nil
}

func (b *axBackend) dragLocked(ctx context.Context, event SyntheticEvent) error {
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

	x, y := event.X, event.Y
	C.goax_mouse_event(0, C.double(x), C.double(y))

	defer func() {
		C.goax_mouse_event(2, C.double(x), C.double(y))
	}()

	hold := 20 * time.Millisecond
	if event.Human {
		hold = time.Duration(80+rand.IntN(70)) * time.Millisecond
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(hold):
	}

	for i := 1; i <= steps; i++ {
		progress := float64(i) / float64(steps)
		if event.Human {
			progress = easeInOut(progress)
		}

		x = int(math.Round(float64(event.X) + (float64(event.ToX)-float64(event.X))*progress))
		y = int(math.Round(float64(event.Y) + (float64(event.ToY)-float64(event.Y))*progress))

		if event.Human {
			x += rand.IntN(3) - 1
			y += rand.IntN(3) - 1
		}

		C.goax_mouse_event(1, C.double(x), C.double(y))

		stepDelay := delay
		if event.Human {
			stepDelay += time.Duration(rand.IntN(8)) * time.Millisecond
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(stepDelay):
		}
	}

	return nil
}

func easeInOut(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}

	f := -2*t + 2

	return 1 - f*f*f/2
}

func clipboardWrite(ctx context.Context, text string) error {
	command := exec.CommandContext(ctx, "pbcopy")
	command.Stdin = strings.NewReader(text)

	return command.Run()
}

func (b *axBackend) ElementAt(ctx context.Context, pid, x, y int) (*Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	h := C.goax_element_at(C.uintptr_t(pid), C.double(x), C.double(y))
	if h == 0 {
		return nil, ErrElementNotFound
	}

	b.mu.Lock()
	id := b.registerHitLocked(h)
	node := b.nodeAttrs(id, h, 0)
	b.mu.Unlock()

	return &node, nil
}

// registerHitLocked records an already-retained hit-test handle, bounding the
// number of refs kept for repeated ElementAt/OCR calls.
func (b *axBackend) registerHitLocked(h C.uintptr_t) string {
	b.counter++
	id := fmt.Sprintf("n%d", b.counter)
	b.refs[id] = h
	b.hitRefs = append(b.hitRefs, id)

	if len(b.hitRefs) > 200 {
		oldest := b.hitRefs[0]
		b.hitRefs = b.hitRefs[1:]

		if handle, ok := b.refs[oldest]; ok {
			C.goax_release(handle)
			delete(b.refs, oldest)
		}
	}

	return id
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
	case "showMenu":
		if axPerform(h, "AXShowMenu") == 0 {
			return nil
		}

		return fmt.Errorf("computer: showMenu failed for %s", ref)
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

	C.goax_click(x+width/2, y+height/2, 0)

	return nil
}

func (b *axBackend) Screenshot(ctx context.Context, w *Window) ([]byte, string, *Rect, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}

	if C.goax_screen_access() == 0 {
		C.goax_request_screen_access()
		return nil, "", nil, errors.New(
			"computer: screen recording permission is not granted; enable it in System Settings and retry")
	}

	file, err := os.CreateTemp("", "computer-shot-*.png")
	if err != nil {
		return nil, "", nil, err
	}

	path := file.Name()
	file.Close()
	defer os.Remove(path)

	targetPID := C.uintptr_t(0)
	if w != nil {
		targetPID = C.uintptr_t(w.PID)
	}

	if targetPID == 0 {
		targetPID = C.goax_frontmost_pid()
	}

	b.mu.Lock()
	id := b.windowID
	idPID := b.windowIDPID
	b.mu.Unlock()

	if idPID != targetPID {
		id = uint32(C.goax_window_id_for(targetPID, 0, 0, 0, 0))
	}

	if id == 0 {
		id = uint32(C.goax_window_id_for(targetPID, 0, 0, 0, 0))
	}

	if id == 0 {
		return nil, "", nil, fmt.Errorf("computer: no capturable window")
	}

	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	code := C.goax_capture_id(C.uintptr_t(id), cpath)
	if code != 0 {
		retry := uint32(C.goax_window_id_for(targetPID, 0, 0, 0, 0))
		if retry != 0 && retry != id {
			id = retry
			code = C.goax_capture_id(C.uintptr_t(id), cpath)
		}
	}

	if code != 0 {
		return nil, "", nil, fmt.Errorf("computer: capture window %d failed (code %d)", id, int(code))
	}

	b.mu.Lock()
	b.windowID = id
	b.windowIDPID = targetPID
	b.mu.Unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", nil, err
	}

	var rx, ry, rw, rh C.double
	var bounds *Rect
	if C.goax_window_bounds(C.uintptr_t(id), &rx, &ry, &rw, &rh) != 0 {
		bounds = &Rect{X: float64(rx), Y: float64(ry), W: float64(rw), H: float64(rh)}
	}

	return data, "image/png", bounds, nil
}

func (b *axBackend) resetLocked() {
	for _, h := range b.refs {
		C.goax_release(h)
	}

	b.refs = map[string]C.uintptr_t{}
	b.hitRefs = nil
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
