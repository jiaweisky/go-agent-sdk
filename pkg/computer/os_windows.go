//go:build windows

package computer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"math/rand/v2"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winOle32    = windows.NewLazySystemDLL("ole32.dll")
	winOleAut32 = windows.NewLazySystemDLL("oleaut32.dll")
	winUser32   = windows.NewLazySystemDLL("user32.dll")
	winGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	winDwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	winKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	winAdvapi32 = windows.NewLazySystemDLL("advapi32.dll")

	procCoInitializeEx            = winOle32.NewProc("CoInitializeEx")
	procCoCreateInstance          = winOle32.NewProc("CoCreateInstance")
	procSysAllocString            = winOleAut32.NewProc("SysAllocString")
	procSysFreeString             = winOleAut32.NewProc("SysFreeString")
	procVariantClear              = winOleAut32.NewProc("VariantClear")
	procGetForegroundWindow       = winUser32.NewProc("GetForegroundWindow")
	procWindowFromPoint           = winUser32.NewProc("WindowFromPoint")
	procGetWindowThreadProcessID  = winUser32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextLengthW      = winUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW            = winUser32.NewProc("GetWindowTextW")
	procGetClassNameW             = winUser32.NewProc("GetClassNameW")
	procSendMessageW              = winUser32.NewProc("SendMessageW")
	procEnumWindows               = winUser32.NewProc("EnumWindows")
	procIsWindowVisible           = winUser32.NewProc("IsWindowVisible")
	procIsWindow                  = winUser32.NewProc("IsWindow")
	procIsIconic                  = winUser32.NewProc("IsIconic")
	procGetWindowRect             = winUser32.NewProc("GetWindowRect")
	procShowWindow                = winUser32.NewProc("ShowWindow")
	procSetForegroundWindow       = winUser32.NewProc("SetForegroundWindow")
	procDwmGetWindowAttribute     = winDwmapi.NewProc("DwmGetWindowAttribute")
	procBringWindowToTop          = winUser32.NewProc("BringWindowToTop")
	procSetActiveWindow           = winUser32.NewProc("SetActiveWindow")
	procSetFocus                  = winUser32.NewProc("SetFocus")
	procAttachThreadInput         = winUser32.NewProc("AttachThreadInput")
	procGetCurrentThreadID        = winKernel32.NewProc("GetCurrentThreadId")
	procGetAncestor               = winUser32.NewProc("GetAncestor")
	procSendInput                 = winUser32.NewProc("SendInput")
	procMapVirtualKeyW            = winUser32.NewProc("MapVirtualKeyW")
	procGetSystemMetrics          = winUser32.NewProc("GetSystemMetrics")
	procOpenClipboard             = winUser32.NewProc("OpenClipboard")
	procCloseClipboard            = winUser32.NewProc("CloseClipboard")
	procEmptyClipboard            = winUser32.NewProc("EmptyClipboard")
	procGetClipboardData          = winUser32.NewProc("GetClipboardData")
	procSetClipboardData          = winUser32.NewProc("SetClipboardData")
	procIsClipboardFormatAvail    = winUser32.NewProc("IsClipboardFormatAvailable")
	procSetProcessDPIAware        = winUser32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwarenessCtx = winUser32.NewProc("SetProcessDpiAwarenessContext")
	procGetDC                     = winUser32.NewProc("GetDC")
	procGetWindowDC               = winUser32.NewProc("GetWindowDC")
	procReleaseDC                 = winUser32.NewProc("ReleaseDC")
	procPrintWindow               = winUser32.NewProc("PrintWindow")
	procCreateCompatibleDC        = winGdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection          = winGdi32.NewProc("CreateDIBSection")
	procSelectObject              = winGdi32.NewProc("SelectObject")
	procBitBlt                    = winGdi32.NewProc("BitBlt")
	procDeleteObject              = winGdi32.NewProc("DeleteObject")
	procDeleteDC                  = winGdi32.NewProc("DeleteDC")
	procGlobalAlloc               = winKernel32.NewProc("GlobalAlloc")
	procGlobalLock                = winKernel32.NewProc("GlobalLock")
	procGlobalUnlock              = winKernel32.NewProc("GlobalUnlock")
	procGlobalFree                = winKernel32.NewProc("GlobalFree")
	procOpenProcess               = winKernel32.NewProc("OpenProcess")
	procQueryFullProcessImageName = winKernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle               = winKernel32.NewProc("CloseHandle")
	procOpenProcessToken          = winAdvapi32.NewProc("OpenProcessToken")
	procGetTokenInformation       = winAdvapi32.NewProc("GetTokenInformation")
)

const (
	winCoInitMultithreaded = 0x0
	winClsCtxInprocServer  = 0x1

	winInputMouse    = 0
	winInputKeyboard = 1

	winMouseMove        = 0x0001
	winMouseLeftDown    = 0x0002
	winMouseLeftUp      = 0x0004
	winMouseRightDown   = 0x0008
	winMouseRightUp     = 0x0010
	winMouseMiddleDown  = 0x0020
	winMouseMiddleUp    = 0x0040
	winMouseWheel       = 0x0800
	winMouseHWheel      = 0x1000
	winMouseVirtualDesk = 0x4000
	winMouseAbsolute    = 0x8000

	winKeyExtended = 0x0001
	winKeyUp       = 0x0002

	winSMXVirtualScreen  = 76
	winSMYVirtualScreen  = 77
	winSMCXVirtualScreen = 78
	winSMCYVirtualScreen = 79

	winCFUnicodeText = 13
	winGMEMoveable   = 0x0002

	winProcessQueryLimitedInformation = 0x1000
	winTokenQuery                     = 0x8
	winTokenIntegrityLevel            = 25
	winSWRestore                      = 9
	winGARoot                         = 2
	winPWRenderFullContent            = 2
	winDwmwaExtendedFrameBounds       = 9
	winSrcCopy                        = 0x00CC0020
	winDIBRGBColors                   = 0

	winVTInt32  = 3
	winVTDouble = 5
	winVTBStr   = 8
	winVTBool   = 11

	winTreeScopeElement = 0x1
	winEMSetSel         = 0x00B1
)

var (
	winCLSIDUIAutomation = windows.GUID{
		Data1: 0xFF48DBA4, Data2: 0x60EF, Data3: 0x4201,
		Data4: [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E},
	}
	winIIDIUIAutomation = windows.GUID{
		Data1: 0x30CBE57D, Data2: 0xD9D0, Data3: 0x452A,
		Data4: [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE},
	}

	winIIDInvokePattern = windows.GUID{
		Data1: 0xFB377FBE, Data2: 0x8EA6, Data3: 0x46D5,
		Data4: [8]byte{0x9C, 0x73, 0x64, 0x99, 0x64, 0x2D, 0x30, 0x59},
	}
	winIIDValuePattern = windows.GUID{
		Data1: 0xA94CD8B1, Data2: 0x0844, Data3: 0x4CD6,
		Data4: [8]byte{0x9D, 0x2D, 0x64, 0x05, 0x37, 0xAB, 0x39, 0xE9},
	}
	winIIDTogglePattern = windows.GUID{
		Data1: 0x94CF8058, Data2: 0x9B8D, Data3: 0x4AB9,
		Data4: [8]byte{0x8B, 0xFD, 0x4C, 0xD0, 0xA3, 0x3C, 0x8C, 0x70},
	}
	winIIDSelectionItemPattern = windows.GUID{
		Data1: 0xA8EFA66A, Data2: 0x0FDA, Data3: 0x421A,
		Data4: [8]byte{0x91, 0x94, 0x38, 0x02, 0x1F, 0x35, 0x78, 0xEA},
	}
	winIIDExpandCollapsePattern = windows.GUID{
		Data1: 0x619BE086, Data2: 0x1F4E, Data3: 0x4EE4,
		Data4: [8]byte{0xBA, 0xFA, 0x21, 0x01, 0x28, 0x73, 0x87, 0x30},
	}
	winIIDScrollItemPattern = windows.GUID{
		Data1: 0xB488300F, Data2: 0xD015, Data3: 0x4F19,
		Data4: [8]byte{0x9C, 0x29, 0xBB, 0x59, 0x5E, 0x36, 0x45, 0xEF},
	}
)

const (
	winPatternInvoke         = 10000
	winPatternValue          = 10002
	winPatternExpandCollapse = 10005
	winPatternSelectionItem  = 10010
	winPatternToggle         = 10015
	winPatternScrollItem     = 10017
)

const (
	winPropProcessID      = 30002
	winPropControlType    = 30003
	winPropName           = 30005
	winPropHasFocus       = 30008
	winPropIsEnabled      = 30010
	winPropAutomationID   = 30011
	winPropIsOffscreen    = 30022
	winPropBoundingRect   = 30001
	winPropValue          = 30045
	winPropSelectionIsSel = 30079
	winPropToggleState    = 30086
)

const (
	winElementSetFocus                = 3
	winElementGetCurrentPropertyValue = 10
	winElementGetCachedPropertyValue  = 12
	winElementGetCurrentPatternAs     = 14
)

const (
	winAutomationElementFromPoint       = 7
	winAutomationElementFromHandleCache = 10
	winAutomationControlViewWalker      = 14
	winAutomationCreateCacheRequest     = 20
)

const (
	winWalkerFirstChildCache  = 10
	winWalkerNextSiblingCache = 12
)

const (
	winCacheAddProperty  = 3
	winCachePutTreeScope = 7
)

const (
	winElementVtblCachedControlType   = 53
	winElementVtblCachedName          = 55
	winElementVtblCachedHasFocus      = 58
	winElementVtblCachedIsEnabled     = 60
	winElementVtblCachedAutomationID  = 61
	winElementVtblCachedNativeHandle  = 68
	winElementVtblCachedIsOffscreen   = 70
	winElementVtblCachedBoundingRect  = 75
	winElementVtblCurrentControlType  = 21
	winElementVtblCurrentName         = 23
	winElementVtblCurrentHasFocus     = 26
	winElementVtblCurrentIsEnabled    = 28
	winElementVtblCurrentAutomationID = 29
	winElementVtblCurrentNativeHandle = 36
	winElementVtblCurrentBoundingRect = 43
)

// windowsBackend drives UI Automation and Win32 input on Windows.
type windowsBackend struct {
	refs        map[string]uintptr
	hitRefs     []string
	counter     int
	pid         uint32
	hwnd        uintptr
	pendingHwnd uintptr
}

// NewOSBackend returns the Windows UI Automation backend.
func NewOSBackend() (Backend, error) {
	if err := winInit(); err != nil {
		return nil, err
	}

	return &windowsBackend{refs: map[string]uintptr{}}, nil
}

// SurfaceCapabilities reports the Windows execution surface. UIA provides
// semantic actions; all input uses the real foreground path.
func (b *windowsBackend) SurfaceCapabilities() SurfaceCapabilities {
	return SurfaceCapabilities{SemanticActions: true}
}

// NewWindowsBackend returns a Windows backend for tests and explicit injection.
func NewWindowsBackend() Backend {
	return &windowsBackend{refs: map[string]uintptr{}}
}

var (
	winOnce       sync.Once
	winErr        error
	winReqs       chan func()
	winAutomation uintptr
	winCache      uintptr
)

func winInit() error {
	winOnce.Do(func() {
		if runtime.GOARCH != "amd64" {
			winErr = fmt.Errorf("%w: windows computer backend supports amd64 only", ErrUnsupported)

			return
		}

		setWindowsDPIAware()

		winReqs = make(chan func())
		ready := make(chan error, 1)

		go func() {
			runtime.LockOSThread()

			hr := winCall(procCoInitializeEx, 0, winCoInitMultithreaded)
			if int32(hr) < 0 && uint32(hr) != 0x80010106 {
				ready <- fmt.Errorf("computer: CoInitializeEx: %#x", hr)

				return
			}

			if err := createWindowsAutomation(); err != nil {
				ready <- err

				return
			}

			ready <- nil

			for fn := range winReqs {
				fn()
			}
		}()

		winErr = <-ready
	})

	return winErr
}

func createWindowsAutomation() error {
	var automation uintptr

	hr := winCall(procCoCreateInstance,
		uintptr(unsafe.Pointer(&winCLSIDUIAutomation)), 0, winClsCtxInprocServer,
		uintptr(unsafe.Pointer(&winIIDIUIAutomation)), uintptr(unsafe.Pointer(&automation)))
	if winFailed(hr) || automation == 0 {
		return fmt.Errorf("%w: CoCreateInstance CUIAutomation: %#x", ErrUnsupported, hr)
	}

	winAutomation = automation

	var cache uintptr
	hr = winComCall(automation, winAutomationCreateCacheRequest, uintptr(unsafe.Pointer(&cache)))
	if winFailed(hr) || cache == 0 {
		return fmt.Errorf("%w: CreateCacheRequest: %#x", ErrUnsupported, hr)
	}

	properties := []uintptr{
		winPropControlType, winPropName, winPropHasFocus, winPropIsEnabled,
		winPropAutomationID, winPropIsOffscreen, winPropBoundingRect,
		winPropValue, winPropSelectionIsSel, winPropToggleState,
	}
	for _, property := range properties {
		winComCall(cache, winCacheAddProperty, property)
	}

	winComCall(cache, winCachePutTreeScope, winTreeScopeElement)
	winCache = cache

	return nil
}

func winComRun(fn func() error) error {
	if err := winInit(); err != nil {
		return err
	}

	done := make(chan error, 1)

	winReqs <- func() {
		var err error

		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("computer: uia panic: %v", recovered)
			}

			done <- err
		}()

		err = fn()
	}

	return <-done
}

func winPointer(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func winCall(proc *windows.LazyProc, args ...uintptr) uintptr {
	result, _, _ := proc.Call(args...)

	return result
}

func winComCall(obj uintptr, index int, args ...uintptr) uintptr {
	if obj == 0 {
		return 0x80004003
	}

	vtable := (*[256]uintptr)(*(*unsafe.Pointer)(winPointer(obj)))
	fn := vtable[index]

	all := make([]uintptr, 0, len(args)+1)
	all = append(all, obj)
	all = append(all, args...)

	r, _, _ := syscall.SyscallN(fn, all...)

	return r
}

func winFailed(hr uintptr) bool {
	return int32(hr) < 0
}

func winRelease(obj uintptr) {
	if obj != 0 {
		winComCall(obj, 2)
	}
}

func winBSTR(value string) uintptr {
	p, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return 0
	}

	r := winCall(procSysAllocString, uintptr(unsafe.Pointer(p)))

	return r
}

func winTakeBSTR(p uintptr) string {
	if p == 0 {
		return ""
	}

	s := windows.UTF16PtrToString((*uint16)(winPointer(p)))
	winCall(procSysFreeString, p)

	return s
}

type winVariant struct {
	vt  uint16
	r1  uint16
	r2  uint16
	r3  uint16
	val uintptr
	_   [8]byte
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winWindow struct {
	hwnd  uintptr
	pid   uint32
	title string
}

func (b *windowsBackend) Frontmost(ctx context.Context) (*Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var window *Window

	err := winComRun(func() error {
		hwnd := winCall(procGetForegroundWindow)
		if hwnd == 0 {
			return ErrNoFrontmost
		}

		pid := winWindowPID(hwnd)
		if pid == 0 {
			return ErrNoFrontmost
		}

		title := winWindowTitle(hwnd)
		window = &Window{
			PID:    int(pid),
			App:    winAppName(pid, title),
			Title:  title,
			handle: hwnd,
		}

		return nil
	})

	return window, err
}

func (b *windowsBackend) Find(ctx context.Context, app string) (*Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var window *Window

	err := winComRun(func() error {
		window = winFindWindow(app)
		if window == nil {
			return fmt.Errorf("%w: %s", ErrAppNotFound, app)
		}

		b.pendingHwnd = window.handle

		return nil
	})

	return window, err
}

// winMinPresentableArea is the smallest accessibility bounding rectangle that
// counts as a real window. CEF/Chromium hosts expose a proxy helper window with
// a normal Win32 rectangle but an empty accessibility root (for example
// WeGame's wegame.exe helper named no_active_wnd), while the composited host
// that actually owns the pixels (browser.exe) reports its full window size.
const winMinPresentableArea = 100 * 100

type winCandidate struct {
	window      winWindow
	name        string
	score       int
	area        int64
	foreground  bool
	presentable bool
}

// winCandidateBetter reports whether a should win over b. A window with a real
// accessibility rectangle always beats a proxy window, even when the proxy
// matches the requested name more exactly.
func winCandidateBetter(a, b winCandidate) bool {
	if a.presentable != b.presentable {
		return a.presentable
	}

	if a.score != b.score {
		return a.score > b.score
	}

	if a.foreground != b.foreground {
		return a.foreground
	}

	return a.area > b.area
}

func winFindWindow(app string) *Window {
	const noMatch = 0

	foreground := winCall(procGetForegroundWindow)

	var (
		best    winCandidate
		bestSet bool
	)

	for _, candidate := range winEnumerate(0) {
		if candidate.title == "" || !winWindowHasArea(candidate.hwnd) {
			continue
		}

		name := winAppName(candidate.pid, candidate.title)
		path := winProcessPath(candidate.pid)
		score := winMatchScore(app, name, path, candidate.title)
		if score == noMatch {
			continue
		}

		option := winCandidate{
			window:     candidate,
			name:       name,
			score:      score,
			area:       winWindowArea(candidate.hwnd),
			foreground: candidate.hwnd == foreground,
		}
		if option.area >= winMinPresentableArea {
			option.presentable = winWindowUIArea(candidate.hwnd) >= winMinPresentableArea
		}

		if !bestSet || winCandidateBetter(option, best) {
			best = option
			bestSet = true
		}
	}

	if !bestSet {
		return nil
	}

	// A CEF host often owns the visible window (for example WeGame is hosted by
	// browser.exe), while the requested process has a zero-sized helper window.
	// Report the caller's name so a --computer-allow list that names the requested
	// app still matches. Only do this for a strong match (process/path/exact
	// title); a weak title-substring hit keeps the resolved process name so the
	// allow list still gates on the real executable.
	identity := app
	if best.score < 2 {
		identity = best.name
	}

	return &Window{PID: int(best.window.pid), App: identity, Title: best.window.title, handle: best.window.hwnd}
}

func winWindowHasArea(hwnd uintptr) bool {
	return winWindowArea(hwnd) > 0
}

func winWindowArea(hwnd uintptr) int64 {
	var rect winRect
	if winCall(procGetWindowRect, hwnd, uintptr(unsafe.Pointer(&rect))) == 0 {
		return 0
	}

	if rect.Right <= rect.Left || rect.Bottom <= rect.Top {
		return 0
	}

	return int64(rect.Right-rect.Left) * int64(rect.Bottom-rect.Top)
}

// winWindowUIArea returns the accessibility bounding rectangle area for a window
// root, or 0 when UIA reports no usable rectangle. GetWindowRect cannot tell a
// composited window from a proxy helper: both can report a normal rectangle even
// though only the composited window has content and a real UIA root.
func winWindowUIArea(hwnd uintptr) int64 {
	if winAutomation == 0 || winCache == 0 {
		return 0
	}

	var root uintptr

	hr := winComCall(winAutomation, winAutomationElementFromHandleCache,
		hwnd, winCache, uintptr(unsafe.Pointer(&root)))
	if winFailed(hr) || root == 0 {
		return 0
	}
	defer winRelease(root)

	bounds := winCachedBounds(root)
	if bounds.W <= 0 || bounds.H <= 0 {
		return 0
	}

	return int64(bounds.W * bounds.H)
}

func winMatchScore(app, name, path, title string) int {
	query := strings.ToLower(strings.TrimSpace(app))
	if query == "" {
		return 0
	}

	nameLower := strings.ToLower(name)
	pathLower := strings.ToLower(path)
	titleLower := strings.ToLower(title)

	switch {
	case query == nameLower, query == nameLower+".exe", query == pathLower:
		return 3
	case strings.HasSuffix(pathLower, `\`+query), strings.HasSuffix(pathLower, `/`+query):
		return 3
	case query == titleLower:
		return 2
	case strings.Contains(titleLower, query):
		return 1
	case strings.Contains(nameLower, query):
		return 1
	default:
		return 0
	}
}

func (b *windowsBackend) Activate(ctx context.Context, pid int) error {
	return b.activate(ctx, &Window{PID: pid})
}

func (b *windowsBackend) activateWindow(ctx context.Context, window *Window) error {
	return b.activate(ctx, window)
}

func (b *windowsBackend) activate(ctx context.Context, window *Window) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if window == nil || window.PID <= 0 {
		return ErrNoWindow
	}

	expected := uint32(window.PID)
	title := window.Title

	return winComRun(func() error {
		pending := b.pendingHwnd
		b.pendingHwnd = 0

		exact := winWindowForHandle(window.handle, expected)
		if window.handle != 0 && exact == 0 {
			return fmt.Errorf("%w: pid %d", ErrNoWindow, window.PID)
		}

		hwnd := exact
		if hwnd == 0 {
			hwnd = pending
			if hwnd == 0 || winWindowPID(hwnd) != expected {
				hwnd = b.hwnd
			}

			if hwnd == 0 || winWindowPID(hwnd) != expected {
				hwnd = 0
			}

			if title != "" {
				if candidate := winWindowForTitle(expected, title); candidate != 0 {
					hwnd = candidate
				}
			}

			if hwnd == 0 {
				hwnd = winWindowForPID(expected, title)
			}
		}

		if hwnd == 0 {
			return fmt.Errorf("%w: pid %d", ErrNoWindow, window.PID)
		}

		commit := func() error {
			b.setWindowLocked(expected, hwnd)
			return nil
		}

		winRestoreVisible(hwnd)

		if winIsForeground(expected, hwnd) {
			return commit()
		}

		winCall(procSetForegroundWindow, hwnd)

		if winIsForeground(expected, hwnd) {
			return commit()
		}

		winAttachForeground(hwnd)

		for attempt := 0; attempt < 50; attempt++ {
			if winIsForeground(expected, hwnd) {
				return commit()
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}

		return fmt.Errorf("%w: pid %d did not come to the front", ErrAppChanged, window.PID)
	})
}

func winAttachForeground(hwnd uintptr) {
	foreground := winCall(procGetForegroundWindow)
	if foreground == 0 {
		return
	}

	fgThread := winCall(procGetWindowThreadProcessID, foreground, 0)
	myThread := winCall(procGetCurrentThreadID)

	if fgThread != 0 && fgThread != myThread {
		winCall(procAttachThreadInput, myThread, fgThread, 1)
		defer winCall(procAttachThreadInput, myThread, fgThread, 0)
	}

	winCall(procBringWindowToTop, hwnd)
	winCall(procSetActiveWindow, hwnd)
	winCall(procSetFocus, hwnd)
	winCall(procSetForegroundWindow, hwnd)
}

func (b *windowsBackend) Snapshot(ctx context.Context, w *Window, opts ScanOptions) (*Scene, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var scene *Scene

	err := winComRun(func() error {
		pid := uint32(0)
		title := ""
		handle := uintptr(0)
		explicitHandle := false

		if w != nil {
			pid = uint32(w.PID)
			title = w.Title
			handle = w.handle
			explicitHandle = handle != 0
		}

		if pid == 0 {
			hwnd := winCall(procGetForegroundWindow)
			pid = winWindowPID(hwnd)
			title = winWindowTitle(hwnd)
			handle = hwnd
		}

		if pid == 0 {
			return ErrNoFrontmost
		}

		hwnd := winWindowForHandle(handle, pid)
		if explicitHandle && hwnd == 0 {
			return ErrNoWindow
		}
		if hwnd == 0 {
			hwnd = winWindowForPID(pid, title)
		}
		if hwnd == 0 {
			return ErrNoWindow
		}

		// A minimized or parked window reports a 0x0 accessibility root; restore
		// it so the scene carries a real frame instead of a bogus empty window.
		winRestoreVisible(hwnd)

		appName := winAppName(pid, winWindowTitle(hwnd))

		var root uintptr
		hr := winComCall(winAutomation, winAutomationElementFromHandleCache,
			hwnd, winCache, uintptr(unsafe.Pointer(&root)))
		if winFailed(hr) || root == 0 {
			return ErrNoWindow
		}

		b.pid = pid
		b.hwnd = hwnd
		b.pendingHwnd = 0
		b.resetLocked()

		budget := opts.MaxNodes
		if budget <= 0 {
			budget = winScanBudget
		}

		rootNode := b.scanLocked(ctx, root, budget)

		if rootNode.Bounds.W <= 0 || rootNode.Bounds.H <= 0 {
			// Accessibility can report an empty root rectangle (vision-only CEF
			// hosts, or a window that is still minimized). Fall back to the real
			// window rectangle so the caller sees the frame instead of 0x0.
			rect, ok := winWindowRect(hwnd)
			if !ok || rect.Left <= -30000 || rect.Top <= -30000 || rect.Right <= rect.Left || rect.Bottom <= rect.Top {
				return ErrNoWindow
			}

			rootNode.Bounds = Rect{
				X: float64(rect.Left),
				Y: float64(rect.Top),
				W: float64(rect.Right - rect.Left),
				H: float64(rect.Bottom - rect.Top),
			}
		}

		scene = &Scene{
			App:    appName,
			Window: rootNode.Name,
			Nodes:  []Node{rootNode},
		}

		if scene.Window == "" && w != nil {
			scene.Window = w.Title
		}

		return nil
	})

	return scene, err
}

const (
	winScanBudget = 800
	winScanDepth  = 15
)

type winScanItem struct {
	id     string
	el     uintptr
	depth  int
	parent int
	node   Node
}

func (b *windowsBackend) scanLocked(ctx context.Context, root uintptr, budget int) Node {
	items := make([]winScanItem, 0, budget)
	add := func(el uintptr, depth, parent int) {
		b.counter++

		id := fmt.Sprintf("n%d", b.counter)
		b.refs[id] = el
		items = append(items, winScanItem{id: id, el: el, depth: depth, parent: parent})
	}

	add(root, 0, -1)

	var walker uintptr
	if hr := winComCall(winAutomation, winAutomationControlViewWalker, uintptr(unsafe.Pointer(&walker))); winFailed(hr) {
		walker = 0
	} else {
		defer winRelease(walker)
	}

	for i := 0; i < len(items) && len(items) < budget; i++ {
		if err := ctx.Err(); err != nil {
			break
		}

		if items[i].depth >= winScanDepth {
			continue
		}

		child := winWalkerChild(walker, items[i].el, winWalkerFirstChildCache)
		for child != 0 {
			if len(items) >= budget {
				winRelease(child)

				break
			}

			add(child, items[i].depth+1, i)
			child = winWalkerChild(walker, child, winWalkerNextSiblingCache)
		}
	}

	for i := range items {
		items[i].node = b.cachedNode(items[i].id, items[i].el)
	}

	children := make([][]Node, len(items))
	var out Node

	for i := len(items) - 1; i >= 0; i-- {
		node := items[i].node
		node.Children = children[i]

		if parent := items[i].parent; parent >= 0 {
			children[parent] = append(children[parent], node)
		} else {
			out = node
		}
	}

	reverseChildren(&out)

	return out
}

func winWalkerChild(walker, el uintptr, index int) uintptr {
	if walker == 0 {
		return 0
	}

	var child uintptr
	winComCall(walker, index, el, winCache, uintptr(unsafe.Pointer(&child)))

	return child
}

func (b *windowsBackend) cachedNode(id string, el uintptr) Node {
	node := Node{ID: id}

	controlType, _ := winCachedInt(el, winElementVtblCachedControlType)
	node.Role = winRole(controlType)
	node.Name = winCachedString(el, winElementVtblCachedName)
	node.Identifier = winCachedString(el, winElementVtblCachedAutomationID)

	enabled, _ := winCachedBool(el, winElementVtblCachedIsEnabled)
	focused, _ := winCachedBool(el, winElementVtblCachedHasFocus)
	offscreen, _ := winCachedBool(el, winElementVtblCachedIsOffscreen)

	node.Bounds = winCachedBounds(el)
	interactive := interactiveRole(node.Role)

	if keepValue(node.Role) {
		if value, ok := winPropertyString(el, winElementGetCachedPropertyValue, winPropValue); ok {
			node.Value = value
		}

		if node.Value == "" && (node.Role == "AXCheckBox" || node.Role == "AXRadioButton") {
			if state, ok := winPropertyInt(el, winElementGetCachedPropertyValue, winPropToggleState); ok {
				if state == 1 {
					node.Value = "1"
				} else if state == 0 {
					node.Value = "0"
				}
			}
		}
	}

	if interactive {
		if enabled {
			node.States = append(node.States, "enabled")
		}

		if focused {
			node.States = append(node.States, "focused")
		}
	}

	if selectableRole(node.Role) && !offscreen {
		if selected, ok := winPropertyBool(el, winElementGetCachedPropertyValue, winPropSelectionIsSel); ok && selected {
			node.States = append(node.States, "selected")
		}
	}

	node.Actions = winActions(node.Role)

	return node
}

func (b *windowsBackend) currentNode(id string, el uintptr) Node {
	node := Node{ID: id}

	controlType, _ := winCurrentInt(el, winElementVtblCurrentControlType)
	node.Role = winRole(controlType)
	node.Name = winCurrentString(el, winElementVtblCurrentName)
	node.Identifier = winCurrentString(el, winElementVtblCurrentAutomationID)

	enabled, _ := winCurrentBool(el, winElementVtblCurrentIsEnabled)
	focused, _ := winCurrentBool(el, winElementVtblCurrentHasFocus)

	node.Bounds = winCurrentBounds(el)
	interactive := interactiveRole(node.Role)

	if keepValue(node.Role) {
		if value, ok := winPropertyString(el, winElementGetCurrentPropertyValue, winPropValue); ok {
			node.Value = value
		}

		if node.Value == "" && (node.Role == "AXCheckBox" || node.Role == "AXRadioButton") {
			if state, ok := winPropertyInt(el, winElementGetCurrentPropertyValue, winPropToggleState); ok {
				if state == 1 {
					node.Value = "1"
				} else if state == 0 {
					node.Value = "0"
				}
			}
		}
	}

	if interactive {
		if enabled {
			node.States = append(node.States, "enabled")
		}

		if focused {
			node.States = append(node.States, "focused")
		}
	}

	if selectableRole(node.Role) {
		if selected, ok := winPropertyBool(el, winElementGetCurrentPropertyValue, winPropSelectionIsSel); ok && selected {
			node.States = append(node.States, "selected")
		}
	}

	node.Actions = winActions(node.Role)

	return node
}

func winRole(controlType int32) string {
	switch controlType {
	case 50000:
		return "AXButton"
	case 50001:
		return "AXCalendar"
	case 50002:
		return "AXCheckBox"
	case 50003:
		return "AXComboBox"
	case 50004:
		return "AXTextField"
	case 50005:
		return "AXLink"
	case 50006:
		return "AXImage"
	case 50007:
		return "AXRow"
	case 50008:
		return "AXList"
	case 50009:
		return "AXMenu"
	case 50010:
		return "AXMenuBar"
	case 50011:
		return "AXMenuItem"
	case 50012:
		return "AXProgressIndicator"
	case 50013:
		return "AXRadioButton"
	case 50014:
		return "AXScrollBar"
	case 50015:
		return "AXSlider"
	case 50016:
		return "AXSpinner"
	case 50017:
		return "AXStatusBar"
	case 50018:
		return "AXTabGroup"
	case 50019:
		return "AXTab"
	case 50020:
		return "AXStaticText"
	case 50021:
		return "AXToolbar"
	case 50022:
		return "AXHelpTag"
	case 50023:
		return "AXOutline"
	case 50024:
		return "AXRow"
	case 50025:
		return "AXGroup"
	case 50026:
		return "AXGroup"
	case 50027:
		return "AXValueIndicator"
	case 50028:
		return "AXTable"
	case 50029:
		return "AXRow"
	case 50030:
		return "AXScrollArea"
	case 50031:
		return "AXMenuButton"
	case 50032:
		return "AXWindow"
	case 50033:
		return "AXGroup"
	case 50034:
		return "AXGroup"
	case 50035:
		return "AXColumn"
	case 50036:
		return "AXTable"
	case 50037:
		return "AXGroup"
	case 50038:
		return "AXSplitter"
	case 50039:
		return "AXGroup"
	case 50040:
		return "AXToolbar"
	default:
		return "AXUnknown"
	}
}

func winActions(role string) []string {
	switch role {
	case "AXButton", "AXLink", "AXMenuItem", "AXCheckBox", "AXRadioButton", "AXTab", "AXRow":
		return []string{"AXPress"}
	case "AXMenuButton", "AXPopUpButton":
		return []string{"AXPress", "AXShowMenu"}
	default:
		return nil
	}
}

func winCachedInt(el uintptr, index int) (int32, bool) {
	var value int32

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return 0, false
	}

	return value, true
}

func winCachedBool(el uintptr, index int) (bool, bool) {
	var value int32

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return false, false
	}

	return value != 0, true
}

func winCachedString(el uintptr, index int) string {
	var value uintptr

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return ""
	}

	return winTakeBSTR(value)
}

func winCachedBounds(el uintptr) Rect {
	var rect winRect

	if winFailed(winComCall(el, winElementVtblCachedBoundingRect, uintptr(unsafe.Pointer(&rect)))) {
		return Rect{}
	}

	return Rect{
		X: float64(rect.Left),
		Y: float64(rect.Top),
		W: float64(rect.Right - rect.Left),
		H: float64(rect.Bottom - rect.Top),
	}
}

func winCurrentInt(el uintptr, index int) (int32, bool) {
	var value int32

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return 0, false
	}

	return value, true
}

func winCurrentBool(el uintptr, index int) (bool, bool) {
	var value int32

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return false, false
	}

	return value != 0, true
}

func winCurrentString(el uintptr, index int) string {
	var value uintptr

	if winFailed(winComCall(el, index, uintptr(unsafe.Pointer(&value)))) {
		return ""
	}

	return winTakeBSTR(value)
}

func winCurrentBounds(el uintptr) Rect {
	var rect winRect

	if winFailed(winComCall(el, winElementVtblCurrentBoundingRect, uintptr(unsafe.Pointer(&rect)))) {
		return Rect{}
	}

	return Rect{
		X: float64(rect.Left),
		Y: float64(rect.Top),
		W: float64(rect.Right - rect.Left),
		H: float64(rect.Bottom - rect.Top),
	}
}

func winPropertyString(el uintptr, index, property int) (string, bool) {
	var variant winVariant

	if winFailed(winComCall(el, index, uintptr(property), uintptr(unsafe.Pointer(&variant)))) {
		return "", false
	}

	defer winCall(procVariantClear, uintptr(unsafe.Pointer(&variant)))

	switch variant.vt {
	case winVTBStr:
		if variant.val == 0 {
			return "", false
		}

		return windows.UTF16PtrToString((*uint16)(winPointer(variant.val))), true
	case winVTInt32:
		return strconv.Itoa(int(*(*int32)(unsafe.Pointer(&variant.val)))), true
	case winVTDouble:
		return strconv.FormatFloat(*(*float64)(unsafe.Pointer(&variant.val)), 'g', -1, 64), true
	case winVTBool:
		if *(*int16)(unsafe.Pointer(&variant.val)) != 0 {
			return "1", true
		}

		return "0", true
	default:
		return "", false
	}
}

func winPropertyBool(el uintptr, index, property int) (bool, bool) {
	var variant winVariant

	if winFailed(winComCall(el, index, uintptr(property), uintptr(unsafe.Pointer(&variant)))) {
		return false, false
	}

	defer winCall(procVariantClear, uintptr(unsafe.Pointer(&variant)))

	switch variant.vt {
	case winVTBool:
		return *(*int16)(unsafe.Pointer(&variant.val)) != 0, true
	case winVTInt32:
		return *(*int32)(unsafe.Pointer(&variant.val)) != 0, true
	default:
		return false, false
	}
}

func winPropertyInt(el uintptr, index, property int) (int32, bool) {
	var variant winVariant

	if winFailed(winComCall(el, index, uintptr(property), uintptr(unsafe.Pointer(&variant)))) {
		return 0, false
	}

	defer winCall(procVariantClear, uintptr(unsafe.Pointer(&variant)))

	switch variant.vt {
	case winVTInt32:
		return *(*int32)(unsafe.Pointer(&variant.val)), true
	case winVTBool:
		if *(*int16)(unsafe.Pointer(&variant.val)) != 0 {
			return 1, true
		}

		return 0, true
	default:
		return 0, false
	}
}

func (b *windowsBackend) ElementAt(ctx context.Context, pid, x, y int) (*Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var node *Node

	err := winComRun(func() error {
		point := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32

		var el uintptr
		hr := winComCall(winAutomation, winAutomationElementFromPoint,
			point, uintptr(unsafe.Pointer(&el)))
		if winFailed(hr) || el == 0 {
			return ErrElementNotFound
		}

		if pid != 0 {
			if elementPID, ok := winPropertyInt(el, winElementGetCurrentPropertyValue, winPropProcessID); ok &&
				int(elementPID) != pid && (b.hwnd == 0 || winPointRoot(x, y) != b.hwnd) {
				winRelease(el)

				return ErrElementNotFound
			}
		}

		id := b.registerHitLocked(el)
		n := b.currentNode(id, el)
		node = &n

		return nil
	})

	return node, err
}

func (b *windowsBackend) registerHitLocked(el uintptr) string {
	b.counter++

	id := fmt.Sprintf("n%d", b.counter)
	b.refs[id] = el
	b.hitRefs = append(b.hitRefs, id)

	if len(b.hitRefs) > 200 {
		oldest := b.hitRefs[0]
		b.hitRefs = b.hitRefs[1:]

		if handle, ok := b.refs[oldest]; ok {
			winRelease(handle)
			delete(b.refs, oldest)
		}
	}

	return id
}

func (b *windowsBackend) resetLocked() {
	for _, el := range b.refs {
		winRelease(el)
	}

	b.refs = map[string]uintptr{}
	b.hitRefs = nil
}

func (b *windowsBackend) setWindowLocked(pid uint32, hwnd uintptr) {
	if b.pid != pid || b.hwnd != hwnd {
		b.resetLocked()
	}

	b.pid = pid
	b.hwnd = hwnd
}

func (b *windowsBackend) Close() error {
	return winComRun(func() error {
		b.resetLocked()
		b.pid = 0
		b.hwnd = 0
		b.pendingHwnd = 0

		return nil
	})
}

func (b *windowsBackend) windowVisible(ctx context.Context, window *Window) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if window == nil {
		return false, nil
	}

	var visible bool

	err := winComRun(func() error {
		hwnd := window.handle
		if hwnd == 0 {
			hwnd = b.hwnd
		}
		if hwnd != 0 {
			visible = winCall(procIsWindowVisible, hwnd) != 0
		}

		return nil
	})

	return visible, err
}

func (b *windowsBackend) Perform(ctx context.Context, ref, action string, args map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return winComRun(func() error {
		if err := b.checkFrontmostLocked(); err != nil {
			return err
		}

		if err := winElevationBlocked(b.pid); err != nil {
			return err
		}

		el := b.refs[ref]
		if el == 0 {
			return fmt.Errorf("%w: %s", ErrElementNotFound, ref)
		}

		switch action {
		case "showMenu":
			if winExpand(el) {
				return nil
			}

			return b.rightClickElement(el)

		case "press":
			if winInvoke(el) || winToggle(el) || winSelectItem(el) || winExpand(el) {
				return nil
			}

			return b.clickElement(el)

		case "focus":
			if !winFailed(winComCall(el, winElementSetFocus)) {
				return nil
			}

			return b.clickElement(el)

		case "setValue":
			value, _ := args["value"].(string)
			if winSetValue(el, value) {
				return nil
			}

			return b.setValueWithInput(ctx, el, value)

		case "scroll":
			return b.scrollElement(el, winDelta(args))

		default:
			return fmt.Errorf("computer: unknown action %q", action)
		}
	})
}

func winExpand(el uintptr) bool {
	pattern := winPattern(el, winPatternExpandCollapse, winIIDExpandCollapsePattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	return !winFailed(winComCall(pattern, 3))
}

func winInvoke(el uintptr) bool {
	pattern := winPattern(el, winPatternInvoke, winIIDInvokePattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	return !winFailed(winComCall(pattern, 3))
}

func winToggle(el uintptr) bool {
	pattern := winPattern(el, winPatternToggle, winIIDTogglePattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	return !winFailed(winComCall(pattern, 3))
}

func winSelectItem(el uintptr) bool {
	pattern := winPattern(el, winPatternSelectionItem, winIIDSelectionItemPattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	return !winFailed(winComCall(pattern, 3))
}

func winScrollIntoView(el uintptr) bool {
	pattern := winPattern(el, winPatternScrollItem, winIIDScrollItemPattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	return !winFailed(winComCall(pattern, 3))
}

func winSetValue(el uintptr, value string) bool {
	pattern := winPattern(el, winPatternValue, winIIDValuePattern)
	if pattern == 0 {
		return false
	}
	defer winRelease(pattern)

	text := winBSTR(value)
	if text == 0 {
		return false
	}
	defer winCall(procSysFreeString, text)

	return !winFailed(winComCall(pattern, 3, text))
}

func winNativeHandle(el uintptr) uintptr {
	var native uintptr

	hr := winComCall(el, winElementVtblCachedNativeHandle, uintptr(unsafe.Pointer(&native)))
	if winFailed(hr) || native == 0 {
		hr = winComCall(el, winElementVtblCurrentNativeHandle, uintptr(unsafe.Pointer(&native)))
	}

	if winFailed(hr) {
		return 0
	}

	return native
}

func winWindowClass(hwnd uintptr) string {
	buf := make([]uint16, 256)

	length := winCall(procGetClassNameW, hwnd, uintptr(unsafe.Pointer(&buf[0])), 256)

	return windows.UTF16ToString(buf[:length])
}

func winNativeSetText(ctx context.Context, el uintptr, value string) bool {
	native := winNativeHandle(el)
	if native == 0 {
		return false
	}

	if !strings.Contains(strings.ToLower(winWindowClass(native)), "edit") {
		return false
	}

	previous, hadPrevious := winClipboardText()

	if err := winSetClipboardText(ctx, value); err != nil {
		return false
	}

	winComCall(el, winElementSetFocus)

	time.Sleep(20 * time.Millisecond)
	winCall(procSendMessageW, native, winEMSetSel, 0, ^uintptr(0))

	time.Sleep(20 * time.Millisecond)
	_ = winSendCombo("ctrl+v")

	time.Sleep(150 * time.Millisecond)

	if hadPrevious {
		restore, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		_ = winSetClipboardText(restore, previous)
	}

	return true
}

func (b *windowsBackend) setValueWithInput(ctx context.Context, el uintptr, value string) error {
	controlType, ok := winCachedInt(el, winElementVtblCachedControlType)
	if !ok || controlType == 0 {
		if current, currentOK := winCurrentInt(el, winElementVtblCurrentControlType); currentOK {
			controlType = current
		}
	}

	switch controlType {
	case 50003, 50004, 50030:
	default:
		return fmt.Errorf("computer: setValue unsupported for this control")
	}

	if winNativeSetText(ctx, el, value) {
		return nil
	}

	if err := b.clickElement(el); err != nil {
		if winFailed(winComCall(el, winElementSetFocus)) {
			return err
		}
	}

	time.Sleep(60 * time.Millisecond)

	if err := winSendCombo("ctrl+a"); err != nil {
		return err
	}

	time.Sleep(20 * time.Millisecond)

	return winPaste(ctx, value)
}

func winPattern(el uintptr, patternID int, iid windows.GUID) uintptr {
	var pattern uintptr

	g := iid
	hr := winComCall(el, winElementGetCurrentPatternAs,
		uintptr(patternID), uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&pattern)))
	if winFailed(hr) || pattern == 0 {
		return 0
	}

	return pattern
}

func (b *windowsBackend) clickElement(el uintptr) error {
	bounds := winCachedBounds(el)
	if bounds.W <= 0 || bounds.H <= 0 {
		bounds = winCurrentBounds(el)
	}

	if bounds.W <= 0 || bounds.H <= 0 {
		return fmt.Errorf("computer: element has no bounds")
	}

	if err := b.checkFrontmostLocked(); err != nil {
		return err
	}

	winClick(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2), "")

	return nil
}

func (b *windowsBackend) rightClickElement(el uintptr) error {
	bounds := winCachedBounds(el)
	if bounds.W <= 0 || bounds.H <= 0 {
		bounds = winCurrentBounds(el)
	}

	if bounds.W <= 0 || bounds.H <= 0 {
		return fmt.Errorf("computer: element has no bounds")
	}

	if err := b.checkFrontmostLocked(); err != nil {
		return err
	}

	winClick(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2), "right")

	return nil
}

func (b *windowsBackend) scrollElement(el uintptr, lines int) error {
	if lines == 0 {
		lines = 3
	}

	offscreen, known := winElementOffscreen(el)
	if known && offscreen && !winScrollIntoView(el) {
		return fmt.Errorf("computer: scroll unavailable for element")
	}

	bounds := winCachedBounds(el)
	if (known && offscreen) || bounds.W <= 0 || bounds.H <= 0 {
		bounds = winCurrentBounds(el)
	}

	if bounds.W <= 0 || bounds.H <= 0 {
		if winScrollIntoView(el) {
			return nil
		}

		return fmt.Errorf("computer: element has no bounds")
	}

	winScroll(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2), lines)

	return nil
}

func winElementOffscreen(el uintptr) (bool, bool) {
	return winPropertyBool(el, winElementGetCurrentPropertyValue, winPropIsOffscreen)
}

func winPointRoot(x, y int) uintptr {
	point := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32

	hwnd := winCall(procWindowFromPoint, point)
	if hwnd == 0 {
		return 0
	}

	return winCall(procGetAncestor, hwnd, winGARoot)
}

func winDelta(args map[string]any) int {
	switch value := args["delta"].(type) {
	case int:
		return value
	case float64:
		return int(value)
	default:
		return 0
	}
}

func (b *windowsBackend) checkFrontmostLocked() error {
	if b.pid == 0 {
		return nil
	}

	b.adoptForegroundLocked(b.pid)
	if winIsForeground(b.pid, b.hwnd) {
		return nil
	}

	front := winForegroundPID()
	title := ""

	if front != 0 {
		hwnd := winCall(procGetForegroundWindow)
		title = winWindowTitle(hwnd)
	}

	return fmt.Errorf("%w: target pid %d, frontmost %d (%q); call computer_activate",
		ErrAppChanged, b.pid, front, title)
}

func (b *windowsBackend) adoptForegroundLocked(expected uint32) {
	if expected == 0 || winIsForeground(expected, b.hwnd) {
		return
	}

	if pending := b.pendingHwnd; pending != 0 &&
		(b.pid != expected || b.hwnd == 0) &&
		winWindowPID(pending) == expected && winIsForeground(expected, pending) {
		b.setWindowLocked(expected, pending)
		b.pendingHwnd = 0

		return
	}

	if b.hwnd == 0 || winWindowPID(b.hwnd) != expected {
		foreground := winCall(procGetForegroundWindow)
		if foreground != 0 && winWindowPID(foreground) == expected {
			b.setWindowLocked(expected, foreground)
		}
	}
}

func (b *windowsBackend) Synthesize(ctx context.Context, pid int, event SyntheticEvent) error {
	return b.synthesizeWindow(ctx, &Window{PID: pid}, event)
}

func (b *windowsBackend) synthesizeWindow(ctx context.Context, window *Window, event SyntheticEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	expected := uint32(0)
	handle := uintptr(0)

	if window != nil {
		expected = uint32(window.PID)
		handle = window.handle
	}

	return winComRun(func() error {
		if expected == 0 {
			expected = b.pid
		}

		if expected != 0 {
			if handle != 0 {
				exact := winWindowForHandle(handle, expected)
				if exact == 0 || !winIsForeground(expected, exact) {
					return fmt.Errorf("%w: target pid %d; call computer_activate", ErrAppChanged, expected)
				}
				b.setWindowLocked(expected, exact)
			} else {
				b.adoptForegroundLocked(expected)
				if !winIsForeground(expected, b.hwnd) {
					return fmt.Errorf("%w: target pid %d; call computer_activate", ErrAppChanged, expected)
				}
				b.pid = expected
			}
		}

		if err := winElevationBlocked(expected); err != nil {
			return err
		}

		switch event.Kind {
		case "click":
			switch strings.ToLower(event.Button) {
			case "", "left":
			case "right":
			case "middle":
			default:
				return fmt.Errorf("computer: unknown mouse button %q", event.Button)
			}

			winClick(event.X, event.Y, strings.ToLower(event.Button))

		case "scroll":
			winScroll(event.X, event.Y, event.Delta)
			if event.DeltaX != 0 {
				winHWheel(event.X, event.Y, event.DeltaX)
			}

		case "drag":
			if err := winDrag(ctx, event); err != nil {
				return err
			}

		case "key":
			strokes, err := winParseCombo(event.Combo)
			if err != nil {
				return err
			}

			for _, stroke := range strokes {
				winSendKey(stroke)
			}

		case "paste":
			if err := winPaste(ctx, event.Text); err != nil {
				return err
			}

		default:
			return fmt.Errorf("computer: unknown synthetic event %q", event.Kind)
		}

		return nil
	})
}

func winIsForeground(pid uint32, hwnd uintptr) bool {
	foreground := winCall(procGetForegroundWindow)
	if foreground == 0 {
		return false
	}

	if hwnd != 0 && foreground == hwnd {
		return true
	}

	// Accept any foreground window owned by the target app: an app may show a
	// new window/tab (for example a browser popup) that becomes foreground while
	// our cached hwnd is a different top-level window of the same process.
	return winWindowPID(foreground) == pid
}

func winForegroundPID() uint32 {
	foreground := winCall(procGetForegroundWindow)
	if foreground == 0 {
		return 0
	}

	return winWindowPID(foreground)
}

func winWindowPID(hwnd uintptr) uint32 {
	var pid uint32

	winCall(procGetWindowThreadProcessID, hwnd, uintptr(unsafe.Pointer(&pid)))

	return pid
}

// winTokenIntegrityRID reads the integrity level RID from a process token
// (TokenIntegrityLevel). The buffer is TOKEN_MANDATORY_LABEL: a PSID followed by
// attributes; the RID is the SID's last sub-authority.
func winTokenIntegrityRID(token uintptr) (uint32, bool) {
	type mandatoryLabel struct {
		sid        unsafe.Pointer
		attributes uint32
	}

	var (
		buffer [256]byte
		needed uint32
	)

	ok := winCall(procGetTokenInformation, token, winTokenIntegrityLevel,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 {
		return 0, false
	}

	label := (*mandatoryLabel)(unsafe.Pointer(&buffer[0]))
	if label.sid == nil {
		return 0, false
	}

	count := *(*uint8)(unsafe.Add(label.sid, 1))
	if count == 0 {
		return 0, false
	}

	return *(*uint32)(unsafe.Add(label.sid, 8+uintptr(count-1)*4)), true
}

// winIntegrityRID returns the integrity level of a process, or false when the
// token cannot be read (for example a protected process).
func winIntegrityRID(pid uint32) (uint32, bool) {
	handle := winCall(procOpenProcess, winProcessQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return 0, false
	}
	defer winCall(procCloseHandle, handle)

	var token uintptr
	if winCall(procOpenProcessToken, handle, winTokenQuery, uintptr(unsafe.Pointer(&token))) == 0 {
		return 0, false
	}
	defer winCall(procCloseHandle, token)

	return winTokenIntegrityRID(token)
}

// winCurrentIntegrityRID returns this process's integrity level. GetCurrentProcess
// returns the pseudo-handle (HANDLE)-1.
func winCurrentIntegrityRID() (uint32, bool) {
	var token uintptr
	if winCall(procOpenProcessToken, ^uintptr(0), winTokenQuery, uintptr(unsafe.Pointer(&token))) == 0 {
		return 0, false
	}
	defer winCall(procCloseHandle, token)

	return winTokenIntegrityRID(token)
}

// winElevationBlocked reports ErrNeedsElevation when the target process runs at a
// higher integrity level than this one: Windows UIPI then silently drops
// SendInput/SetCursorPos, so clicks and keys would have no effect.
func winElevationBlocked(pid uint32) error {
	if pid == 0 {
		return nil
	}

	target, ok := winIntegrityRID(pid)
	if !ok {
		return nil
	}

	current, ok := winCurrentIntegrityRID()
	if !ok {
		return nil
	}

	if target > current {
		return fmt.Errorf("%w (target pid %d is %#x, this process is %#x)",
			ErrNeedsElevation, pid, target, current)
	}

	return nil
}

func winWindowTitle(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}

	length := winCall(procGetWindowTextLengthW, hwnd)
	if length == 0 {
		return ""
	}

	buf := make([]uint16, length+1)
	winCall(procGetWindowTextW, hwnd, uintptr(unsafe.Pointer(&buf[0])), length+1)

	return windows.UTF16ToString(buf)
}

var winEnumState struct {
	pid uint32
	out []winWindow
}

var winEnumCallback = syscall.NewCallback(winEnumWindowsProc)

func winEnumWindowsProc(hwnd uintptr, _ uintptr) uintptr {
	visible := winCall(procIsWindowVisible, hwnd)
	if visible == 0 {
		return 1
	}

	pid := winWindowPID(hwnd)
	if winEnumState.pid != 0 && pid != winEnumState.pid {
		return 1
	}

	winEnumState.out = append(winEnumState.out, winWindow{
		hwnd:  hwnd,
		pid:   pid,
		title: winWindowTitle(hwnd),
	})

	return 1
}

func winEnumerate(pid uint32) []winWindow {
	winEnumState.pid = pid
	winEnumState.out = nil

	winCall(procEnumWindows, winEnumCallback, 0)

	out := winEnumState.out
	winEnumState.out = nil

	return out
}

func winWindowForHandle(hwnd uintptr, pid uint32) uintptr {
	if hwnd == 0 || winWindowPID(hwnd) != pid {
		return 0
	}

	if winCall(procIsWindow, hwnd) == 0 {
		return 0
	}

	return hwnd
}

func winWindowForTitle(pid uint32, title string) uintptr {
	foreground := winCall(procGetForegroundWindow)
	if foreground != 0 && winWindowPID(foreground) == pid &&
		strings.EqualFold(winWindowTitle(foreground), title) {
		return foreground
	}

	for _, candidate := range winEnumerate(pid) {
		if strings.EqualFold(candidate.title, title) {
			return candidate.hwnd
		}
	}

	return 0
}

func winWindowForPID(pid uint32, title string) uintptr {
	foreground := winCall(procGetForegroundWindow)
	if foreground != 0 && winWindowPID(foreground) == pid {
		if title == "" || strings.EqualFold(winWindowTitle(foreground), title) {
			return foreground
		}
	}

	var (
		best     uintptr
		bestArea int64
	)

	for _, candidate := range winEnumerate(pid) {
		if title != "" && strings.EqualFold(candidate.title, title) {
			return candidate.hwnd
		}

		var rect winRect
		winCall(procGetWindowRect, candidate.hwnd, uintptr(unsafe.Pointer(&rect)))

		area := int64(rect.Right-rect.Left) * int64(rect.Bottom-rect.Top)
		if area > bestArea {
			best = candidate.hwnd
			bestArea = area
		}
	}

	return best
}

func winAppName(pid uint32, title string) string {
	name, _ := winProcessImage(pid)
	if name == "" {
		return title
	}

	switch strings.ToLower(name) {
	case "applicationframehost", "shellexperiencehost", "searchhost",
		"startmenuexperiencehost", "textinputhost", "runtimebroker":
		if title != "" {
			return title
		}
	}

	return name
}

func winProcessPath(pid uint32) string {
	_, path := winProcessImage(pid)

	return path
}

func winProcessImage(pid uint32) (string, string) {
	handle := winCall(procOpenProcess, winProcessQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return "", ""
	}
	defer winCall(procCloseHandle, handle)

	buf := make([]uint16, 32768)
	size := uint32(len(buf))

	ok := winCall(procQueryFullProcessImageName,
		handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size == 0 {
		return "", ""
	}

	path := windows.UTF16ToString(buf[:size])
	base := path

	if index := strings.LastIndexAny(base, `\/`); index >= 0 {
		base = base[index+1:]
	}

	if strings.HasSuffix(strings.ToLower(base), ".exe") {
		base = base[:len(base)-4]
	}

	return base, path
}

type winMouseInput struct {
	dx        int32
	dy        int32
	mouseData uint32
	flags     uint32
	time      uint32
	_         uint32
	extraInfo uintptr
}

type winKeybdInput struct {
	vk        uint16
	scan      uint16
	flags     uint32
	time      uint32
	_         uint32
	extraInfo uintptr
}

type winInput struct {
	kind uint32
	_    uint32
	data winMouseInput
}

func winSendInput(input winInput) {
	size := unsafe.Sizeof(input)
	winCall(procSendInput, 1, uintptr(unsafe.Pointer(&input)), size)
}

func winMouseSend(flags uint32, x, y int, data uint32) {
	var input winInput

	input.kind = winInputMouse
	input.data.dx = int32(x)
	input.data.dy = int32(y)
	input.data.mouseData = data
	input.data.flags = flags

	winSendInput(input)
}

func winSignExtendMetric(value uintptr) int {
	return int(int32(uint32(value)))
}

func winSystemMetric(index uintptr) int {
	// GetSystemMetrics returns a 32-bit int. Sign-extend it because a virtual
	// screen origin can be negative (a monitor left of or above the primary).
	return winSignExtendMetric(winCall(procGetSystemMetrics, index))
}

func winMouseAbs(x, y int) (int32, int32) {
	vx := winSystemMetric(winSMXVirtualScreen)
	vy := winSystemMetric(winSMYVirtualScreen)
	vw := winSystemMetric(winSMCXVirtualScreen)
	vh := winSystemMetric(winSMCYVirtualScreen)

	if vw <= 1 || vh <= 1 {
		return int32(x), int32(y)
	}

	ax := float64(x-vx) * 65535.0 / float64(vw-1)
	ay := float64(y-vy) * 65535.0 / float64(vh-1)

	return int32(math.Round(ax)), int32(math.Round(ay))
}

func winMove(x, y int) {
	ax, ay := winMouseAbs(x, y)
	winMouseSend(winMouseMove|winMouseAbsolute|winMouseVirtualDesk, int(ax), int(ay), 0)
}

func winClick(x, y int, button string) {
	winMove(x, y)

	switch button {
	case "right":
		winMouseSend(winMouseRightDown, 0, 0, 0)
		winMouseSend(winMouseRightUp, 0, 0, 0)
	case "middle":
		winMouseSend(winMouseMiddleDown, 0, 0, 0)
		winMouseSend(winMouseMiddleUp, 0, 0, 0)
	default:
		winMouseSend(winMouseLeftDown, 0, 0, 0)
		winMouseSend(winMouseLeftUp, 0, 0, 0)
	}
}

func winScroll(x, y, lines int) {
	winMove(x, y)
	winMouseSend(winMouseWheel, 0, 0, uint32(int32(-lines*120)))
}

func winHWheel(x, y, lines int) {
	winMove(x, y)
	winMouseSend(winMouseHWheel, 0, 0, uint32(int32(lines*120)))
}

func winDrag(ctx context.Context, event SyntheticEvent) error {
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
	winMove(x, y)
	winMouseSend(winMouseLeftDown, 0, 0, 0)

	defer winMouseSend(winMouseLeftUp, 0, 0, 0)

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
			progress = winEaseInOut(progress)
		}

		x = int(math.Round(float64(event.X) + (float64(event.ToX)-float64(event.X))*progress))
		y = int(math.Round(float64(event.Y) + (float64(event.ToY)-float64(event.Y))*progress))

		if event.Human {
			x += rand.IntN(3) - 1
			y += rand.IntN(3) - 1
		}

		winMove(x, y)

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

func winEaseInOut(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}

	f := -2*t + 2

	return 1 - f*f*f/2
}

type winKeyStroke struct {
	vk       uint16
	up       bool
	extended bool
}

func winSendKey(stroke winKeyStroke) {
	var input winInput

	input.kind = winInputKeyboard
	key := (*winKeybdInput)(unsafe.Pointer(&input.data))
	key.vk = stroke.vk

	scan := winCall(procMapVirtualKeyW, uintptr(stroke.vk), 0)
	key.scan = uint16(scan)

	if stroke.extended {
		key.flags |= winKeyExtended
	}

	if stroke.up {
		key.flags |= winKeyUp
	}

	winSendInput(input)
}

var winVirtualKeys = map[string]uint16{
	"a": 'A', "b": 'B', "c": 'C', "d": 'D', "e": 'E', "f": 'F', "g": 'G',
	"h": 'H', "i": 'I', "j": 'J', "k": 'K', "l": 'L', "m": 'M', "n": 'N',
	"o": 'O', "p": 'P', "q": 'Q', "r": 'R', "s": 'S', "t": 'T', "u": 'U',
	"v": 'V', "w": 'W', "x": 'X', "y": 'Y', "z": 'Z',
	"0": '0', "1": '1', "2": '2', "3": '3', "4": '4',
	"5": '5', "6": '6', "7": '7', "8": '8', "9": '9',
	"return": 0x0D, "enter": 0x0D, "tab": 0x09, "space": 0x20,
	"backspace": 0x08, "delete": 0x2E, "del": 0x2E, "escape": 0x1B, "esc": 0x1B,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"insert": 0x2D, "printscreen": 0x2C, "pause": 0x13, "capslock": 0x14,
	"minus": 0xBD, "-": 0xBD, "equal": 0xBB, "=": 0xBB,
	"comma": 0xBC, ",": 0xBC, "period": 0xBE, ".": 0xBE,
	"slash": 0xBF, "/": 0xBF, "semicolon": 0xBA, ";": 0xBA,
	"apostrophe": 0xDE, "'": 0xDE, "leftbracket": 0xDB, "[": 0xDB,
	"rightbracket": 0xDD, "]": 0xDD, "backslash": 0xDC, "\\": 0xDC,
	"grave": 0xC0, "`": 0xC0,
	"numpad0": 0x60, "numpad1": 0x61, "numpad2": 0x62, "numpad3": 0x63,
	"numpad4": 0x64, "numpad5": 0x65, "numpad6": 0x66, "numpad7": 0x67,
	"numpad8": 0x68, "numpad9": 0x69, "numpadmultiply": 0x6A,
	"numpadadd": 0x6B, "numpadsubtract": 0x6D, "numpaddecimal": 0x6E,
	"numpaddivide": 0x6F,
	"f1":           0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
	"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
	"f13": 0x7C, "f14": 0x7D, "f15": 0x7E, "f16": 0x7F,
	"f17": 0x80, "f18": 0x81, "f19": 0x82, "f20": 0x83, "f21": 0x84,
	"f22": 0x85, "f23": 0x86, "f24": 0x87,
	"shift": 0x10, "ctrl": 0x11, "control": 0x11, "alt": 0x12,
	"win": 0x5B, "windows": 0x5B, "super": 0x5B,
}

func winParseCombo(combo string) ([]winKeyStroke, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+")
	if len(parts) == 0 {
		return nil, fmt.Errorf("computer: empty key combo")
	}

	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" {
		return nil, fmt.Errorf("computer: empty key combo")
	}

	var modifiers []winKeyStroke
	for _, part := range parts[:len(parts)-1] {
		switch strings.TrimSpace(part) {
		case "ctrl", "control", "cmd", "command", "meta":
			modifiers = append(modifiers, winKeyStroke{vk: 0x11})
		case "shift":
			modifiers = append(modifiers, winKeyStroke{vk: 0x10})
		case "alt", "option", "opt":
			modifiers = append(modifiers, winKeyStroke{vk: 0x12})
		case "win", "windows", "super":
			modifiers = append(modifiers, winKeyStroke{vk: 0x5B, extended: true})
		default:
			return nil, fmt.Errorf("computer: unknown modifier %q", part)
		}
	}

	vk, extended, ok := winVirtualKey(key)
	if !ok {
		return nil, fmt.Errorf("computer: unknown key %q", key)
	}

	strokes := make([]winKeyStroke, 0, len(modifiers)*2+2)
	strokes = append(strokes, modifiers...)

	strokes = append(strokes,
		winKeyStroke{vk: vk, extended: extended},
		winKeyStroke{vk: vk, extended: extended, up: true})

	for i := len(modifiers) - 1; i >= 0; i-- {
		modifier := modifiers[i]
		modifier.up = true
		strokes = append(strokes, modifier)
	}

	return strokes, nil
}

func winVirtualKey(key string) (uint16, bool, bool) {
	if vk, ok := winVirtualKeys[key]; ok {
		return vk, winExtendedKey(vk), true
	}

	switch {
	case strings.HasPrefix(key, "f") && len(key) > 1:
		if number, err := strconv.Atoi(key[1:]); err == nil && number >= 1 && number <= 24 {
			return uint16(0x6F + number), false, true
		}
	}

	return 0, false, false
}

func winSendCombo(combo string) error {
	strokes, err := winParseCombo(combo)
	if err != nil {
		return err
	}

	for _, stroke := range strokes {
		winSendKey(stroke)
	}

	return nil
}

func winExtendedKey(vk uint16) bool {
	switch vk {
	case 0x25, 0x26, 0x27, 0x28, 0x24, 0x23, 0x21, 0x22, 0x2D, 0x2C, 0x5B, 0x5D:
		return true
	default:
		return false
	}
}

func winPaste(ctx context.Context, text string) error {
	previous, hadPrevious := winClipboardText()

	if err := winSetClipboardText(ctx, text); err != nil {
		return err
	}

	if err := winSendCombo("ctrl+v"); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
	case <-time.After(150 * time.Millisecond):
	}

	if hadPrevious {
		restore, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		_ = winSetClipboardText(restore, previous)
	}

	return nil
}

func winOpenClipboard(ctx context.Context) error {
	for attempt := 0; attempt < 10; attempt++ {
		if ok := winCall(procOpenClipboard, 0); ok != 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}

	return errors.New("computer: cannot open clipboard")
}

func winClipboardText() (string, bool) {
	available := winCall(procIsClipboardFormatAvail, winCFUnicodeText)
	if available == 0 {
		return "", false
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := winOpenClipboard(ctx); err != nil {
		return "", false
	}
	defer winCall(procCloseClipboard)

	handle := winCall(procGetClipboardData, winCFUnicodeText)
	if handle == 0 {
		return "", false
	}

	ptr := winCall(procGlobalLock, handle)
	if ptr == 0 {
		return "", false
	}
	defer winCall(procGlobalUnlock, handle)

	return windows.UTF16PtrToString((*uint16)(winPointer(ptr))), true
}

func winSetClipboardText(ctx context.Context, text string) error {
	encoded, err := windows.UTF16FromString(text)
	if err != nil {
		return fmt.Errorf("computer: clipboard text: %w", err)
	}

	if err := winOpenClipboard(ctx); err != nil {
		return err
	}
	defer winCall(procCloseClipboard)

	winCall(procEmptyClipboard)

	size := uintptr(len(encoded) * 2)

	handle := winCall(procGlobalAlloc, winGMEMoveable, size)
	if handle == 0 {
		return errors.New("computer: GlobalAlloc failed")
	}

	ptr := winCall(procGlobalLock, handle)
	if ptr == 0 {
		winCall(procGlobalFree, handle)

		return errors.New("computer: GlobalLock failed")
	}

	copy(unsafe.Slice((*uint16)(winPointer(ptr)), len(encoded)), encoded)
	winCall(procGlobalUnlock, handle)

	if ok := winCall(procSetClipboardData, winCFUnicodeText, handle); ok == 0 {
		winCall(procGlobalFree, handle)

		return errors.New("computer: SetClipboardData failed")
	}

	return nil
}

func (b *windowsBackend) Screenshot(ctx context.Context, w *Window) ([]byte, string, *Rect, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}

	var (
		data   []byte
		bounds *Rect
		err    error
	)

	err = winComRun(func() error {
		result, rect, captureErr := winCapture(w)
		if captureErr != nil {
			return captureErr
		}

		data = result
		bounds = rect

		return nil
	})

	return data, "image/png", bounds, err
}

func winCapture(w *Window) ([]byte, *Rect, error) {
	pid := uint32(0)
	title := ""
	handle := uintptr(0)
	explicitHandle := false

	if w != nil {
		pid = uint32(w.PID)
		title = w.Title
		handle = w.handle
		explicitHandle = handle != 0
	}

	if pid == 0 {
		pid = winForegroundPID()
	}

	if pid == 0 {
		return nil, nil, ErrNoFrontmost
	}

	hwnd := winWindowForHandle(handle, pid)
	if explicitHandle && hwnd == 0 {
		return nil, nil, fmt.Errorf("computer: no capturable window")
	}
	if hwnd == 0 {
		hwnd = winWindowForPID(pid, title)
	}
	if hwnd == 0 {
		return nil, nil, fmt.Errorf("computer: no capturable window")
	}

	if !winRestoreVisible(hwnd) {
		return nil, nil, ErrCaptureBlank
	}

	rect, ok := winWindowRect(hwnd)
	if !ok || rect.Left <= -30000 || rect.Top <= -30000 {
		return nil, nil, fmt.Errorf("computer: window bounds unavailable")
	}

	width := int(rect.Right - rect.Left)
	height := int(rect.Bottom - rect.Top)
	if width <= 0 || height <= 0 {
		return nil, nil, fmt.Errorf("computer: window has no size")
	}

	screenDC := winCall(procGetDC, 0)
	if screenDC == 0 {
		return nil, nil, fmt.Errorf("computer: GetDC failed")
	}
	defer winCall(procReleaseDC, 0, screenDC)

	memDC := winCall(procCreateCompatibleDC, screenDC)
	if memDC == 0 {
		return nil, nil, fmt.Errorf("computer: CreateCompatibleDC failed")
	}
	defer winCall(procDeleteDC, memDC)

	header := windowsBitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(windowsBitmapInfoHeader{})),
		Width:       int32(width),
		Height:      int32(-height),
		Planes:      1,
		BitCount:    32,
		Compression: 0,
	}

	var bitsPtr uintptr

	bitmap := winCall(procCreateDIBSection,
		screenDC,
		uintptr(unsafe.Pointer(&header)),
		winDIBRGBColors,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0, 0)

	if bitmap == 0 || bitsPtr == 0 {
		return nil, nil, fmt.Errorf("computer: CreateDIBSection failed")
	}
	defer winCall(procDeleteObject, bitmap)

	old := winCall(procSelectObject, memDC, bitmap)
	defer winCall(procSelectObject, memDC, old)

	pixels := unsafe.Slice((*byte)(winPointer(bitsPtr)), width*height*4)

	foreground := false
	if pid := winWindowPID(hwnd); pid != 0 && winIsForeground(pid, hwnd) {
		foreground = true
	}

	if foreground {
		// When the target really is frontmost, the screen bits are exactly what
		// the user sees. PrintWindow can return a stale or partially composited
		// frame for CEF/DirectComposition windows even while they are foreground,
		// so the screen capture is authoritative in that case.
		winDesktopBlit(memDC, screenDC, rect, width, height)
	}

	if !foreground || winPixelsBlank(pixels) {
		drawn := winCall(procPrintWindow, hwnd, memDC, winPWRenderFullContent) != 0
		if !drawn || winPixelsBlank(pixels) {
			winWindowBlit(memDC, hwnd, width, height)
		}
	}

	winCall(procSelectObject, memDC, old)

	if winPixelsBlank(pixels) {
		return nil, nil, ErrCaptureBlank
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	for i := 0; i < width*height; i++ {
		img.Pix[i*4] = pixels[i*4+2]
		img.Pix[i*4+1] = pixels[i*4+1]
		img.Pix[i*4+2] = pixels[i*4]
		img.Pix[i*4+3] = 255
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return nil, nil, err
	}

	return buffer.Bytes(), &Rect{
		X: float64(rect.Left),
		Y: float64(rect.Top),
		W: float64(width),
		H: float64(height),
	}, nil
}

func winPixelsBlank(pixels []byte) bool {
	for offset := 0; offset+3 < len(pixels); offset += 4 {
		if pixels[offset] != 0 || pixels[offset+1] != 0 || pixels[offset+2] != 0 {
			return false
		}
	}

	return true
}

// winDesktopBlit copies the on-screen pixels for a window rectangle. It is only
// used when the target is frontmost, so the bits are the target and not whatever
// covers it.
func winDesktopBlit(memDC, screenDC uintptr, rect winRect, width, height int) {
	winCall(procBitBlt, memDC, 0, 0, uintptr(width), uintptr(height),
		screenDC, uintptr(rect.Left), uintptr(rect.Top), winSrcCopy)
}

func winWindowBlit(memDC, hwnd uintptr, width, height int) {
	windowDC := winCall(procGetWindowDC, hwnd)
	if windowDC == 0 {
		return
	}
	defer winCall(procReleaseDC, hwnd, windowDC)

	winCall(procBitBlt, memDC, 0, 0, uintptr(width), uintptr(height),
		windowDC, 0, 0, winSrcCopy)
}

// winWindowRect returns the visible screen rectangle. GetWindowRect includes the
// invisible DWM resize border on Windows 10/11, which shifts a screen capture and
// the pixel-to-point mapping; the DWM extended frame bounds match the pixels.
func winWindowRect(hwnd uintptr) (winRect, bool) {
	var rect winRect

	hr := winCall(procDwmGetWindowAttribute, hwnd,
		uintptr(winDwmwaExtendedFrameBounds), uintptr(unsafe.Pointer(&rect)), unsafe.Sizeof(rect))
	if int32(hr) >= 0 && rect.Right > rect.Left && rect.Bottom > rect.Top {
		return rect, true
	}

	if winCall(procGetWindowRect, hwnd, uintptr(unsafe.Pointer(&rect))) == 0 {
		return winRect{}, false
	}

	if rect.Right <= rect.Left || rect.Bottom <= rect.Top {
		return winRect{}, false
	}

	return rect, true
}

// winRestoreVisible restores a minimized (or parked off-screen) window and
// reports whether it now has a real on-screen rectangle. A minimized window
// renders no content and parks around (-32000,-32000), which otherwise shows up
// as a blank capture or a 0x0 scene.
func winRestoreVisible(hwnd uintptr) bool {
	if winCall(procIsIconic, hwnd) != 0 {
		winCall(procShowWindow, hwnd, winSWRestore)
	}

	var rect winRect

	for attempt := 0; attempt < 25; attempt++ {
		if winCall(procGetWindowRect, hwnd, uintptr(unsafe.Pointer(&rect))) != 0 &&
			winCall(procIsIconic, hwnd) == 0 &&
			rect.Left > -30000 && rect.Top > -30000 &&
			rect.Right > rect.Left && rect.Bottom > rect.Top {
			return true
		}

		time.Sleep(10 * time.Millisecond)
	}

	return false
}

type windowsBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

func setWindowsDPIAware() {
	if err := procSetProcessDpiAwarenessCtx.Find(); err == nil {
		if ok := winCall(procSetProcessDpiAwarenessCtx, ^uintptr(3)); ok != 0 {
			return
		}
	}

	if err := procSetProcessDPIAware.Find(); err == nil {
		winCall(procSetProcessDPIAware)
	}
}
