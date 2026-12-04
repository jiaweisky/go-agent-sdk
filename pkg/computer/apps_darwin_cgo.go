//go:build darwin && cgo

package computer

/*
#cgo CFLAGS: -Wno-deprecated-declarations -mmacosx-version-min=14.0
#include <ApplicationServices/ApplicationServices.h>
#include <stdlib.h>
#include <string.h>

static char *mika_cstr(CFStringRef s) {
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

static CFArrayRef mika_window_list(void) {
	return CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
}

static CFIndex mika_window_count(CFArrayRef arr) {
	return arr ? CFArrayGetCount(arr) : 0;
}

static CFDictionaryRef mika_window_at(CFArrayRef arr, CFIndex i) {
	return arr ? (CFDictionaryRef)CFArrayGetValueAtIndex(arr, i) : NULL;
}

static int mika_window_pid(CFDictionaryRef info) {
	CFNumberRef ref = info ? (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID) : NULL;
	long long value = 0;
	if (!ref) return 0;
	CFNumberGetValue(ref, kCFNumberLongLongType, &value);
	return (int)value;
}

static char *mika_window_owner(CFDictionaryRef info) {
	return mika_cstr(info ? (CFStringRef)CFDictionaryGetValue(info, kCGWindowOwnerName) : NULL);
}

static char *mika_window_title(CFDictionaryRef info) {
	return mika_cstr(info ? (CFStringRef)CFDictionaryGetValue(info, kCGWindowName) : NULL);
}

static int mika_window_layer(CFDictionaryRef info) {
	CFNumberRef ref = info ? (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer) : NULL;
	int value = 0;
	if (!ref) return 0;
	CFNumberGetValue(ref, kCFNumberIntType, &value);
	return value;
}

static void mika_release(CFTypeRef ref) {
	if (ref) CFRelease(ref);
}

static void mika_release_array(CFArrayRef arr) {
	if (arr) CFRelease(arr);
}
*/
import "C"

import "context"

func (b *axBackend) Windows(ctx context.Context) ([]Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	arr := C.mika_window_list()
	if arr == nil {
		return nil, nil
	}
	defer C.mika_release_array(arr)

	n := int(C.mika_window_count(arr))
	out := make([]Window, 0, n)
	for i := 0; i < n; i++ {
		info := C.mika_window_at(arr, C.CFIndex(i))
		if info == nil || C.mika_window_layer(info) != 0 {
			continue
		}
		app := takeCString(C.mika_window_owner(info))
		title := takeCString(C.mika_window_title(info))
		if app == "" || title == "" {
			continue
		}
		out = append(out, Window{
			PID:   int(C.mika_window_pid(info)),
			App:   app,
			Title: title,
		})
	}
	return out, nil
}
